package hack

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A run whose VM dies mid-block resumes: done blocks are skipped, the crashed block runs
// again, and its partial record moves to latency.crashed.jsonl, so no sample counts twice.
func TestBenchResume(t *testing.T) {
	b := newBench(t)
	if _, code := b.run(t, "FAKE_CRASH_AT=5"); code == 0 {
		t.Fatal("the crashed run exited 0")
	}
	b.finished(t, 3)
	p, code := b.run(t, "SANDBOX_BENCH_RESUME=1")
	if code != 0 {
		t.Fatalf("resume exit %d\nstderr:\n%s", code, &p.stderr)
	}
	b.finished(t, 0)

	// A clean quick run writes one start record per run call: 37.
	if got := lines(t, filepath.Join(b.out, "latency.jsonl")); len(got) != 37 || slices.Contains(got, `{"kind":"start","crashed":true}`) {
		t.Fatalf("latency.jsonl has %d lines (want 37, none from the crashed try):\n%s", len(got), strings.Join(got, "\n"))
	}
	if got := lines(t, filepath.Join(b.out, "latency.crashed.jsonl")); !slices.Equal(got, []string{`{"kind":"start","crashed":true}`}) {
		t.Fatalf("latency.crashed.jsonl: %q", got)
	}
	// Every call once, plus the crashed block's second try.
	if calls := lines(t, filepath.Join(b.state, "calls")); len(calls) != quickCalls+1 {
		t.Fatalf("%d sbbench calls, want %d", len(calls), quickCalls+1)
	}
	cmds := read(t, filepath.Join(b.out, "commands.txt"))
	for _, want := range []string{"), started ", "), resumed ", "moved the lines of a try that did not finish to " + b.out + "/latency.crashed.jsonl"} {
		if !strings.Contains(cmds, want) {
			t.Errorf("commands.txt has no %q:\n%s", want, cmds)
		}
	}
}

// Without resume, an appending run starts over at block 1: old markers do not skip anything.
func TestBenchAppendIgnoresMarkers(t *testing.T) {
	b := newBench(t)
	if _, code := b.run(t); code != 0 {
		t.Fatal("first run failed")
	}
	if _, code := b.run(t, "SANDBOX_BENCH_APPEND=1"); code != 0 {
		t.Fatal("appending run failed")
	}
	if calls := lines(t, filepath.Join(b.state, "calls")); len(calls) != 2*quickCalls {
		t.Fatalf("%d sbbench calls, want %d", len(calls), 2*quickCalls)
	}
}
