package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLima(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "limactl")
	log := filepath.Join(dir, "log")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := &Lima{Label: "lima-vz", Bin: bin, Instance: "sandbox-bench"}
	var tm Timer
	if _, err := l.Start(context.Background(), "x", Workload{Name: "python"}, &tm); err == nil {
		t.Fatal("python workload accepted")
	}
	sb, err := l.Start(context.Background(), "x", Workload{Name: "exec"}, &tm)
	if err != nil {
		t.Fatal(err)
	}
	if len(tm.Marks) != 2 || tm.Marks[1].Name != "exec" {
		t.Fatalf("%+v", tm.Marks)
	}
	if err := sb.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	if string(b) != "start --tty=false sandbox-bench\nshell sandbox-bench true\nstop sandbox-bench\n" {
		t.Fatalf("%q", b)
	}
	if !strings.Contains(string(tail([]byte("  abc  "), 10)), "abc") {
		t.Fatal("tail")
	}
}
