package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

const cgroupRoot, cgroupName = "/sys/fs/cgroup", "sandbox-bench"

func host() bench.Host { return bench.LinuxHost() }

func newRuntime(c *common) (sandbox.Runtime, error) {
	if c.runtime == "lima" {
		return &sandbox.Lima{Label: "lima-vz", Bin: "limactl", Instance: c.lima}, nil
	}
	if err := sandbox.EnsureCgroupParent(cgroupRoot, cgroupName); err != nil {
		return nil, fmt.Errorf("cgroup setup (run as root): %w", err)
	}
	dir := filepath.Join(c.run, c.runtime)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	oci := func(bin string, args ...string) *sandbox.OCI {
		return &sandbox.OCI{Label: c.runtime, Bin: bin, GlobalArgs: args, StateDir: filepath.Join(dir, "state"),
			BundleDir: filepath.Join(dir, "bundles"), CgroupRoot: cgroupRoot, CgroupName: cgroupName}
	}
	switch c.runtime {
	case "runc":
		return oci("runc"), nil
	case "crun":
		return oci("crun"), nil
	case "runsc":
		return oci("runsc", "--network=none"), nil
	case "runsc-kvm":
		return oci("runsc", "--network=none", "--platform=kvm"), nil
	case "firecracker", "firecracker-restore", "firecracker-restore-uffd", "firecracker-vsock", "firecracker-vsock-noserial":
		return firecracker(c, dir), nil
	}
	return nil, fmt.Errorf("unknown runtime %q", c.runtime)
}

func firecracker(c *common, dir string) *sandbox.Firecracker {
	f := &sandbox.Firecracker{Label: c.runtime, Bin: "firecracker", Kernel: c.state + "/fc/vmlinux",
		Rootfs: c.state + "/fc/rootfs.ext4", StateDir: dir, CgroupRoot: cgroupRoot, CgroupName: cgroupName,
		VCPUs: c.fcVCPUs, MemMiB: c.fcMemMiB}
	switch c.runtime {
	case "firecracker-restore":
		f.SnapshotDir = snapDir(c)
	case "firecracker-restore-uffd": // the same snapshot, paged in by the harness
		f.SnapshotDir, f.Uffd = snapDir(c), true
	case "firecracker-vsock":
		f.Vsock = true
	case "firecracker-vsock-noserial":
		f.Vsock, f.NoSerial = true, true
	}
	return f
}

func snapDir(c *common) string {
	return fmt.Sprintf("%s/fc/snap-python-%dcpu-%dmib", c.state, c.fcVCPUs, c.fcMemMiB)
}

func cmdSnapshot(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("snapshot", flag.ExitOnError)
	var c common
	c.register(fs)
	_ = fs.Parse(args)
	c.runtime = "firecracker"
	rt, err := newRuntime(&c)
	if err != nil {
		return err
	}
	w := sandbox.Workloads("", "", "")["python"]
	// -timeout bounds the whole snapshot, so a dead VMM or a stuck guest cannot hang bench.sh.
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	tm, err := sandbox.MakeSnapshot(ctx, rt.(*sandbox.Firecracker), w, snapDir(&c))
	if err != nil {
		return err
	}
	fmt.Printf("snapshot in %s; marks %+v\n", snapDir(&c), tm.Marks)
	return nil
}
