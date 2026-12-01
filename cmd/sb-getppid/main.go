// Command sb-getppid is the init of the getppid and personality workloads, a static binary
// alone in its rootfs. When a line arrives on stdin it makes n calls of one syscall, prints
// SB_OK, and then waits for stdin to close, as a REPL would. Its ready time minus its start
// time is the cost of those calls, without Python's loop around them.
//
//	sb-getppid [n [getppid|personality]]
//
// Docker's seccomp profile allows getppid outright, so the kernel's action cache answers it
// without running the filter. It allows personality only for 5 argument values, so every
// personality(0xffffffff) call, which reads the persona and changes nothing, runs the filter.
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"
)

func main() {
	n, name := 10_000_000, "getppid"
	if len(os.Args) > 1 {
		v, err := strconv.Atoi(os.Args[1])
		if err != nil || v < 0 || len(os.Args) > 3 {
			fmt.Fprintln(os.Stderr, "usage: sb-getppid [n [getppid|personality]]")
			os.Exit(2)
		}
		n = v
	}
	if len(os.Args) > 2 {
		name = os.Args[2]
	}
	call, err := callFor(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sb-getppid:", err)
		os.Exit(2)
	}
	if err := serve(os.Stdin, os.Stdout, n, call); err != nil {
		fmt.Fprintln(os.Stderr, "sb-getppid:", err)
		os.Exit(1)
	}
}

// callFor returns the call that the loop makes.
func callFor(name string) (func(), error) {
	switch name {
	case "getppid":
		return func() { syscall.Getppid() }, nil
	case "personality":
		if sysPersonality == 0 {
			return nil, fmt.Errorf("personality needs Linux")
		}
		// 0xffffffff asks for the current persona and sets nothing.
		return func() { _, _, _ = syscall.RawSyscall(sysPersonality, 0xffffffff, 0, 0) }, nil
	}
	return nil, fmt.Errorf("unknown call %q, want getppid or personality", name)
}

// serve waits for one line on in, calls call n times, writes the marker to out, and then
// reads in until it closes.
func serve(in io.Reader, out io.Writer, n int, call func()) error {
	r := bufio.NewReader(in)
	if _, err := r.ReadString('\n'); err != nil {
		return fmt.Errorf("no probe line: %w", err)
	}
	for range n {
		call()
	}
	if _, err := fmt.Fprintln(out, "SB_"+"OK"); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, r)
	return err
}
