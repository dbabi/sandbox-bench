package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRuntime mimics an OCI runtime: create starts a detached "init" that inherits
// stdio, like runc does in detached pass-through mode.
const fakeRuntime = `#!/bin/sh
echo "$@" >> "$FAKE_LOG"
while [ "$1" = --root ] || [ "$1" = --flag ]; do [ "$1" = --root ] && shift; shift; done
case $1 in
create) exec 3<&0; (read -r line <&3; echo "got $line SB_OK"; sleep 5) & ;;
start|exec|delete) ;;
*) echo "unknown $1" >&2; exit 1 ;;
esac
`

func TestOCIStartStop(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakert")
	if err := os.WriteFile(bin, []byte(fakeRuntime), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	t.Setenv("FAKE_LOG", log)
	o := &OCI{Label: "fake", Bin: bin, GlobalArgs: []string{"--flag"}, StateDir: filepath.Join(dir, "state"),
		BundleDir: filepath.Join(dir, "bundles"), CgroupRoot: dir, CgroupName: "cg"}
	// Generous: the fake runtime is a shell script, and a loaded host can stall it for seconds.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	w := Workload{Name: "python", Args: []string{"python3"}, Rootfs: "/r", Probe: "hi\n", Marker: "SB_OK", Exec: true}
	var tm Timer
	sb, err := o.Start(ctx, "sb1", w, &tm)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range tm.Marks {
		names = append(names, m.Name)
	}
	if strings.Join(names, ",") != "create,start,exec,ready" {
		t.Fatalf("marks %v", names)
	}
	if sb.CgroupDir() != filepath.Join(dir, "cg", "sb1") {
		t.Fatalf("cgroup %s", sb.CgroupDir())
	}
	if err := sb.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bundles", "sb1")); !os.IsNotExist(err) {
		t.Fatal("bundle not removed")
	}
	b, _ := os.ReadFile(log)
	want := "--root " + o.StateDir + " --flag create --bundle " + filepath.Join(dir, "bundles", "sb1") + " sb1"
	if !strings.Contains(string(b), want) || !strings.Contains(string(b), "delete --force sb1") {
		t.Fatalf("log:\n%s", b)
	}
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
