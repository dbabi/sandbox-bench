package main

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// ptraceSeccompGetFilter is PTRACE_SECCOMP_GET_FILTER from include/uapi/linux/ptrace.h.
const ptraceSeccompGetFilter = 0x420c

// filterPrograms stops pid with PTRACE_ATTACH, reads each seccomp filter it runs under, and
// detaches. It needs CAP_SYS_ADMIN. Index 0 is the oldest filter, the first
// installed: get_nth_filter in kernel/seccomp.c walks back from the newest. ptrace(2) says the
// opposite, but the kernel's selftest get_metadata agrees with the code. The kernel answers
// EINVAL at index 0 when there is no filter, and ENOENT past the last one.
func filterPrograms(pid int) (progs [][]sockFilter, err error) {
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
	progs = [][]sockFilter{} // so a sandbox with no filter records [], not null
	for i := 0; ; i++ {
		// With no buffer the kernel returns the length; with one, it copies the program.
		n, _, errno := syscall.Syscall6(syscall.SYS_PTRACE, ptraceSeccompGetFilter, uintptr(pid), uintptr(i), 0, 0, 0)
		switch {
		case errno == syscall.EINVAL && i == 0, errno == syscall.ENOENT:
			return progs, nil
		case errno != 0:
			return progs, fmt.Errorf("PTRACE_SECCOMP_GET_FILTER %d of pid %d: %w", i, pid, errno)
		}
		prog := make([]sockFilter, n)
		if n > 0 {
			got, _, errno := syscall.Syscall6(syscall.SYS_PTRACE, ptraceSeccompGetFilter, uintptr(pid), uintptr(i), uintptr(unsafe.Pointer(&prog[0])), 0, 0)
			if errno != 0 || got != n {
				return progs, fmt.Errorf("PTRACE_SECCOMP_GET_FILTER %d of pid %d, copy: %d of %d, %v", i, pid, got, n, errno)
			}
		}
		progs = append(progs, prog)
	}
}

// auditArch is this arch's AUDIT_ARCH_* value from include/uapi/linux/audit.h, the arch that a
// filter checks first.
var auditArch = map[string]uint32{"arm64": 0xc00000b7, "amd64": 0xc000003e}[runtime.GOARCH]

// probeCalls are the calls whose path through the filters the record shows: the two loops of
// the getppid and personality workloads.
func probeCalls() map[string]seccompData {
	return map[string]seccompData{
		"getppid":     {NR: syscall.SYS_GETPPID, Arch: auditArch},
		"personality": {NR: syscall.SYS_PERSONALITY, Arch: auditArch, Args: [6]uint64{0xffffffff}},
	}
}
