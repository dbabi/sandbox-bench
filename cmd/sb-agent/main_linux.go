//go:build linux

package main

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// port is the agent's vsock port, and the host port of its hello. internal/sandbox has it too.
const port = 52

func main() {
	l, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err == nil {
		err = unix.Bind(l, &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port})
	}
	if err == nil {
		err = unix.Listen(l, 64)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "sb-agent: listen on vsock port %d: %v\n", port, err)
		os.Exit(1)
	}
	hello()
	for {
		// Non-blocking, so the File is pollable and its Close wakes a goroutine that reads it.
		fd, _, err := unix.Accept4(l, unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sb-agent: accept:", err)
			time.Sleep(10 * time.Millisecond)
			continue
		}
		go serve(os.NewFile(uintptr(fd), "vsock"))
	}
}

// hello dials the host once. Firecracker hands the connection to the Unix socket
// <uds_path>_52, where the harness waits for it. Without a listener there, the dial fails,
// which is fine.
func hello() {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return
	}
	_ = unix.Connect(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_HOST, Port: port})
	_ = unix.Close(fd)
}
