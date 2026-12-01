// Command sbbench measures sandbox cold start and density. See README.md.
//
//	sbbench run      -runtime runc -workload python -n 100 [-cold] [-parallel 1] [-seccomp default] -out f.jsonl
//	sbbench density  -runtime runsc -workload python -max 200 [-seccomp default] [-ksm] -out f.jsonl
//	sbbench snapshot                      # Firecracker: boot python and snapshot it
//	sbbench report   [-baseline runc] f.jsonl...
//	sbbench env                           # versions and host facts as JSON
//	sbbench guest-exec -runtime firecracker-vsock-noserial -- cmd args...   # one command in a fresh guest
//	sbbench filter   -runtime runc [-seccomp default] [-out f.jsonl]          # the seccomp filters' sizes
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/report"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

// commit is the source the binary was built from. The build lines set it with
// -ldflags "-X main.commit=$(git describe --always --dirty)", and env.json records it.
var commit = "unknown"

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals(signal.Ignored(syscall.SIGHUP))...)
	defer stop()
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(ctx, os.Args[2:])
	case "density":
		err = cmdDensity(ctx, os.Args[2:])
	case "snapshot":
		err = cmdSnapshot(ctx, os.Args[2:])
	case "report":
		err = cmdReport(os.Args[2:])
	case "env":
		err = cmdEnv(os.Args[2:], os.Stdout)
	case "filter":
		err = cmdFilter(ctx, os.Args[2:])
	case "guest-exec":
		var code int
		if code, err = cmdGuestExec(ctx, os.Args[2:], os.Stdout, os.Stderr); err == nil && code != 0 {
			os.Exit(code) // the guest command's own status, as ssh and runc exec pass it on
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sbbench:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: sbbench run|density|snapshot|report|env|guest-exec|filter [flags]")
	os.Exit(2)
}

// stopSignals cancel the context, so the deferred Stop calls still tear sandboxes down:
// Ctrl-C, SIGTERM (kill, timeout) and SIGHUP (a closed terminal or SSH session).
// SIGHUP stays ignored if it already is, as under nohup.
func stopSignals(hupIgnored bool) []os.Signal {
	if hupIgnored {
		return []os.Signal{os.Interrupt, syscall.SIGTERM}
	}
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

// catchSIGPIPE makes a write to a closed stdout or stderr fail with EPIPE, as a write to
// any other pipe does, until stop is called. Go's default kills the process on such a
// write, before its deferred Stop calls run. The signals are dropped; the write error is
// what counts. It is not one of the stopSignals: a SIGPIPE from writing to a dead VMM's
// stdin would then cancel a whole run.
func catchSIGPIPE() (stop func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGPIPE)
	return func() { signal.Stop(c) }
}

// idPrefix starts the id of every sandbox a command makes. The pid keeps the ids apart
// from those of sandboxes that a killed earlier run left behind.
// shortcut: a pid can repeat once the kernel's pid counter wraps; add a random part if
// leftovers ever outlive that.
func idPrefix(base string, pid int) string { return fmt.Sprintf("%s-%d", base, pid) }

type common struct {
	runtime, workload, state, run, out, lima string
	seccomp                                  string // -seccomp, for run and density only
	timeout                                  time.Duration
	fcVCPUs, fcMemMiB                        int
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.runtime, "runtime", "runc",
		"runc|crun|runsc|runsc-kvm|firecracker|firecracker-restore|firecracker-restore-uffd|firecracker-vsock|firecracker-vsock-noserial|lima")
	fs.StringVar(&c.workload, "workload", "exec", "exec|python|node|syscalls|getppid|personality")
	fs.StringVar(&c.state, "state", "/var/lib/sandbox-bench", "provisioned images and guest files")
	fs.StringVar(&c.run, "rundir", "/run/sandbox-bench", "runtime state, bundles and sockets")
	fs.StringVar(&c.out, "out", "", "append JSONL here (default stdout)")
	fs.StringVar(&c.lima, "lima-instance", "sandbox-bench", "instance for -runtime lima")
	fs.DurationVar(&c.timeout, "timeout", 60*time.Second, "per-sandbox start timeout")
	fs.IntVar(&c.fcVCPUs, "fc-vcpus", 1, "Firecracker vCPUs")
	fs.IntVar(&c.fcMemMiB, "fc-mem", 256, "Firecracker guest memory (MiB)")
}

