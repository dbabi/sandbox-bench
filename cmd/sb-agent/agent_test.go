package main

import (
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSplitArgs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"/bin/true", []string{"/bin/true"}},
		{"  a   b ", []string{"a", "b"}},
		{`it's a\b`, []string{"it's", `a\b`}},
		{`"a b" "" "x\"y\\z\n\x00\xff" plain`, []string{"a b", "", "x\"y\\z\n\x00\xff", "plain"}},
	} {
		got, err := splitArgs(tc.in)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("splitArgs(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{`"unterminated`, `"a"b`, `"\q"`} {
		if got, err := splitArgs(in); err == nil {
			t.Errorf("splitArgs(%q) = %q, want an error", in, got)
		}
	}
	// The host quotes every argument with strconv.Quote; that must round-trip any bytes.
	argv := []string{"python3", "-c", "import os\nprint('a b', \"c\")\t\r\\", "", "\xff\xfe", "ü"}
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = strconv.Quote(a)
	}
	if got, err := splitArgs(strings.Join(q, " ")); err != nil || !slices.Equal(got, argv) {
		t.Errorf("round trip: %q, %v; want %q", got, err, argv)
	}
}

// dial serves one connection over a pipe, as the agent does for each accepted one. It
// returns the host's end, and a channel that closes when serve has returned.
func dial(t *testing.T) (net.Conn, <-chan struct{}) {
	t.Helper()
	host, guest := net.Pipe()
	done := make(chan struct{})
	go func() { serve(guest); close(done) }()
	if err := host.SetDeadline(time.Now().Add(30 * time.Second)); err != nil { // an upper bound, not a target
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	return host, done
}

// ask sends a request and returns the whole reply, which ends when the agent closes.
func ask(t *testing.T, req string) string {
	t.Helper()
	host, done := dial(t)
	// A pipe holds no data, so write while reading: the agent may reply before it has
	// read the whole request. A failed write shows in the reply.
	go func() { _, _ = io.WriteString(host, req) }()
	b, err := io.ReadAll(host)
	if err != nil {
		t.Fatalf("%q: %v after %q", req, err, b)
	}
	<-done
	return string(b)
}

// frames splits an exec reply into the output its frames carry and the line that ends it.
func frames(t *testing.T, reply string) (out, end string) {
	t.Helper()
	s := reply
	for strings.HasPrefix(s, "OUT ") {
		hdr, rest, _ := strings.Cut(s, "\n")
		n, err := strconv.Atoi(strings.TrimPrefix(hdr, "OUT "))
		if err != nil || n <= 0 || n > len(rest) {
			t.Fatalf("bad frame %q in %q", hdr, reply)
		}
		out, s = out+rest[:n], rest[n:]
	}
	if strings.Count(s, "\n") != 1 || !strings.HasSuffix(s, "\n") {
		t.Fatalf("reply %q does not end with one status line", reply)
	}
	return out, s
}

func TestServeExec(t *testing.T) {
	for _, tc := range []struct {
		req, out, end string
	}{
		{"exec true\n", "", "OK 0\n"},
		// stdout and stderr share one stream, in order, and the exit status comes last.
		{`exec sh -c "echo out; echo err >&2; exit 3"` + "\n", "out\nerr\n", "OK 3\n"},
		// stdin is /dev/null: the command must not wait for, or read, the connection.
		{`exec sh -c "cat; echo done"` + "\n", "done\n", "OK 0\n"},
		{`exec sh -c "kill -9 $$"` + "\n", "", "OK 137\n"}, // 128+SIGKILL, as a shell reports it
	} {
		out, end := frames(t, ask(t, tc.req))
		if out != tc.out || end != tc.end {
			t.Errorf("%q: output %q, end %q; want %q, %q", tc.req, out, end, tc.out, tc.end)
		}
	}
	// More output than one read of the pipe holds comes in several frames.
	reply := ask(t, `exec sh -c "head -c 100000 /dev/zero"`+"\n")
	if out, end := frames(t, reply); len(out) != 100000 || strings.Trim(out, "\x00") != "" || end != "OK 0\n" {
		t.Errorf("100000 zero bytes came back as %d bytes, end %q", len(out), end)
	}
	if n := strings.Count(reply, "OUT "); n < 2 {
		t.Errorf("%d frames for 100000 bytes", n)
	}
}

func TestServeErrors(t *testing.T) {
	for _, tc := range []struct{ req, want string }{
		{"exec /nonexistent/sb-test\n", "ERR fork/exec /nonexistent/sb-test: no such file or directory\n"},
		{"exec\n", "ERR exec: no command\n"},
		{"exec \"x\n", `ERR bad quoted argument "\"x"` + "\n"},
		{"run /bin/true\n", `ERR unknown request "run"` + "\n"},
		{"repl cobol\n", `ERR no REPL "cobol"` + "\n"},
		{"exec " + strings.Repeat("x", maxRequest) + "\n", "ERR read request: bufio: buffer full\n"},
	} {
		if got := ask(t, tc.req); got != tc.want {
			t.Errorf("%.40q: reply %q, want %q", tc.req, got, tc.want)
		}
	}
}

// A host that hangs up during a command's output must not leave the agent copying it.
func TestServeExecHostGone(t *testing.T) {
	host, done := dial(t)
	if _, err := io.WriteString(host, `exec sh -c "while :; do echo x; done"`+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(host, make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	host.Close()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // an upper bound, not a target
		t.Fatal("serve still runs after the host hung up")
	}
}

func TestServeREPL(t *testing.T) {
	repls["sh"] = []string{"sh"} // a REPL that every test machine has
	t.Cleanup(func() { delete(repls, "sh") })

	// The probe comes in the same write as the request, as the harness sends it, so it sits
	// in the agent's buffer and must still reach the REPL.
	host, done := dial(t)
	if _, err := io.WriteString(host, "repl sh\necho SB_''OK\n"); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, len("SB_OK\n"))
	if _, err := io.ReadFull(host, b); err != nil || string(b) != "SB_OK\n" {
		t.Fatalf("REPL answered %q, %v", b, err)
	}
	host.Close() // the host hangs up: the agent kills the REPL
	select {
	case <-done:
	case <-time.After(30 * time.Second): // an upper bound, not a target
		t.Fatal("the REPL outlived the connection")
	}

	// A REPL that exits on its own ends the connection.
	if got := ask(t, "repl sh\necho bye; exit 0\n"); got != "bye\n" {
		t.Errorf("reply %q", got)
	}
}
