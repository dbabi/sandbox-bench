package bench

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

// fakeRT starts in-memory sandboxes; each start lowers MemAvailable in the fake meminfo.
type fakeRT struct {
	mu       sync.Mutex
	meminfo  string
	avail    int64
	costKiB  int64
	failAt   int // start number that fails (0 = never)
	starts   atomic.Int32
	live     atomic.Int32
	maxLive  atomic.Int32
	stopped  atomic.Int32
	cgroupOf string
	stopErr  error       // returned by every Stop
	onStart  func(n int) // runs after start n (from 1) succeeds
	// timed makes sandboxes mark their own teardown, as the OCI driver does; their marks
	// are kept here by sandbox id.
	timed     bool
	teardowns sync.Map
}

func (f *fakeRT) Name() string { return "fake" }

func (f *fakeRT) Start(_ context.Context, id string, _ sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	n := int(f.starts.Add(1))
	tm.Begin()
	tm.Mark("create")
	if f.failAt != 0 && n == f.failAt {
		return nil, errors.New("boom")
	}
	tm.Mark("ready")
	if l := f.live.Add(1); l > f.maxLive.Load() {
		f.maxLive.Store(l)
	}
	if f.meminfo != "" {
		f.mu.Lock()
		f.avail -= f.costKiB
		writeMeminfo(f.meminfo, f.avail)
		f.mu.Unlock()
	}
	if f.onStart != nil {
		f.onStart(n)
	}
	if f.timed {
		return &timedSB{fakeSB{f: f, id: id}}, nil
	}
	return &fakeSB{f: f, id: id}, nil
}

type fakeSB struct {
	f  *fakeRT
	id string
}

func (s *fakeSB) Pids() []int       { return []int{42} }
func (s *fakeSB) CgroupDir() string { return s.f.cgroupOf }
func (s *fakeSB) Stop(context.Context) error {
	s.f.live.Add(-1)
	s.f.stopped.Add(1)
	return s.f.stopErr
}

// timedSB marks its teardown after an untimed lookup, as the OCI driver does after state.
type timedSB struct{ fakeSB }

func (s *timedSB) StopTimed(ctx context.Context, tm *sandbox.Timer) error {
	time.Sleep(20 * time.Millisecond) // the untimed lookup
	tm.Begin()
	time.Sleep(2 * time.Millisecond)
	tm.Mark("kill")
	time.Sleep(time.Millisecond)
	tm.Mark("delete")
	s.f.teardowns.Store(s.id, tm.Marks)
	return s.Stop(ctx)
}

func writeMeminfo(path string, avail int64) { writeMem(path, avail, 50000, 4000) }

// writeMem writes a meminfo with the page cache split 3:1 into Active(file) and Inactive(file).
func writeMem(path string, avail, free, cache int64) {
	_ = os.WriteFile(path, fmt.Appendf(nil, "MemTotal: 1000000 kB\nMemFree: %d kB\nMemAvailable: %d kB\nActive(file): %d kB\nInactive(file): %d kB\n",
		free, avail, cache*3/4, cache/4), 0o644)
}

