package main

import "testing"

// firecracker-restore-uffd restores the snapshot that firecracker-restore uses, with the
// Uffd memory backend.
func TestFirecrackerRestoreUffd(t *testing.T) {
	c := &common{runtime: "firecracker-restore", state: "/var/lib/sandbox-bench", fcVCPUs: 1, fcMemMiB: 256}
	file := firecracker(c, "/run/sandbox-bench/firecracker-restore")
	c.runtime = "firecracker-restore-uffd"
	uffd := firecracker(c, "/run/sandbox-bench/firecracker-restore-uffd")
	if !uffd.Uffd || file.Uffd || uffd.SnapshotDir == "" || uffd.SnapshotDir != file.SnapshotDir {
		t.Fatalf("uffd restore %+v, file restore %+v", uffd, file)
	}
	if uffd.Name() != "firecracker-restore-uffd" {
		t.Fatalf("records would say %q", uffd.Name())
	}
}

func TestFirecrackerVariants(t *testing.T) {
	for name, want := range map[string]struct{ snapshot, uffd, vsock, noSerial bool }{
		"firecracker":                {},
		"firecracker-restore":        {snapshot: true},
		"firecracker-restore-uffd":   {snapshot: true, uffd: true},
		"firecracker-vsock":          {vsock: true},
		"firecracker-vsock-noserial": {vsock: true, noSerial: true},
	} {
		f := firecracker(&common{runtime: name, state: "/state", fcVCPUs: 1, fcMemMiB: 256}, "/run/x")
		if f.Label != name || (f.SnapshotDir != "") != want.snapshot || f.Uffd != want.uffd || f.Vsock != want.vsock || f.NoSerial != want.noSerial {
			t.Errorf("%s: %+v", name, f)
		}
	}
}
