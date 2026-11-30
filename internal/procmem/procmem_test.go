package procmem

import (
	"os"
	"path/filepath"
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
	if v, err := PageCacheKiB("testdata/meminfo"); err != nil || v != 500 {
		t.Fatalf("page cache %v %v", v, err)
	}
}

func TestPgsteal(t *testing.T) {
	vm := filepath.Join(t.TempDir(), "vmstat")
	for _, c := range []struct {
		vmstat string
		want   int64 // -1: an error
	}{
		// pgsteal_anon and pgsteal_file split the same pages by type, and pgscan counts pages looked at.
		{"pgscan_kswapd 99\npgsteal_kswapd 10\npgsteal_direct 5\npgsteal_khugepaged 1\npgsteal_anon 9\npgsteal_file 7\n", 16},
		{"pgsteal_kswapd 10\npgsteal_direct 5\n", 15}, // before 6.2
		{"pgsteal_kswapd 10\n", -1},
		{"pgsteal_kswapd x\npgsteal_direct 5\n", -1},
	} {
		if err := os.WriteFile(vm, []byte(c.vmstat), 0o644); err != nil {
			t.Fatal(err)
		}
		v, err := PgstealPages(vm)
		if (c.want < 0) != (err != nil) || (err == nil && v != c.want) {
			t.Errorf("%q: got %d, %v; want %d", c.vmstat, v, err, c.want)
		}
	}
}

func TestPPidAndCgroup(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "7")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(d, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", "7 (a) b) (c) S 3 7 7 0 -1 4194560\n") // a command name with spaces and parentheses
	write("cgroup", "1:name=systemd:/x\n0::/sandbox-bench/sb1\n")
	if p, err := PPid(root, 7); err != nil || p != 3 {
		t.Fatalf("ppid %d %v", p, err)
	}
	if c, err := Cgroup(root, 7); err != nil || c != "/sandbox-bench/sb1" {
		t.Fatalf("cgroup %q %v", c, err)
	}
	write("stat", "7 (sh")
	write("cgroup", "1:name=systemd:/x\n") // cgroup v1 only
	if _, err := PPid(root, 7); err == nil {
		t.Fatal("want error for a cut stat line")
	}
	if _, err := Cgroup(root, 7); err == nil {
		t.Fatal("want error without a cgroup v2 line")
	}
	if _, err := PPid(root, 8); err == nil {
		t.Fatal("want error for a missing process")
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

func TestCgroupFaults(t *testing.T) {
	if f, maj, err := CgroupFaults("testdata/cg"); err != nil || f != 4321 || maj != 12 {
		t.Fatalf("pgfault %d pgmajfault %d %v", f, maj, err)
	}
	if _, _, err := CgroupFaults("testdata/cg/sub"); err == nil {
		t.Fatal("want error without memory.stat")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "memory.stat"), []byte("anon 0\npgfault 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if f, maj, err := CgroupFaults(dir); err == nil || f != 0 || maj != 0 {
		t.Fatalf("no pgmajfault line: got %d %d %v, want an error and zeros", f, maj, err)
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
