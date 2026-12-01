//go:build unix

package hack

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeLimaBaseline is limactl, git, go and sysctl for lima-baseline.sh. limactl's list -q
// prints $FAKE_VMS, its status is $FAKE_STATUS, its stop exits $FAKE_STOP_RC, and its shell,
// the lock check, exits $FAKE_LOCK_RC. go build writes a bin/sbbench that logs its run and
// writes one record.
var fakeLimaBaseline = map[string]string{
	"limactl": `#!/bin/sh
echo "limactl $*" >> "$FAKE_STATE/calls"
case "$1 $2" in
"list -q") printf '%s\n' $FAKE_VMS ;;
"list --format") echo "$FAKE_STATUS" ;;
"stop "*) exit "${FAKE_STOP_RC:-0}" ;;
"shell "*) exit "${FAKE_LOCK_RC:-0}" ;; # sudo flock -n /run/sandbox-bench.lock true
esac
`,
	"git": "#!/bin/sh\necho abc1234\n",
	"go": `#!/bin/sh
if [ "$1" = version ]; then echo "go version go1.26.11 fake"; exit 0; fi
echo "go $*" >> "$FAKE_STATE/calls"
mkdir -p bin
printf '#!/bin/sh\necho "sbbench $*" >> "$FAKE_STATE/calls"\nfor a; do [ "$p" = -out ] && o=$a; p=$a; done\necho "{}" >> "$o"\n' > bin/sbbench
chmod +x bin/sbbench
`,
	"sysctl": "#!/bin/sh\necho 'Fake CPU'\n",
}

// TestLimaBaseline covers the four VM states that PR #21 tried by hand: missing, Stopped,
// Running, and Running with a stop that fails. A Running VM whose measuring lock is held is
// left alone.
func TestLimaBaseline(t *testing.T) {
	const sbRun = "bin/sbbench run -runtime lima -workload exec -n 5 -warmup 0 -timeout 300s -out results/r/lima.jsonl"
	const status, shell = "limactl list --format {{.Status}} sandbox-bench", "limactl shell sandbox-bench -- sudo flock -n /run/sandbox-bench.lock true"
	const build = "go build -ldflags -X main.commit=abc1234 -o bin/sbbench ./cmd/sbbench"
	sb := "sbbench " + sbRun[len("bin/sbbench "):]
	for _, c := range []struct {
		name, vms, status, stopRC, lockRC string
		code                              int
		calls                             []string // after limactl list -q
	}{
		{"missing", "other", "", "", "", 1, nil},
		{"stopped", "sandbox-bench", "Stopped", "", "", 0, []string{status, build, status, sb}},
		{"running", "sandbox-bench", "Running", "", "", 0, []string{status, shell, build, status, "limactl stop sandbox-bench", sb}},
		{"failing stop", "sandbox-bench", "Running", "1", "", 1, []string{status, shell, build, status, "limactl stop sandbox-bench"}},
		{"lock held", "sandbox-bench", "Running", "", "1", 1, []string{status, shell}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := checkout(t, "lima-baseline.sh")
			state := t.TempDir()
			_, path := fakes(t, fakeLimaBaseline)
			p, code := run(t, []string{path, "FAKE_STATE=" + state, "FAKE_VMS=" + c.vms, "FAKE_STATUS=" + c.status, "FAKE_STOP_RC=" + c.stopRC, "FAKE_LOCK_RC=" + c.lockRC},
				filepath.Join(root, "hack/lima-baseline.sh"), "r")
			if code != c.code {
				t.Fatalf("exit %d, want %d\nstderr:\n%s", code, c.code, &p.stderr)
			}
			calls := lines(t, filepath.Join(state, "calls"))
			want := append([]string{"limactl list -q"}, c.calls...)
			if refuse := map[string]string{"missing": "no sandbox-bench instance", "lock held": "another measuring run holds the VM"}[c.name]; refuse != "" {
				if !strings.Contains(p.stderr.String(), refuse) || exists(filepath.Join(root, "results/r")) || strings.Join(calls, "\n") != strings.Join(want, "\n") {
					t.Fatalf("stderr %q, results/r made: %v, calls %q", &p.stderr, exists(filepath.Join(root, "results/r")), calls)
				}
				return
			}
			if strings.Join(calls, "\n") != strings.Join(want, "\n") {
				t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
			}
			cmds := lines(t, filepath.Join(root, "results/r/commands.txt"))
			if !regexp.MustCompile(`^# lima-baseline\.sh r 5 started \S+Z$`).MatchString(cmds[0]) || cmds[1] != "# commit abc1234, built with go version go1.26.11 fake" {
				t.Errorf("commands.txt starts %q", cmds[:2])
			}
			if c.code == 0 && cmds[2] != sbRun+"  # on the macOS host, Fake CPU" {
				t.Errorf("commands.txt logs %q", cmds[2])
			}
			if last := cmds[len(cmds)-1]; !regexp.MustCompile(`^# finished \S+ status=` + map[int]string{0: "0", 1: "1"}[c.code] + `$`).MatchString(last) {
				t.Errorf("commands.txt ends with %q", last)
			}
		})
	}
}
