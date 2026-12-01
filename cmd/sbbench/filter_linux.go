package main

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
)

// ptraceSeccompGetFilter is PTRACE_SECCOMP_GET_FILTER from include/uapi/linux/ptrace.h.
const ptraceSeccompGetFilter = 0x420c

// filterSizes stops pid with PTRACE_ATTACH, reads the instruction count of each seccomp filter
// it runs under, and detaches. It needs CAP_SYS_ADMIN. Index 0 is the oldest filter, the first
// installed: get_nth_filter in kernel/seccomp.c walks back from the newest. ptrace(2) says the
// opposite, but the kernel's selftest get_metadata agrees with the code. The kernel answers
// EINVAL at index 0 when there is no filter, and ENOENT past the last one.
func filterSizes(pid int) (sizes []int, err error) {
	runtime.LockOSThread() // every ptrace request must come from the thread that attached
	defer runtime.UnlockOSThread()
	if err := syscall.PtraceAttach(pid); err != nil {
		return nil, fmt.Errorf("ptrace attach %d: %w", pid, err)
	}
	defer func() { err = errors.Join(err, syscall.PtraceDetach(pid)) }()
	var ws syscall.WaitStatus
	if _, err := syscall.Wait4(pid, &ws, syscall.WALL, nil); err != nil {
		return nil, fmt.Errorf("wait for %d to stop: %w", pid, err)
	}
	sizes = []int{} // so a sandbox with no filter records [], not null
	for i := 0; ; i++ {
		n, _, errno := syscall.Syscall6(syscall.SYS_PTRACE, ptraceSeccompGetFilter, uintptr(pid), uintptr(i), 0, 0, 0)
		switch {
		case errno == syscall.EINVAL && i == 0, errno == syscall.ENOENT:
			return sizes, nil
		case errno != 0:
			return sizes, fmt.Errorf("PTRACE_SECCOMP_GET_FILTER %d of pid %d: %w", i, pid, errno)
		}
		sizes = append(sizes, int(n))
	}
}
