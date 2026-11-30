//go:build unix

package hack

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// offcpuSample is what bpftrace 0.20 prints for offcpu.bt: the attach line, the exit status
// line from its printf, then @ns sorted by value. A key's kernel stack is leaf first, 4 spaces
// before each frame. It holds the same function at two offsets (python3, pipe_read), unresolved
// frames (gvisor_sentry), a stack bpftrace could not look up (runc:[2:INIT]), a thread name with
// a ";" (a;b) and one under half a microsecond (lost).
const offcpuSample = `Attaching 4 probes...
command exit 0


@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
, a;b]: 600
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
, lost]: 400
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    pipe_read+716
    vfs_read+564
    ksys_read+120
    __arm64_sys_read+36
    invoke_syscall+80
    el0_svc_common.constprop.0+72
    do_el0_svc+36
    el0_svc+52
    el0t_64_sync_handler+288
    el0t_64_sync+400
, python3]: 1499
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    0xffff80007a1b2c3d
    0xffff80007a1b2d00
    do_notify_resume+208
    el0_interrupt+88
    __el0_irq_handler_common+24
    el0t_64_irq_handler+16
    el0t_64_irq+404
, gvisor_sentry]: 1500
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+76
    pipe_read+700
    vfs_read+564
    ksys_read+120
    __arm64_sys_read+36
    invoke_syscall+80
    el0_svc_common.constprop.0+72
    do_el0_svc+36
    el0_svc+52
    el0t_64_sync_handler+288
    el0t_64_sync+400
, python3]: 2501
@ns[, runc:[2:INIT]]: 2500
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    io_schedule+68
    folio_wait_bit_common+356
    filemap_fault+1140
    __do_fault+68
    do_fault+380
    __handle_mm_fault+1720
    handle_mm_fault+292
    do_page_fault+284
    do_translation_fault+176
    do_mem_abort+76
    el0_da+92
    el0t_64_sync_handler+232
    el0t_64_sync+400
, python3]: 41250000
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    kvm_vcpu_block+80
    kvm_vcpu_halt+428
    kvm_vcpu_wfi+96
    kvm_handle_wfx+316
    handle_exit+108
    kvm_arch_vcpu_ioctl_run+1124
    kvm_vcpu_ioctl+632
    __arm64_sys_ioctl+180
    invoke_syscall+80
    el0_svc_common.constprop.0+72
    do_el0_svc+36
    el0_svc+52
    el0t_64_sync_handler+288
    el0t_64_sync+400
, fc_vcpu 0]: 98765432
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    do_wait+376
    kernel_wait4+172
    __do_sys_wait4+120
    __arm64_sys_wait4+36
    invoke_syscall+80
    el0_svc_common.constprop.0+72
    do_el0_svc+36
    el0_svc+52
    el0t_64_sync_handler+288
    el0t_64_sync+400
, runc]: 123456789

`

// offcpuFolded is offcpuSample folded, sorted: thread name, then the frames root first, in us.
var offcpuFolded = []string{
	"a_b;schedule;__schedule;__traceiter_sched_switch 1",
	"fc_vcpu 0;el0t_64_sync;el0t_64_sync_handler;el0_svc;do_el0_svc;el0_svc_common.constprop.0;invoke_syscall;__arm64_sys_ioctl;kvm_vcpu_ioctl;kvm_arch_vcpu_ioctl_run;handle_exit;kvm_handle_wfx;kvm_vcpu_wfi;kvm_vcpu_halt;kvm_vcpu_block;schedule;__schedule;__traceiter_sched_switch 98765",
	"gvisor_sentry;el0t_64_irq;el0t_64_irq_handler;__el0_irq_handler_common;el0_interrupt;do_notify_resume;[unknown];schedule;__schedule;__traceiter_sched_switch 2",
	"python3;el0t_64_sync;el0t_64_sync_handler;el0_da;do_mem_abort;do_translation_fault;do_page_fault;handle_mm_fault;__handle_mm_fault;do_fault;__do_fault;filemap_fault;folio_wait_bit_common;io_schedule;schedule;__schedule;__traceiter_sched_switch 41250",
	"python3;el0t_64_sync;el0t_64_sync_handler;el0_svc;do_el0_svc;el0_svc_common.constprop.0;invoke_syscall;__arm64_sys_read;ksys_read;vfs_read;pipe_read;schedule;__schedule;__traceiter_sched_switch 4",
	"runc:[2:INIT];[unknown] 3",
	"runc;el0t_64_sync;el0t_64_sync_handler;el0_svc;do_el0_svc;el0_svc_common.constprop.0;invoke_syscall;__arm64_sys_wait4;__do_sys_wait4;kernel_wait4;do_wait;schedule;__schedule;__traceiter_sched_switch 123457",
}

