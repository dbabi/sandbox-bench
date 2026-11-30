package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Firecracker boots a microVM per sandbox, or restores one from a snapshot when
// SnapshotDir is set. It runs the VMM binary directly (no jailer); see DECISIONS.md.
type Firecracker struct {
	Label       string
	Bin         string
	Kernel      string
	Rootfs      string // shared read-only ext4 with /sbin/sb-init
	StateDir    string // API sockets live here
	CgroupRoot  string
	CgroupName  string
	VCPUs       int
	MemMiB      int
	SnapshotDir string // holds vm.snap and mem; empty means cold boot
	// Uffd restores with the Uffd memory backend: the harness, not the kernel, pages the
	// guest memory in from SnapshotDir/mem (uffd_linux.go).
	Uffd bool
	// Vsock gives the guest a vsock device, and its init execs /sbin/sb-agent. The harness
	// then talks to the agent over vsock instead of the serial console. Cold boot only.
	Vsock bool
	// NoSerial boots a Vsock guest with no serial console; see vsockBootArgs.
	NoSerial bool
}

func (f *Firecracker) Name() string { return f.Label }

type fcSandbox struct {
	f      *Firecracker
	id     string
	cmd    *exec.Cmd
	api    *fcClient
	sock   string
	cgroup string
	stdin  *os.File
	out    *os.File
	uffd   *uffdServer  // nil unless restored with Uffd
	vsock  string       // the vsock device's Unix socket, with Vsock
	hello  net.Listener // where the agent's hello comes in
	conn   net.Conn     // a REPL workload's connection to the agent
}

