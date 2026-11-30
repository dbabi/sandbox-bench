package bench

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dbabi/sandbox-bench/internal/procmem"
	"github.com/dbabi/sandbox-bench/internal/stats"
)

// ksmd's settings during density -ksm: it scans ksmPagesToScan pages, then sleeps
// ksmSleepMS. That is 100 times the kernel default of 100 pages per 20 ms, or 500,000
// pages a second plus the scan time. One pass over 4 GiB of 4 KiB pages, about a million
// of them, then takes 2 s plus the scan time, against over 3 minutes at the default.
const (
	ksmPagesToScan = 10000
	ksmSleepMS     = 20
	// ksmPasses is how many more full scans to wait for after the settle. A page with no
	// merged twin merges on its second scan at the earliest, because the first only
	// records its checksum (mm/ksm.c, cmp_and_merge_page). The pass under way when the
	// wait starts is partial, so two whole passes take three.
	ksmPasses = 3
	ksmCap    = 120 * time.Second // the longest wait for ksmPasses
	ksmPoll   = 100 * time.Millisecond
	userHZ    = 100        // USER_HZ (include/asm-generic/param.h): the unit of utime and stime in /proc/<pid>/stat
	pfKthread = 0x00200000 // PF_KTHREAD (include/linux/sched.h) in the flags of /proc/<pid>/stat
)

// ksmKnobs are the files under /sys/kernel/mm/ksm that startKSM sets, in the order it
// sets them: the scan rate first, so ksmd starts at it.
var ksmKnobs = [...]string{"pages_to_scan", "sleep_millisecs", "run"}

// KSMSummary is what a density run with KSM on records, after the settle and ksmd's
// scans. The pages_* counters are the host's, in pages of PageSize bytes, and include
// sbbench's own pages. MergingPages and Scanned cover the sandboxes only.
type KSMSummary struct {
	PagesToScan int `json:"pages_to_scan"` // ksmd's settings during the run
	SleepMS     int `json:"sleep_millisecs"`
	// WaitFullScans is how many full scans ksmd finished in the WaitMS after the settle:
	// ksmPasses, unless the wait reached ksmCap first.
	WaitFullScans int64   `json:"wait_full_scans"`
	WaitMS        float64 `json:"wait_ms"`
	PagesShared   int64   `json:"pages_shared"`   // KSM pages in use
	PagesSharing  int64   `json:"pages_sharing"`  // further mappings of those pages: the pages saved
	PagesUnshared int64   `json:"pages_unshared"` // unique pages ksmd keeps checking
	// GeneralProfit is the bytes saved, net of ksmd's own rmap items. It is left out on a
	// kernel without /sys/kernel/mm/ksm/general_profit.
	GeneralProfit *int64 `json:"general_profit,omitempty"`
	PageSize      int    `json:"page_size"`
	// MergingPages is, per sandbox, ksm_merging_pages summed over its processes: how many
	// of its pages map a KSM page. Sandboxes with no readable file are left out of it.
	MergingPages stats.Summary `json:"merging_pages"`
	// Scanned counts the sandboxes with a process that ksmd has scanned, that is, one with
	// ksm_rmap_items above 0 in /proc/<pid>/ksm_stat. See startKSM for why it can be 0.
	Scanned int `json:"scanned"`
	// KsmdCPUMS is the CPU time ksmd used in the WallMS from turning KSM on until these
	// counters were read. It is left out if ksmd was not found.
	KsmdCPUMS float64 `json:"ksmd_cpu_ms,omitempty"`
	WallMS    float64 `json:"wall_ms"`
}

// ksmRun is KSM turned on for one density run. A nil *ksmRun means KSM is left alone.
type ksmRun struct {
	dir   string
	saved []string // the values of ksmKnobs before the run
	set   int      // how many of ksmKnobs, in order, hold our values
	ksmd  int      // ksmd's pid, or 0 if it was not found
	cpu0  float64  // ksmd's CPU ms when KSM went on
	t0    time.Time
	cap   time.Duration // the longest wait for ksmd's scans: ksmCap, shorter in tests
}