// fold runs offcpu-fold.awk on input, and returns its output lines, sorted, and its exit code.
func fold(t *testing.T, input string) (lines []string, stderr string, code int) {
	t.Helper()
	in := filepath.Join(t.TempDir(), "bpftrace.out")
	write(t, in, input)
	cmd := exec.Command("awk", "-f", "offcpu-fold.awk", in)
	var errb strings.Builder
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if s := strings.TrimSuffix(string(out), "\n"); s != "" {
		lines = strings.Split(s, "\n")
	}
	slices.Sort(lines)
	return lines, errb.String(), code
}

func TestOffcpuFold(t *testing.T) {
	got, stderr, code := fold(t, offcpuSample)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	if !slices.Equal(got, offcpuFolded) {
		t.Errorf("folded:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(offcpuFolded, "\n"))
	}
}

// TestOffcpuFoldMalformed checks that output in a shape the converter does not know fails,
// rather than folding into wrong stacks.
func TestOffcpuFoldMalformed(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"thread name first", "@ns[python3, \n    schedule+72\n]: 5\n", "line 1: not the end of an @ns entry"},
		{"no value", "@ns[\n    schedule+72\n, python3]: \n", "line 3: not the end of an @ns entry"},
		{"cut off", "@ns[\n    schedule+72\n", "the output ends inside an @ns entry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, stderr, code := fold(t, tc.input)
			if code != 1 || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, output %q, stderr:\n%s", code, got, stderr)
			}
		})
	}
}

// TestOffcpuMapKey pins the @ns key that offcpu-fold.awk parses: the kernel stack, then the
// thread name. Reordering it in offcpu.bt would fold names into stacks.
func TestOffcpuMapKey(t *testing.T) {
	bt := read(t, "offcpu.bt")
	if n := strings.Count(bt, "@ns["); n != 1 {
		t.Fatalf("offcpu.bt uses @ns %d times, want once", n)
	}
	if !strings.Contains(bt, "@ns[@stack[args->next_pid], args->next_comm] = sum(nsecs - $t);") {
		t.Error("offcpu.bt no longer keys @ns by kernel stack, then thread name")
	}
}

// fakeOffcpuBpftrace stands in for bpftrace: it runs the -c command, split at spaces as bpftrace
// splits it, then writes to -o what offcpu.bt would print. FAKE_BPF=signal leaves out the exit
// status line, as for a command killed by a signal, and FAKE_BPF=empty the map.
const fakeOffcpuBpftrace = `#!/bin/sh
if [ "$1" = --version ]; then echo "bpftrace v0.20.2"; exit 0; fi
while [ $# -gt 1 ]; do
  case $1 in
  -o) out=$2; shift 2 ;;
  -c) cmd=$2; shift 2 ;;
  *) echo "fake bpftrace: unknown flag $1" >&2; exit 2 ;;
  esac
done
[ -f "$1" ] || { echo "fake bpftrace: no program $1" >&2; exit 1; }
printf '%s\n' "$cmd" >> "$FAKE_STATE/bpftrace-c"
echo "Attaching 4 probes..." > "$out"
set -f
$cmd
status=$?
[ "$FAKE_BPF" = signal ] || echo "command exit $status" >> "$out"
[ "$FAKE_BPF" = empty ] || cat "$FAKE_SAMPLE" >> "$out"
`

// offcpuRunSample is the map part of the fake bpftrace's output in the flame.sh tests.
const offcpuRunSample = `@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    futex_wait_queue+108
, runc]: 1000000
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    pipe_read+716
, python3]: 3000000
@ns[
    __traceiter_sched_switch+56
    __schedule+1536
    schedule+72
    do_wait+376
, runc]: 6000000
`

type offcpuRun struct{ root, out, state, path, bin string }

// newOffcpuRun makes a checkout with flame.sh, offcpu.bt, offcpu-fold.awk and a fake sbbench,
// and a fake bpftrace on PATH.
func newOffcpuRun(t *testing.T) *offcpuRun {
	t.Helper()
	r := &offcpuRun{root: checkout(t, "flame.sh", "offcpu.bt", "offcpu-fold.awk"), state: t.TempDir()}
	r.out = filepath.Join(r.root, "results/r/flame")
	r.bin = filepath.Join(r.root, "bin/sbbench-linux-arm64")
	write(t, r.bin, fakeSbbench)
	write(t, filepath.Join(r.state, "sample"), offcpuRunSample)
	_, r.path = fakes(t, map[string]string{"bpftrace": fakeOffcpuBpftrace})
	return r
}

