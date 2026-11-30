package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

// fakeKSMHost makes a KSM sysfs directory with the kernel defaults and a proc root that
// holds ksmd, a kernel thread with pid 7 and 1.5 s of CPU. merges counts MergeAny calls.
func fakeKSMHost(t *testing.T) (h Host, merges *int) {
	t.Helper()
	dir := t.TempDir()
	h = Host{ProcRoot: filepath.Join(dir, "proc"), Meminfo: filepath.Join(dir, "meminfo"), KSM: filepath.Join(dir, "ksm")}
	writeFiles(t, h.KSM, map[string]string{"run": "0\n", "pages_to_scan": "100\n", "sleep_millisecs": "20\n", "full_scans": "0\n",
		"pages_shared": "40\n", "pages_sharing": "300\n", "pages_unshared": "900\n", "general_profit": "1191936\n"})
	writeKsmd(t, h.ProcRoot, 150)
	merges = new(int)
	h.MergeAny = func() error { *merges++; return nil }
	return h, merges
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeKsmd writes /proc/7/stat for ksmd: flags 0x200040 (PF_KTHREAD set) and stime ticks.
func writeKsmd(t *testing.T, proc string, stime int) {
	t.Helper()
	writeFiles(t, filepath.Join(proc, "7"), map[string]string{"stat": fmt.Sprintf("7 (ksmd) S 2 0 0 0 -1 2097216 0 0 0 0 0 %d 0 0 25 5 1 0 30 0 0\n", stime)})
}

// knobs returns pages_to_scan, sleep_millisecs and run.
func knobs(t *testing.T, h Host) string {
	t.Helper()
	var vs []string
	for _, name := range ksmKnobs {
		b, err := os.ReadFile(filepath.Join(h.KSM, name))
		if err != nil {
			t.Fatal(err)
		}
		vs = append(vs, strings.TrimSpace(string(b)))
	}
	return strings.Join(vs, " ")
}

// scanning plays ksmd until the test ends: it adds 1 to full_scans every interval, and
// calls at(n), if at is set, just before it writes scan n. Each write is a rename, so a
// reader never sees a half-written file.
func scanning(t *testing.T, path string, every time.Duration, at func(n int)) {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for n := 1; ; n++ {
			select {
			case <-stop:
				return
			case <-time.After(every):
			}
			if at != nil {
				at(n)
			}
			if os.WriteFile(path+".tmp", []byte(strconv.Itoa(n)), 0o644) == nil {
				_ = os.Rename(path+".tmp", path)
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
}

func TestKSMOnAndRestored(t *testing.T) {
	h, merges := fakeKSMHost(t)
	k, err := startKSM(h, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := knobs(t, h); got != "10000 20 1" || *merges != 1 || k.ksmd != 7 || k.cpu0 != 1500 {
		t.Fatalf("knobs %q, merges %d, ksmd %d, cpu0 %v", got, *merges, k.ksmd, k.cpu0)
	}
	var rerr error
	k.restore(&rerr)
	if got := knobs(t, h); rerr != nil || got != "100 20 0" {
		t.Fatalf("after restore: knobs %q, err %v", got, rerr)
	}
	// A second restore writes nothing.
	writeFiles(t, h.KSM, map[string]string{"run": "2"})
	k.restore(&rerr)
	if got := knobs(t, h); rerr != nil || got != "100 20 2" {
		t.Fatalf("second restore: knobs %q, err %v", got, rerr)
	}
}

func TestKSMStartFailuresLeaveHostAsItWas(t *testing.T) {
	if _, err := startKSM(Host{}, true); err == nil {
		t.Fatal("KSM started on a host without it")
	}
	h, merges := fakeKSMHost(t)
	if err := os.Remove(filepath.Join(h.KSM, "run")); err != nil {
		t.Fatal(err)
	}
	if _, err := startKSM(h, true); err == nil || *merges != 0 {
		t.Fatalf("missing run: err %v, merges %d", err, *merges)
	}

	h, _ = fakeKSMHost(t)
	h.MergeAny = func() error { return errors.New("invalid argument") }
	if _, err := startKSM(h, true); err == nil || !strings.Contains(err.Error(), "PR_SET_MEMORY_MERGE") || knobs(t, h) != "100 20 0" {
		t.Fatalf("failed prctl: err %v, knobs %q", err, knobs(t, h))
	}

	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes, so the failed write cannot be faked")
	}
	h, _ = fakeKSMHost(t)
	if err := os.Chmod(filepath.Join(h.KSM, "sleep_millisecs"), 0o444); err != nil {
		t.Fatal(err)
	}
	// pages_to_scan was already set when sleep_millisecs failed, so it is put back.
	if _, err := startKSM(h, true); err == nil || knobs(t, h) != "100 20 0" {
		t.Fatalf("failed write: err %v, knobs %q", err, knobs(t, h))
	}
}

func TestKSMWait(t *testing.T) {
	h, _ := fakeKSMHost(t)
	k, err := startKSM(h, true)
	if err != nil {
		t.Fatal(err)
	}
	// Sandbox 0 has two processes, and ksmd has scanned one. Sandbox 1's processes have
	// exited: one file is empty, the other is gone. Sandbox 2 was never scanned.
	writeFiles(t, filepath.Join(h.ProcRoot, "42"), map[string]string{"ksm_merging_pages": "10\n",
		"ksm_stat": "ksm_rmap_items 100\nksm_zero_pages 0\nksm_merging_pages 10\nksm_process_profit 36864\n"})
	writeFiles(t, filepath.Join(h.ProcRoot, "43"), map[string]string{"ksm_merging_pages": "5\n"})
	writeFiles(t, filepath.Join(h.ProcRoot, "44"), map[string]string{"ksm_merging_pages": ""})
	writeFiles(t, filepath.Join(h.ProcRoot, "45"), map[string]string{"ksm_merging_pages": "0\n", "ksm_stat": "ksm_rmap_items 0\n"})
	writeKsmd(t, h.ProcRoot, 400)
	scanning(t, filepath.Join(h.KSM, "full_scans"), time.Millisecond, nil)
	s, err := k.wait(context.Background(), h, []held{{pids: []int{42, 43}}, {pids: []int{44, 46}}, {pids: []int{45}}})
	if err != nil {
		t.Fatal(err)
	}
	if s.WaitFullScans < ksmPasses || s.PagesToScan != 10000 || s.SleepMS != 20 || s.PageSize != os.Getpagesize() {
		t.Fatalf("%+v", s)
	}
	if s.PagesShared != 40 || s.PagesSharing != 300 || s.PagesUnshared != 900 || s.GeneralProfit == nil || *s.GeneralProfit != 1191936 {
		t.Fatalf("counters %+v", s)
	}
	if s.MergingPages.N != 2 || s.MergingPages.Min != 0 || s.MergingPages.Max != 15 || s.Scanned != 1 {
		t.Fatalf("merging %+v, scanned %d", s.MergingPages, s.Scanned)
	}
	if s.KsmdCPUMS != 2500 || s.WallMS < s.WaitMS {
		t.Fatalf("ksmd cpu %v ms, wall %v ms, wait %v ms", s.KsmdCPUMS, s.WallMS, s.WaitMS)
	}
}

func TestKSMWaitCapAndCancel(t *testing.T) {
	h, _ := fakeKSMHost(t)
	if err := os.Remove(filepath.Join(h.KSM, "general_profit")); err != nil {
		t.Fatal(err)
	}
	k, err := startKSM(h, true)
	if err != nil {
		t.Fatal(err)
	}
	// full_scans never moves, so the wait ends at the cap.
	k.cap = 50 * time.Millisecond
	s, err := k.wait(context.Background(), h, nil)
	if err != nil || s.WaitFullScans != 0 || s.WaitMS < 50 || s.GeneralProfit != nil || s.MergingPages.N != 0 {
		t.Fatalf("err %v, %+v", err, s)
	}
	if b, _ := json.Marshal(s); strings.Contains(string(b), "general_profit") {
		t.Fatalf("a missing general_profit is recorded: %s", b)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	k.cap = time.Minute
	if _, err := k.wait(ctx, h, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait: %v", err)
	}
}

func TestDensityWithoutKSMLeavesItAlone(t *testing.T) {
	h, merges := fakeKSMHost(t)
	writeMeminfo(h.Meminfo, 900000)
	var out bytes.Buffer
	sum, err := Density(context.Background(), h, DensityConfig{Runtime: &fakeRT{}, Max: 2, Timeout: time.Second}, &out)
	if err != nil || sum.N != 2 || sum.KSM != nil || *merges != 0 || knobs(t, h) != "100 20 0" {
		t.Fatalf("err %v, n %d, ksm %+v, merges %d, knobs %q", err, sum.N, sum.KSM, *merges, knobs(t, h))
	}
	if strings.Contains(out.String(), `"ksm"`) {
		t.Fatalf("a run without KSM records it: %s", out.String())
	}
}

// spyRT runs at before each start of a fakeRT.
type spyRT struct {
	*fakeRT
	at func()
}

func (s spyRT) Start(ctx context.Context, id string, w sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	s.at()
	return s.fakeRT.Start(ctx, id, w, tm)
}

// TestDensityWithKSM runs on synctest's fake clock, so ksmd's scans, the wait's polls and
// the final sample happen in an exact order.
func TestDensityWithKSM(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, merges := fakeKSMHost(t)
		writeMeminfo(h.Meminfo, 900000)
		proc := filepath.Join(h.ProcRoot, "42")
		writeFiles(t, proc, map[string]string{"smaps_rollup": "Rss: 300 kB\nPss: 100 kB\n",
			"ksm_merging_pages": "7\n", "ksm_stat": "ksm_rmap_items 50\n"})
		// ksmd finishes a full scan every ksmPoll from the start of the run. The settle ends
		// half a scan after the 10th, so each of the wait's polls sees one more scan. Pss
		// falls to 60 kB just before scan 13, the third after the settle. A final sample
		// taken before the wait, or after a wait for fewer scans, still reads 100.
		scanning(t, filepath.Join(h.KSM, "full_scans"), ksmPoll, func(n int) {
			if n != 13 {
				return
			}
			if err := os.WriteFile(filepath.Join(proc, "smaps_rollup"), []byte("Rss: 300 kB\nPss: 60 kB\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
		var during []string
		rt := spyRT{fakeRT: &fakeRT{}, at: func() { during = append(during, knobs(t, h)) }}
		var out bytes.Buffer
		sum, err := Density(context.Background(), h, DensityConfig{Runtime: rt, Workload: sandbox.Workload{Name: "w"},
			Max: 2, Settle: 10*ksmPoll + ksmPoll/2, Timeout: time.Second, KSM: true}, &out)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(during, ",") != "10000 20 1,10000 20 1" || *merges != 1 || knobs(t, h) != "100 20 0" {
			t.Fatalf("knobs during the run %q, after %q; merges %d", during, knobs(t, h), *merges)
		}
		// 3, not ksmPasses, so that a change to ksmPasses fails here.
		k := sum.KSM
		if k == nil || k.WaitFullScans != 3 || k.Scanned != 2 || k.MergingPages.N != 2 || k.MergingPages.P50 != 7 || k.PagesSharing != 300 {
			t.Fatalf("ksm %+v", k)
		}
		ds := decode[DensitySummary](t, out.Bytes(), "density")
		if len(ds) != 1 || ds[0].KSM == nil || ds[0].KSM.Scanned != 2 || ds[0].PSSKiB.P50 != 60 {
			t.Fatalf("summary line %+v", ds)
		}
	})
}

func TestDensityWithKSMRestoresOnError(t *testing.T) {
	h, _ := fakeKSMHost(t)
	writeMeminfo(h.Meminfo, 900000)
	scanning(t, filepath.Join(h.KSM, "full_scans"), time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Density(ctx, h, DensityConfig{Runtime: &fakeRT{}, Max: 2, Timeout: time.Second, KSM: true}, &bytes.Buffer{})
	if !errors.Is(err, context.Canceled) || knobs(t, h) != "100 20 0" {
		t.Fatalf("canceled run: err %v, knobs %q", err, knobs(t, h))
	}
	// A restore that fails is an error of the run, and the other knobs are still put back.
	run := filepath.Join(h.KSM, "run")
	rt := spyRT{fakeRT: &fakeRT{}, at: func() { _ = os.Remove(run); _ = os.Mkdir(run, 0o755) }}
	_, err = Density(context.Background(), h, DensityConfig{Runtime: rt, Max: 1, Timeout: time.Second, KSM: true}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "restore run") {
		t.Fatalf("failed restore: err %v", err)
	}
	for name, want := range map[string]string{"pages_to_scan": "100", "sleep_millisecs": "20"} {
		if b, _ := os.ReadFile(filepath.Join(h.KSM, name)); string(b) != want {
			t.Fatalf("%s = %q after the failed restore, want %q", name, b, want)
		}
	}
}

func TestProcStat(t *testing.T) {
	proc := t.TempDir()
	// A name may hold spaces and parentheses.
	writeFiles(t, filepath.Join(proc, "9"), map[string]string{"stat": "9 (a) b) R 1 9 9 0 -1 4194560 10 0 0 0 30 12 0 0 20 0 1 0 5 0 0\n"})
	comm, kthread, cpu, err := procStat(proc, 9)
	if err != nil || comm != "a) b" || kthread || cpu != 420 {
		t.Fatalf("comm %q, kthread %v, cpu %v, err %v", comm, kthread, cpu, err)
	}
	// A user process that calls itself ksmd is not ksmd.
	writeFiles(t, filepath.Join(proc, "8"), map[string]string{"stat": "8 (ksmd) S 1 8 8 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 5 0 0\n"})
	writeFiles(t, filepath.Join(proc, "10"), map[string]string{"stat": "10 (short) S 1\n"})
	if pid, cpu := findKsmd(proc); pid != 0 || cpu != 0 {
		t.Fatalf("found ksmd at pid %d", pid)
	}
	if _, _, _, err := procStat(proc, 10); err == nil {
		t.Fatal("a short stat line parsed")
	}
	writeKsmd(t, proc, 3)
	if pid, cpu := findKsmd(proc); pid != 7 || cpu != 30 {
		t.Fatalf("ksmd: pid %d, cpu %v", pid, cpu)
	}
}
