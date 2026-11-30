package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// SIGTERM and SIGHUP must cancel the context like Ctrl-C does. Before, they killed the
// process, and the deferred Stop calls never ran.
func TestStopSignalsCancel(t *testing.T) {
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		ctx, stop := signal.NotifyContext(context.Background(), stopSignals(false)...)
		if err := self.Signal(sig); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second): // an upper bound, not a target
			t.Errorf("%v did not cancel the context", sig)
		}
		stop()
	}
}

func TestStopSignalsUnderNohup(t *testing.T) {
	sigs := stopSignals(true)
	if slices.Contains(sigs, os.Signal(syscall.SIGHUP)) {
		t.Fatal("SIGHUP is caught although it was ignored")
	}
	if !slices.Contains(sigs, os.Interrupt) || !slices.Contains(sigs, os.Signal(syscall.SIGTERM)) {
		t.Fatalf("signals %v", sigs)
	}
}

func TestIDPrefix(t *testing.T) {
	if idPrefix("sandbox-bench-runc", 41) == idPrefix("sandbox-bench-runc", 42) {
		t.Fatal("two processes share an id prefix")
	}
	// The longest id: density on firecracker-restore, a 7-digit pid (the most Linux
	// allows) and sandbox 99999. Firecracker's --id and a container's hostname both
	// take at most 64 characters.
	id := idPrefix("sandbox-bench-d-firecracker-restore", 4194303) + "-99999"
	if !regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`).MatchString(id) {
		t.Fatalf("id %q is not a valid Firecracker --id", id)
	}
}

// env.json is published with the results, so it must not name the machine.
func TestEnvLeavesOutHostname(t *testing.T) {
	host, err := os.Hostname()
	if err != nil || host == "" {
		t.Skip("no hostname to look for")
	}
	uname, err := exec.LookPath("uname")
	if err != nil {
		t.Skip(err)
	}
	// Only uname is on PATH, so the test runs no runtime or VM tool.
	bin := t.TempDir()
	if err := os.Symlink(uname, filepath.Join(bin, "uname")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	var out bytes.Buffer
	if err := cmdEnv([]string{"-state", t.TempDir()}, &out); err != nil {
		t.Fatal(err)
	}
	var env map[string]string
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env["uname"] == "" {
		t.Fatal("env has no uname")
	}
	if strings.Contains(out.String(), host) {
		t.Fatal("env output contains the hostname")
	}
}

// The linker skips an -X flag whose name matches no variable, without an error. So this
// builds the binary the way the build lines do and reads the commit back from env.
func TestEnvRecordsBuildCommit(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "sbbench")
	build := exec.Command("go", "build", "-ldflags", "-X main.commit=abc1234-dirty", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	env := exec.Command(bin, "env", "-state", t.TempDir())
	env.Env = append(os.Environ(), "PATH="+t.TempDir()) // the last PATH wins: no tool to run
	out, err := env.Output()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["commit"] != "abc1234-dirty" {
		t.Fatalf("env.json commit = %q, want the -ldflags value", got["commit"])
	}
}