// newRuntimeFor is newRuntime, as a variable so tests can run setup without root.
var newRuntimeFor = newRuntime

func (c *common) setup() (sandbox.Runtime, sandbox.Workload, io.WriteCloser, error) {
	ws := sandbox.Workloads(c.state+"/images/python/rootfs", c.state+"/images/node/rootfs", c.state+"/images/getppid/rootfs")
	w, ok := ws[c.workload]
	if !ok {
		return nil, w, nil, fmt.Errorf("unknown workload %q", c.workload)
	}
	if c.seccomp != "" {
		if err := checkSeccomp(c.runtime, c.seccomp); err != nil {
			return nil, w, nil, err
		}
		w.Seccomp = c.seccomp
	}
	rt, err := newRuntimeFor(c)
	if err != nil {
		return nil, w, nil, err
	}
	var out io.WriteCloser = nopCloser{os.Stdout}
	if c.out != "" {
		f, err := os.OpenFile(c.out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, w, nil, err
		}
		out = f
	}
	if c.seccomp != "" {
		out = tagSeccomp(out, c.seccomp)
	}
	return rt, w, out, nil
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func cmdRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	var c common
	c.register(fs)
	n := fs.Int("n", 50, "recorded iterations")
	warmup := fs.Int("warmup", 2, "unrecorded iterations first")
	parallel := fs.Int("parallel", 1, "sandboxes started at once")
	cold := fs.Bool("cold", false, "drop the page cache before every iteration")
	c.seccompFlag(fs)
	_ = fs.Parse(args)
	rt, w, out, err := c.setup()
	if err != nil {
		return err
	}
	defer out.Close()
	failed, err := bench.Run(ctx, host(), bench.RunConfig{Runtime: rt, Workload: w, Iterations: *n, Warmup: *warmup,
		Parallel: *parallel, Cold: *cold, Timeout: c.timeout, IDPrefix: idPrefix("sandbox-bench-"+rt.Name(), os.Getpid())}, out)
	if err != nil {
		return err
	}
	if failed.Recorded > 0 || failed.Warmup > 0 {
		fmt.Fprintf(os.Stderr, "sbbench: %d of %d recorded starts failed (see err in the records), %d of %d warmup starts failed\n",
			failed.Recorded, *n**parallel, failed.Warmup, *warmup**parallel)
	}
	return nil
}

func cmdDensity(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("density", flag.ExitOnError)
	var c common
	c.register(fs)
	max := fs.Int("max", 100, "hard cap on sandboxes")
	floor := fs.Float64("min-avail-pct", 20, "stop when MemAvailable falls under this % of MemTotal")
	settle := fs.Duration("settle", 10*time.Second, "idle time before the final memory sample")
	c.seccompFlag(fs)
	ksm := fs.Bool("ksm", false, "turn KSM on (ksmd at 10000 pages per 20 ms, prctl(PR_SET_MEMORY_MERGE) for the sandboxes), measure "+
		"after 2 more full scans (120 s at most), restore the KSM settings at exit; see internal/bench/ksm.go")
	_ = fs.Parse(args)
	rt, w, out, err := c.setup()
	if err != nil {
		return err
	}
	defer out.Close()
	sum, err := bench.Density(ctx, host(), bench.DensityConfig{Runtime: rt, Workload: w, Max: *max, MinAvailPct: *floor,
		Settle: *settle, Timeout: c.timeout, IDPrefix: idPrefix("sandbox-bench-d-"+rt.Name(), os.Getpid()), KSM: *ksm}, out)
	fmt.Fprintf(os.Stderr, "sbbench: %s/%s: %d sandboxes (%s), %.1f MiB host memory each, est. fit %d\n",
		sum.Runtime, sum.Workload, sum.N, sum.StopReason, sum.HostKiBPerSandbox/1024, sum.EstFit)
	if k := sum.KSM; k != nil {
		fmt.Fprintf(os.Stderr, "sbbench: ksm: %d pages sharing, ksmd scanned %d of %d sandboxes, %d full scans in %.0f s after the settle, ksmd %.1f s CPU in %.0f s\n",
			k.PagesSharing, k.Scanned, sum.N, k.WaitFullScans, k.WaitMS/1000, k.KsmdCPUMS/1000, k.WallMS/1000)
	}
	return err
}

