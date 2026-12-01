package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

func loopRecord(workload, runtime, seccomp string, start, ready float64) bench.Record {
	return bench.Record{Kind: "start", Workload: workload, Runtime: runtime, Seccomp: seccomp, Cache: "warm", Parallel: 1,
		Marks: []sandbox.Mark{{Name: "create", MS: start / 2}, {Name: "start", MS: start}, {Name: "ready", MS: ready}}}
}

// The loop table takes the p50 of ready − start, so a slower create and start under the
// profile stays out of the cost per call, and it leaves out failed and timed-out starts.
func TestLoopCost(t *testing.T) {
	rs := []bench.Record{
		loopRecord("personality", "crun", "", 10, 1410), loopRecord("personality", "crun", "", 10, 1430), loopRecord("personality", "crun", "", 10, 1500),
		// 50 ms more before the loop, and 711 ms more in it: 71.1 ns per call
		loopRecord("personality", "crun", "default", 60, 2121), loopRecord("personality", "crun", "default", 60, 2191), loopRecord("personality", "crun", "default", 60, 2300),
		loopRecord("python", "crun", "", 10, 100),
	}
	failed := loopRecord("personality", "crun", "default", 60, 99999)
	failed.Err = "boom"
	timedOut := loopRecord("personality", "crun", "default", 60, 99999)
	timedOut.Timeout = true
	var b bytes.Buffer
	loopCost(&b, append(rs, failed, timedOut))
	out := b.String()
	for _, want := range []string{
		"| personality | crun | 3 | 1420.0 | - |",
		"| personality | crun +seccomp default | 3 | 2131.0 | 71.1 |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "python") {
		t.Errorf("a workload with no loop is in the table:\n%s", out)
	}
	b.Reset()
	loopCost(&b, rs[6:])
	if b.Len() != 0 {
		t.Errorf("a table for records with no loop workload:\n%s", b.String())
	}
}
