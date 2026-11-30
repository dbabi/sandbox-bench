package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// fcClient talks to the Firecracker API on its Unix socket.
type fcClient struct {
	http *http.Client
}

func newFCClient(sock string) *fcClient {
	return &fcClient{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}}
}

// call sends a JSON request and fails on any non-2xx answer.
func (c *fcClient) call(ctx context.Context, method, path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("firecracker %s %s: %s: %s", method, path, resp.Status, bytes.TrimSpace(msg))
	}
	return nil
}

// waitReady polls until the API answers, so "spawn" ends when the VMM can take requests.
// It gives up as soon as exited is closed, because a VMM that has exited never answers.
func (c *fcClient) waitReady(ctx context.Context, exited <-chan struct{}) error {
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/", nil)
		if err != nil {
			return err
		}
		if resp, err := c.http.Do(req); err == nil {
			resp.Body.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("firecracker API never came up: %w", ctx.Err())
		case <-exited:
			return errors.New("firecracker exited before its API came up")
		case <-time.After(500 * time.Microsecond):
		}
	}
}

// vmmOutput reads the VMM's stdout and stderr pipe and closes exited when the pipe ends.
// Start closes its own copy of the write end, so the pipe ends only when the VMM exits,
// and by then the watcher that reads through vmmOutput holds all the VMM wrote.
type vmmOutput struct {
	r      io.Reader
	once   sync.Once
	exited chan struct{}
}

func newVMMOutput(r io.Reader) *vmmOutput { return &vmmOutput{r: r, exited: make(chan struct{})} }

func (o *vmmOutput) Read(p []byte) (int, error) {
	n, err := o.r.Read(p)
	if err != nil {
		o.once.Do(func() { close(o.exited) })
	}
	return n, err
}

// freshCgroup creates the cgroup of one sandbox. A cgroup that a killed run left behind
// is removed first. rmdir fails on a cgroup that still has processes, so a VMM that was
// left running fails the start instead of sharing its cgroup.
func freshCgroup(dir string) error {
	if err := os.Remove(dir); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("stale cgroup: %w", err)
	}
	return os.Mkdir(dir, 0o755)
}

// BootArgs is the guest kernel command line for a workload.
func BootArgs(workload string) string {
	return "console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=" + workload
}