// guestExecer is a sandbox that runs commands through its guest agent.
type guestExecer interface {
	Exec(ctx context.Context, argv []string, out io.Writer) (int, error)
}

// cmdGuestExec boots one sandbox, runs a command in the guest through its agent with the
// output streamed to stdout, and stops the sandbox. It returns the command's exit status.
// It lets the nested-cost probes run in a guest with no serial console (#13).
func cmdGuestExec(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	fs := flag.NewFlagSet("guest-exec", flag.ExitOnError)
	var c common
	c.register(fs)
	_ = fs.Parse(args)
	if !strings.HasPrefix(c.runtime, "firecracker-vsock") {
		return 0, fmt.Errorf("guest-exec needs a runtime with the guest agent, firecracker-vsock or firecracker-vsock-noserial, not %q", c.runtime)
	}
	if fs.NArg() == 0 {
		return 0, errors.New("guest-exec: no command after --")
	}
	rt, err := newRuntime(&c)
	if err != nil {
		return 0, err
	}
	// -timeout bounds the boot and the command together, so a stuck guest cannot hang a script.
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	// The guest's output goes to stdout. If its reader quits (guest-exec ... | head -1),
	// the write fails, Exec returns the error, and Stop still tears the VM down.
	stopPipe := catchSIGPIPE()
	defer stopPipe()
	var tm sandbox.Timer
	sb, err := rt.Start(ctx, idPrefix("sandbox-bench-g-"+rt.Name(), os.Getpid()), sandbox.Workload{Name: "exec"}, &tm)
	if err != nil {
		return 0, err
	}
	code, err := sb.(guestExecer).Exec(ctx, fs.Args(), stdout)
	if err == nil {
		fmt.Fprintf(stderr, "sbbench: guest-exec: exit %d; boot marks %+v\n", code, tm.Marks)
	}
	// Stop must outlive ctx: with ctx expired, it would give up on the cgroup at once.
	return code, errors.Join(err, sb.Stop(context.WithoutCancel(ctx)))
}

// cmdFilter starts one sandbox with the bundle that run would give it, and writes one record
// with the instruction count of each seccomp filter that the sandbox's init runs under, oldest
// first, and the path that the getppid and personality loops' calls take through them. runc and crun compile the profile with libseccomp themselves, so the two can differ.
func cmdFilter(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("filter", flag.ExitOnError)
	var c common
	c.register(fs)
	c.seccompFlag(fs)
	dump := fs.String("dump", "", "also write each filter's program here, one instruction per line")
	_ = fs.Parse(args)
	if c.runtime != "runc" && c.runtime != "crun" {
		return fmt.Errorf("filter reads the host seccomp filters that runc or crun install, not %q's", c.runtime)
	}
	rt, w, out, err := c.setup()
	if err != nil {
		return err
	}
	defer out.Close()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var tm sandbox.Timer
	sb, err := rt.Start(ctx, idPrefix("sandbox-bench-f-"+rt.Name(), os.Getpid()), w, &tm)
	if err != nil {
		return err
	}
	var progs [][]sockFilter
	var status map[string]string
	if pids := sb.Pids(); len(pids) == 0 {
		err = errors.New("filter: the sandbox has no process")
	} else {
		pid := slices.Min(pids) // the init, which every process in it forks from
		if progs, err = readFilters(pid); err == nil {
			status, err = readStatus(pid)
		}
	}
	if err = errors.Join(err, sb.Stop(context.WithoutCancel(ctx))); err != nil {
		return err
	}
	if *dump != "" {
		if err := dumpFilters(*dump, progs); err != nil {
			return err
		}
	}
	sizes, total := []int{}, 0
	for _, p := range progs {
		sizes = append(sizes, len(p))
		total += len(p)
	}
	calls, err := callPaths(progs, probeCalls())
	if err != nil {
		return err
	}
	// setup's writer adds "seccomp" when -seccomp is set, as it does to run's records.
	return json.NewEncoder(out).Encode(map[string]any{"kind": "seccomp_filter", "runtime": rt.Name(),
		"workload": w.Name, "filters": sizes, "instructions": total, "calls": calls, "status": status})
}

