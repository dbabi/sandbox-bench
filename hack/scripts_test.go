//go:build unix

// Package hack tests the scripts in hack/. Each test runs a script in a temp copy of the
// checkout with fake commands on PATH, so it needs bash and coreutils, but no VM, root,
// KVM, perf, bpftrace or Firecracker.
package hack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain runs this test binary as the fake bpftrace when kvm-exits.sh starts it. bash
// starts a background job with SIGINT ignored, and a shell script cannot undo that, so a
// fake that must catch SIGINT, as bpftrace does, cannot be a script.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "bpftrace" {
		fakeBpftrace()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// checkout copies the named scripts into a temp tree laid out like the checkout, which
// the VM mounts at /bench. It returns the tree's root as the scripts see it.
func checkout(t *testing.T, scripts ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scripts {
		write(t, filepath.Join(root, "hack", s), read(t, s))
	}
	return root
}

// write writes an executable file, and its directory.
func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(read(t, path), "\n"), "\n")
}

func sum(t *testing.T, path string) string {
	t.Helper()
	s := sha256.Sum256([]byte(read(t, path)))
	return hex.EncodeToString(s[:])
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// fakes writes fake commands into a new directory and returns it, and a PATH setting that
// finds them first.
func fakes(t *testing.T, scripts map[string]string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	write(t, filepath.Join(dir, "flock"), fakeFlock) // macOS has no flock; a script may replace it
	for name, s := range scripts {
		write(t, filepath.Join(dir, name), s)
	}
	return dir, "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// fastSleep makes every sleep in a script short.
const fastSleep = "#!/bin/sh\nexec /bin/sleep 0.1\n"

type proc struct {
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer
}

// fakeFlock stands in for flock(1), which bench.sh and flame.sh take their lock with. It takes
// the lock unless FAKE_FLOCK=held.
const fakeFlock = "#!/bin/sh\n[ \"$FAKE_FLOCK\" = held ] && exit 1\nexit 0\n"

// start starts a script in its own process group, as a terminal would, with env added to
// this test's environment. The measuring lock is a temp file unless env names one.
func start(t *testing.T, env []string, path string, args ...string) *proc {
	t.Helper()
	p := &proc{cmd: exec.Command(path, args...)}
	p.cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "SANDBOX_BENCH_APPEND=")
	}), append([]string{"SANDBOX_BENCH_LOCK=" + filepath.Join(t.TempDir(), "lock")}, env...)...)
	p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
	p.cmd.Dir = t.TempDir() // the scripts must not write where they start
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd.WaitDelay = 10 * time.Second // a child left behind must not hold the output open
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) })
	return p
}

// wait returns the script's exit status. It fails the test if the script runs over
// 3 minutes, which only a busy Mac comes near.
func (p *proc) wait(t *testing.T) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(3 * time.Minute):
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-done
		t.Fatalf("%s ran over 3 minutes\nstdout:\n%s\nstderr:\n%s", p.cmd.Path, &p.stdout, &p.stderr)
	}
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0
}

func run(t *testing.T, env []string, path string, args ...string) (*proc, int) {
	t.Helper()
	p := start(t, env, path, args...)
	return p, p.wait(t)
}

// waitFor waits up to a minute for a file to have at least n lines.
func waitFor(t *testing.T, path string, n int) {
	t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(path); err == nil && bytes.Count(b, []byte("\n")) >= n {
			return
		}
	}
	t.Fatalf("%s did not get %d lines", path, n)
}

