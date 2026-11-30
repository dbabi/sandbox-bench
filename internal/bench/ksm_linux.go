package bench

import "syscall"

const prSetMemoryMerge = 67 // PR_SET_MEMORY_MERGE, include/uapi/linux/prctl.h, Linux 6.4 and later

// mergeAny calls prctl(PR_SET_MEMORY_MERGE, 1) on this process: KSM may merge any of
// its private pages. startKSM says when the processes it starts get scanned too.
func mergeAny() error {
	if _, _, e := syscall.Syscall6(syscall.SYS_PRCTL, prSetMemoryMerge, 1, 0, 0, 0, 0); e != 0 {
		return e
	}
	return nil
}
