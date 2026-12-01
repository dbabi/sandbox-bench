package report

import (
	"fmt"
	"io"
	"sort"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
	"github.com/dbabi/sandbox-bench/internal/stats"
)

// loopCost writes the p50 of ready − start for the syscall-loop workloads, getppid and
// personality, by runtime and seccomp profile. With a profile it also writes the difference
// from the same runtime without one, per call. ready − start leaves out the profile's one-time
// cost in create and start (DECISIONS 32). Warm, one-at-a-time, finished starts only.
func loopCost(w io.Writer, rs []bench.Record) {
	type key struct{ workload, runtime, seccomp string }
	loops := map[key][]float64{}
	for _, r := range rs {
		if (r.Workload != "getppid" && r.Workload != "personality") || r.Err != "" || r.Timeout || r.Cache != "warm" || r.Parallel != 1 {
			continue
		}
		var start, ready float64
		var hasStart, hasReady bool
		for _, m := range r.Marks {
			switch m.Name {
			case "start":
				start, hasStart = m.MS, true
			case "ready":
				ready, hasReady = m.MS, true
			}
		}
		if hasStart && hasReady {
			k := key{r.Workload, r.Runtime, r.Seccomp}
			loops[k] = append(loops[k], ready-start)
		}
	}
	if len(loops) == 0 {
		return
	}
	keys := make([]key, 0, len(loops))
	for k := range loops {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.workload != b.workload {
			return a.workload < b.workload
		}
		if a.runtime != b.runtime {
			return a.runtime < b.runtime
		}
		return a.seccomp < b.seccomp
	})
	fmt.Fprintf(w, "\n### Syscall loops (p50 ms of ready − start, %d calls per start)\n\n", sandbox.GetppidLoop)
	fmt.Fprintln(w, "ns/call is the p50 difference from the same runtime and workload with no profile, divided by the calls.")
	fmt.Fprintln(w, "\n| workload | runtime | n | ready − start p50 | ns/call over no profile |")
	fmt.Fprintln(w, "|---|---|---|---|---|")
	for _, k := range keys {
		p := stats.Summarize(loops[k]).P50
		cost := "-"
		if base, ok := loops[key{k.workload, k.runtime, ""}]; ok && k.seccomp != "" {
			cost = fmt.Sprintf("%.1f", (p-stats.Summarize(base).P50)*1e6/sandbox.GetppidLoop)
		}
		fmt.Fprintf(w, "| %s | %s | %d | %.1f | %s |\n", k.workload, Label(k.runtime, k.seccomp), len(loops[k]), p, cost)
	}
}