// fakeSbbench stands in for bin/sbbench-linux-arm64. It logs how it was called and writes
// what the real one would. FAKE_FAIL fails that subcommand. FAKE_FIRST_RUN makes the
// first `run` change the checkout, as a rebuild and an editor on the Mac would, or block
// until a signal ends it.
const fakeSbbench = `#!/bin/sh
echo "$0 $*" >> "$FAKE_STATE/calls"
for a; do [ "$prev" = -out ] && out=$a; prev=$a; done
if [ "$1" = "$FAKE_FAIL" ]; then echo "sbbench: fake $1 failure" >&2; exit 1; fi
case $1 in
env) echo '{"fake": "env"}' ;;
snapshot) echo "snapshot in /fake" ;;
report) echo "# fake report of $2 $3" ;;
density)
  echo '{"kind":"density"}' >> "$out"
  echo "sbbench: fake/python: 5 sandboxes (max)" >&2 ;;
run)
  # FAKE_CRASH_AT=N: the Nth run call writes one record and dies, once, as a run does when the VM dies.
  if [ -n "$FAKE_CRASH_AT" ] && [ ! -e "$FAKE_STATE/crashed" ]; then
    echo x >> "$FAKE_STATE/runs"
    if [ "$(wc -l < "$FAKE_STATE/runs")" -eq "$FAKE_CRASH_AT" ]; then
      : > "$FAKE_STATE/crashed"
      echo '{"kind":"start","crashed":true}' >> "$out"
      exit 3
    fi
  fi
  if [ ! -e "$FAKE_STATE/ran" ]; then
    : > "$FAKE_STATE/ran"
    case $FAKE_FIRST_RUN in
    change)
      rm "$FAKE_ROOT/bin/sbbench-linux-arm64"
      printf '#!/bin/sh\necho "REBUILT $*" >> "$FAKE_STATE/calls"\n' > "$FAKE_ROOT/bin/sbbench-linux-arm64"
      chmod +x "$FAKE_ROOT/bin/sbbench-linux-arm64"
      # in place, as many editors save, so every later byte of the script moves under bash
      { echo "# an added line"; cat "$FAKE_ROOT/hack/bench.sh"; } > "$FAKE_STATE/bench.sh"
      cat "$FAKE_STATE/bench.sh" > "$FAKE_ROOT/hack/bench.sh" ;;
    block) : > "$FAKE_STATE/blocked"; while :; do /bin/sleep 1; done ;;
    esac
  fi
  echo '{"kind":"start"}' >> "$out" ;;
esac
`

// quickCalls is how many times a quick run calls sbbench: 37 runs, 6 density runs, env, snapshot and report.
const quickCalls = 46

type bench struct{ root, out, state string }

// newBench makes a checkout with bench.sh, a fake nested-probe.sh and a fake sbbench.
func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{root: checkout(t, "bench.sh"), state: t.TempDir()}
	b.out = filepath.Join(b.root, "results/r")
	write(t, filepath.Join(b.root, "hack/nested-probe.sh"), "#!/bin/sh\necho '## fake nested probe'\n")
	write(t, filepath.Join(b.root, "bin/sbbench-linux-arm64"), fakeSbbench)
	return b
}

func (b *bench) start(t *testing.T, env ...string) *proc {
	t.Helper()
	_, path := fakes(t, nil) // flock; a PATH in env replaces this one, so it comes from fakes too
	return start(t, append([]string{path, "FAKE_STATE=" + b.state, "FAKE_ROOT=" + b.root}, env...),
		filepath.Join(b.root, "hack/bench.sh"), "r", "quick")
}

func (b *bench) run(t *testing.T, env ...string) (*proc, int) {
	t.Helper()
	p := b.start(t, env...)
	return p, p.wait(t)
}

// finished checks that commands.txt ends with the finished line, with this status.
func (b *bench) finished(t *testing.T, status int) {
	t.Helper()
	cmds := lines(t, filepath.Join(b.out, "commands.txt"))
	if last := cmds[len(cmds)-1]; !regexp.MustCompile(fmt.Sprintf(`^# finished \S+ status=%d$`, status)).MatchString(last) {
		t.Fatalf("commands.txt ends with %q, not a finished line with status=%d", last, status)
	}
}

