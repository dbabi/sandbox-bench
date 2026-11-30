//go:build !linux

package main

import (
	"fmt"
	"os"
)

// The agent needs AF_VSOCK, so it only runs in a Linux guest. Its protocol code builds
// everywhere, so its tests run on the macOS host too.
func main() {
	fmt.Fprintln(os.Stderr, "sb-agent: runs only in a Linux guest")
	os.Exit(1)
}
