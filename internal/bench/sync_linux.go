package bench

import "syscall"

func syncFS() error { syscall.Sync(); return nil }