// startKSM, when on is set, saves the ksmKnobs under h.KSM, calls prctl(PR_SET_MEMORY_MERGE, 1)
// on this process (h.MergeAny) for the sandboxes it starts to inherit, and sets ksmd
// running at the rate above. restore puts the saved values back.
//
// Do the sandboxes inherit it? From the Linux v6.8 source (tag v6.8):
//   - The prctl sets MMF_VM_MERGE_ANY in mm->flags, and __ksm_enter adds the mm to
//     ksm_mm_head, the list that ksmd scans (kernel/sys.c:2735; mm/ksm.c:2867
//     ksm_enable_merge_any, :2966 __ksm_enter, :2562 scan_get_next_rmap_item).
//   - MMF_INIT_MASK holds MMF_VM_MERGE_ANY, since 3c6f33b7273a in v6.7, but not
//     MMF_VM_MERGEABLE, the bit __ksm_enter sets (include/linux/sched/coredump.h:59,92,95).
//     mm_init copies mm->flags & MMF_INIT_MASK from current->mm into every new mm
//     (kernel/fork.c:1285).
//   - fork: dup_mm runs mm_init, then dup_mmap calls ksm_fork, which calls __ksm_enter
//     when the parent is on the list (kernel/fork.c:655, include/linux/ksm.h:46). The
//     child is scanned. Go's os/exec clones with CLONE_VM|CLONE_VFORK (syscall/exec_linux.go),
//     so sbbench's own children skip this and go straight to execve.
//   - execve: bprm_mm_init takes a new mm from mm_alloc, so mm_init carries the flag over
//     (fs/exec.c:374, kernel/fork.c:1323). Nothing on v6.8's exec path calls __ksm_enter
//     (fs/exec.c:254 __bprm_mm_init). The new image keeps the flag, and ksm_add_vma marks
//     its new VMAs VM_MERGEABLE (mm/ksm.c:2828), but ksmd never scans it. A second prctl
//     in the child would not help either: ksm_enable_merge_any returns early when the
//     flag is already set (mm/ksm.c:2871).
//   - 3a9e567ca45f ("mm/ksm: fix ksm exec support for prctl", v6.10) adds ksm_execve to
//     __bprm_mm_init. The 6.8.y stable branch has it as 57977d414bf7, first in v6.8.12.
//
// runc, crun, runsc and firecracker all reach their sandbox through execve. So on v6.8
// to v6.8.11, ksmd scans no sandbox process. sbbench cannot fix that from outside:
// process_madvise refuses MADV_MERGEABLE (mm/madvise.c:1198). Only the process itself,
// after its last execve, could get scanned, with PR_SET_MEMORY_MERGE 0 and then 1, and
// the runtimes and their workloads do not do that. A distribution 6.8 kernel may or may
// not carry the backport. /proc/<pid>/smaps shows "mg" on the VMAs either way, so
// KSMSummary.Scanned counts the sandboxes ksmd really scanned.
//
// With the fix, ksmd scans every process under sbbench, but only private memory can
// merge (mm/ksm.c:716 vma_ksm_compatible refuses VM_SHARED). gVisor keeps application
// memory in its runsc-memory memfd, mapped MAP_SHARED (pkg/sentry/pgalloc), so under
// runsc only the Sentry's and the gofer's own memory can merge. Firecracker v1.18 backs
// guest memory with private anonymous memory (src/vmm/src/resources.rs), so a booted
// guest's pages can merge. A restored guest maps the snapshot file privately: its pages
// are shared page cache until the guest writes them, and can merge after.
func startKSM(h Host, on bool) (*ksmRun, error) {
	if !on {
		return nil, nil
	}
	if h.KSM == "" || h.MergeAny == nil {
		return nil, errors.New("ksm: needs Linux with /sys/kernel/mm/ksm")
	}
	k := &ksmRun{dir: h.KSM, cap: ksmCap}
	for _, name := range ksmKnobs {
		b, err := os.ReadFile(filepath.Join(k.dir, name))
		if err != nil {
			return nil, fmt.Errorf("ksm: %w", err)
		}
		k.saved = append(k.saved, strings.TrimSpace(string(b)))
	}
	if err := h.MergeAny(); err != nil {
		return nil, fmt.Errorf("ksm: prctl(PR_SET_MEMORY_MERGE, 1): %w", err)
	}
	k.ksmd, k.cpu0 = findKsmd(h.ProcRoot)
	k.t0 = time.Now()
	for i, v := range [...]string{strconv.Itoa(ksmPagesToScan), strconv.Itoa(ksmSleepMS), "1"} {
		if err := os.WriteFile(filepath.Join(k.dir, ksmKnobs[i]), []byte(v), 0o644); err != nil {
			err = fmt.Errorf("ksm: %w", err)
			k.restore(&err)
			return nil, err
		}
		k.set++
	}
	return k, nil
}

// restore writes the saved values back over the ones startKSM set, last first, and joins
// any failure into *err. A nil k has nothing to restore.
func (k *ksmRun) restore(err *error) {
	if k == nil {
		return
	}
	for ; k.set > 0; k.set-- {
		name := ksmKnobs[k.set-1]
		if werr := os.WriteFile(filepath.Join(k.dir, name), []byte(k.saved[k.set-1]), 0o644); werr != nil {
			*err = errors.Join(*err, fmt.Errorf("ksm: restore %s: %w", name, werr))
		}
	}
}

