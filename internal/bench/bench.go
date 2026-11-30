// Package bench runs the start-latency and density experiments and writes one JSON
// object per line, so raw data stays greppable and every summary can be recomputed.
package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/dbabi/sandbox-bench/internal/procmem"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
	"github.com/dbabi/sandbox-bench/internal/stats"
)

// Host abstracts the machine-level reads, so tests can run without root.
type Host struct {
	ProcRoot   string // /proc
	Meminfo    string // /proc/meminfo
	Loadavg    string // /proc/loadavg; empty skips it
	DropCaches func() error
}

// LinuxHost is the real host.
func LinuxHost() Host {
	return Host{ProcRoot: "/proc", Meminfo: "/proc/meminfo", Loadavg: "/proc/loadavg", DropCaches: func() error {
		// sync first so dirty pages are not left behind, then drop page cache, dentries and inodes.
		if err := syncFS(); err != nil {
			return err
		}
		return os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0o200)
	}}
}

// Record is one sandbox start in a latency run.
type Record struct {
	Kind     string         `json:"kind"` // "start"
	Runtime  string         `json:"runtime"`
	Workload string         `json:"workload"`
	Cache    string         `json:"cache"` // "warm" or "cold"
	Parallel int            `json:"parallel"`
	Iter     int            `json:"iter"`
	Slot     int            `json:"slot"`
	Marks    []sandbox.Mark `json:"marks"`
	DeleteMS float64        `json:"delete_ms"`
	Load1    float64        `json:"load1"` // 1-minute load average when the iteration began
	Err      string         `json:"err,omitempty"`
	// Timeout is true when the start failed because it ran past TimeoutMS. Such a start
	// is a censored sample (slower than TimeoutMS), not a missing one.
	Timeout   bool    `json:"timeout,omitempty"`
	TimeoutMS float64 `json:"timeout_ms,omitempty"`
	// StopErr is set when Stop failed after a successful start. Err stays empty, so the
	// start still counts as a success; DeleteMS is how long the failed Stop took.
	StopErr string `json:"stop_err,omitempty"`
	// TeardownOverlap, on a finished start, counts the other slots of its iteration whose
	// start failed without timing out. The runtime tears a failed start down inside Start
	// (OCI and Firecracker do), before the harness's own deletes, so that teardown may have
	// overlapped this start. A timed-out start is torn down at its deadline, after this
	// start finished, so it is not counted.
	TeardownOverlap int `json:"teardown_overlap,omitempty"`
}

// RunConfig configures a latency run.
type RunConfig struct {
	Runtime    sandbox.Runtime
	Workload   sandbox.Workload
	Iterations int
	Warmup     int // iterations run first and not recorded
	Parallel   int // sandboxes started at once per iteration
	Cold       bool
	Timeout    time.Duration // per sandbox start
	IDPrefix   string
	Log        io.Writer // failed warmup starts and every Stop error are printed here; nil means os.Stderr
}

// Failures counts the failed starts of a Run.
type Failures struct {
	Recorded int // written to the JSONL with err set
	Warmup   int // not written; each is printed to RunConfig.Log
}

type writer struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (w *writer) put(v any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.enc.Encode(v)
}

