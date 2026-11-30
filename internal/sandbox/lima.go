package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
)

// Lima is the full-VM baseline: it starts a stopped Lima instance and runs one command
// over SSH. It runs on the macOS host, against the bench VM itself (one VM at a time).
type Lima struct {
	Label    string
	Bin      string // limactl
	Instance string
}

func (l *Lima) Name() string { return l.Label }

func (l *Lima) run(ctx context.Context, args ...string) error {
	c := exec.CommandContext(ctx, l.Bin, args...)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s %v: %w: %s", l.Bin, args, err, tail(out.Bytes(), 400))
	}
	return nil
}

func (l *Lima) Start(ctx context.Context, _ string, w Workload, tm *Timer) (Sandbox, error) {
	if w.Name != "exec" {
		return nil, fmt.Errorf("lima baseline only runs the exec workload")
	}
	tm.Begin()
	if err := l.run(ctx, "start", "--tty=false", l.Instance); err != nil {
		return nil, err
	}
	tm.Mark("start")
	if err := l.run(ctx, "shell", l.Instance, "true"); err != nil {
		return nil, err
	}
	tm.Mark("exec")
	return &limaSandbox{l}, nil
}

type limaSandbox struct{ l *Lima }

func (s *limaSandbox) Pids() []int       { return nil }
func (s *limaSandbox) CgroupDir() string { return "" }
func (s *limaSandbox) Stop(ctx context.Context) error {
	return s.l.run(ctx, "stop", s.l.Instance)
}

func tail(b []byte, n int) []byte { return bytes.TrimSpace(b[max(0, len(b)-n):]) }