func (f *Firecracker) Start(ctx context.Context, id string, w Workload, tm *Timer) (_ Sandbox, err error) {
	if w.Name != "exec" && w.Name != "python" {
		return nil, fmt.Errorf("firecracker: workload %q not in the guest image", w.Name)
	}
	if f.SnapshotDir != "" && w.Probe == "" {
		return nil, fmt.Errorf("firecracker restore needs a REPL workload")
	}
	cg := filepath.Join(f.CgroupRoot, f.CgroupName, id)
	if err := freshCgroup(cg); err != nil {
		return nil, err
	}
	cgfd, err := os.Open(cg)
	if err != nil {
		return nil, errors.Join(err, os.Remove(cg))
	}
	defer cgfd.Close()
	sock := filepath.Join(f.StateDir, id+".sock")
	_ = os.Remove(sock)
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, os.Remove(cg))
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, inR.Close(), inW.Close(), os.Remove(cg))
	}
	s := &fcSandbox{f: f, id: id, sock: sock, cgroup: cg, stdin: inW, out: outR, api: newFCClient(sock)}
	defer func() {
		if err != nil {
			if serr := s.Stop(context.WithoutCancel(ctx)); serr != nil {
				err = fmt.Errorf("%w; stop: %w", err, serr)
			}
		}
	}()
	if f.Vsock {
		// Firecracker binds the device socket at PUT /vsock, which fails on a socket left
		// by a killed run.
		s.vsock = vsockPath(f.StateDir, id)
		_ = os.Remove(s.vsock)
		if s.hello, err = listenHello(s.vsock); err != nil {
			return s, err
		}
	}
	vmm := newVMMOutput(outR)
	wt := newWatcher(vmm)

	// The VMM starts inside the sandbox cgroup, so every page it touches is charged there.
	s.cmd = exec.Command(f.Bin, "--api-sock", sock, "--id", id)
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = inR, outW, outW
	s.cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(cgfd.Fd())}
	tm.Begin()
	err = s.cmd.Start()
	_ = inR.Close()
	_ = outW.Close()
	if err != nil {
		return s, err
	}
	if err := s.api.waitReady(ctx, vmm.exited); err != nil {
		return s, fmt.Errorf("%w; tail: %q", err, wt.Tail(400))
	}
	tm.Mark("spawn")

	if f.SnapshotDir != "" {
		mem := filepath.Join(f.SnapshotDir, "mem")
		backend := map[string]any{"backend_type": "File", "backend_path": mem}
		if f.Uffd {
			// Firecracker connects to this socket during the load; ".uffd" is as long as
			// ".sock", so the path fits wherever the API socket's does.
			usock := filepath.Join(f.StateDir, id+".uffd")
			if s.uffd, err = serveUffd(usock, mem, func() { _ = s.cmd.Process.Kill() }); err != nil {
				return s, err
			}
			backend = map[string]any{"backend_type": "Uffd", "backend_path": usock}
		}
		if err := s.api.call(ctx, http.MethodPut, "/snapshot/load", map[string]any{
			"snapshot_path": filepath.Join(f.SnapshotDir, "vm.snap"),
			"mem_backend":   backend,
			"resume_vm":     true,
		}); err != nil {
			return s, err
		}
		tm.Mark("restore")
	} else {
		if err := s.configure(ctx, w.Name); err != nil {
			return s, err
		}
		tm.Mark("configure")
		if err := s.api.call(ctx, http.MethodPut, "/actions", map[string]any{"action_type": "InstanceStart"}); err != nil {
			return s, err
		}
		tm.Mark("start")
		if f.Vsock {
			return s, s.agentReady(ctx, w, tm, vmm.exited, wt)
		}
		if err := wt.Wait(ctx, "SB_BOOTED"); err != nil {
			return s, err
		}
		tm.Mark("booted")
		if w.Exec {
			if err := wt.Wait(ctx, "SB_READY"); err != nil {
				return s, err
			}
			tm.Mark("exec")
		}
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

// agentReady waits for the agent's hello, then times the workload over vsock. exec runs
// /bin/true through the agent. A REPL workload sends the probe on a connection that stays
// open, as the REPL's stdin and stdout, until Stop.
func (s *fcSandbox) agentReady(ctx context.Context, w Workload, tm *Timer, exited <-chan struct{}, wt *watcher) error {
	if err := waitHello(ctx, s.hello, exited); err != nil {
		return fmt.Errorf("%w; tail: %q", err, wt.Tail(400))
	}
	tm.Mark("booted")
	if w.Exec {
		code, err := agentExec(ctx, s.vsock, []string{"/bin/true"}, io.Discard)
		if err == nil && code != 0 {
			err = fmt.Errorf("guest /bin/true exited %d", code)
		}
		if err != nil {
			return err
		}
		tm.Mark("exec")
	}
	if w.Probe != "" {
		c, err := dialVsock(ctx, s.vsock, agentPort)
		if err != nil {
			return err
		}
		s.conn = c
		// One write; the agent passes what follows the request line on to the REPL.
		if _, err := fmt.Fprintf(c, "repl %s\n%s", w.Name, w.Probe); err != nil {
			return fmt.Errorf("write probe: %w", err)
		}
		if err := newWatcher(c).Wait(ctx, w.Marker); err != nil {
			return err
		}
		tm.Mark("ready")
	}
	return nil
}

// Exec runs argv in the guest through sb-agent, copies its output to out, and returns its
// exit status. It needs a Vsock sandbox.
func (s *fcSandbox) Exec(ctx context.Context, argv []string, out io.Writer) (int, error) {
	if s.vsock == "" {
		return 0, errors.New("firecracker: exec in the guest needs the vsock agent")
	}
	return agentExec(ctx, s.vsock, argv, out)
}

func (s *fcSandbox) configure(ctx context.Context, workload string) error {
	f := s.f
	args := BootArgs(workload)
	if f.Vsock {
		args = vsockBootArgs(workload, f.NoSerial)
	}
	if err := s.api.call(ctx, http.MethodPut, "/boot-source", map[string]any{
		"kernel_image_path": f.Kernel, "boot_args": args,
	}); err != nil {
		return err
	}
	if err := s.api.call(ctx, http.MethodPut, "/drives/rootfs", map[string]any{
		"drive_id": "rootfs", "path_on_host": f.Rootfs, "is_root_device": true, "is_read_only": true,
	}); err != nil {
		return err
	}
	if err := s.api.call(ctx, http.MethodPut, "/machine-config", map[string]any{
		"vcpu_count": f.VCPUs, "mem_size_mib": f.MemMiB,
	}); err != nil || !f.Vsock {
		return err
	}
	// CID 3 does for every guest: each VM has its own device and host socket.
	return s.api.call(ctx, http.MethodPut, "/vsock", map[string]any{"guest_cid": 3, "uds_path": s.vsock})
}

// Snapshot pauses the VM and writes a full snapshot into dir.
func (s *fcSandbox) Snapshot(ctx context.Context, dir string) error {
	if err := s.api.call(ctx, http.MethodPatch, "/vm", map[string]any{"state": "Paused"}); err != nil {
		return err
	}
	return s.api.call(ctx, http.MethodPut, "/snapshot/create", map[string]any{
		"snapshot_type": "Full", "snapshot_path": filepath.Join(dir, "vm.snap"), "mem_file_path": filepath.Join(dir, "mem"),
	})
}

func (s *fcSandbox) Pids() []int {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	return []int{s.cmd.Process.Pid}
}

func (s *fcSandbox) CgroupDir() string { return s.cgroup }

// Stop kills the VMM; a microVM has no state worth a clean shutdown here.
func (s *fcSandbox) Stop(ctx context.Context) error {
	var err error
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if s.hello != nil {
		_ = s.hello.Close() // closed already after a hello
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait() // "killed" is the expected exit
	}
	if s.uffd != nil {
		err = s.uffd.Close() // the VMM is gone, so no guest waits on a page
	}
	err = errors.Join(err, s.stdin.Close(), s.out.Close())
	for _, p := range []string{s.sock, s.vsock} {
		if p == "" {
			continue // no vsock device
		}
		if rerr := os.Remove(p); rerr != nil && !os.IsNotExist(rerr) {
			err = errors.Join(err, rerr)
		}
	}
	// The cgroup empties a moment after the VMM is reaped.
	for i := 0; ; i++ {
		rerr := os.Remove(s.cgroup)
		if rerr == nil || os.IsNotExist(rerr) {
			break
		}
		if i == 200 || ctx.Err() != nil {
			return errors.Join(err, rerr)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return err
}

// MakeSnapshot boots w on f (which must not have SnapshotDir set), waits until it is
// ready, and writes a snapshot to dir.
func MakeSnapshot(ctx context.Context, f *Firecracker, w Workload, dir string) (*Timer, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var tm Timer
	sb, err := f.Start(ctx, "sandbox-bench-snap", w, &tm)
	if err != nil {
		return nil, err
	}
	err = sb.(*fcSandbox).Snapshot(ctx, dir)
	tm.Mark("snapshot")
	// Stop must outlive ctx: with ctx expired, it would give up on the cgroup at once.
	return &tm, errors.Join(err, sb.Stop(context.WithoutCancel(ctx)))
}
