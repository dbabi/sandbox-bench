package sandbox

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestWatcherSequentialMarkers(t *testing.T) {
	r, w := io.Pipe()
	wt := newWatcher(r)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // an upper bound, not a target
	defer cancel()
	go func() {
		_, _ = w.Write([]byte("boot noise SB_BO"))
		time.Sleep(10 * time.Millisecond)
		_, _ = w.Write([]byte("OTED\n>>> SB_OK\n"))
	}()
	if err := wt.Wait(ctx, "SB_BOOTED"); err != nil {
		t.Fatal(err)
	}
	if err := wt.Wait(ctx, "SB_OK"); err != nil {
		t.Fatal(err)
	}
	// A second SB_OK must come from new output, not the one already matched.
	go func() { _, _ = w.Write([]byte("SB_OK")); _ = w.Close() }()
	if err := wt.Wait(ctx, "SB_OK"); err != nil {
		t.Fatal(err)
	}
	if err := wt.Wait(ctx, "SB_OK"); err == nil || !strings.Contains(err.Error(), "output ended") {
		t.Fatalf("want end-of-stream error, got %v", err)
	}
}

func TestWatcherContext(t *testing.T) {
	r, _ := io.Pipe()
	wt := newWatcher(r)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := wt.Wait(ctx, "never"); err == nil {
		t.Fatal("want timeout")
	}
}

func TestTimer(t *testing.T) {
	var tm Timer
	tm.Begin()
	time.Sleep(2 * time.Millisecond)
	tm.Mark("a")
	tm.Mark("b")
	if len(tm.Marks) != 2 || tm.Marks[0].MS < 2 || tm.Marks[1].MS < tm.Marks[0].MS {
		t.Fatalf("marks %+v", tm.Marks)
	}
	tm.Begin()
	if len(tm.Marks) != 0 {
		t.Fatal("Begin must reset marks")
	}
}

func TestWorkloads(t *testing.T) {
	ws := Workloads("/py", "/node", "/getppid")
	if !ws["exec"].Exec || ws["exec"].Rootfs != "/py" || ws["node"].Rootfs != "/node" {
		t.Fatalf("%+v", ws)
	}
	// A bare os.getppid() in the loop would make the REPL print a million lines and bury the marker.
	if w := ws["syscalls"]; w.Rootfs != "/py" || !strings.Contains(w.Probe, "range(1000000): _ = os.getppid()") || !strings.HasSuffix(w.Probe, "\n") {
		t.Fatalf("syscalls workload %+v", w)
	}
	if w := ws["getppid"]; w.Rootfs != "/getppid" || strings.Join(w.Args, " ") != "/sb-getppid 10000000" || w.Probe != "go\n" || w.Marker != "SB_OK" {
		t.Fatalf("getppid workload %+v", w)
	}
	if w := ws["personality"]; w.Rootfs != "/getppid" || strings.Join(w.Args, " ") != "/sb-getppid 10000000 personality" || w.Probe != "go\n" {
		t.Fatalf("personality workload %+v", w)
	}
	for _, n := range []string{"python", "node", "syscalls", "getppid", "personality"} {
		w := ws[n]
		// The marker must not appear in the probe itself, or a terminal echo would match.
		if strings.Contains(w.Probe, w.Marker) {
			t.Fatalf("%s probe contains its marker", n)
		}
	}
}
