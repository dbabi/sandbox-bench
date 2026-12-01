//go:build unix

package hack

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeLimaBaseline is limactl, git, go and sysctl for lima-baseline.sh. limactl's list -q
// prints $FAKE_VMS, its status is $FAKE_STATUS, and its stop exits $FAKE_STOP_RC. go build
// writes a bin/sbbench that logs its run and writes one record.
var fakeLimaBaseline = map[string]string{
	"limactl": `#!/bin/sh
echo "limactl $*" >> "$FAKE_STATE/calls"
case "$1 $2" in
"list -q") printf '%s\n' $FAKE_VMS ;;
"list --format") echo "$FAKE_STATUS" ;;
"stop "*) exit "${FAKE_STOP_RC:-0}" ;;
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
// Running, and Running with a stop that fails.
func TestLimaBaseline(t *testing.T) {
	const sbRun = "bin/sbbench run -runtime lima -workload exec -n 5 -warmup 0 -timeout 300s -out results/r/lima.jsonl"
	for _, c := range []struct {
		name, vms, status, stopRC string
		code                      int
		calls                     []string // after the list calls
	}{
		{"missing", "other", "", "", 1, nil},
		{"stopped", "sandbox-bench", "Stopped", "", 0, []string{"sbbench " + sbRun[len("bin/sbbench "):]}},
		{"running", "sandbox-bench", "Running", "", 0, []string{"limactl stop sandbox-bench", "sbbench " + sbRun[len("bin/sbbench "):]}},
		{"failing stop", "sandbox-bench", "Running", "1", 1, []string{"limactl stop sandbox-bench"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := checkout(t, "lima-baseline.sh")
			state := t.TempDir()
			_, path := fakes(t, fakeLimaBaseline)
			p, code := run(t, []string{path, "FAKE_STATE=" + state, "FAKE_VMS=" + c.vms, "FAKE_STATUS=" + c.status, "FAKE_STOP_RC=" + c.stopRC},
				filepath.Join(root, "hack/lima-baseline.sh"), "r")
			if code != c.code {
				t.Fatalf("exit %d, want %d\nstderr:\n%s", code, c.code, &p.stderr)
			}
			if c.name == "missing" {
				if !strings.Contains(p.stderr.String(), "no sandbox-bench instance") || exists(filepath.Join(root, "results/r")) {
					t.Fatalf("a missing VM: stderr %q, and results/r exists: %v", &p.stderr, exists(filepath.Join(root, "results/r")))
				}
				return
			}
			calls := lines(t, filepath.Join(state, "calls"))
			want := append([]string{"limactl list -q", "go build -ldflags -X main.commit=abc1234 -o bin/sbbench ./cmd/sbbench",
				"limactl list --format {{.Status}} sandbox-bench"}, c.calls...)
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
