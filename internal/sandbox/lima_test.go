package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLimactl logs its arguments to $FAKE_LOG. list prints each name in $FAKE_LIST with its
// status, which start and stop keep in $FAKE_STATE.<name>, and which is Stopped at first.
// A subcommand named in $FAKE_FAIL prints a path under $HOME, then $FAKE_PAD, and fails.
const fakeLimactl = `#!/bin/sh
echo "$@" >> "$FAKE_LOG"
case " $FAKE_FAIL " in *" $1 "*) printf '%s' "$HOME/.lima/sandbox-bench/ha.stderr.log $FAKE_PAD"; exit 1 ;; esac
case $1 in
list) for n in $FAKE_LIST; do printf '%s %s\n' "$n" "$(cat "$FAKE_STATE.$n" 2>/dev/null || echo Stopped)"; done ;;
start) echo Running > "$FAKE_STATE.$3" ;;
stop) echo Stopped > "$FAKE_STATE.$2" ;;
esac
`

const listCall = "list --format {{.Name}} {{.Status}}\n"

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
	t.Setenv("FAKE_STATE", filepath.Join(dir, "state"))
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
	if b := ran(log); b != listCall+"start --tty=false sandbox-bench\nshell sandbox-bench true\nstop sandbox-bench\n" {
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
		if b := ran(log); b != listCall {
			t.Fatalf("instance %q: limactl ran %q", inst, b)
		}
	}
}

func TestLimaStopsAfterFailedStart(t *testing.T) {
	// The redacted output is exactly the 400 bytes tail keeps. Redacting after the cut
	// would leave the end of the home path and no ~.
	t.Setenv("FAKE_PAD", strings.Repeat("x", 400-len("~/.lima/sandbox-bench/ha.stderr.log ")))
	for fail, want := range map[string]string{
		"start": listCall + "start --tty=false sandbox-bench\nstop sandbox-bench\n",
		"shell": listCall + "start --tty=false sandbox-bench\nshell sandbox-bench true\nstop sandbox-bench\n",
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

// A running VM's start returns at once, so a sample from it would be fast and wrong. A stop
// that fails after a failed shell leaves the VM running, and the next sample must refuse.
func TestLimaTimesOnlyAStoppedVM(t *testing.T) {
	l, log := fakeLima(t, "sandbox-bench", "shell stop")
	var tm Timer
	if _, err := l.Start(context.Background(), "x", Workload{Name: "exec"}, &tm); err == nil || !strings.Contains(err.Error(), "; stop: ") {
		t.Fatalf("a failed shell and stop: %v", err)
	}
	t.Setenv("FAKE_FAIL", "")
	_ = os.Truncate(log, 0)
	_, err := l.Start(context.Background(), "x", Workload{Name: "exec"}, &tm)
	if err == nil || !strings.Contains(err.Error(), `"sandbox-bench" is Running, not Stopped`) {
		t.Fatalf("a running VM: %v", err)
	}
	if b := ran(log); b != listCall {
		t.Fatalf("a running VM: limactl ran %q", b)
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