func (r *offcpuRun) run(t *testing.T, name string, env ...string) (*proc, int) {
	t.Helper()
	env = append([]string{r.path, "FAKE_STATE=" + r.state, "FAKE_ROOT=" + r.root, "FAKE_SAMPLE=" + filepath.Join(r.state, "sample")}, env...)
	return run(t, env, filepath.Join(r.root, "hack/flame.sh"), name, "offcpu")
}

// tmpGone checks that the run's temp dir, with the copies and the bpftrace output, is gone.
func (r *offcpuRun) tmpGone(t *testing.T) {
	t.Helper()
	if dir := filepath.Dir(flameCopy(t, read(t, filepath.Join(r.out, "commands.txt")), r.bin)); exists(dir) {
		t.Errorf("left %s", dir)
	}
}

func TestFlameOffcpu(t *testing.T) {
	r := newOffcpuRun(t)
	p, code := r.run(t, "r")
	// The FlameGraph scripts are not here, so the first flame graph fails, after the folding.
	if code == 0 || !strings.Contains(p.stderr.String(), "flamegraph.pl") {
		t.Fatalf("exit %d without FlameGraph\nstderr:\n%s", code, &p.stderr)
	}
	cmds := read(t, filepath.Join(r.out, "commands.txt"))
	copied := flameCopy(t, cmds, r.bin)
	tmp := filepath.Dir(copied)
	sb := copied + " run -runtime runc -workload python -n 20 -warmup 1 -timeout 180s -out " + r.out + "/runc-offcpu.jsonl"
	if got := read(t, filepath.Join(r.state, "bpftrace-c")); got != sb+"\n" {
		t.Errorf("bpftrace -c got %q, want %q", got, sb)
	}
	if got := read(t, filepath.Join(r.state, "calls")); got != copied+" env\n"+sb+"\n" {
		t.Errorf("sbbench ran as %q, want %q", got, sb)
	}
	for _, want := range []string{
		"# bpftrace v0.20.2\n",
		"# sha256 " + sum(t, r.bin) + "  " + copied + "\n",
		"# sha256 " + sum(t, filepath.Join(r.root, "hack/offcpu.bt")) + "  " + tmp + "/offcpu.bt\n",
		"# sha256 " + sum(t, filepath.Join(r.root, "hack/offcpu-fold.awk")) + "  " + tmp + "/offcpu-fold.awk\n",
		"# sha256 " + sum(t, filepath.Join(r.root, "hack/flame.sh")) + "  " + r.root + "/hack/flame.sh\n",
		copied + " env > " + r.out + "/env-offcpu.json\n",
		"# after each bpftrace run: post_offcpu, with rt its runtime, data=" + tmp + "/offcpu.out, tmp=" + tmp + ",",
		tmp + "/offcpu-fold.awk", "| LC_ALL=C sort >", "--colors=io --countname=us --width 1400", "gzip -f ",
		" -c '" + sb + "' " + tmp + "/offcpu.bt\n",
	} {
		if !strings.Contains(cmds, want) {
			t.Errorf("commands.txt lacks %q:\n%s", want, cmds)
		}
	}
	for f, want := range map[string]string{
		"runc-offcpu.jsonl": `{"kind":"start"}` + "\n",
		"runc-offcpu.folded": "python3;pipe_read;schedule;__schedule;__traceiter_sched_switch 3000\n" +
			"runc;do_wait;schedule;__schedule;__traceiter_sched_switch 6000\n" +
			"runc;futex_wait_queue;schedule;__schedule;__traceiter_sched_switch 1000\n",
		"runc-offcpu-top.txt": " 70.00% runc\n 30.00% python3\n",
	} {
		if got := read(t, filepath.Join(r.out, f)); got != want {
			t.Errorf("%s is %q, want %q", f, got, want)
		}
	}
	for _, f := range []string{"runc.jsonl", "env.json"} {
		if exists(filepath.Join(r.out, f)) {
			t.Errorf("offcpu wrote the on-CPU run's %s", f)
		}
	}
	if got := read(t, filepath.Join(r.out, "env-offcpu.json")); got != `{"fake": "env"}`+"\n" {
		t.Errorf("env-offcpu.json is %q", got)
	}
	if !strings.HasPrefix(cmds, "# flame.sh r offcpu started ") {
		t.Errorf("commands.txt does not start with its started line:\n%s", cmds)
	}
	flameFinished(t, cmds, code) // 127 under bash 5, where flamegraph.pl is not found; 1 under bash 3.2
	r.tmpGone(t)
}