// calls checks that sbbench ran a full quick run, and that every call ran bin.
func (b *bench) calls(t *testing.T, bin string) {
	t.Helper()
	calls := lines(t, filepath.Join(b.state, "calls"))
	for _, c := range calls {
		if !strings.HasPrefix(c, bin+" ") {
			t.Fatalf("sbbench ran as %q, not as %s", c, bin)
		}
	}
	if len(calls) != quickCalls {
		t.Errorf("%d sbbench calls, want %d", len(calls), quickCalls)
	}
}

// TestBench runs the quick matrix while the checkout changes under it: hostload.sh has
// already started, and during the run the binary is rebuilt and bench.sh is edited.
func TestBench(t *testing.T) {
	b := newBench(t)
	write(t, filepath.Join(b.out, "hostload.txt"), "2026-12-01T10:00:00Z { 1.00 2.00 3.00 }\n")
	sha := sum(t, filepath.Join(b.root, "bin/sbbench-linux-arm64"))
	shaScript := sum(t, filepath.Join(b.root, "hack/bench.sh"))
	p, code := b.run(t, "FAKE_FIRST_RUN=change")
	if code != 0 {
		t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
	}
	if !strings.Contains(read(t, filepath.Join(b.root, "bin/sbbench-linux-arm64")), "REBUILT") ||
		!strings.HasPrefix(read(t, filepath.Join(b.root, "hack/bench.sh")), "# an added line\n") {
		t.Fatal("the fake did not change the checkout")
	}
	out := b.out
	cmds := lines(t, filepath.Join(out, "commands.txt"))
	if !regexp.MustCompile(`^# sandbox-bench run r \(quick\), started \S+$`).MatchString(cmds[0]) {
		t.Errorf("commands.txt starts with %q", cmds[0])
	}
	b.finished(t, 0)

	// Every call ran a copy of the binary, made before the rebuild, and the copy is gone after the run.
	var bin string
	copyOf := regexp.MustCompile(`^# (\S+) is a copy of ` + regexp.QuoteMeta(b.root+"/bin/sbbench-linux-arm64") + `$`)
	for _, l := range cmds {
		if m := copyOf.FindStringSubmatch(l); m != nil {
			bin = m[1]
		}
	}
	if bin == "" || strings.HasPrefix(bin, b.root) {
		t.Fatalf("commands.txt names no copy of the binary:\n%s", strings.Join(cmds, "\n"))
	}
	b.calls(t, bin)
	if exists(filepath.Dir(bin)) {
		t.Errorf("the copy's directory %s is still there", filepath.Dir(bin))
	}

	// commands.txt identifies the harness and names every output file.
	for _, want := range []string{
		"# sha256 " + sha + "  " + bin,
		"# sha256 " + shaScript + "  " + b.root + "/hack/bench.sh",
		"# sha256 " + sum(t, filepath.Join(b.root, "hack/nested-probe.sh")) + "  " + b.root + "/hack/nested-probe.sh",
		bin + " env > " + out + "/env.json",
		b.root + "/hack/nested-probe.sh > " + out + "/nested-probe.txt",
		bin + " snapshot > " + out + "/fc-snapshot.txt",
		bin + " run -runtime runc -workload exec -n 3 -warmup 1 -timeout 180s -out " + out + "/latency.jsonl",
		bin + " density -runtime runc -workload python -max 5 -timeout 180s -out " + out + "/density.jsonl 2>> " + out + "/density.txt",
		bin + " report " + out + "/latency.jsonl " + out + "/density.jsonl > " + out + "/report.md",
	} {
		if !slices.Contains(cmds, want) {
			t.Errorf("commands.txt lacks %q", want)
		}
	}

	for f, want := range map[string]string{
		"env.json":         `{"fake": "env"}` + "\n",
		"nested-probe.txt": "## fake nested probe\n",
		"fc-snapshot.txt":  "snapshot in /fake\n",
		"report.md":        "# fake report of " + out + "/latency.jsonl " + out + "/density.jsonl\n",
		"hostload.txt":     "2026-12-01T10:00:00Z { 1.00 2.00 3.00 }\n",
	} {
		if got := read(t, filepath.Join(out, f)); got != want {
			t.Errorf("%s is %q, want %q", f, got, want)
		}
	}
	// density's summaries are on the terminal, and kept in density.txt.
	summary := "sbbench: fake/python: 5 sandboxes (max)"
	if got := lines(t, filepath.Join(out, "density.txt")); len(got) != 6 || slices.ContainsFunc(got, func(l string) bool { return l != summary }) {
		t.Errorf("density.txt is %q", got)
	}
	if n := strings.Count(p.stderr.String(), summary); n != 6 {
		t.Errorf("%d density summaries on stderr, want 6:\n%s", n, &p.stderr)
	}
	if want := "done: " + out + "/report.md\n"; p.stdout.String() != want {
		t.Errorf("stdout is %q, want %q", &p.stdout, want)
	}
}

