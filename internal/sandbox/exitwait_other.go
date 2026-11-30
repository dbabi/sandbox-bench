//go:build !linux || !(amd64 || arm64)

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// exitWatch polls where there is no pidfd: macOS, for the unit tests, and Linux on other
// architectures. It sees an exit only once the process has been reaped.
type exitWatch struct{ p *os.Process }

func watchExit(pid int) (exitWatch, error) {
	p, err := os.FindProcess(pid)
	return exitWatch{p}, err
}

func (w exitWatch) wait(limit time.Duration) error {
	for end := time.Now().Add(limit); ; time.Sleep(time.Millisecond) {
		if errors.Is(w.p.Signal(syscall.Signal(0)), os.ErrProcessDone) {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("still running after %v", limit)
		}
	}
}

func (w exitWatch) close() { _ = w.p.Release() }
