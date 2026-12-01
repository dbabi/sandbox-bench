package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestIntegration starts one sandbox per runtime and workload on a provisioned VM.
// Run as root inside the VM: SANDBOX_BENCH_INTEGRATION=1 ./sandbox.test -test.v
func TestIntegration(t *testing.T) {
	if os.Getenv("SANDBOX_BENCH_INTEGRATION") == "" {
		t.Skip("set SANDBOX_BENCH_INTEGRATION=1 on a provisioned VM")
	}
	const state = "/var/lib/sandbox-bench"
	run := t.TempDir()
	// runsc bind-mounts an empty netns file into its --root; unmount it so cleanup works.
	t.Cleanup(func() { _ = syscall.Unmount(filepath.Join(run, "runsc", "state", "null-netns"), syscall.MNT_DETACH) })
	if err := EnsureCgroupParent("/sys/fs/cgroup", "sandbox-bench-test"); err != nil {
		t.Fatal(err)
	}
	ws := Workloads(state+"/images/python/rootfs", state+"/images/node/rootfs", state+"/images/getppid/rootfs")
	oci := func(label, bin string, args ...string) Runtime {
		d := filepath.Join(run, label)
		return &OCI{Label: label, Bin: bin, GlobalArgs: args, StateDir: d + "/state", BundleDir: d + "/b",
			CgroupRoot: "/sys/fs/cgroup", CgroupName: "sandbox-bench-test"}
	}
	fc := &Firecracker{Label: "firecracker", Bin: "firecracker", Kernel: state + "/fc/vmlinux", Rootfs: state + "/fc/rootfs.ext4",
		StateDir: run, CgroupRoot: "/sys/fs/cgroup", CgroupName: "sandbox-bench-test", VCPUs: 1, MemMiB: 256}
	cases := []struct {
		rt Runtime
		ws []string
	}{
		{oci("runc", "runc"), []string{"exec", "python", "node", "getppid", "personality"}},
		{oci("crun", "crun"), []string{"exec", "python", "node", "getppid", "personality"}},
		{oci("runsc", "runsc", "--network=none"), []string{"exec", "python", "node", "getppid"}},
		{fc, []string{"exec", "python"}},
	}
	for _, c := range cases {
		for _, wn := range c.ws {
			t.Run(c.rt.Name()+"/"+wn, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				defer cancel()
				var tm Timer
				sb, err := c.rt.Start(ctx, "sandbox-bench-it-"+c.rt.Name()+"-"+wn, ws[wn], &tm)
				if err != nil {
					t.Fatal(err)
				}
				if len(sb.Pids()) == 0 {
					t.Error("no pids for a running sandbox")
				}
				if err := sb.Stop(ctx); err != nil {
					t.Fatal(err)
				}
				t.Logf("marks %+v", tm.Marks)
			})
		}
	}
	t.Run("firecracker-restore", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		dir := t.TempDir()
		if _, err := MakeSnapshot(ctx, fc, ws["python"], dir); err != nil {
			t.Fatal(err)
		}
		r := *fc
		r.Label, r.SnapshotDir = "firecracker-restore", dir
		for i := range 2 { // two restores of one snapshot must both answer
			var tm Timer
			sb, err := r.Start(ctx, "sandbox-bench-it-restore-"+string(rune('a'+i)), ws["python"], &tm)
			if err != nil {
				t.Fatal(err)
			}
			if err := sb.Stop(ctx); err != nil {
				t.Fatal(err)
			}
		}
	})
	_ = os.Remove("/sys/fs/cgroup/sandbox-bench-test")
}
