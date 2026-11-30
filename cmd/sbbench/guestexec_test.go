package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// guest-exec refuses what it cannot run before it starts anything, so these need no VM.
func TestGuestExecArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--", "true"}, `firecracker-vsock-noserial, not "runc"`},             // runc has no guest agent
		{[]string{"-runtime", "firecracker", "--", "true"}, `not "firecracker"`},       // nor has the serial guest
		{[]string{"-runtime", "firecracker-vsock-noserial"}, "guest-exec: no command"}, // nothing to run
	} {
		var out, errOut bytes.Buffer
		code, err := cmdGuestExec(context.Background(), tc.args, &out, &errOut)
		if err == nil || !strings.Contains(err.Error(), tc.want) || code != 0 || out.Len()+errOut.Len() != 0 {
			t.Errorf("%q: code %d, err %v, output %q; want an error with %q", tc.args, code, err, out.String()+errOut.String(), tc.want)
		}
	}
}

// guest-exec streams the guest's output to stdout. When the reader quits, as in
// `sbbench guest-exec ... -- yes | head -1`, the write must fail with EPIPE, so that Exec
// returns and Stop tears the VM down. Go's default is to kill the process with SIGPIPE,
// which left the VM running. The test binary runs itself with stdout on a pipe that has
// no reader, once without the guard, to show that default, and once with it.
func TestCatchSIGPIPE(t *testing.T) {
	if mode := os.Getenv("SBBENCH_TEST_SIGPIPE"); mode != "" {
		stop := func() {}
		if mode == "catch" {
			stop = catchSIGPIPE()
		}
		_, err := os.Stdout.WriteString("x\n")
		stop()
		if errors.Is(err, syscall.EPIPE) {
			os.Exit(3)
		}
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(4)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode string) (*os.ProcessState, string) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		_ = r.Close() // the pipe has no reader now, so a write to it gets EPIPE
		cmd := exec.Command(exe, "-test.run=^TestCatchSIGPIPE$")
		cmd.Env = append(os.Environ(), "SBBENCH_TEST_SIGPIPE="+mode)
		var errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = w, &errOut
		if err := cmd.Run(); cmd.ProcessState == nil {
			t.Fatal(err)
		}
		return cmd.ProcessState, errOut.String()
	}
	if p, errOut := run("default"); p.Sys().(syscall.WaitStatus).Signal() != syscall.SIGPIPE {
		t.Fatalf("without the guard: %v, stderr %q; want death by SIGPIPE", p, errOut)
	}
	if p, errOut := run("catch"); p.ExitCode() != 3 {
		t.Fatalf("with the guard: %v, stderr %q; want exit status 3: the write failed with EPIPE", p, errOut)
	}
}
