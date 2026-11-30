package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVsockBootArgs(t *testing.T) {
	// The serial runtimes keep their command line.
	if got, want := BootArgs("python"), "console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python"; got != want {
		t.Errorf("BootArgs = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		workload string
		noSerial bool
		want     string
	}{
		{"python", false, "console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python sb.agent=vsock"},
		{"exec", true, "reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=exec sb.agent=vsock 8250.nr_uarts=0"},
	} {
		if got := vsockBootArgs(tc.workload, tc.noSerial); got != tc.want {
			t.Errorf("vsockBootArgs(%q, %v) = %q, want %q", tc.workload, tc.noSerial, got, tc.want)
		}
	}
}

// A Unix socket path takes at most 107 bytes on Linux. The longest id is density's on the
// longest runtime name, with a 7-digit pid (the most Linux allows) and sandbox 99999.
func TestVsockPathsFit(t *testing.T) {
	dir := "/run/sandbox-bench/firecracker-vsock-noserial" // sbbench's default -rundir
	id := "sandbox-bench-d-firecracker-vsock-noserial-4194303-99999"
	api := filepath.Join(dir, id+".sock")
	hello := vsockPath(dir, id) + "_52"
	if len(api) > 107 || len(hello) > len(api) {
		t.Fatalf("paths too long: API socket %d bytes, hello socket %d", len(api), len(hello))
	}
}

// fakeFirecracker plays Firecracker's side of a hybrid vsock device at uds. It accepts one
// connection, checks the CONNECT line, and hands the stream to guest.
func fakeFirecracker(t *testing.T, uds string, guest func(c net.Conn, br *bufio.Reader)) {
	t.Helper()
	l, err := net.Listen("unix", uds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		if line, err := br.ReadString('\n'); line != "CONNECT 52\n" {
			t.Errorf("CONNECT line %q, %v", line, err)
			return
		}
		guest(c, br)
	}()
}

func ctx30(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // an upper bound, not a target
	t.Cleanup(cancel)
	return ctx
}

func TestDialVsock(t *testing.T) {
	dir := t.TempDir()
	// The guest's first bytes come right behind Firecracker's OK; the dial must leave them.
	uds := filepath.Join(dir, "ok.v")
	fakeFirecracker(t, uds, func(c net.Conn, _ *bufio.Reader) { _, _ = io.WriteString(c, "OK 1073741824\nfrom the guest") })
	c, err := dialVsock(ctx30(t), uds, agentPort)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(c); err != nil || string(b) != "from the guest" {
		t.Errorf("stream after the handshake: %q, %v", b, err)
	}
	c.Close()

	// Nothing listens on the guest port: Firecracker closes the stream.
	uds = filepath.Join(dir, "none.v")
	fakeFirecracker(t, uds, func(net.Conn, *bufio.Reader) {})
	if _, err := dialVsock(ctx30(t), uds, agentPort); err == nil || !strings.Contains(err.Error(), "CONNECT 52: EOF") {
		t.Errorf("want EOF, got %v", err)
	}

	uds = filepath.Join(dir, "bad.v")
	fakeFirecracker(t, uds, func(c net.Conn, _ *bufio.Reader) { _, _ = io.WriteString(c, "NOPE\n") })
	if _, err := dialVsock(ctx30(t), uds, agentPort); err == nil || !strings.Contains(err.Error(), `answer "NOPE"`) {
		t.Errorf("want a bad answer error, got %v", err)
	}

	// A guest that never answers must not outlive the context.
	uds = filepath.Join(dir, "slow.v")
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	fakeFirecracker(t, uds, func(net.Conn, *bufio.Reader) { <-hold })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := dialVsock(ctx, uds, agentPort); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want the deadline, got %v", err)
	}
}

func TestWaitHello(t *testing.T) {
	uds := filepath.Join(t.TempDir(), "h.v")
	hello := uds + "_52"
	if err := os.WriteFile(hello, nil, 0o600); err != nil { // left by a killed run
		t.Fatal(err)
	}
	l, err := listenHello(uds)
	if err != nil {
		t.Fatal(err)
	}
	go func() { // the agent, through Firecracker
		if c, err := net.Dial("unix", hello); err == nil {
			c.Close()
		}
	}()
	if err := waitHello(ctx30(t), l, make(chan struct{})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hello); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("hello socket left behind: %v", err)
	}

	// A VMM that exits never says hello, and neither does one that runs past the context.
	exited := make(chan struct{})
	close(exited)
	l, err = listenHello(uds)
	if err != nil {
		t.Fatal(err)
	}
	if err := waitHello(ctx30(t), l, exited); err == nil || !strings.Contains(err.Error(), "exited before") {
		t.Errorf("want the exit error, got %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if l, err = listenHello(uds); err != nil {
		t.Fatal(err)
	}
	if err := waitHello(ctx, l, make(chan struct{})); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want the deadline, got %v", err)
	}
}

func TestReadExecReply(t *testing.T) {
	for _, tc := range []struct {
		reply, out string
		code       int
		err        string
	}{
		{"OK 0\n", "", 0, ""},
		{"OUT 3\nab\nOUT 5\nc\nOK\nOK 3\n", "ab\nc\nOK\n", 3, ""}, // a frame holds any bytes
		{"OUT 2\nhi" + "ERR late\n", "hi", 0, "guest agent: late"},
		{"ERR fork/exec x: no such file\n", "", 0, "guest agent: fork/exec x: no such file"},
		{"OUT 9\nshort", "short", 0, "guest agent output: EOF"},
		{"OUT 2\nhi", "hi", 0, "guest agent reply: EOF"},
		{"OUT -1\n", "", 0, "bad frame"},
		{"OK x\n", "", 0, "bad exit status"},
		{"HELLO\n", "", 0, "bad reply"},
	} {
		var out bytes.Buffer
		code, err := readExecReply(strings.NewReader(tc.reply), &out)
		if out.String() != tc.out || code != tc.code || (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%q: output %q, code %d, err %v; want %q, %d, %q", tc.reply, &out, code, err, tc.out, tc.code, tc.err)
		}
	}
}

func TestAgentExec(t *testing.T) {
	dir := t.TempDir()
	uds := filepath.Join(dir, "x.v")
	fakeFirecracker(t, uds, func(c net.Conn, br *bufio.Reader) {
		_, _ = io.WriteString(c, "OK 1073741824\n")
		// Every argument is quoted, so spaces, quotes and newlines get through.
		if req, err := br.ReadString('\n'); req != `exec "sh" "-c" "echo \"a b\"\n" ""`+"\n" {
			t.Errorf("request %q, %v", req, err)
		}
		_, _ = io.WriteString(c, "OUT 4\na b\nOK 7\n")
	})
	var out bytes.Buffer
	code, err := agentExec(ctx30(t), uds, []string{"sh", "-c", "echo \"a b\"\n", ""}, &out)
	if err != nil || code != 7 || out.String() != "a b\n" {
		t.Errorf("code %d, output %q, err %v", code, &out, err)
	}

	// A command that runs past the context ends with the context's error.
	uds = filepath.Join(dir, "slow.v")
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	fakeFirecracker(t, uds, func(c net.Conn, _ *bufio.Reader) { _, _ = io.WriteString(c, "OK 1\nOUT 1\nx"); <-hold })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := agentExec(ctx, uds, []string{"sleep", "60"}, io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want the deadline, got %v", err)
	}
}