// Run starts and deletes sandboxes, writing a Record per recorded start. Warmup starts
// are not recorded, so Run prints their failures to cfg.Log; it prints every Stop error
// there too. It returns the failed starts, recorded and warmup counted apart; I/O errors
// abort the run.
func Run(ctx context.Context, h Host, cfg RunConfig, out io.Writer) (failed Failures, err error) {
	if cfg.Parallel < 1 {
		cfg.Parallel = 1
	}
	logw := cfg.Log
	if logw == nil {
		logw = os.Stderr
	}
	cache := "warm"
	if cfg.Cold {
		cache = "cold"
	}
	w := &writer{enc: json.NewEncoder(out)}
	for it := -cfg.Warmup; it < cfg.Iterations; it++ {
		if err := ctx.Err(); err != nil {
			return failed, err
		}
		if cfg.Cold {
			if err := h.DropCaches(); err != nil {
				return failed, fmt.Errorf("drop caches: %w", err)
			}
		}
		load := load1(h.Loadavg)
		recs := make([]Record, cfg.Parallel)
		ids := make([]string, cfg.Parallel)
		sbs := make([]sandbox.Sandbox, cfg.Parallel)
		var wg sync.WaitGroup
		for slot := range cfg.Parallel {
			ids[slot] = fmt.Sprintf("%s-%d-%d", cfg.IDPrefix, it+cfg.Warmup, slot)
			wg.Go(func() {
				sctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
				defer cancel()
				var tm sandbox.Timer
				sb, err := cfg.Runtime.Start(sctx, ids[slot], cfg.Workload, &tm)
				recs[slot] = Record{Kind: "start", Runtime: cfg.Runtime.Name(), Workload: cfg.Workload.Name,
					Cache: cache, Parallel: cfg.Parallel, Iter: it, Slot: slot, Marks: tm.Marks, Load1: load,
					TimeoutMS: float64(cfg.Timeout.Milliseconds())}
				if err != nil {
					// Start has already torn a failed sandbox down, so it is not stopped again.
					recs[slot].Err = err.Error()
					recs[slot].Timeout = sctx.Err() == context.DeadlineExceeded
					return
				}
				sbs[slot] = sb
			})
		}
		wg.Wait()
		// Every slot's Start has returned, so the deletes below never overlap a timed start.
		// The harness cannot hold back the runtime's own teardown of a failed start: it runs
		// inside Start, while the other slots may still be starting. TeardownOverlap records it.
		torn := 0
		for _, r := range recs {
			if r.Err != "" && !r.Timeout {
				torn++
			}
		}
		for slot, sb := range sbs {
			if sb == nil {
				continue
			}
			wg.Go(func() {
				t := time.Now()
				if err := sb.Stop(context.WithoutCancel(ctx)); err != nil {
					recs[slot].StopErr = err.Error()
				}
				recs[slot].DeleteMS = float64(time.Since(t).Microseconds()) / 1000
			})
		}
		wg.Wait()
		for slot, r := range recs {
			if r.StopErr != "" {
				fmt.Fprintf(logw, "stop %s failed: %s\n", ids[slot], r.StopErr)
			}
			if it < 0 {
				if r.Err != "" {
					failed.Warmup++
					fmt.Fprintf(logw, "warmup start %s failed: %s\n", ids[slot], r.Err)
				}
				continue
			}
			if r.Err != "" {
				failed.Recorded++
			} else {
				r.TeardownOverlap = torn
			}
			if err := w.put(r); err != nil {
				return failed, err
			}
		}
	}
	return failed, nil
}

