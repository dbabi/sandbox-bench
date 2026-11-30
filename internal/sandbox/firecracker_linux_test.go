package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestIntegrationFirecrackerDeadVMM starts a fake firecracker that exits at once, under an
// id whose empty cgroup a killed run left behind. Start must fail fast with the fake's own
// message and remove the cgroup. It needs root and cgroup v2, but no KVM.
func TestIntegrationFirecrackerDeadVMM(t *testing.T) {
	if os.Getenv("SANDBOX_BENCH_INTEGRATION") == "" {
		t.Skip("set SANDBOX_BENCH_INTEGRATION=1 on a provisioned VM")
	}
	const root, parent, id = "/sys/fs/cgroup", "sandbox-bench-test-fc", "sandbox-bench-it-dead-vmm"
	if err := EnsureCgroupParent(root, parent); err != nil {
		t.Fatal(err)
	}
	cg := filepath.Join(root, parent, id)
	t.Cleanup(func() { _ = os.Remove(cg); _ = os.Remove(filepath.Join(root, parent)) })
	if err := os.Mkdir(cg, 0o755); err != nil && !os.IsExist(err) { // the leftover
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "firecracker")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'fake firecracker: bad flag' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &Firecracker{Label: "firecracker", Bin: bin, StateDir: dir, CgroupRoot: root, CgroupName: parent}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var tm Timer
	_, err := f.Start(ctx, id, Workload{Name: "exec"}, &tm)
	if err == nil || !strings.Contains(err.Error(), "exited before its API came up") || !strings.Contains(err.Error(), "bad flag") {
		t.Fatalf("want the fake's own error, got %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("Start ran into its deadline instead of failing fast")
	}
	if _, err := os.Stat(cg); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cgroup left behind: %v", err)
	}
}
