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
	Vmstat     string // /proc/vmstat, for the reclaim check of a density run; empty skips it
	DropCaches func() error
	KSM        string       // /sys/kernel/mm/ksm, for density -ksm; empty means the host has none
	MergeAny   func() error // prctl(PR_SET_MEMORY_MERGE, 1) on this process; see ksm.go
}

// LinuxHost is the real host.
func LinuxHost() Host {
	return Host{ProcRoot: "/proc", Meminfo: "/proc/meminfo", Loadavg: "/proc/loadavg", Vmstat: "/proc/vmstat", DropCaches: func() error {
		// sync first so dirty pages are not left behind, then drop page cache, dentries and inodes.
		if err := syncFS(); err != nil {
			return err
		}
		return os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0o200)
	}, KSM: "/sys/kernel/mm/ksm", MergeAny: mergeAny}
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
	// DeleteMS is the whole teardown, in every record. For an OCI runtime it runs from
	// sending KILL to the end of a delete without --force; records from before #10 timed
	// delete --force instead, which for runc holds a fixed 100 ms sleep. For Firecracker
	// and Lima it is the whole Stop.
	DeleteMS float64 `json:"delete_ms"`
	// KillMS, for an OCI runtime, is the first part of DeleteMS: from sending KILL until
	// the init process (for runsc, the sandbox process) had exited. DeleteMS - KillMS is
	// the delete itself.
	KillMS float64 `json:"kill_ms,omitempty"`
	Load1  float64 `json:"load1"` // 1-minute load average when the iteration began
	Err    string  `json:"err,omitempty"`
	// Timeout is true when the start failed because it ran past TimeoutMS. Such a start
	// is a censored sample (slower than TimeoutMS), not a missing one.
	// Seccomp names the profile in the bundle, when sbbench -seccomp set one (cmd/sbbench adds it).
	Seccomp   string  `json:"seccomp,omitempty"`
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
	// PagesServed, PgFault and PgMajFault are read as soon as a start succeeds, before Stop
	// removes the sandbox's cgroup. PagesServed counts the guest pages the harness copied in
	// through userfaultfd (sandbox.PageServer, as in firecracker-restore-uffd).
	PagesServed int64 `json:"pages_served,omitempty"`
	// PgFault and PgMajFault are pgfault and pgmajfault of the sandbox's own cgroup
	// (procmem.CgroupFaults). For a Firecracker restore with the File backend, PgFault
	// includes KVM's faults on guest memory, and PgMajFault those that missed the page cache.
	// With Uffd, the kernel does not count those faults, since KVM's retry finds the served
	// page mapped; PagesServed counts their pages instead. PgFault is not a page count: a
	// read fault on a file can map the cached pages around it too.
	PgFault    int64 `json:"pgfault,omitempty"`
	PgMajFault int64 `json:"pgmajfault,omitempty"`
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
				if ps, ok := sb.(sandbox.PageServer); ok {
					recs[slot].PagesServed = ps.PagesServed()
				}
				if dir := sb.CgroupDir(); dir != "" {
					recs[slot].PgFault, recs[slot].PgMajFault, _ = procmem.CgroupFaults(dir)
				}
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
			wg.Go(func() { stop(context.WithoutCancel(ctx), sb, &recs[slot]) })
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

// timedStopper is a sandbox that marks its own teardown phases on tm, as the OCI driver
// does: "kill" once the init process has exited, then "delete".
type timedStopper interface {
	StopTimed(ctx context.Context, tm *sandbox.Timer) error
}

