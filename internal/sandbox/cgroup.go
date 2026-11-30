package sandbox

import (
	"os"
	"path/filepath"

	"github.com/dbabi/sandbox-bench/internal/procmem"
)

func cgroupPids(dir string) []int {
	pids, _ := procmem.CgroupPids(dir) // a missing cgroup means no pids
	return pids
}

// EnsureCgroupParent creates root/name with the memory and pids controllers enabled
// for its children.
func EnsureCgroupParent(root, name string) error {
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), []byte("+memory +pids"), 0o644)
}
