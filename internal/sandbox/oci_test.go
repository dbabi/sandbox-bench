package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRuntime mimics an OCI runtime: create starts a detached "init" that inherits
// stdio, like runc does in detached pass-through mode, and state reports its pid.
// $FAKE_KILL set to fail makes kill fail; set to ignore, kill leaves the init running.
const fakeRuntime = `#!/bin/sh
echo "$@" >> "$FAKE_LOG"
while [ "$1" = --root ] || [ "$1" = --flag ]; do [ "$1" = --root ] && shift; shift; done
case $1 in
create) exec 3<&0; (read -r line <&3; echo "got $line SB_OK"; exec sleep 60) & echo $! > "$FAKE_LOG.pid" ;;
state) printf '{"id":"%s","pid":%s,"status":"running"}\n' "$2" "$(cat "$FAKE_LOG.pid")" ;;
kill)
  case $FAKE_KILL in fail) echo "kill refused" >&2; exit 1 ;; ignore) exit 0 ;; esac
  kill -s "$3" "$(cat "$FAKE_LOG.pid")" ;;
start|exec|delete) ;;
*) echo "unknown $1" >&2; exit 1 ;;
esac
`

// fakeOCI returns an OCI that drives fakeRuntime, and the fake's log. An init that Stop
// leaves running ends once Stop has closed its pipes: its echo then dies of SIGPIPE.
func fakeOCI(t *testing.T, kill string) (*OCI, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakert")
	if err := os.WriteFile(bin, []byte(fakeRuntime), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	t.Setenv("FAKE_LOG", log)
	t.Setenv("FAKE_KILL", kill)
	return &OCI{Label: "fake", Bin: bin, GlobalArgs: []string{"--flag"}, StateDir: filepath.Join(dir, "state"),
		BundleDir: filepath.Join(dir, "bundles"), CgroupRoot: dir, CgroupName: "cg"}, log
}

func TestOCIStartStop(t *testing.T) {
	o, log := fakeOCI(t, "")
	dir := filepath.Dir(log)
	// Generous: the fake runtime is a shell script, and a loaded host can stall it for seconds.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	w := Workload{Name: "python", Args: []string{"python3"}, Rootfs: "/r", Probe: "hi\n", Marker: "SB_OK", Exec: true}
	var tm Timer
	sb, err := o.Start(ctx, "sb1", w, &tm)
	if err != nil {
		t.Fatal(err)
	}
	if names := markNames(tm); names != "create,start,exec,ready" {
		t.Fatalf("marks %v", names)
	}
	if sb.CgroupDir() != filepath.Join(dir, "cg", "sb1") {
		t.Fatalf("cgroup %s", sb.CgroupDir())
	}
	var stm Timer
	if err := sb.(*ociSandbox).StopTimed(ctx, &stm); err != nil {
		t.Fatal(err)
	}
	if names := markNames(stm); names != "kill,delete" || stm.Marks[0].MS > stm.Marks[1].MS {
		t.Fatalf("teardown marks %+v", stm.Marks)
	}
	t.Logf("start marks %+v, teardown marks %+v", tm.Marks, stm.Marks)
	if _, err := os.Stat(filepath.Join(dir, "bundles", "sb1")); !os.IsNotExist(err) {
		t.Fatal("bundle not removed")
	}
	b, _ := os.ReadFile(log)
	want := "--root " + o.StateDir + " --flag create --bundle " + filepath.Join(dir, "bundles", "sb1") + " sb1"
	teardown := "--root " + o.StateDir + " --flag state sb1\n--root " + o.StateDir + " --flag kill sb1 KILL\n--root " + o.StateDir + " --flag delete sb1\n"
	if !strings.Contains(string(b), want) || !strings.HasSuffix(string(b), teardown) {
		t.Fatalf("log:\n%s", b)
	}
}

// When kill fails, or the init outlives it, Stop says so and force-deletes the container.
func TestOCIStopFallsBackToForceDelete(t *testing.T) {
	defer func(d time.Duration) { killWait = d }(killWait)
	killWait = 200 * time.Millisecond
	for kill, want := range map[string]string{"fail": "kill refused", "ignore": "still running after 200ms"} {
		t.Run(kill, func(t *testing.T) {
			o, log := fakeOCI(t, kill)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			var tm Timer
			sb, err := o.Start(ctx, "sb2", Workload{Name: "exec", Args: []string{"sleep"}, Rootfs: "/r", Exec: true}, &tm)
			if err != nil {
				t.Fatal(err)
			}
			if err := sb.Stop(ctx); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("want an error with %q, got %v", want, err)
			}
			b, _ := os.ReadFile(log)
			if !strings.HasSuffix(string(b), " delete --force sb2\n") {
				t.Fatalf("log:\n%s", b)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(log), "bundles", "sb2")); !os.IsNotExist(err) {
				t.Fatal("bundle not removed")
			}
		})
	}
}

// A process is followed from before it is killed until it has exited.
func TestExitWatch(t *testing.T) {
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	reaped := make(chan struct{})
	go func() { _ = c.Wait(); close(reaped) }() // the polling watch needs the reap; a pidfd does not
	w, err := watchExit(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	if err := w.wait(50 * time.Millisecond); err == nil {
		t.Fatal("want a timeout while the process runs")
	}
	if err := c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := w.wait(30 * time.Second); err != nil { // an upper bound, not a target
		t.Fatal(err)
	}
	<-reaped
	gone, err := watchExit(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer gone.close()
	if err := gone.wait(30 * time.Second); err != nil {
		t.Fatalf("a process that is gone already: %v", err)
	}
}

func markNames(tm Timer) string {
	var names []string
	for _, m := range tm.Marks {
		names = append(names, m.Name)
	}
	return strings.Join(names, ",")
}

func TestOCICreateFailureCleansUp(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakert")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncase \"$*\" in *create*) echo boom >&2; exit 1;; esac\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := &OCI{Label: "fake", Bin: bin, StateDir: dir, BundleDir: filepath.Join(dir, "b"), CgroupRoot: dir, CgroupName: "cg"}
	var tm Timer
	_, err := o.Start(context.Background(), "x", Workload{Args: []string{"a"}, Rootfs: "/r"}, &tm)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want create error with stderr, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b", "x")); !os.IsNotExist(err) {
		t.Fatal("bundle left behind")
	}
}

func TestEnsureCgroupParent(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureCgroupParent(dir, "sb"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "sb", "cgroup.subtree_control"))
	if string(b) != "+memory +pids" {
		t.Fatalf("%q", b)
	}
}