func TestBenchRunName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string // already in results/r
		env   []string
	}{
		{"used", []string{"commands.txt", "latency.jsonl"}, nil},
		{"used by flame.sh", []string{"flame/runc.jsonl"}, nil},
		{"only 1 appends", []string{"commands.txt", "latency.jsonl"}, []string{"SANDBOX_BENCH_APPEND=0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t)
			for _, f := range tc.files {
				write(t, filepath.Join(b.out, f), "old\n")
			}
			p, code := b.run(t, tc.env...)
			if code != 1 || !strings.Contains(p.stderr.String(), b.out+" already has results") {
				t.Fatalf("exit %d, stderr:\n%s", code, &p.stderr)
			}
			if exists(filepath.Join(b.state, "calls")) {
				t.Error("sbbench ran")
			}
			for _, f := range tc.files { // untouched: no finished line was added to the old run
				if got := read(t, filepath.Join(b.out, f)); got != "old\n" {
					t.Errorf("%s is now %q", f, got)
				}
			}
		})
	}

	t.Run("append", func(t *testing.T) {
		b := newBench(t)
		old := "# sandbox-bench run r (quick), started 2026-12-01T10:00:00Z\n# finished 2026-12-01T10:10:00Z status=0\n"
		write(t, filepath.Join(b.out, "commands.txt"), old)
		// The snapshot fails, to keep the test short: the run got past the check.
		p, code := b.run(t, "SANDBOX_BENCH_APPEND=1", "FAKE_FAIL=snapshot")
		if code != 1 || !strings.Contains(p.stderr.String(), "sbbench: fake snapshot failure") {
			t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
		}
		if !strings.HasPrefix(read(t, filepath.Join(b.out, "commands.txt")), old+"# sandbox-bench run r (quick)") {
			t.Error("the run did not add to commands.txt")
		}
		b.finished(t, 1)
	})
}

// TestBenchFinishedLine checks that a failed or hung-up run still ends commands.txt with
// the finished line that hostload.sh waits for.
func TestBenchFinishedLine(t *testing.T) {
	t.Run("failed", func(t *testing.T) {
		b := newBench(t)
		p, code := b.run(t, "FAKE_FAIL=snapshot")
		if code != 1 {
			t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
		}
		b.finished(t, 1)
		if !strings.Contains(p.stderr.String(), "sbbench: fake snapshot failure") {
			t.Errorf("the error is not on the terminal; stderr:\n%s", &p.stderr)
		}
	})
	t.Run("hung up", func(t *testing.T) {
		b := newBench(t)
		p := b.start(t, "FAKE_FIRST_RUN=block")
		waitFor(t, filepath.Join(b.state, "blocked"), 0)
		if err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP); err != nil { // a dropped `limactl shell`
			t.Fatal(err)
		}
		if code := p.wait(t); code != 129 {
			t.Fatalf("exit %d, want 129\nstderr:\n%s", code, &p.stderr)
		}
		b.finished(t, 129)
	})
}

