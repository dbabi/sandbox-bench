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
	return nil
}

func writeMeminfo(path string, avail int64) {
	_ = os.WriteFile(path, fmt.Appendf(nil, "MemTotal: 1000000 kB\nMemFree: 50000 kB\nMemAvailable: %d kB\n", avail), 0o644)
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
	if failed != 1 || drops != 4 || rt.maxLive.Load() != 2 || rt.live.Load() != 0 {
		t.Fatalf("failed=%d drops=%d maxLive=%d live=%d", failed, drops, rt.maxLive.Load(), rt.live.Load())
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
	if err != nil || failed != 1 {
		t.Fatalf("failed=%d err=%v", failed, err)
	}
	recs := decode[Record](t, out.Bytes(), "start")
	if len(recs) != 1 || !recs[0].Timeout || recs[0].TimeoutMS != 20 {
		t.Fatalf("%+v", recs)
	}
}
