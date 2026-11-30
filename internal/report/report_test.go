package report

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `{"kind":"start","runtime":"runc","workload":"python","cache":"warm","parallel":1,"iter":0,"slot":0,"marks":[{"name":"create","ms":10},{"name":"start","ms":12},{"name":"ready","ms":50}],"delete_ms":5}
{"kind":"start","runtime":"runc","workload":"python","cache":"warm","parallel":1,"iter":1,"slot":0,"marks":[{"name":"create","ms":11},{"name":"start","ms":13},{"name":"ready","ms":70}],"delete_ms":6}
{"kind":"start","runtime":"runsc","workload":"python","cache":"warm","parallel":1,"iter":0,"slot":0,"marks":[{"name":"create","ms":100},{"name":"start","ms":120},{"name":"ready","ms":200}],"delete_ms":50}
{"kind":"start","runtime":"runsc","workload":"python","cache":"warm","parallel":1,"iter":1,"slot":0,"err":"boom","marks":[]}
{"kind":"start","runtime":"crun","workload":"exec","cache":"cold","parallel":1,"iter":0,"slot":0,"err":"x","marks":[]}
{"kind":"start","runtime":"runc","workload":"exec","cache":"warm","parallel":10,"iter":0,"slot":0,"marks":[{"name":"exec","ms":100}],"delete_ms":30,"kill_ms":10}
{"kind":"start","runtime":"runc","workload":"exec","cache":"warm","parallel":10,"iter":0,"slot":1,"marks":[{"name":"exec","ms":90}],"delete_ms":900,"kill_ms":800,"stop_err":"busy"}
{"kind":"start","runtime":"runc","workload":"exec","cache":"warm","parallel":10,"iter":0,"slot":2,"marks":[{"name":"exec","ms":120}],"delete_ms":20,"kill_ms":5,"teardown_overlap":1}
{"kind":"start","runtime":"crun","workload":"exec","cache":"warm","parallel":1,"iter":0,"slot":0,"marks":[{"name":"exec","ms":5}],"delete_ms":3,"stop_err":"busy"}
{"kind":"start","runtime":"runsc","workload":"exec","cache":"warm","parallel":10,"iter":0,"slot":0,"marks":[{"name":"exec","ms":400}]}
{"kind":"start","runtime":"runsc","workload":"exec","cache":"warm","parallel":10,"iter":0,"slot":1,"err":"waiting: context deadline exceeded","timeout":true,"timeout_ms":1000,"marks":[]}
{"kind":"start","runtime":"runsc","workload":"exec","cache":"warm","parallel":10,"iter":0,"slot":2,"err":"waiting for \"SB_OK\": context deadline exceeded","marks":[]}
{"kind":"density_step","n":1}
{"kind":"density","runtime":"runc","workload":"python","n":10,"stop_reason":"reached max 10","host_kib_per_sandbox":10240,"free_kib_per_sandbox":20480,"pss_kib":{"p50":8192},"rss_kib":{"p50":20480},"cgroup_kib":{"p50":9216},"est_fit":400}
{"kind":"density","runtime":"crun","workload":"python","n":10,"stop_reason":"reached max 10","host_kib_per_sandbox":10240,"free_kib_per_sandbox":20480,"page_cache_start_kib":4096,"page_cache_end_kib":14336,"page_cache_kib_per_sandbox":1024,"reclaimed_pages":0,"pss_kib":{"p50":8192},"rss_kib":{"p50":20480},"cgroup_kib":{"p50":9216},"est_fit":400}
{"kind":"density","runtime":"runsc","workload":"python","n":10,"stop_reason":"reached max 10","host_kib_per_sandbox":10240,"free_kib_per_sandbox":2048,"page_cache_start_kib":4096,"page_cache_end_kib":1024,"page_cache_kib_per_sandbox":-307.2,"reclaimed_pages":5,"pss_kib":{"p50":8192},"rss_kib":{"p50":20480},"cgroup_kib":{"p50":9216},"est_fit":400}
`