// stop tears sb down and records the teardown in r. A sandbox that marks its own phases
// keeps its untimed lookups out of DeleteMS; for the others DeleteMS is the whole Stop,
// as it is when a marked teardown fails.
func stop(ctx context.Context, sb sandbox.Sandbox, r *Record) {
	t := time.Now()
	var tm sandbox.Timer
	var err error
	if ts, ok := sb.(timedStopper); ok {
		err = ts.StopTimed(ctx, &tm)
	} else {
		err = sb.Stop(ctx)
	}
	r.DeleteMS = float64(time.Since(t).Microseconds()) / 1000
	for _, m := range tm.Marks {
		switch m.Name {
		case "kill":
			r.KillMS = m.MS
		case "delete":
			r.DeleteMS = m.MS
		}
	}
	if err != nil {
		r.StopErr = err.Error()
	}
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
	Seccomp     string `json:"seccomp,omitempty"` // see Record.Seccomp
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
	// FreeKiBPerSandbox is the drop in MemFree divided by N. Density drops the page cache
	// before its first start, so this also counts the page cache that the sandboxes pull
	// in, such as rootfs pages and the snapshot memory file. Records without
	// PageCacheStartKiB come from runs that did not drop it. Once the kernel reclaims
	// (ReclaimedPages > 0), the drop stops measuring use: reclaim turns page cache back
	// into free memory, so MemFree stays near the low watermark.
	FreeKiBPerSandbox float64 `json:"free_kib_per_sandbox"`
	// PageCacheStartKiB and PageCacheEndKiB are the file page cache, Active(file) +
	// Inactive(file), before the first start (after the drop) and after the settle. The
	// drop keeps mapped pages, such as running programs, so the start is not 0. Shared
	// memory, such as a tmpfs or runsc's memory file, is not in it.
	PageCacheStartKiB int64 `json:"page_cache_start_kib"`
	PageCacheEndKiB   int64 `json:"page_cache_end_kib"`
	// PageCacheKiBPerSandbox is the growth of the file page cache divided by N: the page
	// cache part of FreeKiBPerSandbox.
	PageCacheKiBPerSandbox float64 `json:"page_cache_kib_per_sandbox"`
	// ReclaimedPages is how many pages global reclaim freed from before the first start to
	// the final sample (pgsteal in /proc/vmstat). Above 0, FreeKiBPerSandbox and
	// PageCacheKiBPerSandbox do not measure use. Records from before the field read as 0.
	ReclaimedPages int64         `json:"reclaimed_pages"`
	PSSKiB         stats.Summary `json:"pss_kib"`
	RSSKiB         stats.Summary `json:"rss_kib"`
	CgroupKiB      stats.Summary `json:"cgroup_kib"`
	// CostKiB is the per-sandbox cost the fit estimate uses: the larger of
	// HostKiBPerSandbox and mean PSS.
	CostKiB float64 `json:"cost_kib"`
	// EstFit is how many sandboxes fit in (Avail0 - Reserve) at CostKiB each.
	EstFit int `json:"est_fit"`
	// KSM is set when the run had KSM on (DensityConfig.KSM). The views above are then
	// sampled after ksmd's scans, so they show the memory left after merging.
	KSM *KSMSummary `json:"ksm,omitempty"`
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
	KSM         bool // turn KSM on for the run, and the host's settings back after; see ksm.go
}

type held struct {
	sb   sandbox.Sandbox
	pids []int
}

