// Package report turns raw JSONL results into Markdown tables.
package report

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/stats"
)

// Data is everything read from result files.
type Data struct {
	Starts  []bench.Record
	Density []bench.DensitySummary
}

// Load reads JSONL files; lines of unknown kinds are skipped.
func Load(paths ...string) (Data, error) {
	var d Data
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return d, err
		}
		err = d.read(f)
		f.Close()
		if err != nil {
			return d, fmt.Errorf("%s: %w", p, err)
		}
	}
	return d, nil
}

func (d *Data) read(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for line := 1; sc.Scan(); line++ {
		var k struct{ Kind string }
		if err := json.Unmarshal(sc.Bytes(), &k); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		var err error
		switch k.Kind {
		case "start":
			var r bench.Record
			err = json.Unmarshal(sc.Bytes(), &r)
			d.Starts = append(d.Starts, r)
		case "density":
			var s bench.DensitySummary
			err = json.Unmarshal(sc.Bytes(), &s)
			d.Density = append(d.Density, s)
		}
		if err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
	}
	return sc.Err()
}

type key struct {
	Runtime, Workload, Cache string
	Parallel                 int
}

// densityLabel is Label plus "+ksm" for a density run that had KSM on.
func densityLabel(s bench.DensitySummary) string {
	if s.KSM != nil {
		return Label(s.Runtime, s.Seccomp) + " +ksm"
	}
	return Label(s.Runtime, s.Seccomp)
}

// ksmTable lists what ksmd merged in the density runs that had KSM on.
func ksmTable(w io.Writer, ds []bench.DensitySummary) {
	var rows []bench.DensitySummary
	for _, s := range ds {
		if s.KSM != nil {
			rows = append(rows, s)
		}
	}
	if len(rows) == 0 {
		return
	}
	fmt.Fprintln(w, "\n### KSM (density runs with -ksm)")
	fmt.Fprintln(w, "\npages sharing = further mappings of merged pages, so the memory saved; profit is net of ksmd's own bookkeeping.")
	fmt.Fprintln(w, "\n| workload | runtime | sandboxes | pages sharing (MiB) | MiB saved per sandbox | profit (MiB) | full scans in the wait | wait s |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|")
	for _, s := range rows {
		k := s.KSM
		mib := float64(k.PagesSharing) * 4096 / (1 << 20)
		per := "-"
		if s.N > 0 {
			per = fmt.Sprintf("%.1f", mib/float64(s.N))
		}
		profit := "-"
		if k.GeneralProfit != nil {
			profit = fmt.Sprintf("%.1f", float64(*k.GeneralProfit)/(1<<20))
		}
		fmt.Fprintf(w, "| %s | %s | %d | %.1f | %s | %s | %d | %.0f |\n", s.Workload, densityLabel(s), s.N, mib, per, profit, k.WaitFullScans, k.WaitMS/1000)
	}
}

// Label is the runtime name a report shows: runs with a seccomp profile get their own rows.
func Label(runtime, seccomp string) string {
	if seccomp == "" {
		return runtime
	}
	return runtime + " +seccomp " + seccomp
}

// Group is the start records of one configuration.
type Group struct {
	key
	OK int
	// TimedOut starts ran past their timeout. They count in the headline percentiles as
	// +Inf (slower than any finished start), so a timeout can never make a group look faster.
	TimedOut  int
	TimeoutMS float64 // the largest timeout seen; 0 if the records predate the field
	Failed    int     // starts that failed for any other reason; left out of the percentiles
	// StopFailed counts finished starts whose teardown then failed (stop_err). Their
	// teardown times are left out of Delete and Kill.
	StopFailed int
	// Overlapped counts finished starts that ran while the runtime tore down a failed
	// start of the same burst (teardown_overlap above 0).
	Overlapped int
	// Phases holds cumulative ms-since-zero per mark name, in first-seen order, for the
	// starts that finished.
	Order  []string
	Phases map[string][]float64
	Delete []float64 // the whole teardown, delete_ms
	Kill   []float64 // its kill part, kill_ms, where the runtime times it (OCI, from #10 on)
}

// Headline is the last phase: time to first exec or to a ready REPL.
func (g *Group) Headline() string {
	if len(g.Order) == 0 {
		if g.Workload == "exec" {
			return "exec"
		}
		return "ready"
	}
	return g.Order[len(g.Order)-1]
}