// load1 returns the 1-minute load average, or 0 if it cannot be read.
func load1(path string) float64 {
	if path == "" {
		return 0
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var v float64
	_, _ = fmt.Sscan(string(b), &v)
	return v
}

// Mem is the memory attributed to one sandbox.
type Mem struct {
	PSSKiB    int64 `json:"pss_kib"`
	RSSKiB    int64 `json:"rss_kib"`
	CgroupKiB int64 `json:"cgroup_kib"`
	Procs     int   `json:"procs"`
}

// DensityStep is written after each sandbox in a density run becomes ready.
type DensityStep struct {
	Kind        string  `json:"kind"` // "density_step"
	Runtime     string  `json:"runtime"`
	Workload    string  `json:"workload"`
	N           int     `json:"n"`
	ReadyMS     float64 `json:"ready_ms"`
	MemAvailKiB int64   `json:"mem_available_kib"`
	Mem         Mem     `json:"mem"`
}

// DensitySummary closes a density run.
type DensitySummary struct {
	Kind        string `json:"kind"` // "density"
	Runtime     string `json:"runtime"`
	Workload    string `json:"workload"`
	N           int    `json:"n"`
	StopReason  string `json:"stop_reason"`
	MemTotalKiB int64  `json:"mem_total_kib"`
	Avail0KiB   int64  `json:"mem_available_start_kib"`
	AvailEndKiB int64  `json:"mem_available_end_kib"`
	ReserveKiB  int64  `json:"reserve_kib"`
	Free0KiB    int64  `json:"mem_free_start_kib"`
	FreeEndKiB  int64  `json:"mem_free_end_kib"`
	// HostKiBPerSandbox is the drop in MemAvailable divided by N, after the idle settle.
	// It includes kernel memory and page tables, which per-process PSS misses. It treats
	// file-backed pages as free to reclaim, so it undercounts sandboxes that share a
	// mapped file (a Firecracker snapshot's memory file); PSS covers that case.
	HostKiBPerSandbox float64 `json:"host_kib_per_sandbox"`
	// FreeKiBPerSandbox is the drop in MemFree divided by N; it also counts page cache
	// the sandboxes pulled in, such as the rootfs and the snapshot memory file.
	FreeKiBPerSandbox float64       `json:"free_kib_per_sandbox"`
	PSSKiB            stats.Summary `json:"pss_kib"`
	RSSKiB            stats.Summary `json:"rss_kib"`
	CgroupKiB         stats.Summary `json:"cgroup_kib"`
	// CostKiB is the per-sandbox cost the fit estimate uses: the larger of
	// HostKiBPerSandbox and mean PSS.
	CostKiB float64 `json:"cost_kib"`
	// EstFit is how many sandboxes fit in (Avail0 - Reserve) at CostKiB each.
	EstFit int `json:"est_fit"`
}

// DensityConfig configures a density run.
type DensityConfig struct {
	Runtime     sandbox.Runtime
	Workload    sandbox.Workload
	Max         int     // hard cap on sandboxes
	MinAvailPct float64 // stop before MemAvailable drops under this share of MemTotal
	Settle      time.Duration
	Timeout     time.Duration
	IDPrefix    string
}

type held struct {
	sb   sandbox.Sandbox
	pids []int
}

// Density starts idle sandboxes one at a time until Max, the memory floor, or a failed
// start, then measures them all after Settle and stops them.
func Density(ctx context.Context, h Host, cfg DensityConfig, out io.Writer) (DensitySummary, error) {
	w := &writer{enc: json.NewEncoder(out)}
	total, err := procmem.MemTotalKiB(h.Meminfo)
	if err != nil {
		return DensitySummary{}, err
	}
	avail0, err := procmem.MemAvailableKiB(h.Meminfo)
	if err != nil {
		return DensitySummary{}, err
	}
	free0, err := procmem.MemFreeKiB(h.Meminfo)
	if err != nil {
		return DensitySummary{}, err
	}
	sum := DensitySummary{Kind: "density", Runtime: cfg.Runtime.Name(), Workload: cfg.Workload.Name,
		MemTotalKiB: total, Avail0KiB: avail0, Free0KiB: free0, ReserveKiB: int64(float64(total) * cfg.MinAvailPct / 100)}
	var hs []held
	defer func() {
		for _, x := range hs {
			_ = x.sb.Stop(context.WithoutCancel(ctx))
		}
	}()
	attributed := map[int]bool{os.Getpid(): true}
	for len(hs) < cfg.Max {
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		avail, err := procmem.MemAvailableKiB(h.Meminfo)
		if err != nil {
			return sum, err
		}
		if avail < sum.ReserveKiB {
			sum.StopReason = fmt.Sprintf("memory floor: MemAvailable %d KiB < reserve %d KiB", avail, sum.ReserveKiB)
			break
		}
		before, err := procmem.AllPids(h.ProcRoot)
		if err != nil {
			return sum, err
		}
		for _, p := range before {
			attributed[p] = true
		}
		var tm sandbox.Timer
		sctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		sb, err := cfg.Runtime.Start(sctx, fmt.Sprintf("%s-%d", cfg.IDPrefix, len(hs)), cfg.Workload, &tm)
		cancel()
		if err != nil {
			sum.StopReason = "start failed: " + err.Error()
			break
		}
		x := held{sb: sb, pids: newPids(h.ProcRoot, attributed, sb)}
		hs = append(hs, x)
		m := measure(h, x)
		avail, _ = procmem.MemAvailableKiB(h.Meminfo)
		var ready float64
		if n := len(tm.Marks); n > 0 {
			ready = tm.Marks[n-1].MS
		}
		if err := w.put(DensityStep{Kind: "density_step", Runtime: sum.Runtime, Workload: sum.Workload,
			N: len(hs), ReadyMS: ready, MemAvailKiB: avail, Mem: m}); err != nil {
			return sum, err
		}
	}
	if sum.StopReason == "" {
		sum.StopReason = fmt.Sprintf("reached max %d", cfg.Max)
	}
	sum.N = len(hs)
	select {
	case <-time.After(cfg.Settle):
	case <-ctx.Done():
		return sum, ctx.Err()
	}
	var pss, rss, cg []float64
	for _, x := range hs {
		m := measure(h, x)
		pss, rss, cg = append(pss, float64(m.PSSKiB)), append(rss, float64(m.RSSKiB)), append(cg, float64(m.CgroupKiB))
	}
	if sum.AvailEndKiB, err = procmem.MemAvailableKiB(h.Meminfo); err != nil {
		return sum, err
	}
	if sum.FreeEndKiB, err = procmem.MemFreeKiB(h.Meminfo); err != nil {
		return sum, err
	}
	sum.PSSKiB, sum.RSSKiB, sum.CgroupKiB = stats.Summarize(pss), stats.Summarize(rss), stats.Summarize(cg)
	sum.HostKiBPerSandbox = perSandbox(sum.Avail0KiB, sum.AvailEndKiB, sum.N)
	sum.FreeKiBPerSandbox = perSandbox(sum.Free0KiB, sum.FreeEndKiB, sum.N)
	sum.CostKiB = max(sum.HostKiBPerSandbox, sum.PSSKiB.Mean)
	sum.EstFit = fit(sum.Avail0KiB, sum.ReserveKiB, sum.CostKiB)
	return sum, w.put(sum)
}

func perSandbox(start, end int64, n int) float64 {
	if n == 0 {
		return 0
	}
	return float64(start-end) / float64(n)
}

// fit returns how many sandboxes of cost KiB fit in avail0 above the reserve.
func fit(avail0, reserve int64, cost float64) int {
	if cost <= 0 || avail0 <= reserve {
		return 0
	}
	return int(float64(avail0-reserve) / cost)
}

// newPids returns the processes that appeared since attributed was filled, plus the
// ones the runtime reports, and marks them attributed. runsc's sandbox and gofer, and
// any helper a runtime leaves behind, are counted this way even outside the cgroup.
func newPids(procRoot string, attributed map[int]bool, sb sandbox.Sandbox) []int {
	now, _ := procmem.AllPids(procRoot)
	seen := map[int]bool{}
	var out []int
	for _, p := range append(append(now, sb.Pids()...), cgroupPids(sb)...) {
		if seen[p] || (attributed[p] && !inList(p, sb.Pids())) {
			continue
		}
		seen[p] = true
		attributed[p] = true
		out = append(out, p)
	}
	return out
}

func cgroupPids(sb sandbox.Sandbox) []int {
	if sb.CgroupDir() == "" {
		return nil
	}
	pids, _ := procmem.CgroupPids(sb.CgroupDir())
	return pids
}

func inList(p int, xs []int) bool {
	for _, x := range xs {
		if x == p {
			return true
		}
	}
	return false
}

func measure(h Host, x held) Mem {
	u, n := procmem.Sum(h.ProcRoot, x.pids)
	m := Mem{PSSKiB: u.PSSKiB, RSSKiB: u.RSSKiB, Procs: n}
	if dir := x.sb.CgroupDir(); dir != "" {
		m.CgroupKiB, _ = procmem.CgroupCurrentKiB(dir)
	}
	return m
}
