package procmem

import (
	"slices"
	"strings"
	"testing"
)

func TestParseSmapsRollup(t *testing.T) {
	u, err := Proc("testdata/proc", 42)
	if err != nil {
		t.Fatal(err)
	}
	if u.RSSKiB != 4096 || u.PSSKiB != 1500 {
		t.Fatalf("got %+v", u)
	}
	if _, err := ParseSmapsRollup(strings.NewReader("Rss: 1 kB\n")); err == nil {
		t.Fatal("want error when Pss is missing")
	}
	if _, err := ParseSmapsRollup(strings.NewReader("Rss: x kB\nPss: 1 kB\n")); err == nil {
		t.Fatal("want error on a bad number")
	}
}

func TestSumSkipsMissing(t *testing.T) {
	u, n := Sum("testdata/proc", []int{42, 43, 999})
	if n != 2 || u.RSSKiB != 4196 || u.PSSKiB != 1550 {
		t.Fatalf("got %+v n=%d", u, n)
	}
}

func TestMeminfo(t *testing.T) {
	if v, err := MemAvailableKiB("testdata/meminfo"); err != nil || v != 5538000 {
		t.Fatalf("MemAvailable %v %v", v, err)
	}
	if v, err := MemTotalKiB("testdata/meminfo"); err != nil || v != 6052000 {
		t.Fatalf("MemTotal %v %v", v, err)
	}
	if v, err := MemFreeKiB("testdata/meminfo"); err != nil || v != 100 {
		t.Fatalf("MemFree %v %v", v, err)
	}
	if _, err := meminfoField("testdata/meminfo", "Nope:"); err == nil {
		t.Fatal("want error for a missing key")
	}
}

func TestCgroup(t *testing.T) {
	if v, err := CgroupCurrentKiB("testdata/cg"); err != nil || v != 7168 {
		t.Fatalf("memory.current %v %v", v, err)
	}
	pids, err := CgroupPids("testdata/cg")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(pids)
	if !slices.Equal(pids, []int{42, 43, 44}) {
		t.Fatalf("pids %v", pids)
	}
}

func TestAllPids(t *testing.T) {
	pids, err := AllPids("testdata/proc")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(pids)
	if !slices.Equal(pids, []int{42, 43}) {
		t.Fatalf("pids %v", pids)
	}
}