// HeadlineSamples are the finished starts' headline times plus +Inf per timed-out start.
func (g *Group) HeadlineSamples() []float64 {
	xs := append([]float64(nil), g.Phases[g.Headline()]...)
	for range g.TimedOut {
		xs = append(xs, math.Inf(1))
	}
	return xs
}

// timedOut also recognizes records written before Record.Timeout existed.
func timedOut(r bench.Record) bool {
	return r.Timeout || strings.Contains(r.Err, "context deadline exceeded")
}

// Groups collects start records by configuration, in a stable order.
func Groups(rs []bench.Record) []*Group {
	m := map[key]*Group{}
	var keys []key
	for _, r := range rs {
		k := key{Label(r.Runtime, r.Seccomp), r.Workload, r.Cache, r.Parallel}
		g := m[k]
		if g == nil {
			g = &Group{key: k, Phases: map[string][]float64{}}
			m[k] = g
			keys = append(keys, k)
		}
		if r.Err != "" {
			if timedOut(r) {
				g.TimedOut++
				g.TimeoutMS = max(g.TimeoutMS, r.TimeoutMS)
			} else {
				g.Failed++
			}
			continue
		}
		g.OK++
		if r.TeardownOverlap > 0 {
			g.Overlapped++
		}
		for _, mk := range r.Marks {
			if _, ok := g.Phases[mk.Name]; !ok {
				g.Order = append(g.Order, mk.Name)
			}
			g.Phases[mk.Name] = append(g.Phases[mk.Name], mk.MS)
		}
		if r.StopErr != "" {
			g.StopFailed++ // a failed teardown took some other path, so its time is not comparable
			continue
		}
		g.Delete = append(g.Delete, r.DeleteMS)
		if r.KillMS > 0 {
			g.Kill = append(g.Kill, r.KillMS)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Workload != b.Workload {
			return a.Workload < b.Workload
		}
		if a.Cache != b.Cache {
			return a.Cache > b.Cache // warm first
		}
		if a.Parallel != b.Parallel {
			return a.Parallel < b.Parallel
		}
		return a.Runtime < b.Runtime
	})
	var out []*Group
	for _, k := range keys {
		out = append(out, m[k]) // all-failed groups stay visible
	}
	return out
}

// censored formats a percentile that fell on a timed-out start.
func censored(limit float64) string {
	if limit > 0 {
		return "> " + ms(limit)
	}
	return "timeout"
}

func msOr(v, limit float64) string {
	if math.IsInf(v, 1) {
		return censored(limit)
	}
	return ms(v)
}

