package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/dbabi/sandbox-bench/internal/oci"
)

// OCI drives an OCI runtime CLI (runc, crun, runsc) directly, with no containerd or
// shim in between, so the numbers are the runtime's own.
type OCI struct {
	Label      string   // name in results, e.g. "runsc-kvm"
	Bin        string   // runtime binary
	GlobalArgs []string // flags before the subcommand, e.g. --platform=kvm
	StateDir   string   // passed as --root
	BundleDir  string   // bundles are written under here
	CgroupRoot string   // cgroup v2 mount, normally /sys/fs/cgroup
	CgroupName string   // parent cgroup under CgroupRoot, e.g. sandbox-bench
}

func (o *OCI) Name() string { return o.Label }

func (o *OCI) cmd(ctx context.Context, args ...string) *exec.Cmd {
	a := append([]string{"--root", o.StateDir}, o.GlobalArgs...)
	return exec.CommandContext(ctx, o.Bin, append(a, args...)...)
}

func (o *OCI) run(ctx context.Context, args ...string) error {
	c := o.cmd(ctx, args...)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s %v: %w: %s", o.Bin, args, err, bytes.TrimSpace(out.Bytes()))
	}
	return nil
}

type ociSandbox struct {
	o      *OCI
	id     string
	bundle string
	stdin  *os.File
	out    *os.File
	errLog *os.File
}

// Start runs create, start, then exec or the REPL probe. The init process inherits
// our pipe ends as its stdio (runtimes pass stdio through in detached mode).
func (o *OCI) Start(ctx context.Context, id string, w Workload, tm *Timer) (_ Sandbox, err error) {
	bundle := filepath.Join(o.BundleDir, id)
	if err := oci.WriteBundle(bundle, oci.Options{
		Rootfs: w.Rootfs, Args: w.Args, Env: w.Env, Hostname: id,
		CgroupsPath: "/" + o.CgroupName + "/" + id,
	}); err != nil {
		return nil, err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, inR.Close(), inW.Close())
	}
	errLog, err := os.Create(filepath.Join(bundle, "stderr.log"))
	if err != nil {
		return nil, errors.Join(err, inR.Close(), inW.Close(), outR.Close(), outW.Close())
	}
	s := &ociSandbox{o: o, id: id, bundle: bundle, stdin: inW, out: outR, errLog: errLog}
	defer func() {
		if err != nil {
			err = fmt.Errorf("%w; stderr: %q", err, tailFile(errLog.Name(), 400))
			_ = s.Stop(context.WithoutCancel(ctx))
		}
	}()
	wt := newWatcher(outR)

	tm.Begin()
	c := o.cmd(ctx, "create", "--bundle", bundle, id)
	c.Stdin, c.Stdout, c.Stderr = inR, outW, errLog
	err = c.Run()
	_ = inR.Close()
	_ = outW.Close()
	if err != nil {
		return s, fmt.Errorf("%s create: %w", o.Bin, err)
	}
	tm.Mark("create")
	if err := o.run(ctx, "start", id); err != nil {
		return s, err
	}
	tm.Mark("start")
	if w.Exec {
		if err := o.run(ctx, "exec", id, "/bin/true"); err != nil {
			return s, err
		}
		tm.Mark("exec")
	}
	if w.Probe != "" {
		if _, err := inW.WriteString(w.Probe); err != nil {
			return s, fmt.Errorf("write probe: %w", err)
		}
		if err := wt.Wait(ctx, w.Marker); err != nil {
			return s, err
		}
		tm.Mark("ready")
	}
	return s, nil
}

func (s *ociSandbox) CgroupDir() string {
	return filepath.Join(s.o.CgroupRoot, s.o.CgroupName, s.id)
}

func (s *ociSandbox) Pids() []int { return cgroupPids(s.CgroupDir()) }

// Stop force-deletes the container and removes its bundle.
func (s *ociSandbox) Stop(ctx context.Context) error {
	err := s.o.run(ctx, "delete", "--force", s.id)
	err = errors.Join(err, s.stdin.Close(), s.out.Close(), s.errLog.Close())
	return errors.Join(err, os.RemoveAll(s.bundle))
}

func tailFile(path string, n int) string {
	b, _ := os.ReadFile(path)
	return string(b[max(0, len(b)-n):])
}
