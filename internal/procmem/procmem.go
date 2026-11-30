// Package procmem reads per-process and per-cgroup memory from /proc and cgroup v2 files.
package procmem

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Usage is memory in KiB. PSS splits shared pages among the processes that map them,
// so summing PSS over a sandbox's processes does not double-count shared libraries.
type Usage struct {
	RSSKiB int64 `json:"rss_kib"`
	PSSKiB int64 `json:"pss_kib"`
}

// ParseSmapsRollup reads the Rss and Pss lines of /proc/<pid>/smaps_rollup.
func ParseSmapsRollup(r io.Reader) (Usage, error) {
	var u Usage
	var seen int
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		var dst *int64
		switch f[0] {
		case "Rss:":
			dst = &u.RSSKiB
		case "Pss:":
			dst = &u.PSSKiB
		default:
			continue
		}
		v, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			return Usage{}, fmt.Errorf("smaps_rollup %s: %w", f[0], err)
		}
		*dst = v
		seen++
	}
	if err := sc.Err(); err != nil {
		return Usage{}, err
	}
	if seen < 2 {
		return Usage{}, fmt.Errorf("smaps_rollup: missing Rss or Pss")
	}
	return u, nil
}

// Proc reads /proc/<pid>/smaps_rollup under procRoot (normally "/proc").
func Proc(procRoot string, pid int) (Usage, error) {
	f, err := os.Open(filepath.Join(procRoot, strconv.Itoa(pid), "smaps_rollup"))
	if err != nil {
		return Usage{}, err
	}
	defer f.Close()
	return ParseSmapsRollup(f)
}

// Sum adds the usage of pids. Processes that exit mid-read are skipped and not counted.
func Sum(procRoot string, pids []int) (Usage, int) {
	var total Usage
	n := 0
	for _, pid := range pids {
		u, err := Proc(procRoot, pid)
		if err != nil {
			continue
		}
		total.RSSKiB += u.RSSKiB
		total.PSSKiB += u.PSSKiB
		n++
	}
	return total, n
}

// MemAvailableKiB reads MemAvailable from a meminfo file.
func MemAvailableKiB(meminfo string) (int64, error) {
	return meminfoField(meminfo, "MemAvailable:")
}

// MemFreeKiB reads MemFree from a meminfo file.
func MemFreeKiB(meminfo string) (int64, error) {
	return meminfoField(meminfo, "MemFree:")
}

// MemTotalKiB reads MemTotal from a meminfo file.
func MemTotalKiB(meminfo string) (int64, error) {
	return meminfoField(meminfo, "MemTotal:")
}

func meminfoField(meminfo, key string) (int64, error) {
	b, err := os.ReadFile(meminfo)
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == key {
			return strconv.ParseInt(f[1], 10, 64)
		}
	}
	return 0, fmt.Errorf("%s: no %s line", meminfo, key)
}

// CgroupCurrentKiB reads memory.current (bytes) of a cgroup v2 directory.
func CgroupCurrentKiB(dir string) (int64, error) {
	b, err := os.ReadFile(filepath.Join(dir, "memory.current"))
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("memory.current: %w", err)
	}
	return v / 1024, nil
}

// CgroupPids lists the pids in dir and all its child cgroups.
func CgroupPids(dir string) ([]int, error) {
	var pids []int
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "cgroup.procs" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for f := range strings.FieldsSeq(string(b)) {
			pid, err := strconv.Atoi(f)
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			pids = append(pids, pid)
		}
		return nil
	})
	return pids, err
}

// AllPids lists the numeric entries of procRoot.
func AllPids(procRoot string) ([]int, error) {
	ents, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}