func decode[T any](t *testing.T, b []byte, kind string) []T {
	t.Helper()
	var out []T
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var k struct{ Kind string }
		if err := json.Unmarshal(sc.Bytes(), &k); err != nil {
			t.Fatal(err)
		}
		if k.Kind != kind {
			continue
		}
		var v T
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func TestRunWarmupParallelAndFailures(t *testing.T) {
	rt := &fakeRT{failAt: 4}
	drops := 0
	h := Host{DropCaches: func() error { drops++; return nil }}
	var out bytes.Buffer
	failed, err := Run(context.Background(), h, RunConfig{Runtime: rt, Workload: sandbox.Workload{Name: "w"},
		Iterations: 3, Warmup: 1, Parallel: 2, Cold: true, Timeout: time.Second, IDPrefix: "t"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 6 { // warmup round not recorded
		t.Fatalf("%d records", len(recs))
	}
	if failed != (Failures{Recorded: 1}) || drops != 4 || rt.maxLive.Load() != 2 || rt.live.Load() != 0 {
		t.Fatalf("failed=%+v drops=%d maxLive=%d live=%d", failed, drops, rt.maxLive.Load(), rt.live.Load())
	}
	errs := 0
	for _, r := range recs {
		if r.Cache != "cold" || r.Parallel != 2 || r.Iter < 0 {
			t.Fatalf("bad record %+v", r)
		}
		if r.Err != "" {
			errs++
		}
	}
	if errs != 1 {
		t.Fatalf("%d error records", errs)
	}
}

func TestDensityStopsAtFloorAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	mi := filepath.Join(dir, "meminfo")
	writeMeminfo(mi, 500000)
	proc := filepath.Join(dir, "proc", "42")
	if err := os.MkdirAll(proc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "smaps_rollup"), []byte("Rss: 300 kB\nPss: 100 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cg := filepath.Join(dir, "cg")
	if err := os.MkdirAll(cg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cg, "memory.current"), []byte("2048000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := &fakeRT{meminfo: mi, avail: 500000, costKiB: 100000, cgroupOf: cg}
	h := Host{ProcRoot: filepath.Join(dir, "proc"), Meminfo: mi}
	var out bytes.Buffer
	// Reserve is 20% of 1,000,000 KiB: starts stop once MemAvailable < 200,000.
	sum, err := Density(context.Background(), h, DensityConfig{Runtime: rt, Workload: sandbox.Workload{Name: "w"},
		Max: 50, MinAvailPct: 20, Timeout: time.Second, IDPrefix: "d"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if sum.N != 4 || rt.stopped.Load() != 4 {
		t.Fatalf("n=%d stopped=%d reason=%s", sum.N, rt.stopped.Load(), sum.StopReason)
	}
	// MemFree is not rewritten by the fake, so its drop is 0.
	if sum.HostKiBPerSandbox != 100000 || sum.FreeKiBPerSandbox != 0 || sum.CostKiB != 100000 || sum.EstFit != 3 {
		t.Fatalf("per=%v free=%v cost=%v fit=%d", sum.HostKiBPerSandbox, sum.FreeKiBPerSandbox, sum.CostKiB, sum.EstFit)
	}
	if sum.PSSKiB.P50 != 100 || sum.CgroupKiB.P50 != 2000 {
		t.Fatalf("pss %+v cg %+v", sum.PSSKiB, sum.CgroupKiB)
	}
	steps := decode[DensityStep](t, out.Bytes(), "density_step")
	if len(steps) != 4 || steps[3].N != 4 || steps[0].Mem.Procs != 1 {
		t.Fatalf("steps %+v", steps)
	}
	if len(decode[DensitySummary](t, out.Bytes(), "density")) != 1 {
		t.Fatal("no summary line")
	}
}

func TestDensityStartFailureAndMax(t *testing.T) {
	dir := t.TempDir()
	mi := filepath.Join(dir, "meminfo")
	writeMeminfo(mi, 900000)
	h := Host{ProcRoot: dir, Meminfo: mi}
	rt := &fakeRT{failAt: 3}
	sum, err := Density(context.Background(), h, DensityConfig{Runtime: rt, Max: 10, Timeout: time.Second}, &bytes.Buffer{})
	if err != nil || sum.N != 2 || rt.stopped.Load() != 2 {
		t.Fatalf("err=%v n=%d stopped=%d", err, sum.N, rt.stopped.Load())
	}
	rt = &fakeRT{}
	sum, _ = Density(context.Background(), h, DensityConfig{Runtime: rt, Max: 3, Timeout: time.Second}, &bytes.Buffer{})
	if sum.N != 3 || sum.StopReason != "reached max 3" {
		t.Fatalf("%+v", sum)
	}
}

func TestLoad1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "loadavg")
	_ = os.WriteFile(p, []byte("3.25 2.00 1.00 1/200 999\n"), 0o644)
	if v := load1(p); v != 3.25 {
		t.Fatalf("load1 %v", v)
	}
	if load1("") != 0 || load1("/nonexistent") != 0 {
		t.Fatal("missing loadavg must read as 0")
	}
}

func TestFit(t *testing.T) {
	if perSandbox(100, 50, 0) != 0 || perSandbox(1000, 900, 10) != 10 {
		t.Fatal("perSandbox")
	}
	if fit(1000, 100, 10) != 90 {
		t.Fatal("fit")
	}
	if fit(1000, 100, 0) != 0 || fit(1000, 100, -5) != 0 || fit(100, 200, 10) != 0 {
		t.Fatal("no estimate without a positive cost and headroom")
	}
}

func TestDensityCostUsesPSSWhenAvailableBarelyMoves(t *testing.T) {
	dir := t.TempDir()
	mi := filepath.Join(dir, "meminfo")
	writeMeminfo(mi, 900000)
	proc := filepath.Join(dir, "proc", "42")
	_ = os.MkdirAll(proc, 0o755)
	_ = os.WriteFile(filepath.Join(proc, "smaps_rollup"), []byte("Rss: 300 kB\nPss: 1000 kB\n"), 0o644)
	// The fake leaves MemAvailable alone (cost 0), like file-backed snapshot memory.
	rt := &fakeRT{}
	sum, err := Density(context.Background(), Host{ProcRoot: filepath.Join(dir, "proc"), Meminfo: mi},
		DensityConfig{Runtime: rt, Max: 2, MinAvailPct: 10, Timeout: time.Second}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.CostKiB != 1000 || sum.EstFit != 800 {
		t.Fatalf("cost=%v fit=%d", sum.CostKiB, sum.EstFit)
	}
}

// Each fake sandbox uses 1000 KiB of its own memory and adds 500 KiB of page cache, so
// MemFree drops 1500 KiB. The page cache part is recorded apart, and so is reclaim.
func TestDensityFreeViewAndReclaim(t *testing.T) {
	for _, steal := range []int64{0, 7} { // pages reclaimed per start
		dir := t.TempDir()
		mi, vm := filepath.Join(dir, "meminfo"), filepath.Join(dir, "vmstat")
		vmstat := func(n int64) {
			_ = os.WriteFile(vm, fmt.Appendf(nil, "pgsteal_kswapd %d\npgsteal_direct 3\npgsteal_file 999\n", 100+n*steal), 0o644)
		}
		writeMem(mi, 900000, 800000, 4000)
		vmstat(0)
		rt := &fakeRT{onStart: func(n int) {
			writeMem(mi, 900000-int64(n)*1000, 800000-int64(n)*1500, 4000+int64(n)*500)
			vmstat(int64(n))
		}}
		sum, err := Density(context.Background(), Host{ProcRoot: dir, Meminfo: mi, Vmstat: vm},
			DensityConfig{Runtime: rt, Max: 2, Timeout: time.Second}, &bytes.Buffer{})
		if err != nil {
			t.Fatal(err)
		}
		if sum.HostKiBPerSandbox != 1000 || sum.FreeKiBPerSandbox != 1500 || sum.PageCacheKiBPerSandbox != 500 ||
			sum.PageCacheStartKiB != 4000 || sum.PageCacheEndKiB != 5000 || sum.ReclaimedPages != 2*steal {
			t.Fatalf("steal %d: %+v", steal, sum)
		}
	}
	// Without a vmstat file there is nothing to compare against, so Density refuses to start.
	dir := t.TempDir()
	mi := filepath.Join(dir, "meminfo")
	writeMeminfo(mi, 900000)
	rt := &fakeRT{}
	if _, err := Density(context.Background(), Host{ProcRoot: dir, Meminfo: mi, Vmstat: filepath.Join(dir, "none")},
		DensityConfig{Runtime: rt, Max: 2, Timeout: time.Second}, &bytes.Buffer{}); err == nil || rt.starts.Load() != 0 {
		t.Fatalf("err=%v starts=%d", err, rt.starts.Load())
	}
}

// Density drops the page cache before its first reading, so the free view counts the page
// cache that the sandboxes pull in, not what an earlier run left cached (#11).
func TestDensityDropsCachesFirst(t *testing.T) {
	dir := t.TempDir()
	mi := filepath.Join(dir, "meminfo")
	writeMem(mi, 900000, 600000, 300000) // an earlier run left 300,000 KiB of page cache
	rt := &fakeRT{onStart: func(n int) {
		writeMem(mi, 900000-int64(n)*1000, 880000-int64(n)*1500, 20000+int64(n)*500)
	}}
	var drops []int32 // the starts made before each drop
	h := Host{ProcRoot: dir, Meminfo: mi, DropCaches: func() error {
		drops = append(drops, rt.starts.Load())
		writeMem(mi, 900000, 880000, 20000)
		return nil
	}}
	sum, err := Density(context.Background(), h, DensityConfig{Runtime: rt, Max: 2, Timeout: time.Second}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(drops, []int32{0}) || sum.Free0KiB != 880000 || sum.PageCacheStartKiB != 20000 ||
		sum.FreeKiBPerSandbox != 1500 || sum.PageCacheKiBPerSandbox != 500 {
		t.Fatalf("starts before each drop %v: %+v", drops, sum)
	}
	// A failed drop ends the run before any start.
	rt = &fakeRT{}
	h.DropCaches = func() error { return errors.New("denied") }
	if _, err := Density(context.Background(), h, DensityConfig{Runtime: rt, Max: 2, Timeout: time.Second},
		&bytes.Buffer{}); err == nil || rt.starts.Load() != 0 {
		t.Fatalf("err=%v starts=%d", err, rt.starts.Load())
	}
}

// slowRT never becomes ready; Start returns when its context ends.
type slowRT struct{}

func (slowRT) Name() string { return "slow" }
func (slowRT) Start(ctx context.Context, _ string, _ sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	tm.Begin()
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRunFlagsTimeouts(t *testing.T) {
	var out bytes.Buffer
	failed, err := Run(context.Background(), Host{}, RunConfig{Runtime: slowRT{}, Workload: sandbox.Workload{Name: "w"},
		Iterations: 1, Timeout: 20 * time.Millisecond, IDPrefix: "t"}, &out)
	if err != nil || failed != (Failures{Recorded: 1}) {
		t.Fatalf("failed=%+v err=%v", failed, err)
	}
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 1 || !recs[0].Timeout || recs[0].TimeoutMS != 20 {
		t.Fatalf("%+v", recs)
	}
}

// burstRT plays one burst of 4. Slot 0 fails fast and is torn down inside Start, as OCI
// and Firecracker do. Slot 1 never gets ready and times out. Slots 2 and 3 finish only
// after slot 0's teardown, so that teardown ran during their timed starts.
type burstRT struct {
	torn     chan struct{}
	starting atomic.Int32 // Starts in flight
	stops    atomic.Int32
	early    atomic.Int32 // harness Stops while a Start was in flight
	restops  atomic.Int32 // harness Stops of a sandbox whose Start failed
}

func (b *burstRT) Name() string { return "burst" }

func (b *burstRT) Start(ctx context.Context, id string, _ sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	b.starting.Add(1)
	defer b.starting.Add(-1)
	tm.Begin()
	switch id[strings.LastIndex(id, "-")+1:] {
	case "0":
		close(b.torn) // the runtime's own teardown of its failed start
		return &burstSB{b: b, failed: true}, errors.New("create failed")
	case "1":
		<-ctx.Done()
		return &burstSB{b: b, failed: true}, ctx.Err()
	}
	<-b.torn
	tm.Mark("ready")
	return &burstSB{b: b}, nil
}

type burstSB struct {
	b      *burstRT
	failed bool
}

func (s *burstSB) Pids() []int       { return nil }
func (s *burstSB) CgroupDir() string { return "" }
func (s *burstSB) Stop(context.Context) error {
	s.b.stops.Add(1)
	if s.b.starting.Load() > 0 {
		s.b.early.Add(1)
	}
	if s.failed {
		s.b.restops.Add(1)
	}
	return nil
}

func TestRunBurstTeardownOverlap(t *testing.T) {
	rt := &burstRT{torn: make(chan struct{})}
	var out bytes.Buffer
	failed, err := Run(context.Background(), Host{}, RunConfig{Runtime: rt, Workload: sandbox.Workload{Name: "w"},
		Iterations: 1, Parallel: 4, Timeout: 200 * time.Millisecond, IDPrefix: "t"}, &out)
	if err != nil || failed != (Failures{Recorded: 2}) {
		t.Fatalf("failed=%+v err=%v", failed, err)
	}
	// The harness stops only the finished slots, and only after every Start has returned.
	if rt.stops.Load() != 2 || rt.early.Load() != 0 || rt.restops.Load() != 0 {
		t.Fatalf("stops=%d early=%d restops=%d", rt.stops.Load(), rt.early.Load(), rt.restops.Load())
	}
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 4 || recs[0].Err == "" || recs[0].Timeout || !recs[1].Timeout {
		t.Fatalf("%+v", recs)
	}
	// Slot 0's teardown overlapped slots 2 and 3. Slot 1 was torn down after they finished.
	for _, r := range recs {
		want := 0
		if r.Err == "" {
			want = 1
		}
		if r.TeardownOverlap != want {
			t.Fatalf("slot %d: teardown_overlap %d, want %d", r.Slot, r.TeardownOverlap, want)
		}
	}
}

func TestRunKeepsStopAndWarmupFailuresApart(t *testing.T) {
	// The first warmup start fails, and every Stop fails.
	rt := &fakeRT{failAt: 1, stopErr: errors.New("busy")}
	var out, logs bytes.Buffer
	failed, err := Run(context.Background(), Host{}, RunConfig{Runtime: rt, Workload: sandbox.Workload{Name: "w"},
		Iterations: 2, Warmup: 2, Timeout: time.Second, IDPrefix: "t", Log: &logs}, &out)
	if err != nil || failed != (Failures{Warmup: 1}) {
		t.Fatalf("failed=%+v err=%v", failed, err)
	}
	// A failed Stop does not fail the start: the record keeps its marks and gets stop_err.
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 2 {
		t.Fatalf("%d records", len(recs))
	}
	for _, r := range recs {
		if r.Err != "" || r.StopErr != "busy" || len(r.Marks) != 2 {
			t.Fatalf("bad record %+v", r)
		}
	}
	want := "warmup start t-0-0 failed: boom\nstop t-1-0 failed: busy\nstop t-2-0 failed: busy\nstop t-3-0 failed: busy\n"
	if logs.String() != want {
		t.Fatalf("log:\n%s\nwant:\n%s", logs.String(), want)
	}
}

// A sandbox that marks its own teardown gets kill_ms and delete_ms from its marks, so its
// untimed lookup is not in delete_ms. Other sandboxes get the whole Stop, as before.
func TestRunRecordsMarkedTeardown(t *testing.T) {
	rt := &fakeRT{timed: true}
	var out bytes.Buffer
	if _, err := Run(context.Background(), Host{}, RunConfig{Runtime: rt, Workload: sandbox.Workload{Name: "w"},
		Iterations: 2, Parallel: 2, Timeout: time.Second, IDPrefix: "t"}, &out); err != nil {
		t.Fatal(err)
	}
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 4 {
		t.Fatalf("%d records", len(recs))
	}
	for _, r := range recs {
		v, _ := rt.teardowns.Load(fmt.Sprintf("t-%d-%d", r.Iter, r.Slot))
		marks, _ := v.([]sandbox.Mark)
		if len(marks) != 2 || r.KillMS != marks[0].MS || r.DeleteMS != marks[1].MS || r.KillMS < 2 || r.StopErr != "" {
			t.Fatalf("record %+v, marks %+v", r, marks)
		}
	}
	var r Record
	stop(context.Background(), &fakeSB{f: &fakeRT{stopErr: errors.New("busy")}}, &r)
	if r.KillMS != 0 || r.StopErr != "busy" {
		t.Fatalf("unmarked stop %+v", r)
	}
}

// fakeProc writes /proc/<pid>/stat and /proc/<pid>/cgroup under root.
func fakeProc(t *testing.T, root string, pid, ppid int, cgroup string) {
	t.Helper()
	d := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "stat"), fmt.Appendf(nil, "%d (x) S %d 1 1 0 -1\n", pid, ppid), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "cgroup"), []byte("0::"+cgroup+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Only processes from the runtime are charged to a sandbox, not others born during its start.
func TestNewPidsKeepsTheRuntimesProcessesOnly(t *testing.T) {
	root := t.TempDir()
	self := os.Getpid()
	const scope = "/user.slice/user-0.slice/session-1.scope"
	// Fake pids above Linux's pid_max, so none can be this test's own.
	const shell, oldShell, helper, helperChild, child, timerJob, login, fromOldShell = 5000001, 5000002, 5000003, 5000004, 5000005, 5000006, 5000007, 5000008
	const sshd, muxShell, muxTop = 5000009, 5000010, 5000011
	fakeProc(t, root, 1, 0, "/init.scope")
	fakeProc(t, root, sshd, 1, scope)     // sshd: user@notty, the SSH connection that every limactl shell shares
	fakeProc(t, root, shell, sshd, scope) // started sbbench
	fakeProc(t, root, self, shell, scope)
	fakeProc(t, root, oldShell, 1, scope) // another shell of the same login, running before the start
	// Born during the start:
	fakeProc(t, root, helper, 1, scope) // reparented to init when its runtime command exited, like runsc's fd-parking sidecar
	fakeProc(t, root, helperChild, helper, scope)
	fakeProc(t, root, child, self, "/elsewhere") // still sbbench's child, in another cgroup
	fakeProc(t, root, timerJob, 1, "/system.slice/apt-daily.service")
	fakeProc(t, root, login, 1, "/user.slice/user-0.slice/session-2.scope") // a login over its own SSH connection
	fakeProc(t, root, fromOldShell, oldShell, scope)
	// A second limactl shell, multiplexed over sbbench's SSH connection, so in its scope.
	fakeProc(t, root, muxShell, sshd, scope)
	fakeProc(t, root, muxTop, muxShell, scope)
	attributed := map[int]bool{1: true, sshd: true, shell: true, self: true, oldShell: true}
	got := newPids(root, attributed, &fakeSB{f: &fakeRT{}}) // the fake runtime reports pid 42
	slices.Sort(got)
	if want := []int{42, helper, helperChild, child}; !slices.Equal(got, want) {
		t.Fatalf("pids %v, want %v", got, want)
	}
	// Charged pids are attributed, so a later sandbox does not get them again.
	if again := newPids(root, attributed, &fakeSB{f: &fakeRT{}}); !slices.Equal(again, []int{42}) {
		t.Fatalf("second call %v", again)
	}
}

// pagedRT starts sandboxes that serve their guest pages, as firecracker-restore-uffd does,
// each with its own cgroup directory. Stop removes the directory, as the real runtimes
// remove the cgroup, and drops the page count, so counts read after Stop would be lost.
type pagedRT struct{ cgroups string }

func (p *pagedRT) Name() string { return "paged" }

func (p *pagedRT) Start(_ context.Context, id string, _ sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	tm.Begin()
	dir := filepath.Join(p.cgroups, id)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "memory.stat"), []byte("pgfault 1200\npgmajfault 3\n"), 0o644); err != nil {
		return nil, err
	}
	tm.Mark("ready")
	return &pagedSB{dir: dir, pages: 900}, nil
}

type pagedSB struct {
	dir   string
	pages int64
}

func (s *pagedSB) Pids() []int        { return nil }
func (s *pagedSB) CgroupDir() string  { return s.dir }
func (s *pagedSB) PagesServed() int64 { return s.pages }
func (s *pagedSB) Stop(context.Context) error {
	s.pages = 0
	return os.RemoveAll(s.dir)
}

func TestRunRecordsPageFaults(t *testing.T) {
	var out bytes.Buffer
	failed, err := Run(context.Background(), Host{}, RunConfig{Runtime: &pagedRT{cgroups: t.TempDir()},
		Workload: sandbox.Workload{Name: "w"}, Iterations: 2, Parallel: 2, Timeout: time.Second, IDPrefix: "t"}, &out)
	if err != nil || failed != (Failures{}) {
		t.Fatalf("failed=%+v err=%v", failed, err)
	}
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 4 {
		t.Fatalf("%d records", len(recs))
	}
	for _, r := range recs {
		if r.PagesServed != 900 || r.PgFault != 1200 || r.PgMajFault != 3 || r.StopErr != "" {
			t.Fatalf("bad record %+v", r)
		}
	}
	if !strings.Contains(out.String(), `"pages_served":900,"pgfault":1200,"pgmajfault":3`) {
		t.Fatalf("JSONL keys: %s", out.String())
	}
	// A sandbox with no cgroup and no page server writes the same keys as before.
	out.Reset()
	if _, err := Run(context.Background(), Host{}, RunConfig{Runtime: &fakeRT{}, Workload: sandbox.Workload{Name: "w"},
		Iterations: 1, Timeout: time.Second, IDPrefix: "t"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"pages_served", "pgfault", "pgmajfault"} {
		if strings.Contains(out.String(), k) {
			t.Fatalf("%q in %s", k, out.String())
		}
	}
}
