//go:build linux && (amd64 || arm64)

package sandbox

import (
	"fmt"
	"syscall"
	"time"
)

// sysPidfdOpen is pidfd_open(2), Linux 5.3 and later. It has this number on amd64 and
// arm64, and the syscall package has no name for it.
const sysPidfdOpen = 434

// exitWatch follows one process through a pidfd, so a reused pid cannot fool it.
type exitWatch struct{ fd int } // -1: the process was gone already

func watchExit(pid int) (exitWatch, error) {
	fd, _, errno := syscall.Syscall(sysPidfdOpen, uintptr(pid), 0, 0)
	switch errno {
	case 0:
		return exitWatch{int(fd)}, nil // pidfd_open sets close-on-exec
	case syscall.ESRCH:
		return exitWatch{-1}, nil
	}
	return exitWatch{}, fmt.Errorf("pidfd_open %d: %w", pid, errno)
}

// wait blocks until the process has exited, or limit has passed. A pidfd turns readable
// once the whole thread group has exited, before anyone reaps it, so no reaper delay is
// timed and a zombie counts as exited, as runc, crun and runsc count it.
func (w exitWatch) wait(limit time.Duration) error {
	if w.fd < 0 {
		return nil
	}
	ep, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		return err
	}
	defer syscall.Close(ep)
	if err := syscall.EpollCtl(ep, syscall.EPOLL_CTL_ADD, w.fd, &syscall.EpollEvent{Events: syscall.EPOLLIN}); err != nil {
		return err
	}
	ev := make([]syscall.EpollEvent, 1)
	for end := time.Now().Add(limit); ; {
		left := time.Until(end)
		if left < 0 {
			return fmt.Errorf("still running after %v", limit)
		}
		// Round up: a timeout of 0 would return at once, and a negative one never.
		n, err := syscall.EpollWait(ep, ev, int((left+time.Millisecond-1)/time.Millisecond))
		if n > 0 {
			return nil
		}
		if err != nil && err != syscall.EINTR {
			return err
		}
	}
}

func (w exitWatch) close() {
	if w.fd >= 0 {
		_ = syscall.Close(w.fd)
	}
}
