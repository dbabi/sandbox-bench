package main

import (
	"bytes"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer that serve can write while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// serve makes its calls only after the probe line, answers once, and then stays up, as a REPL
// does, until its stdin closes.
func TestServe(t *testing.T) {
	in, w := io.Pipe()
	var out syncBuffer
	calls := 0
	done := make(chan error, 1)
	go func() {
		done <- serve(in, &out, 5, func() {
			if out.String() != "" {
				t.Error("a call after the answer")
			}
			calls++
		})
	}()
	if _, err := io.WriteString(w, "go\n"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); out.String() == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	if got := out.String(); got != "SB_OK\n" {
		t.Fatalf("output %q", got)
	}
	select {
	case err := <-done:
		t.Fatalf("serve returned after its answer, with stdin still open: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := io.WriteString(w, "more input\n"); err != nil { // read and dropped
		t.Fatal(err)
	}
	w.Close()
	if err := <-done; err != nil || calls != 5 {
		t.Fatalf("serve returned %v after %d calls", err, calls)
	}
	if err := serve(strings.NewReader("no newline"), &out, 5, func() { t.Error("a call before the probe line") }); err == nil {
		t.Fatal("no probe line, no error")
	}
}

func TestCallFor(t *testing.T) {
	for _, name := range []string{"getppid", "personality"} {
		call, err := callFor(name)
		if name == "personality" && runtime.GOOS != "linux" {
			if err == nil {
				t.Error("personality off Linux, no error")
			}
			continue
		}
		if err != nil || call == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := callFor("getpid"); err == nil {
		t.Error("an unknown call was accepted")
	}
}
