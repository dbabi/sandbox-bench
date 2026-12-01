package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

// -seccomp must fail before any start unless the host kernel would filter with the profile.
func TestCheckSeccompRefuses(t *testing.T) {
	for rt, want := range map[string]string{
		"runsc":               "inside gVisor's Sentry",
		"runsc-kvm":           "inside gVisor's Sentry",
		"firecracker":         "firecracker boots a VM",
		"firecracker-restore": "firecracker-restore boots a VM",
		"lima":                "lima boots a VM",
		"kata":                `not "kata"`,
	} {
		if err := checkSeccomp(rt, "default"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", rt, err, want)
		}
	}
	for _, rt := range []string{"runc", "crun"} {
		if err := checkSeccomp(rt, "unconfined"); err == nil || !strings.Contains(err.Error(), "unknown seccomp profile") {
			t.Errorf("%s: got %v, want an unknown profile error", rt, err)
		}
	}
}

// setup refuses -seccomp before newRuntime makes directories or cgroups.
func TestSetupChecksSeccompFirst(t *testing.T) {
	c := common{runtime: "runsc", workload: "python", seccomp: "default", state: t.TempDir(), run: t.TempDir()}
	if _, _, _, err := c.setup(); err == nil || !strings.Contains(err.Error(), "inside gVisor's Sentry") {
		t.Fatalf("got %v, want the runsc error", err)
	}
	if left, _ := os.ReadDir(c.run); len(left) != 0 {
		t.Fatalf("setup made %v before refusing", left)
	}
}