// A second measuring run in the VM is refused before it writes anything.
func TestMeasuringLock(t *testing.T) {
	t.Run("bench.sh", func(t *testing.T) {
		b := newBench(t)
		p, code := b.run(t, "FAKE_FLOCK=held")
		if code != 1 || !strings.Contains(p.stderr.String(), "bench.sh: another measuring run holds the VM") {
			t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
		}
		if exists(b.out) {
			t.Errorf("it made %s", b.out)
		}
	})
	t.Run("flame.sh", func(t *testing.T) {
		r := newOffcpuRun(t)
		p, code := r.run(t, "r", "FAKE_FLOCK=held")
		if code != 1 || !strings.Contains(p.stderr.String(), "flame.sh: another measuring run holds the VM") {
			t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
		}
		if exists(r.out) {
			t.Errorf("it made %s", r.out)
		}
	})
}

func TestHostload(t *testing.T) {
	const header = "# sandbox-bench run r (full), started 2026-12-01T10:00:00Z\n"
	hostFakes := map[string]string{
		"sysctl":          "#!/bin/sh\necho '{ 1.00 2.00 3.00 }'\n",
		"sleep":           fastSleep,
		"memory_pressure": "#!/bin/sh\necho 'The system has 25769803776 (6291456 pages with a page size of 4096).'\necho 'System-wide memory free percentage: 41%'\n",
		// two agentbox VMs, and three Lima VMs with this one
		"pgrep": "#!/bin/sh\ncase $2 in qemu-system) echo 11; echo 12 ;; 'limactl hostagent') echo 21; echo 22; echo 23 ;; *) exit 1 ;; esac\n",
	}
	_, path := fakes(t, hostFakes)
	hostload := func(t *testing.T, root string, env ...string) *proc {
		return start(t, append(env, path), filepath.Join(root, "hack/hostload.sh"), filepath.Join(root, "results/r/hostload.txt"))
	}
	// samples checks hostload.txt, and that commands.txt ends with the command that wrote it.
	samples := func(t *testing.T, root string) {
		t.Helper()
		got := lines(t, filepath.Join(root, "results/r/hostload.txt"))
		for _, l := range got {
			if !regexp.MustCompile(`^\S+ \{ 1\.00 2\.00 3\.00 \} free=41% qemu=2 lima=3$`).MatchString(l) {
				t.Fatalf("hostload.txt has %q", l)
			}
		}
		cmds := lines(t, filepath.Join(root, "results/r/commands.txt"))
		if want := fmt.Sprintf("hack/hostload.sh results/r/hostload.txt  # on the macOS host, %d samples", len(got)); cmds[len(cmds)-1] != want {
			t.Errorf("commands.txt ends with %q, want %q", cmds[len(cmds)-1], want)
		}
	}

	for _, tc := range []struct{ name, before string }{
		{"run going", header},
		{"older run finished, SANDBOX_BENCH_APPEND", header + "# finished 2026-12-01T09:00:00Z status=0\n" + header},
		{"bench.sh not started", ""}, // and results/r not made yet
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := checkout(t, "hostload.sh")
			cmds := filepath.Join(root, "results/r/commands.txt")
			if tc.before != "" {
				write(t, cmds, tc.before)
			}
			p := hostload(t, root)
			waitFor(t, filepath.Join(root, "results/r/hostload.txt"), 2)
			if tc.before == "" {
				write(t, cmds, header)
			}
			f, err := os.OpenFile(cmds, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString("# finished 2026-12-01T11:00:00Z status=1\n"); err != nil {
				t.Fatal(err)
			}
			f.Close()
			if code := p.wait(t); code != 0 {
				t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
			}
			samples(t, root)
		})
	}

	// The Mac slept between the second and the third sample: date jumps by 185 s.
	t.Run("sleep gap", func(t *testing.T) {
		root := checkout(t, "hostload.sh")
		write(t, filepath.Join(root, "results/r/commands.txt"), header)
		state := t.TempDir()
		gap := maps.Clone(hostFakes)
		gap["date"] = `#!/bin/sh
if [ "$1" != +%s ]; then exec /bin/date "$@"; fi
n=$(cat "$FAKE_STATE/n" 2>/dev/null || echo 0)
echo $((n + 1)) > "$FAKE_STATE/n"
case $n in 0) echo 1000 ;; 1) echo 1015 ;; *) echo $((1200 + 15 * (n - 2))) ;; esac
`
		_, gpath := fakes(t, gap)
		p := start(t, []string{gpath, "FAKE_STATE=" + state}, filepath.Join(root, "hack/hostload.sh"), filepath.Join(root, "results/r/hostload.txt"))
		waitFor(t, filepath.Join(root, "results/r/hostload.txt"), 4)
		f, err := os.OpenFile(filepath.Join(root, "results/r/commands.txt"), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("# finished 2026-12-01T11:00:00Z status=0\n"); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if code := p.wait(t); code != 0 {
			t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
		}
		got := lines(t, filepath.Join(root, "results/r/hostload.txt"))
		if len(got) < 4 || !regexp.MustCompile(`^# gap 185 s at \S+Z$`).MatchString(got[2]) || strings.HasPrefix(got[1], "#") || strings.HasPrefix(got[3], "#") {
			t.Errorf("want one gap line between the second and third samples:\n%s", strings.Join(got, "\n"))
		}
		if n := strings.Count(strings.Join(got, "\n"), "# gap"); n != 1 {
			t.Errorf("%d gap lines, want 1", n)
		}
	})

	t.Run("run already finished", func(t *testing.T) { // started late, or the name was reused
		root := checkout(t, "hostload.sh")
		before := header + "# finished 2026-12-01T11:00:00Z status=0\n"
		write(t, filepath.Join(root, "results/r/commands.txt"), before)
		if p := hostload(t, root); p.wait(t) != 0 {
			t.Fatalf("it failed\nstderr:\n%s", &p.stderr)
		}
		if exists(filepath.Join(root, "results/r/hostload.txt")) || read(t, filepath.Join(root, "results/r/commands.txt")) != before {
			t.Error("it logged for a finished run")
		}
	})

	t.Run("cap", func(t *testing.T) { // bench.sh died without its finished line
		root := checkout(t, "hostload.sh")
		write(t, filepath.Join(root, "results/r/commands.txt"), header)
		// bash starts SECONDS at this value, 5 s before the 6 h cap. SECONDS counts whole
		// seconds, so with 1 s to go the cap can pass before the first sample.
		if p := hostload(t, root, "SECONDS=21595"); p.wait(t) != 0 {
			t.Fatalf("it failed\nstderr:\n%s", &p.stderr)
		}
		samples(t, root)
	})
}

