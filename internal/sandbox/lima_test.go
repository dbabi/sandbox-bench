package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLimactl logs its arguments to $FAKE_LOG, and list prints the names in $FAKE_LIST.
// A subcommand named in $FAKE_FAIL prints a path under $HOME, then $FAKE_PAD, and fails.
const fakeLimactl = `#!/bin/sh
echo "$@" >> "$FAKE_LOG"
case " $FAKE_FAIL " in *" $1 "*) printf '%s' "$HOME/.lima/sandbox-bench/ha.stderr.log $FAKE_PAD"; exit 1 ;; esac
case $1 in list) printf '%s\n' $FAKE_LIST ;; esac
`

// fakeLima returns a Lima that drives fakeLimactl, and the fake's log. HOME is the
// fake's directory, so its path in error text must come out as ~.
func fakeLima(t *testing.T, list, fail string) (*Lima, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "limactl")
	if err := os.WriteFile(bin, []byte(fakeLimactl), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	t.Setenv("FAKE_LOG", log)
	t.Setenv("FAKE_LIST", list)
	t.Setenv("FAKE_FAIL", fail)
	t.Setenv("HOME", dir)
	return &Lima{Label: "lima-vz", Bin: bin, Instance: "sandbox-bench"}, log
}

func ran(log string) string {
	b, _ := os.ReadFile(log)
	return string(b)
}

func TestLima(t *testing.T) {
	l, log := fakeLima(t, "other sandbox-bench", "")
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
	if b := ran(log); b != "list -q\nstart --tty=false sandbox-bench\nshell sandbox-bench true\nstop sandbox-bench\n" {
		t.Fatalf("%q", b)
	}
	if !strings.Contains(string(tail([]byte("  abc  "), 10)), "abc") {
		t.Fatal("tail")
	}
}

// limactl start of a missing instance would create a VM from the default template, and
// limactl start "" would start or create the instance named default.
func TestLimaRefusesMissingInstance(t *testing.T) {
	for _, inst := range []string{"sandbox-bench", ""} {
		l, log := fakeLima(t, "sandbox-bench-old other", "")
		l.Instance = inst
		var tm Timer
		if _, err := l.Start(context.Background(), "x", Workload{Name: "exec"}, &tm); err == nil || !strings.Contains(err.Error(), "hack/vm.sh") {
			t.Fatalf("instance %q: %v", inst, err)
		}
		if b := ran(log); b != "list -q\n" {
			t.Fatalf("instance %q: limactl ran %q", inst, b)
		}
	}
}

func TestLimaStopsAfterFailedStart(t *testing.T) {
	// The redacted output is exactly the 400 bytes tail keeps. Redacting after the cut
	// would leave the end of the home path and no ~.
	t.Setenv("FAKE_PAD", strings.Repeat("x", 400-len("~/.lima/sandbox-bench/ha.stderr.log ")))
	for fail, want := range map[string]string{
		"start": "list -q\nstart --tty=false sandbox-bench\nstop sandbox-bench\n",
		"shell": "list -q\nstart --tty=false sandbox-bench\nshell sandbox-bench true\nstop sandbox-bench\n",
	} {
		l, log := fakeLima(t, "sandbox-bench", fail)
		var tm Timer
		_, err := l.Start(context.Background(), "x", Workload{Name: "exec"}, &tm)
		if err == nil {
			t.Fatalf("%s failure not reported", fail)
		}
		if b := ran(log); b != want {
			t.Fatalf("%s failed: limactl ran %q", fail, b)
		}
		if msg := err.Error(); strings.Contains(msg, os.Getenv("HOME")) || !strings.Contains(msg, "~/.lima/sandbox-bench/ha.stderr.log") {
			t.Fatalf("%s failed: home not redacted: %s", fail, msg)
		}
	}
}

// A start that timed out has a done context, and the VM may still be booting.
func TestLimaStopAfterIgnoresCancel(t *testing.T) {
	l, log := fakeLima(t, "", "stop")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	boom := errors.New("boom")
	if err := l.stopAfter(ctx, boom); !errors.Is(err, boom) || !strings.Contains(err.Error(), "; stop: ") {
		t.Fatalf("%v", err)
	}
	if b := ran(log); b != "stop sandbox-bench\n" {
		t.Fatalf("limactl ran %q", b)
	}
}

func TestUnhome(t *testing.T) {
	const s = "see /Users/x/.lima/a.log"
	for home, want := range map[string]string{
		"/Users/x":  "see ~/.lima/a.log",
		"/Users/x/": "see ~/.lima/a.log",
		"/":         s, // would turn every slash into ~
		"":          s,
	} {
		t.Setenv("HOME", home)
		if got := unhome(s); got != want {
			t.Errorf("HOME=%q: %q", home, got)
		}
	}
}
