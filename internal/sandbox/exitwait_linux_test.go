//go:build linux && (amd64 || arm64)

package sandbox

import (
	"os/exec"
	"testing"
	"time"
)

// The pidfd sees the exit before anyone reaps the process, so a slow reaper is not timed.
func TestExitWatchSeesUnreapedExit(t *testing.T) {
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Wait() }() // the reap comes only after the wait below
	w, err := watchExit(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	if err := c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := w.wait(30 * time.Second); err != nil { // an upper bound, not a target
		t.Fatal(err)
	}
}