// fakeFirecracker prints what the guest prints on its serial console. FAKE_FC=fail makes
// the guest exit before the loop, and FAKE_FC=hang makes it hang. With FAKE_BPF=die it
// waits for bpftrace to die, and for the script to reap it, before the loop starts.
const fakeFirecracker = `#!/bin/sh
echo $$ > "$FAKE_STATE/fc.pid"
echo "fake guest booting"
case $FAKE_FC in
fail) echo "fake guest: no rootfs"; exit 1 ;;
hang) exec /bin/sleep 60 ;;
esac
if [ "$FAKE_BPF" = die ]; then
  while kill -0 "$(cat "$FAKE_STATE/bpftrace.pid")" 2>/dev/null; do /bin/sleep 0.01; done
fi
IFS= read -r line
echo SB_LOOP_START
/bin/sleep 0.3
echo "SB_LOOP_END calls=1000 us_per_call=5.00"
exec /bin/sleep 60
`

// fakeBpftrace prints its maps on SIGUSR1 and exits on SIGINT or SIGTERM. With FAKE_BPF=die
// it fails once the guest starts, as a real bpftrace can during a trace.
func fakeBpftrace() {
	state := os.Getenv("FAKE_STATE")
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGUSR1, syscall.SIGINT, syscall.SIGTERM)
	if err := os.WriteFile(filepath.Join(state, "bpftrace.pid"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		fmt.Println("ERROR:", err)
		os.Exit(1)
	}
	fmt.Println("Attaching 4 probes...")
	if os.Getenv("FAKE_BPF") == "die" {
		for !exists(filepath.Join(state, "fc.pid")) {
			time.Sleep(10 * time.Millisecond)
		}
		fmt.Println("ERROR: fake bpftrace lost its probes")
		os.Exit(1)
	}
	for n := 1; <-sigs == syscall.SIGUSR1; n++ {
		fmt.Printf("@exits[36]: %d\n@total: %d\n", 100*n, 150*n)
	}
}