// setup must give the workload the profile and tag every record with it, so the records
// always say what the bundles got.
func TestSetupSeccomp(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Docker's profile is resolved against the running Linux kernel")
	}
	newRuntimeFor = func(*common) (sandbox.Runtime, error) { return instantRT{}, nil } // no root, cgroups or runc
	t.Cleanup(func() { newRuntimeFor = newRuntime })
	c := common{runtime: "runc", workload: "python", seccomp: "default", state: t.TempDir(), run: t.TempDir(),
		out: filepath.Join(t.TempDir(), "r.jsonl")}
	_, w, out, err := c.setup()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if w.Seccomp != "default" {
		t.Errorf("workload Seccomp %q, want default", w.Seccomp)
	}
	if err := json.NewEncoder(out).Encode(bench.Record{Kind: "start"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(c.out); err != nil || !bytes.Contains(b, []byte(`"seccomp":"default"`)) {
		t.Fatalf(`want a record with "seccomp":"default" in -out (%v), got %s`, err, b)
	}
}

type instantRT struct{}

func (instantRT) Name() string { return "fake" }
func (instantRT) Start(_ context.Context, _ string, _ sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	tm.Begin()
	tm.Mark("ready")
	return instantSB{}, nil
}

type instantSB struct{}

func (instantSB) Pids() []int                { return nil }
func (instantSB) CgroupDir() string          { return "" }
func (instantSB) Stop(context.Context) error { return nil }

type buffer struct{ bytes.Buffer }

func (*buffer) Close() error { return nil }

// Every record bench writes through tagSeccomp gets the field, and still decodes as before.
func TestTagSeccomp(t *testing.T) {
	var b buffer
	out := tagSeccomp(&b, "default")
	failed, err := bench.Run(context.Background(), bench.Host{}, bench.RunConfig{Runtime: instantRT{},
		Workload: sandbox.Workload{Name: "python"}, Iterations: 3, Parallel: 2, Timeout: time.Minute, IDPrefix: "t"}, out)
	if err != nil || failed.Recorded != 0 {
		t.Fatalf("run: %v, %d failed", err, failed.Recorded)
	}
	if err := json.NewEncoder(out).Encode(bench.DensitySummary{Kind: "density", Runtime: "fake"}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for sc := bufio.NewScanner(&b); sc.Scan(); n++ {
		var r bench.Record // Seccomp is a Record field, so the tag decodes into it
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("line %d: %v: %s", n+1, err, sc.Bytes())
		}
		if r.Seccomp != "default" || r.Runtime != "fake" || (r.Kind != "start" && r.Kind != "density") {
			t.Fatalf("line %d lost a field: %s", n+1, sc.Bytes())
		}
	}
	if n != 3*2+1 {
		t.Fatalf("%d lines, want 7", n)
	}
	if _, err := out.Write([]byte("{}\n")); err == nil {
		t.Fatal("an empty object would become invalid JSON, but was accepted")
	}
	if _, err := out.Write([]byte(`{"kind":"start",`)); err == nil {
		t.Fatal("half a record was accepted")
	}
}

// filter writes one record, with "seccomp" once when -seccomp is set and not at all when it is
// not. A fake runtime and readFilters stand in for runc and ptrace.
func TestFilterRecord(t *testing.T) {
	newRuntimeFor = func(*common) (sandbox.Runtime, error) { return pidRT{}, nil }
	readFilters = func(pid int) ([][]sockFilter, error) {
		if pid != 42 {
			t.Errorf("read the filters of pid %d, not the init's", pid)
		}
		return [][]sockFilter{testFilter, {{bpfRET | bpfK, 0, 0, 0x7fff0000}}}, nil
	}
	readStatus = func(pid int) (map[string]string, error) {
		if pid != 42 {
			t.Errorf("read the status of pid %d, not the init's", pid)
		}
		return map[string]string{"Speculation_Store_Bypass": "thread force mitigated"}, nil
	}
	t.Cleanup(func() { newRuntimeFor, readFilters, readStatus = newRuntime, filterPrograms, procStatus })
	cases := map[string][]string{"no profile": nil}
	if runtime.GOOS == "linux" { // Docker's profile is resolved against the running Linux kernel
		cases["default profile"] = []string{"-seccomp", "default"}
	}
	for name, extra := range cases {
		out, dump := filepath.Join(t.TempDir(), "f.jsonl"), filepath.Join(t.TempDir(), "filters.txt")
		args := append([]string{"-runtime", "crun", "-state", t.TempDir(), "-rundir", t.TempDir(), "-out", out, "-dump", dump}, extra...)
		if err := cmdFilter(context.Background(), args); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		if extra != nil {
			want = 1
		}
		if n := bytes.Count(b, []byte(`"seccomp":`)); n != want || !bytes.Contains(b, []byte(`"filters":[10,1],"instructions":11`)) ||
			!bytes.Contains(b, []byte(`"status":{"Speculation_Store_Bypass":"thread force mitigated"}`)) {
			t.Errorf("%s: %d seccomp keys, want %d: %s", name, n, want, b)
		}
		// testFilter checks for aarch64, so the paths are known on linux/arm64 only.
		if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" &&
			!bytes.Contains(b, []byte(`"calls":{"getppid":{"action":"allow","steps":6},"personality":{"action":"allow","steps":9}}`)) {
			t.Errorf("%s: paths: %s", name, b)
		}
		d, err := os.ReadFile(dump)
		if err != nil || bytes.Count(d, []byte("\n")) != 11 || !bytes.HasPrefix(d, []byte("filter 0 pc 0: code 0x0020 jt 0 jf 0 k 0x00000004\n")) {
			t.Errorf("%s: dump %v:\n%s", name, err, d)
		}
	}
	if err := cmdFilter(context.Background(), []string{"-runtime", "runsc"}); err == nil {
		t.Error("filter took runsc, whose filters are its own and not the profile")
	}
}

type pidRT struct{ instantRT }

func (pidRT) Start(ctx context.Context, id string, w sandbox.Workload, tm *sandbox.Timer) (sandbox.Sandbox, error) {
	_, err := instantRT{}.Start(ctx, id, w, tm)
	return pidSB{}, err
}

type pidSB struct{ instantSB }

func (pidSB) Pids() []int { return []int{57, 42, 99} }

// procStatus keeps only the seccomp and speculation lines of a process's status.
func TestProcStatus(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	m, err := procStatus(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"Seccomp", "Seccomp_filters", "NoNewPrivs", "Speculation_Store_Bypass"} {
		if m[k] == "" {
			t.Errorf("no %s in %v", k, m)
		}
	}
	if m["Name"] != "" {
		t.Fatalf("kept Name: %v", m)
	}
	for k := range m {
		if k != "Seccomp" && k != "Seccomp_filters" && k != "NoNewPrivs" && !strings.HasPrefix(k, "Speculation") {
			t.Errorf("kept %q", k)
		}
	}
}
