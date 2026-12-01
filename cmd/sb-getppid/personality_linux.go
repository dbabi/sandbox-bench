package main

import "syscall"

// personality returns a call of personality(0xffffffff), which asks for the current persona and
// sets nothing.
func personality() (func(), error) {
	return func() { _, _, _ = syscall.RawSyscall(syscall.SYS_PERSONALITY, 0xffffffff, 0, 0) }, nil
}