// kvmExits runs kvm-exits.sh with fakes, and checks that on its way out it stopped
// bpftrace and the guest and removed its temp files.
func kvmExits(t *testing.T, env ...string) (*proc, int) {
	t.Helper()
	root := checkout(t, "kvm-exits.sh")
	state := t.TempDir()
	dir, path := fakes(t, map[string]string{
		"firecracker": fakeFirecracker,
		"sleep":       fastSleep,
		"timeout":     "#!/bin/sh\nshift\nexec \"$@\"\n", // the fakes end on their own
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(dir, "bpftrace")); err != nil {
		t.Fatal(err)
	}
	glob := func() []string {
		m, err := filepath.Glob("/tmp/sandbox-bench-exits.*")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := glob()
	p, code := run(t, append([]string{path, "FAKE_STATE=" + state}, env...), filepath.Join(root, "hack/kvm-exits.sh"))
	for _, f := range glob() {
		if !slices.Contains(before, f) {
			t.Errorf("left %s", f)
		}
	}
	// Nothing it started may outlive it, in its process group. Only the fake sleeps end on their own.
	for end := time.Now().Add(10 * time.Second); syscall.Kill(-p.cmd.Process.Pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Error("bpftrace or the guest still runs")
			break
		}
	}
	return p, code
}

func TestKvmExits(t *testing.T) {
	p, code := kvmExits(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, &p.stdout, &p.stderr)
	}
	// Two map dumps, of 100 and 200 exits, give 100 exits over 1000 calls.
	for _, re := range []string{`(?m)^SB_LOOP_END calls=1000 us_per_call=5\.00$`, `(?m)^@exits\[36\] +100  0\.100 per call$`, `(?m)^@total +150  0\.150 per call$`} {
		if !regexp.MustCompile(re).MatchString(p.stdout.String()) {
			t.Errorf("stdout does not match %s:\n%s", re, &p.stdout)
		}
	}
}

func TestKvmExitsFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
		want []string // in stdout, which the results file keeps
	}{
		{"guest exits", []string{"FAKE_FC=fail"}, []string{"no SB_LOOP_START from the guest; its last output:\n", "fake guest: no rootfs"}},
		// bash starts SECONDS at this value, so the 120 s deadline has passed at the first poll.
		{"guest hangs", []string{"FAKE_FC=hang", "SECONDS=120"}, []string{"no SB_LOOP_START from the guest; its last output:\n"}},
		{"bpftrace dies", []string{"FAKE_BPF=die"}, []string{"bpftrace exited during the trace:\n", "ERROR: fake bpftrace lost its probes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			began := time.Now()
			p, code := kvmExits(t, tc.env...)
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if took := time.Since(began); took > 90*time.Second { // the deadline, 120 s, is the slow way out
				t.Errorf("it took %v to give up", took)
			}
			for _, want := range tc.want {
				if !strings.Contains(p.stdout.String(), want) {
					t.Errorf("stdout lacks %q:\n%s", want, &p.stdout)
				}
			}
		})
	}
}