// callPaths runs every filter on each call, as the kernel does when its action cache has no
// answer, and returns the action that wins and how many instructions ran in all. Like
// seccomp_run_filters, it starts from the newest filter and keeps a result only when its action
// value is lower, so on a tie the newest filter's value, errno and all, wins. progs is oldest
// first, as filterPrograms returns it. With no filter a call is allowed in 0 instructions.
func callPaths(progs [][]sockFilter, calls map[string]seccompData) (map[string]any, error) {
	out := map[string]any{}
	for name, d := range calls {
		ret, steps := uint32(0x7fff0000), 0
		for i := len(progs) - 1; i >= 0; i-- {
			r, n, err := runBPF(progs[i], d)
			if err != nil {
				return nil, fmt.Errorf("filter %d on %s: %w", i, name, err)
			}
			steps += n
			if int32(r&0xffff0000) < int32(ret&0xffff0000) {
				ret = r
			}
		}
		out[name] = map[string]any{"action": seccompAction(ret), "steps": steps}
	}
	return out, nil
}

// dumpFilters writes each filter's program, one instruction per line.
func dumpFilters(path string, progs [][]sockFilter) error {
	var b strings.Builder
	for i, p := range progs {
		for pc, ins := range p {
			fmt.Fprintf(&b, "filter %d pc %d: code 0x%04x jt %d jf %d k 0x%08x\n", i, pc, ins.Code, ins.Jt, ins.Jf, ins.K)
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// readFilters is filterPrograms, and readStatus is procStatus, as variables so tests can run
// cmdFilter without ptrace or the sandbox's /proc.
var readFilters, readStatus = filterPrograms, procStatus

// procStatus returns the lines of /proc/<pid>/status that say how seccomp and the kernel's
// speculation mitigations treat the process. A seccomp filter can turn on the speculative store
// bypass mitigation, for example on x86 booted with spec_store_bypass_disable=seccomp, and that
// would change how the sandbox runs, whatever the filter answers.
func procStatus(pid int) (map[string]string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if ok && (k == "Seccomp" || k == "Seccomp_filters" || k == "NoNewPrivs" || strings.HasPrefix(k, "Speculation")) {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m, nil
}

func cmdReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	baseline := fs.String("baseline", "runc", "runtime the ratios compare against")
	_ = fs.Parse(args)
	d, err := report.Load(fs.Args()...)
	if err != nil {
		return err
	}
	report.Markdown(os.Stdout, d, *baseline)
	return nil
}

// cmdEnv writes the facts that go into env.json. That file is published, so it leaves out
// the hostname: uname runs with -srvmo, which has no -n.
func cmdEnv(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("env", flag.ExitOnError)
	state := fs.String("state", "/var/lib/sandbox-bench", "provisioned images")
	_ = fs.Parse(args)
	env := map[string]string{"goos": runtime.GOOS, "goarch": runtime.GOARCH, "go": runtime.Version(),
		"time": time.Now().UTC().Format(time.RFC3339), "ncpu": fmt.Sprint(runtime.NumCPU()), "commit": commit}
	for k, cmd := range map[string][]string{
		"uname": {"uname", "-srvmo"}, "runc": {"runc", "--version"}, "crun": {"crun", "--version"},
		"runsc": {"runsc", "--version"}, "firecracker": {"firecracker", "--version"}, "limactl": {"limactl", "--version"},
		"cpu": {"lscpu"}, "meminfo": {"head", "-3", "/proc/meminfo"}, "kvm": {"ls", "-l", "/dev/kvm"},
		"python_digest": {"cat", *state + "/images/python.digest"}, "node_digest": {"cat", *state + "/images/node.digest"},
		"getppid_sha256": {"cat", *state + "/stamps/getppid"}, // the getppid workload's whole rootfs
	} {
		if b, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput(); err == nil {
			env[k] = strings.TrimSpace(string(b))
		}
	}
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(env)
}
