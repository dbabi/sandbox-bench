// Command sb-getppid is the init of the getppid workload, a static binary alone in its rootfs.
// When a line arrives on stdin it makes n getppid calls, prints SB_OK, and then waits for stdin
// to close, as a REPL would. Its ready time minus its start time is the cost of those calls,
// without Python's loop around them.
//
//	sb-getppid [n]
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
	n := 10_000_000
	if len(os.Args) > 1 {
		v, err := strconv.Atoi(os.Args[1])
		if err != nil || v < 0 {
			fmt.Fprintln(os.Stderr, "usage: sb-getppid [n]")
			os.Exit(2)
		}
		n = v
	}
	if err := serve(os.Stdin, os.Stdout, n, func() { syscall.Getppid() }); err != nil {
		fmt.Fprintln(os.Stderr, "sb-getppid:", err)
		os.Exit(1)
	}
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