// fakePerf records by running the command after --. As perf does, it keeps an older
// recording as .old; it makes one at once, so one run shows the cleanup.
const fakePerf = `#!/bin/sh
if [ "$1" = record ]; then
  while [ "$1" != -- ]; do [ "$1" = -o ] && o=$2; shift; done
  shift
  echo old > "$o.old"
  echo recording > "$o"
  exec "$@"
fi
`

func TestFlame(t *testing.T) {
	root := checkout(t, "flame.sh")
	bin := filepath.Join(root, "bin/sbbench-linux-arm64")
	write(t, bin, "#!/bin/sh\n")
	_, path := fakes(t, map[string]string{"perf": fakePerf})
	p, code := run(t, []string{path}, filepath.Join(root, "hack/flame.sh"), "r")
	// The FlameGraph scripts are not here, so the first post step fails, after the logging.
	if code == 0 {
		t.Fatalf("exit 0 without FlameGraph\nstderr:\n%s", &p.stderr)
	}
	out := filepath.Join(root, "results/r/flame")
	cmds := read(t, filepath.Join(out, "commands.txt"))
	copied := flameCopy(t, cmds, bin)
	for _, want := range []string{
		"# sha256 " + sum(t, bin) + "  " + copied + "\n",
		"# sha256 " + sum(t, filepath.Join(root, "hack/flame.sh")) + "  " + root + "/hack/flame.sh\n",
		copied + " env > " + out + "/env.json\n",
		"# after each perf record: post, with rt its runtime, data=" + filepath.Dir(copied) + "/perf.data,",
		"/stackcollapse-perf.pl", "/flamegraph.pl", "| sort -rn | head -12 >", "gzip -f ",
		"perf record -q -F 997 -a -g -o " + filepath.Dir(copied) + "/perf.data -- " + copied + " run -runtime runc ",
	} {
		if !strings.Contains(cmds, want) {
			t.Errorf("flame/commands.txt lacks %q:\n%s", want, cmds)
		}
	}
	if !strings.HasPrefix(cmds, "# flame.sh r started ") {
		t.Errorf("flame/commands.txt does not start with its started line:\n%s", cmds)
	}
	flameFinished(t, cmds, code)
	if !exists(filepath.Join(out, "env.json")) {
		t.Error("no flame/env.json")
	}
	if exists(filepath.Dir(copied)) {
		t.Errorf("left %s, with the copy and the perf data", filepath.Dir(copied))
	}
}

// flameCopy returns the copy of bin that flame/commands.txt says the run used, and checks that it
// is in a temp dir of its own.
func flameCopy(t *testing.T, cmds, bin string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^# (/tmp/sandbox-bench-flame\.\w+/sbbench-linux-arm64) is a copy of ` + regexp.QuoteMeta(bin) + `$`).FindStringSubmatch(cmds)
	if m == nil {
		t.Fatalf("flame/commands.txt names no copy of %s:\n%s", bin, cmds)
	}
	return m[1]
}

// flameFinished checks that flame/commands.txt ends with a finished line with the status.
func flameFinished(t *testing.T, cmds string, status int) {
	t.Helper()
	l := strings.Split(strings.TrimSuffix(cmds, "\n"), "\n")
	if last := l[len(l)-1]; !regexp.MustCompile(fmt.Sprintf(`^# finished \S+ status=%d$`, status)).MatchString(last) {
		t.Errorf("flame/commands.txt ends with %q, not a finished line with status=%d", last, status)
	}
}

func TestFlameRunName(t *testing.T) {
	root := checkout(t, "flame.sh")
	old := filepath.Join(root, "results/r/flame/runc.jsonl")
	write(t, old, "old\n")
	p, code := run(t, nil, filepath.Join(root, "hack/flame.sh"), "r")
	if code != 1 || !strings.Contains(p.stderr.String(), "already has results") {
		t.Fatalf("exit %d, stderr:\n%s", code, &p.stderr)
	}
	if entries, _ := os.ReadDir(filepath.Dir(old)); len(entries) != 1 || read(t, old) != "old\n" {
		t.Errorf("flame/ changed: %v", entries)
	}
}
