package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestIntegrationSeccomp starts every workload under runc and crun with Docker's default
// seccomp profile. The sandbox's processes must run under a seccomp filter, and a call the
// profile denies must fail. Without the profile there is no filter, and the call succeeds.
// Run as root inside the VM: SANDBOX_BENCH_INTEGRATION=1 ./sandbox.test -test.run Integration -test.v
func TestIntegrationSeccomp(t *testing.T) {
	if os.Getenv("SANDBOX_BENCH_INTEGRATION") == "" {
		t.Skip("set SANDBOX_BENCH_INTEGRATION=1 on a provisioned VM")
	}
	const state, cg = "/var/lib/sandbox-bench", "sandbox-bench-test-seccomp"
	run := t.TempDir()
	if err := EnsureCgroupParent("/sys/fs/cgroup", cg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove("/sys/fs/cgroup/" + cg) })
	ws := Workloads(state+"/images/python/rootfs", state+"/images/node/rootfs", state+"/images/getppid/rootfs")
	for _, bin := range []string{"runc", "crun"} {
		d := filepath.Join(run, bin)
		o := &OCI{Label: bin, Bin: bin, StateDir: d + "/state", BundleDir: d + "/b", CgroupRoot: "/sys/fs/cgroup", CgroupName: cg}
		for _, c := range []struct{ workload, seccomp, mode string }{
			{"exec", "default", "2"}, {"python", "default", "2"}, {"node", "default", "2"}, {"python", "", "0"},
		} {
			t.Run(fmt.Sprintf("%s/%s/seccomp=%s", bin, c.workload, c.seccomp), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				defer cancel()
				w := ws[c.workload]
				w.Seccomp = c.seccomp
				var tm Timer
				id := fmt.Sprintf("sandbox-bench-it-seccomp-%s-%s-%s", bin, c.workload, c.mode)
				sb, err := o.Start(ctx, id, w, &tm)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := sb.Stop(ctx); err != nil {
						t.Error(err)
					}
				}()
				pids := sb.Pids()
				if len(pids) == 0 {
					t.Fatal("no pids for a running sandbox")
				}
				// proc_pid_status(5): Seccomp is 0 with no filter and 2 in filter mode.
				for _, pid := range pids {
					b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Contains(b, []byte("\nSeccomp:\t"+c.mode+"\n")) {
						t.Errorf("pid %d: want Seccomp: %s in\n%s", pid, c.mode, b)
					}
				}
				if c.workload == "python" {
					// Docker's profile allows personality(2) for a few personas only, and
					// ADDR_NO_RANDOMIZE is not one: the call fails with the profile, not without.
					want := "0" // the previous persona, PER_LINUX
					if c.seccomp != "" {
						want = "-1"
					}
					x := o.cmd(ctx, "exec", id, "python3", "-c", "import ctypes; print(ctypes.CDLL(None).personality(0x0040000))")
					var stderr bytes.Buffer
					x.Stderr = &stderr
					out, err := x.Output()
					if err != nil || string(bytes.TrimSpace(out)) != want {
						t.Errorf("personality(ADDR_NO_RANDOMIZE) printed %q (%v, stderr %q), want %s", out, err, stderr.Bytes(), want)
					}
				}
				t.Logf("marks %+v", tm.Marks)
			})
		}
	}
}
