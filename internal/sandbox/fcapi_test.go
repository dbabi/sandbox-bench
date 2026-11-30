package sandbox

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFCClient(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "api.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // an upper bound, not a target
	defer cancel()
	c := newFCClient(sock)
	// The socket does not exist yet; waitReady must keep polling.
	got := make(chan map[string]any, 1)
	go func() {
		time.Sleep(20 * time.Millisecond)
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Error(err)
			return
		}
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				w.WriteHeader(http.StatusOK)
			case "/actions":
				var m map[string]any
				_ = json.NewDecoder(r.Body).Decode(&m)
				got <- m
				w.WriteHeader(http.StatusNoContent)
			default:
				http.Error(w, `{"fault_message":"bad"}`, http.StatusBadRequest)
			}
		}))
	}()
	if err := c.waitReady(ctx, make(chan struct{})); err != nil { // the VMM never exits
		t.Fatal(err)
	}
	if err := c.call(ctx, http.MethodPut, "/actions", map[string]any{"action_type": "InstanceStart"}); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["action_type"] != "InstanceStart" {
		t.Fatalf("body %v", m)
	}
	err := c.call(ctx, http.MethodPut, "/drives/x", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "fault_message") {
		t.Fatalf("want API error with body, got %v", err)
	}
}

// A VMM that exits before its API comes up must end waitReady at once, and the watcher
// must already hold the VMM's last output for the error.
func TestWaitReadyVMMExited(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // an upper bound, not a target
	defer cancel()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outR.Close()
	vmm := newVMMOutput(outR)
	wt := newWatcher(vmm)
	// Wired the way Start wires firecracker: stdout and stderr share one pipe.
	cmd := exec.Command("sh", "-c", "echo 'Error: bind api.sock: name too long' >&2; exit 1")
	cmd.Stdout, cmd.Stderr = outW, outW
	err = cmd.Start()
	_ = outW.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	err = newFCClient(filepath.Join(t.TempDir(), "api.sock")).waitReady(ctx, vmm.exited)
	if err == nil || !strings.Contains(err.Error(), "exited before its API came up") {
		t.Fatalf("want the VMM exit error, got %v", err)
	}
	if tail := wt.Tail(400); !strings.Contains(tail, "name too long") {
		t.Fatalf("tail %q lacks the VMM's error", tail)
	}
}

func TestFreshCgroup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sandbox-bench-snap")
	// Missing, then left behind empty by a killed run: both calls must succeed.
	for range 2 {
		if err := freshCgroup(dir); err != nil {
			t.Fatal(err)
		}
	}
	// rmdir fails on a cgroup that has processes, and on a directory with a file in it.
	// The file stands in for a VMM that is still running: the start must fail and keep it.
	procs := filepath.Join(dir, "cgroup.procs")
	if err := os.WriteFile(procs, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := freshCgroup(dir); err == nil || !strings.Contains(err.Error(), "stale cgroup") {
		t.Fatalf("want a stale cgroup error, got %v", err)
	}
	if _, err := os.Stat(procs); err != nil {
		t.Fatal(err)
	}
}

func TestBootArgs(t *testing.T) {
	if a := BootArgs("python"); !strings.HasSuffix(a, "init=/sbin/sb-init sb.workload=python") {
		t.Fatal(a)
	}
}
