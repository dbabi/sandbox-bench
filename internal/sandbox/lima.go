package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Lima is the full-VM baseline: it starts a stopped Lima instance and runs one command
// over SSH. It runs on the macOS host, against the bench VM itself (one VM at a time).
type Lima struct {
	Label    string
	Bin      string // limactl
	Instance string
}

func (l *Lima) Name() string { return l.Label }

// run returns limactl's combined output. Its errors end up in published records, so they
// name the host home directory as ~.
func (l *Lima) run(ctx context.Context, args ...string) (string, error) {
	c := exec.CommandContext(ctx, l.Bin, args...)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		// Redact before tail cuts the output, so the cut cannot leave part of the home path.
		msg := fmt.Sprintf("%s %v: %v: %s", l.Bin, args, err, tail([]byte(unhome(out.String())), 400))
		return "", errors.New(unhome(msg))
	}
	return out.String(), nil
}

func (l *Lima) Start(ctx context.Context, _ string, w Workload, tm *Timer) (Sandbox, error) {
	if w.Name != "exec" {
		return nil, fmt.Errorf("lima baseline only runs the exec workload")
	}
	// limactl start of a missing instance would create a new VM from the default template,
	// and a start of a running one returns at once, which would be timed as a fast start.
	list, err := l.run(ctx, "list", "--format", "{{.Name}} {{.Status}}")
	if err != nil {
		return nil, err
	}
	status := ""
	for _, line := range strings.Split(list, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == l.Instance {
			status = f[1]
		}
	}
	if l.Instance == "" || status == "" {
		return nil, fmt.Errorf("no lima instance %q in limactl list; create it with hack/vm.sh", l.Instance)
	}
	if status != "Stopped" {
		return nil, fmt.Errorf("lima instance %q is %s, not Stopped, so its start cannot be timed; stop it first", l.Instance, status)
	}
	tm.Begin()
	if _, err := l.run(ctx, "start", "--tty=false", l.Instance); err != nil {
		return nil, l.stopAfter(ctx, err)
	}
	tm.Mark("start")
	if _, err := l.run(ctx, "shell", l.Instance, "true"); err != nil {
		return nil, l.stopAfter(ctx, err)
	}
	tm.Mark("exec")
	return &limaSandbox{l}, nil
}

// stopAfter stops the instance after a failed start, so the next start is not timed
// against a running VM. It stops even when ctx is done: a timed-out start may still boot.
func (l *Lima) stopAfter(ctx context.Context, err error) error {
	if _, serr := l.run(context.WithoutCancel(ctx), "stop", l.Instance); serr != nil {
		return fmt.Errorf("%w; stop: %v", err, serr)
	}
	return err
}

type limaSandbox struct{ l *Lima }

func (s *limaSandbox) Pids() []int       { return nil }
func (s *limaSandbox) CgroupDir() string { return "" }
func (s *limaSandbox) Stop(ctx context.Context) error {
	_, err := s.l.run(ctx, "stop", s.l.Instance)
	return err
}

func tail(b []byte, n int) []byte { return bytes.TrimSpace(b[max(0, len(b)-n):]) }

// unhome replaces the host home directory with ~, because the path names the user.
func unhome(s string) string {
	h, err := os.UserHomeDir()
	h = filepath.Clean(h)
	if err != nil || h == "/" || !filepath.IsAbs(h) {
		return s // no home, or one that would rewrite every path
	}
	return strings.ReplaceAll(s, h, "~")
}
