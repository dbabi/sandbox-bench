// Command sb-agent is the guest agent of the firecracker-vsock runtimes. vm/sb-init execs
// it as the guest's init process when the kernel command line has sb.agent=vsock. It
// listens on vsock port 52. Once it listens, it dials the host on port 52 once, so the
// harness learns that it is up without polling the guest.
//
// Each connection carries one request line, then the reply:
//
//	exec <arg>...  Run the command with a fork and exec, stdin on /dev/null. The reply
//	               streams its stdout and stderr, in the order they were written, as
//	               frames: "OUT <n>\n" and then n bytes. Once the command has exited,
//	               "OK <code>\n" ends the reply. <code> is its exit status, or 128+N if
//	               signal N killed it.
//	repl <name>    Start the REPL python (python3 -u -i -q) or node (node -i) with pipes.
//	               From then on, what the host sends goes to the REPL's stdin, and its
//	               stdout and stderr come back, until the REPL exits. The host closes the
//	               connection to kill it.
//
// A request that fails before any reply is sent gets "ERR <message>\n". The agent closes
// the connection after every reply. An argument is either a bare word, with no space and
// not starting with '"', or a Go string literal in double quotes, as strconv.Quote writes
// it, which can hold any byte.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// maxRequest bounds a request line. A quoted Python probe is a few KiB at most.
const maxRequest = 64 << 10

// repls are the REPLs that "repl <name>" starts, with the flags of the container workloads.
var repls = map[string][]string{
	"python": {"python3", "-u", "-i", "-q"},
	"node":   {"node", "-i"},
}

// serve answers the one request on conn, then closes it.
func serve(conn io.ReadWriteCloser) {
	defer conn.Close()
	br := bufio.NewReaderSize(conn, maxRequest)
	if err := handle(conn, br); err != nil {
		_, _ = fmt.Fprintf(conn, "ERR %s\n", strings.ReplaceAll(err.Error(), "\n", " "))
	}
}

// handle reads a request from br and replies on w. It returns an error only if it has not
// replied yet.
func handle(w io.Writer, br *bufio.Reader) error {
	line, err := br.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	verb, rest, _ := strings.Cut(string(line[:len(line)-1]), " ")
	switch verb {
	case "exec":
		argv, err := splitArgs(rest)
		if err != nil {
			return err
		}
		if len(argv) == 0 {
			return errors.New("exec: no command")
		}
		return run(w, argv)
	case "repl":
		return repl(w, br, rest)
	}
	return fmt.Errorf("unknown request %q", verb)
}

// splitArgs splits the arguments of a request at spaces. See the package doc.
func splitArgs(s string) ([]string, error) {
	var args []string
	for {
		s = strings.TrimLeft(s, " ")
		if s == "" {
			return args, nil
		}
		if s[0] != '"' {
			word, rest, _ := strings.Cut(s, " ")
			args, s = append(args, word), rest
			continue
		}
		q, err := strconv.QuotedPrefix(s)
		if err != nil {
			return nil, fmt.Errorf("bad quoted argument %.40q", s)
		}
		a, _ := strconv.Unquote(q) // QuotedPrefix has checked it
		args, s = append(args, a), s[len(q):]
		if s != "" && s[0] != ' ' {
			return nil, fmt.Errorf("no space after argument %.40s", q)
		}
	}
}

// run runs argv and streams its output to w in frames, then its exit code.
func run(w io.Writer, argv []string) error {
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = pw, pw // one pipe, so the frames keep the order of the writes
	err = cmd.Start()
	pw.Close()
	if err != nil {
		return err
	}
	// shortcut: the output ends when every process holding the pipe has exited, as in a
	// shell pipeline, so a daemon the command leaves behind holds the reply open.
	buf := make([]byte, 32<<10)
	for {
		n, rerr := pr.Read(buf)
		if n > 0 {
			if _, err := fmt.Fprintf(w, "OUT %d\n%s", n, buf[:n]); err != nil {
				_ = cmd.Process.Kill() // the host is gone
				break
			}
		}
		if rerr != nil {
			break
		}
	}
	_ = cmd.Wait()
	_, _ = fmt.Fprintf(w, "OK %d\n", exitCode(cmd.ProcessState))
	return nil
}

// exitCode is the exit status, or 128+N if signal N killed the process, as a shell has it.
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}

// repl starts the named REPL and splices it to the connection: r feeds its stdin, and its
// stdout and stderr go to w. It returns once the REPL has exited.
func repl(w io.Writer, r io.Reader, name string) error {
	argv, ok := repls[name]
	if !ok {
		return fmt.Errorf("no REPL %q", name)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = pw, pw
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	pw.Close()
	if err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(stdin, r)
		// The host hung up or the REPL stopped reading; either way it is done.
		_ = cmd.Process.Kill()
	}()
	_, _ = io.Copy(w, pr)
	_ = cmd.Wait()
	return nil
}