func TestFlameOffcpuFailures(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		env        []string
		sample     string // replaces offcpuRunSample
	}{
		{"sbbench fails", "flame.sh: sbbench failed for runc: command exit 1\n", []string{"FAKE_FAIL=run"}, ""},
		{"sbbench killed", "flame.sh: sbbench failed for runc: no exit status\n", []string{"FAKE_BPF=signal"}, ""},
		{"no stacks", "flame.sh: no off-CPU stacks for runc; the bpftrace output begins:\nAttaching 4 probes...\ncommand exit 0\n", []string{"FAKE_BPF=empty"}, ""},
		{"unknown output", "offcpu-fold.awk: line 3: not the end of an @ns entry: @ns[runc, ", nil, "@ns[runc, \n    schedule+72\n]: 5\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOffcpuRun(t)
			if tc.sample != "" {
				write(t, filepath.Join(r.state, "sample"), tc.sample)
			}
			p, code := r.run(t, "r", tc.env...)
			if code != 1 || !strings.Contains(p.stderr.String(), tc.want) {
				t.Fatalf("exit %d, want 1 and %q on stderr:\n%s", code, tc.want, &p.stderr)
			}
			if f := filepath.Join(r.out, "runc-offcpu-top.txt"); exists(f) {
				t.Errorf("it went on to the top list: %s", f)
			}
			flameFinished(t, read(t, filepath.Join(r.out, "commands.txt")), 1)
			r.tmpGone(t)
		})
	}
	// A dropped `limactl shell` hangs up the run: the trap ends commands.txt with status 129.
	t.Run("hung up", func(t *testing.T) {
		r := newOffcpuRun(t)
		env := []string{r.path, "FAKE_STATE=" + r.state, "FAKE_ROOT=" + r.root, "FAKE_SAMPLE=" + filepath.Join(r.state, "sample"), "FAKE_FIRST_RUN=block"}
		p := start(t, env, filepath.Join(r.root, "hack/flame.sh"), "r", "offcpu")
		waitFor(t, filepath.Join(r.state, "blocked"), 0)
		if err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		if code := p.wait(t); code != 129 {
			t.Fatalf("exit %d, want 129\nstderr:\n%s", code, &p.stderr)
		}
		flameFinished(t, read(t, filepath.Join(r.out, "commands.txt")), 129)
		r.tmpGone(t)
	})
}

func TestFlameOffcpuRunName(t *testing.T) {
	for _, tc := range []struct {
		name   string
		files  []string // already in results/r/flame
		env    []string
		refuse string // on stderr, if flame.sh must refuse to run
	}{
		{"after the on-CPU run", []string{"commands.txt", "runc.jsonl", "runc-python.svg"}, nil, ""},
		{"used by offcpu", []string{"runc-offcpu.jsonl"}, nil, "already has off-CPU results"},
		{"used by offcpu, SANDBOX_BENCH_APPEND", []string{"runc-offcpu.jsonl"}, []string{"SANDBOX_BENCH_APPEND=1"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOffcpuRun(t)
			for _, f := range tc.files {
				write(t, filepath.Join(r.out, f), "old\n")
			}
			p, code := r.run(t, "r", tc.env...)
			ran := exists(filepath.Join(r.state, "bpftrace-c"))
			if tc.refuse != "" {
				if code != 1 || !strings.Contains(p.stderr.String(), tc.refuse) || ran {
					t.Fatalf("exit %d, bpftrace ran %v, stderr:\n%s", code, ran, &p.stderr)
				}
			} else if !ran {
				t.Fatalf("bpftrace did not run; exit %d, stderr:\n%s", code, &p.stderr)
			}
			// A run adds to commands.txt and its own JSONL file, and leaves the on-CPU files alone.
			for _, f := range tc.files {
				got := read(t, filepath.Join(r.out, f))
				added := tc.refuse == "" && (f == "commands.txt" || strings.Contains(f, "offcpu"))
				if !strings.HasPrefix(got, "old\n") || !added && got != "old\n" {
					t.Errorf("%s is now %q", f, got)
				}
			}
		})
	}

	t.Run("space in the path", func(t *testing.T) {
		r := newOffcpuRun(t)
		p, code := r.run(t, "my run")
		if code != 1 || !strings.Contains(p.stderr.String(), "offcpu needs paths without spaces") {
			t.Fatalf("exit %d, stderr:\n%s", code, &p.stderr)
		}
		if exists(filepath.Join(r.root, "results")) || exists(filepath.Join(r.state, "bpftrace-c")) {
			t.Error("it wrote results or ran bpftrace")
		}
	})

	t.Run("unknown mode", func(t *testing.T) {
		root := checkout(t, "flame.sh")
		p, code := run(t, nil, filepath.Join(root, "hack/flame.sh"), "r", "oncpu")
		if code != 2 || !strings.Contains(p.stderr.String(), "usage: flame.sh <run-name> [offcpu]") {
			t.Fatalf("exit %d, stderr:\n%s", code, &p.stderr)
		}
		if exists(filepath.Join(root, "results")) {
			t.Error("it wrote results")
		}
	})
}
