package sandbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// agentPort is the vsock port that cmd/sb-agent listens on in the guest, and the host port
// it dials once to say hello.
const agentPort = 52

// vsockBootArgs is the kernel command line for a guest whose init execs sb-agent. With
// noSerial the guest has no serial console: no console=ttyS0, and 8250.nr_uarts=0, so no
// UART driver touches the serial port's page (#13).
func vsockBootArgs(workload string, noSerial bool) string {
	a := BootArgs(workload) + " sb.agent=vsock"
	if noSerial {
		a = strings.TrimPrefix(a, "console=ttyS0 ") + " 8250.nr_uarts=0"
	}
	return a
}

// vsockPath is the Unix socket of a sandbox's vsock device. With the hello's "_52" it is
// as long as the API socket <id>.sock, so it fits in a socket address wherever that does.
func vsockPath(dir, id string) string { return filepath.Join(dir, id+".v") }

// listenHello listens where Firecracker forwards the agent's hello: a guest connection to
// host port P goes to the Unix socket <uds>_P. A socket left by a killed run is removed.
func listenHello(uds string) (net.Listener, error) {
	p := fmt.Sprintf("%s_%d", uds, agentPort)
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return net.Listen("unix", p)
}

// waitHello waits for the agent's hello, which it sends as soon as it listens, and closes l.
// Polling the guest with CONNECT instead would cost the booting guest a packet and a reset
// per try, each several VM exits, and an exit costs about 0.3 ms under nested
// virtualization (results/2026-11-29-m5-nested/kvm-exits.txt).
func waitHello(ctx context.Context, l net.Listener, exited <-chan struct{}) error {
	defer l.Close()
	got := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err == nil {
			_ = c.Close()
		}
		got <- err
	}()
	select {
	case err := <-got:
		return err
	case <-ctx.Done():
		return fmt.Errorf("no hello from the guest agent: %w", ctx.Err())
	case <-exited:
		return errors.New("firecracker exited before the guest agent said hello")
	}
}

// dialVsock connects to a guest port through Firecracker's hybrid vsock. It dials the
// device's Unix socket, sends "CONNECT <port>\n" and reads Firecracker's "OK <host port>\n".
// From then on the stream is the guest's. If nothing listens on the port, Firecracker
// closes the stream instead.
func dialVsock(ctx context.Context, uds string, port int) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", uds)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	// One write: Firecracker reads the whole command as soon as the socket is readable.
	_, err = fmt.Fprintf(c, "CONNECT %d\n", port)
	var ok string
	if err == nil {
		ok, err = readLine(c)
	}
	if err == nil && !strings.HasPrefix(ok, "OK ") {
		err = fmt.Errorf("answer %q", ok)
	}
	if !stop() {
		err = ctx.Err() // the AfterFunc closed c
	}
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("vsock CONNECT %d: %w", port, err)
	}
	return c, nil
}

// readLine reads up to '\n' one byte at a time, so it takes nothing that follows the line.
func readLine(r io.Reader) (string, error) {
	var line []byte
	b := make([]byte, 1)
	for len(line) < 256 {
		if _, err := io.ReadFull(r, b); err != nil {
			return string(line), err
		}
		if b[0] == '\n' {
			return string(line), nil
		}
		line = append(line, b[0])
	}
	return "", fmt.Errorf("line too long: %q", line)
}

// agentExec runs argv in the guest through sb-agent, copies the command's output to out,
// and returns its exit status. The request quotes every argument, so any bytes get through.
func agentExec(ctx context.Context, uds string, argv []string, out io.Writer) (int, error) {
	c, err := dialVsock(ctx, uds, agentPort)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	req := []byte("exec")
	for _, a := range argv {
		req = strconv.AppendQuote(append(req, ' '), a)
	}
	code := 0
	if _, err = c.Write(append(req, '\n')); err == nil {
		code, err = readExecReply(c, out)
	}
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("guest exec %q: %w", argv, ctx.Err())
	}
	return code, err
}

// readExecReply copies the output frames of an exec reply to out and returns the exit
// status that ends the reply. cmd/sb-agent documents the format.
func readExecReply(r io.Reader, out io.Writer) (int, error) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadSlice('\n')
		if err != nil {
			return 0, fmt.Errorf("guest agent reply: %w", err)
		}
		verb, arg, _ := strings.Cut(string(line[:len(line)-1]), " ")
		switch verb {
		case "OUT":
			n, err := strconv.Atoi(arg)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("bad frame from the guest agent: %q", line)
			}
			if _, err := io.CopyN(out, br, int64(n)); err != nil {
				return 0, fmt.Errorf("guest agent output: %w", err)
			}
		case "OK":
			code, err := strconv.Atoi(arg)
			if err != nil {
				return 0, fmt.Errorf("bad exit status from the guest agent: %q", line)
			}
			return code, nil
		case "ERR":
			return 0, fmt.Errorf("guest agent: %s", arg)
		default:
			return 0, fmt.Errorf("bad reply from the guest agent: %q", line)
		}
	}
}