func ms(v float64) string {
	if math.IsNaN(v) {
		return "-"
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

// Markdown writes the latency, phase and density tables. Ratios compare each runtime's
// headline p50 with the baseline runtime's for the same workload, cache and parallelism.
func Markdown(w io.Writer, d Data, baseline string) {
	gs := Groups(d.Starts)
	base := map[key]float64{}
	for _, g := range gs {
		if g.Runtime == baseline && g.OK > 0 {
			k := g.key
			k.Runtime = ""
			base[k] = stats.Summarize(g.HeadlineSamples()).P50
		}
	}
	fmt.Fprintf(w, "### Time to ready (ms from zero; p50 ratio vs %s)\n\n", baseline)
	fmt.Fprintln(w, "Timed-out starts count as slower than every finished start; \"> T\" marks a percentile that fell on one.")
	fmt.Fprintln(w, "Other failed starts are left out.")
	fmt.Fprintln(w, "Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.")
	fmt.Fprintln(w, "\n| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x "+baseline+" |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, g := range gs {
		xs := g.HeadlineSamples()
		if len(xs) == 0 {
			fmt.Fprintf(w, "| %s | %s | %d | %s | - | 0 | 0 | %d | 0 | 0 | - | - | - | - | - |\n", g.Workload, g.Cache, g.Parallel, g.Runtime, g.Failed)
			continue
		}
		s := stats.Summarize(xs)
		k := g.key
		k.Runtime = ""
		ratio := "-"
		if b, ok := base[k]; ok && b > 0 && !math.IsInf(b, 1) {
			switch {
			case !math.IsInf(s.P50, 1):
				ratio = fmt.Sprintf("%.2f", s.P50/b)
			case g.TimeoutMS > 0:
				ratio = fmt.Sprintf("> %.0f", g.TimeoutMS/b)
			}
		}
		fmt.Fprintf(w, "| %s | %s | %d | %s | %s | %d | %d | %d | %d | %d | %s | %s | %s | %s | %s |\n",
			g.Workload, g.Cache, g.Parallel, g.Runtime, g.Headline(), s.N, g.TimedOut, g.Failed, g.StopFailed, g.Overlapped,
			msOr(s.P50, g.TimeoutMS), msOr(s.P95, g.TimeoutMS), msOr(s.P99, g.TimeoutMS), msOr(s.Max, g.TimeoutMS), ratio)
	}
	fmt.Fprintln(w, "\n### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)")
	fmt.Fprintln(w, "\nTeardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.")
	fmt.Fprintln(w, "\n| workload | cache | parallel | runtime | phases | teardown p50 |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|")
	for _, g := range gs {
		if g.OK == 0 {
			continue
		}
		var ps []string
		for _, name := range g.Order {
			ps = append(ps, fmt.Sprintf("%s %s", name, ms(stats.Summarize(g.Phases[name]).P50)))
		}
		teardown := p50(g.Delete)
		if len(g.Kill) > 0 {
			teardown = "kill " + p50(g.Kill) + " → delete " + teardown
		}
		fmt.Fprintf(w, "| %s | %s | %d | %s | %s | %s |\n", g.Workload, g.Cache, g.Parallel, g.Runtime,
			strings.Join(ps, " → "), teardown)
	}
	loopCost(w, d.Starts)
	if len(d.Density) == 0 {
		return
	}
	fmt.Fprintln(w, "\n### Density (idle sandboxes; KiB = 1024 bytes, shown as MiB)")
	fmt.Fprintln(w, "\nhost = drop in MemAvailable per sandbox; free = drop in MemFree; page cache = growth of the file page cache, a part of free; est. fit uses max(host, mean PSS).")
	fmt.Fprintln(w, "Each run drops the page cache before its first start, so free and page cache count the page cache that its sandboxes pull in.")
	fmt.Fprintln(w, "They read \"reclaimed\" when the kernel reclaimed memory during the run, because reclaim turns page cache back into free memory.")
	fmt.Fprintln(w, "A page cache of \"-\" marks an older run that did not drop it, so its free leaves out pages that were already cached.")
	fmt.Fprintln(w, "\n| workload | runtime | sandboxes | stop reason | host MiB/sb | free MiB/sb | page cache MiB/sb | PSS MiB p50 | RSS MiB p50 | cgroup MiB p50 | est. fit |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|---|")
	ds := append([]bench.DensitySummary(nil), d.Density...)
	sort.SliceStable(ds, func(i, j int) bool {
		if ds[i].Workload != ds[j].Workload {
			return ds[i].Workload < ds[j].Workload
		}
		return ds[i].Runtime < ds[j].Runtime
	})
	for _, s := range ds {
		reason := s.StopReason
		if len(reason) > 60 {
			reason = reason[:60] + "…"
		}
		free, cache := fmt.Sprintf("%.1f", s.FreeKiBPerSandbox/1024), fmt.Sprintf("%.1f", s.PageCacheKiBPerSandbox/1024)
		switch {
		case s.ReclaimedPages > 0:
			free, cache = "reclaimed", "reclaimed"
		case s.PageCacheStartKiB == 0 && s.PageCacheEndKiB == 0:
			cache = "-" // written before the page cache was recorded
		}
		fmt.Fprintf(w, "| %s | %s | %d | %s | %.1f | %s | %s | %.1f | %.1f | %.1f | %d |\n", s.Workload, densityLabel(s), s.N, reason,
			s.HostKiBPerSandbox/1024, free, cache, s.PSSKiB.P50/1024, s.RSSKiB.P50/1024, s.CgroupKiB.P50/1024, s.EstFit)
	}
	ksmTable(w, ds)
}

// p50 formats the median of xs, or "-" when there are none.
func p50(xs []float64) string {
	if len(xs) == 0 {
		return "-"
	}
	return ms(stats.Summarize(xs).P50)
}