// Density starts idle sandboxes one at a time until Max, the memory floor, or a failed
// start, then measures them all after Settle and stops them. It first drops the page
// cache, if h.DropCaches is set, so the free view does not depend on what earlier runs
// left cached (#11). Only the first start is cold. With cfg.KSM it turns KSM on first,
// measures after ksmd's scans too, and puts the host's KSM settings back.
func Density(ctx context.Context, h Host, cfg DensityConfig, out io.Writer) (_ DensitySummary, err error) {
	w := &writer{enc: json.NewEncoder(out)}
	if h.DropCaches != nil {
		if err := h.DropCaches(); err != nil {
			return DensitySummary{}, fmt.Errorf("drop caches: %w", err)
		}
	}
	k, err := startKSM(h, cfg.KSM)
	if err != nil {
		return DensitySummary{}, err
	}
	defer k.restore(&err)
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
	cache0, err := procmem.PageCacheKiB(h.Meminfo)
	if err != nil {
		return DensitySummary{}, err
	}
	steal0, err := pgsteal(h.Vmstat)
	if err != nil {
		return DensitySummary{}, err
	}
	sum := DensitySummary{Kind: "density", Runtime: cfg.Runtime.Name(), Workload: cfg.Workload.Name,
		MemTotalKiB: total, Avail0KiB: avail0, Free0KiB: free0, PageCacheStartKiB: cache0,
		ReserveKiB: int64(float64(total) * cfg.MinAvailPct / 100)}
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
	if sum.KSM, err = k.wait(ctx, h, hs); err != nil {
		return sum, err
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
	if sum.PageCacheEndKiB, err = procmem.PageCacheKiB(h.Meminfo); err != nil {
		return sum, err
	}
	steal, err := pgsteal(h.Vmstat)
	if err != nil {
		return sum, err
	}
	sum.ReclaimedPages = steal - steal0
	sum.PSSKiB, sum.RSSKiB, sum.CgroupKiB = stats.Summarize(pss), stats.Summarize(rss), stats.Summarize(cg)
	sum.HostKiBPerSandbox = perSandbox(sum.Avail0KiB, sum.AvailEndKiB, sum.N)
	sum.FreeKiBPerSandbox = perSandbox(sum.Free0KiB, sum.FreeEndKiB, sum.N)
	sum.PageCacheKiBPerSandbox = perSandbox(sum.PageCacheEndKiB, sum.PageCacheStartKiB, sum.N) // growth, not drop
	sum.CostKiB = max(sum.HostKiBPerSandbox, sum.PSSKiB.Mean)
	sum.EstFit = fit(sum.Avail0KiB, sum.ReserveKiB, sum.CostKiB)
	return sum, w.put(sum)
}

// pgsteal reads the global reclaim counter; an empty path reads as 0.
func pgsteal(vmstat string) (int64, error) {
	if vmstat == "" {
		return 0, nil
	}
	return procmem.PgstealPages(vmstat)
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

// newPids returns the sandbox's processes and marks them attributed: the ones the
// runtime reports, the ones in the sandbox's cgroup, and the ones born since attributed
// was filled that came from the runtime, wherever they live. A process came from the
// runtime if its parents, through other new processes, lead to sbbench, or lead to init
// while it shares sbbench's cgroup: a helper reparented to init when the runtime command
// that started it exited, such as runsc's fd-parking sidecar. A timer job or a new login
// that starts meanwhile is neither, so it is not charged (#11). Nor is a second limactl
// shell: Lima multiplexes them over one SSH connection, so it shares sbbench's session
// scope, but its parent is the sshd process of that connection, not init.
func newPids(procRoot string, attributed map[int]bool, sb sandbox.Sandbox) []int {
	now, _ := procmem.AllPids(procRoot)
	born := map[int]bool{}
	for _, p := range now {
		born[p] = !attributed[p]
	}
	self := os.Getpid()
	selfCg, _ := procmem.Cgroup(procRoot, self)
	fromRuntime := func(p int) bool {
		q := p
		for range 64 { // a bound: racing reads of exiting processes could loop
			var err error
			if q, err = procmem.PPid(procRoot, q); err != nil {
				return false
			}
			if q == self {
				return true
			}
			if !born[q] {
				// shortcut: misses helpers reparented to a subreaper ancestor, and charges a
				// daemon that a shell in sbbench's session detaches during a start; give
				// sbbench a cgroup of its own if sbbench runs under a subreaper.
				cg, err := procmem.Cgroup(procRoot, p)
				return q == 1 && err == nil && selfCg != "" && cg == selfCg
			}
		}
		return false
	}
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		seen[p], attributed[p] = true, true
		out = append(out, p)
	}
	for _, p := range sb.Pids() {
		if !seen[p] {
			add(p)
		}
	}
	for _, p := range cgroupPids(sb) {
		if !seen[p] && !attributed[p] {
			add(p)
		}
	}
	for _, p := range now {
		if !seen[p] && born[p] && fromRuntime(p) {
			add(p)
		}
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

func measure(h Host, x held) Mem {
	u, n := procmem.Sum(h.ProcRoot, x.pids)
	m := Mem{PSSKiB: u.PSSKiB, RSSKiB: u.RSSKiB, Procs: n}
	if dir := x.sb.CgroupDir(); dir != "" {
		m.CgroupKiB, _ = procmem.CgroupCurrentKiB(dir)
	}
	return m
}