// wait waits until ksmd has finished ksmPasses more full scans, or for k.cap, then
// reads the KSM counters and each sandbox's merged pages. A nil k returns nil.
func (k *ksmRun) wait(ctx context.Context, h Host, hs []held) (*KSMSummary, error) {
	if k == nil {
		return nil, nil
	}
	scans := filepath.Join(k.dir, "full_scans")
	scans0, err := readInt(scans)
	if err != nil {
		return nil, fmt.Errorf("ksm: %w", err)
	}
	s := &KSMSummary{PagesToScan: ksmPagesToScan, SleepMS: ksmSleepMS, PageSize: os.Getpagesize()}
	t := time.Now()
	for s.WaitFullScans < ksmPasses && time.Since(t) < k.cap {
		select {
		case <-time.After(ksmPoll):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		n, err := readInt(scans)
		if err != nil {
			return nil, fmt.Errorf("ksm: %w", err)
		}
		s.WaitFullScans = n - scans0
	}
	s.WaitMS = float64(time.Since(t).Microseconds()) / 1000
	for name, dst := range map[string]*int64{"pages_shared": &s.PagesShared, "pages_sharing": &s.PagesSharing, "pages_unshared": &s.PagesUnshared} {
		if *dst, err = readInt(filepath.Join(k.dir, name)); err != nil {
			return nil, fmt.Errorf("ksm: %w", err)
		}
	}
	if v, err := readInt(filepath.Join(k.dir, "general_profit")); err == nil {
		s.GeneralProfit = &v
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("ksm: %w", err)
	}
	var merging []float64
	for _, x := range hs {
		var pages, rmap int64
		readable := false
		for _, p := range x.pids {
			dir := filepath.Join(h.ProcRoot, strconv.Itoa(p))
			// An exited process has no file, or an empty one.
			if n, err := readInt(filepath.Join(dir, "ksm_merging_pages")); err == nil {
				pages += n
				readable = true
			}
			rmap += rmapItems(filepath.Join(dir, "ksm_stat"))
		}
		if readable {
			merging = append(merging, float64(pages))
		}
		if rmap > 0 {
			s.Scanned++
		}
	}
	s.MergingPages = stats.Summarize(merging)
	if k.ksmd != 0 {
		if _, _, cpu, err := procStat(h.ProcRoot, k.ksmd); err == nil {
			s.KsmdCPUMS = cpu - k.cpu0
		}
	}
	s.WallMS = float64(time.Since(k.t0).Microseconds()) / 1000
	return s, nil
}

func readInt(path string) (int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

// rmapItems reads ksm_rmap_items from a /proc/<pid>/ksm_stat file: how many of the
// process's pages ksmd tracks. It stays 0 until ksmd scans the process, and reads as 0
// when the file is missing.
func rmapItems(path string) int64 {
	b, _ := os.ReadFile(path)
	for line := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "ksm_rmap_items "); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

// findKsmd returns the pid of the ksmd kernel thread and its CPU time in ms, or zeros if
// procRoot has none.
func findKsmd(procRoot string) (int, float64) {
	pids, _ := procmem.AllPids(procRoot)
	for _, p := range pids {
		if comm, kthread, cpu, err := procStat(procRoot, p); err == nil && kthread && comm == "ksmd" {
			return p, cpu
		}
	}
	return 0, 0
}

// procStat reads /proc/<pid>/stat: the command name, whether the task is a kernel
// thread, and its user plus system CPU time in ms.
func procStat(procRoot string, pid int) (comm string, kthread bool, cpuMS float64, err error) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", false, 0, err
	}
	s := string(b)
	// The name is in parentheses and may hold any byte, so the last ')' ends it.
	l, r := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	f := strings.Fields(s[r+1:]) // f[0] is field 3, state; utime and stime are fields 14 and 15
	if l < 0 || r < l || len(f) < 13 {
		return "", false, 0, fmt.Errorf("%s/%d/stat: unexpected format", procRoot, pid)
	}
	flags, err1 := strconv.ParseUint(f[6], 10, 64)
	utime, err2 := strconv.ParseUint(f[11], 10, 64)
	stime, err3 := strconv.ParseUint(f[12], 10, 64)
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", false, 0, fmt.Errorf("%s/%d/stat: %w", procRoot, pid, err)
	}
	return s[l+1 : r], flags&pfKthread != 0, float64(utime+stime) * 1000 / userHZ, nil
}
