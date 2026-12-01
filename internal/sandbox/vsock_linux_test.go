package sandbox

import (
	"bytes"
	"context"
	"io"
	"os"
	"slices"
	"testing"
	"time"
)

// TestIntegrationVsock boots both vsock runtimes with each workload, then runs commands
// through the guest agent. Like TestIntegration, it needs root and KVM on a provisioned VM.
func TestIntegrationVsock(t *testing.T) {
	if os.Getenv("SANDBOX_BENCH_INTEGRATION") == "" {
		t.Skip("set SANDBOX_BENCH_INTEGRATION=1 on a provisioned VM")
	}
	const state, root, parent = "/var/lib/sandbox-bench", "/sys/fs/cgroup", "sandbox-bench-test-vsock"
	if err := EnsureCgroupParent(root, parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(root + "/" + parent) })
	dir := t.TempDir()
	ws := Workloads("", "", "")
	for _, noSerial := range []bool{false, true} {
		f := &Firecracker{Label: "firecracker-vsock", Bin: "firecracker", Kernel: state + "/fc/vmlinux",
			Rootfs: state + "/fc/rootfs.ext4", StateDir: dir, CgroupRoot: root, CgroupName: parent,
			VCPUs: 1, MemMiB: 256, Vsock: true, NoSerial: noSerial}
		if noSerial {
			f.Label += "-noserial"
		}
		for _, wn := range []string{"exec", "python"} {
			t.Run(f.Label+"/"+wn, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				defer cancel()
				var tm Timer
				sb, err := f.Start(ctx, "sb-it-"+f.Label+"-"+wn, ws[wn], &tm)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := sb.Stop(ctx); err != nil {
						t.Error(err)
					}
				}()
				t.Logf("marks %+v", tm.Marks)
				want := map[string][]string{"exec": {"spawn", "configure", "start", "booted", "exec"},
					"python": {"spawn", "configure", "start", "booted", "ready"}}[wn]
				var got []string
				for _, m := range tm.Marks {
					got = append(got, m.Name)
				}
				if !slices.Equal(got, want) {
					t.Errorf("marks %v, want %v", got, want)
				}
				fc := sb.(*fcSandbox)
				var out bytes.Buffer
				code, err := fc.Exec(ctx, []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, &out)
				if err != nil || code != 3 || out.String() != "out\nerr\n" {
					t.Errorf("exec: code %d, output %q, err %v", code, &out, err)
				}
				// The serial-free guest must not have registered a UART at all.
				code, err = fc.Exec(ctx, []string{"test", "-e", "/sys/class/tty/ttyS0"}, io.Discard)
				if err != nil || (code == 0) == noSerial {
					t.Errorf("ttyS0 test: code %d, err %v, with noSerial %v", code, err, noSerial)
				}
			})
		}
	}
}