func TestMarkdown(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.jsonl")
	if err := os.WriteFile(p, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Starts) != 12 || len(d.Density) != 3 {
		t.Fatalf("%d starts %d density", len(d.Starts), len(d.Density))
	}
	var b bytes.Buffer
	Markdown(&b, d, "runc")
	out := b.String()
	for _, want := range []string{
		"| python | warm | 1 | runc | ready | 2 | 0 | 0 | 0 | 0 | 50.0 | 70.0 | 70.0 | 70.0 | 1.00 |",
		"| python | warm | 1 | runsc | ready | 1 | 0 | 1 | 0 | 0 | 200 | 200 | 200 | 200 | 4.00 |",
		"| exec | cold | 1 | crun | - | 0 | 0 | 1 | 0 | 0 |",
		// one finished start and two timeouts (one from before the timeout field): p50 is censored
		"| exec | warm | 10 | runsc | exec | 3 | 2 | 0 | 0 | 0 | > 1000 | > 1000 | > 1000 | > 1000 | > 10 |",
		// a failed stop still counts as a finished start, but its delete time is left out
		"| exec | warm | 10 | runc | exec | 3 | 0 | 0 | 1 | 1 | 100 | 120 | 120 | 120 | 1.00 |",
		"| exec | warm | 10 | runc | exec 100 | kill 5.0 → delete 20.0 |", // the failed stop's kill time is left out too
		"| exec | warm | 1 | crun | exec 5.0 | - |",
		"create 10.0 → start 12.0 → ready 50.0 | 5.0 |", // records without kill_ms show the whole teardown
		"| python | runc | 10 | reached max 10 | 10.0 | 20.0 | - | 8.0 | 20.0 | 9.0 | 400 |",
		"| python | crun | 10 | reached max 10 | 10.0 | 20.0 | 1.0 | 8.0 | 20.0 | 9.0 | 400 |",
		"| python | runsc | 10 | reached max 10 | 10.0 | reclaimed | reclaimed | 8.0 | 20.0 | 9.0 | 400 |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load("/nonexistent"); err == nil {
		t.Fatal("want error")
	}
	p := filepath.Join(t.TempDir(), "bad.jsonl")
	_ = os.WriteFile(p, []byte("{not json\n"), 0o644)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("want line error, got %v", err)
	}
}

func TestSeccompRowsAreSeparate(t *testing.T) {
	in := `{"kind":"start","runtime":"runc","workload":"python","cache":"warm","parallel":1,"marks":[{"name":"ready","ms":100}]}
{"kind":"start","runtime":"runc","workload":"python","cache":"warm","parallel":1,"seccomp":"default","marks":[{"name":"ready","ms":110}]}
{"kind":"density","runtime":"runc","workload":"python","n":1,"seccomp":"default","stop_reason":"reached max 1"}
`
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	Markdown(&b, d, "runc")
	out := b.String()
	for _, want := range []string{"| runc | ready | 1 |", "| runc +seccomp default | ready | 1 |", "| 110 |", "1.10 |", "| python | runc +seccomp default | 1 |"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestKSMRows(t *testing.T) {
	in := `{"kind":"density","runtime":"runc","workload":"python","n":10,"stop_reason":"reached max 10"}
{"kind":"density","runtime":"runc","workload":"python","n":10,"stop_reason":"reached max 10","ksm":{"pages_to_scan":10000,"sleep_millisecs":20,"wait_full_scans":2,"wait_ms":4000,"pages_shared":100,"pages_sharing":2560,"pages_unshared":7,"general_profit":9437184}}
`
	p := filepath.Join(t.TempDir(), "k.jsonl")
	if err := os.WriteFile(p, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	Markdown(&b, d, "runc")
	out := b.String()
	for _, want := range []string{"| python | runc | 10 |", "| python | runc +ksm | 10 |", "### KSM", "| python | runc +ksm | 10 | 10.0 | 1.0 | 9.0 | 2 | 4 |"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}
