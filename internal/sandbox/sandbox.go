// Package sandbox starts and stops sandboxes on different runtimes and timestamps
// each startup phase.
package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"
)

// Workload is what runs inside a sandbox and how the harness knows it is ready.
type Workload struct {
	Name   string
	Args   []string // init process for container runtimes
	Env    []string
	Rootfs string // container rootfs; ignored by VM runtimes
	// Exec, when true, times one `exec /bin/true` right after start.
	Exec bool
	// Probe is written to the sandbox's stdin; Marker on stdout means the REPL ran it.
	Probe  string
	Marker string
	// Seccomp names the seccomp profile OCI bundles get: "" for none, "default" for Docker's.
	// runc and crun install it as a host seccomp filter. runsc enforces it inside its Sentry
	// instead, and the VM runtimes have no bundle.
	Seccomp string
}

// SyscallLoop is how many getppid calls the syscalls workload makes before it answers.
const SyscallLoop = 1000000

// GetppidLoop is how many getppid calls the getppid workload's static helper makes.
const GetppidLoop = 10000000

// Workloads returns the standard workloads for container runtimes.
// exec uses the python image's rootfs; any image with coreutils would do. getppidRootfs holds
// only the static cmd/sb-getppid, which provision.sh puts there.
func Workloads(pythonRootfs, nodeRootfs, getppidRootfs string) map[string]Workload {
	env := []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/tmp", "TERM=dumb", "PYTHONDONTWRITEBYTECODE=1", "NODE_REPL_HISTORY=",
	}
	return map[string]Workload{
		"exec":   {Name: "exec", Args: []string{"sleep", "infinity"}, Env: env, Rootfs: pythonRootfs, Exec: true},
		"python": {Name: "python", Args: []string{"python3", "-u", "-i", "-q"}, Env: env, Rootfs: pythonRootfs, Probe: "print('SB'+'_OK')\n", Marker: "SB_OK"},
		"node":   {Name: "node", Args: []string{"node", "-i"}, Env: env, Rootfs: nodeRootfs, Probe: "console.log('SB'+'_OK')\n", Marker: "SB_OK"},
		// syscalls is python with a probe that first makes SyscallLoop getppid calls, so its
		// ready time minus python's is the cost of those calls (for example under seccomp).
		// The result is assigned: the REPL prints every bare expression, even inside a loop.
		"syscalls": {Name: "syscalls", Args: []string{"python3", "-u", "-i", "-q"}, Env: env, Rootfs: pythonRootfs,
			Probe: fmt.Sprintf("import os\nfor _ in range(%d): _ = os.getppid()\n\nprint('SB'+'_OK')\n", SyscallLoop), Marker: "SB_OK"},
		// getppid makes GetppidLoop calls from a static binary when the probe line arrives, so its
		// ready time minus its start time is the cost of those calls, without Python's loop.
		"getppid": {Name: "getppid", Args: []string{"/sb-getppid", strconv.Itoa(GetppidLoop)}, Env: env, Rootfs: getppidRootfs,
			Probe: "go\n", Marker: "SB_OK"},
		// personality is the same loop with personality(0xffffffff), which Docker's profile allows
		// only for some argument values, so the kernel runs the filter for every call (#81).
		"personality": {Name: "personality", Args: []string{"/sb-getppid", strconv.Itoa(GetppidLoop), "personality"}, Env: env,
			Rootfs: getppidRootfs, Probe: "go\n", Marker: "SB_OK"},
	}
}

// Runtime starts sandboxes.
type Runtime interface {
	Name() string
	// Start creates a sandbox named id running w and records phase marks on tm.
	// It returns once the sandbox is ready (after exec or the probe answer).
	Start(ctx context.Context, id string, w Workload, tm *Timer) (Sandbox, error)
}

// Sandbox is a running sandbox.
type Sandbox interface {
	// Pids are the host processes the runtime knows belong to the sandbox.
	Pids() []int
	// CgroupDir is the sandbox's cgroup v2 directory, or "" if it has none.
	CgroupDir() string
	Stop(ctx context.Context) error
}

// Mark is a phase boundary in milliseconds since Timer.Begin.
type Mark struct {
	Name string  `json:"name"`
	MS   float64 `json:"ms"`
}

// Timer records phase marks for one sandbox start.
type Timer struct {
	t0    time.Time
	Marks []Mark
}

// Begin sets time zero.
func (t *Timer) Begin() { t.t0 = time.Now(); t.Marks = nil }

// Mark records that phase name finished now.
func (t *Timer) Mark(name string) {
	t.Marks = append(t.Marks, Mark{name, float64(time.Since(t.t0).Microseconds()) / 1000})
}

// watcher reads a stream in the background and lets callers wait for markers in it.
// Each Wait searches only text after the previous match.
type watcher struct {
	mu      sync.Mutex
	buf     []byte
	from    int
	err     error
	changed chan struct{}
}

const watchCap = 1 << 20 // keep at most 1 MiB of output

func newWatcher(r io.Reader) *watcher {
	w := &watcher{changed: make(chan struct{})}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := r.Read(b)
			w.mu.Lock()
			if n > 0 && len(w.buf) < watchCap {
				w.buf = append(w.buf, b[:min(n, watchCap-len(w.buf))]...)
			}
			if err != nil {
				w.err = err
			}
			close(w.changed)
			w.changed = make(chan struct{})
			w.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return w
}

// Wait blocks until marker appears in the stream, the stream ends, or ctx is done.
func (w *watcher) Wait(ctx context.Context, marker string) error {
	for {
		w.mu.Lock()
		if i := bytes.Index(w.buf[w.from:], []byte(marker)); i >= 0 {
			w.from += i + len(marker)
			w.mu.Unlock()
			return nil
		}
		err, ch := w.err, w.changed
		w.mu.Unlock()
		if err != nil {
			return fmt.Errorf("output ended before %q: %w; tail: %q", marker, err, w.Tail(400))
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return fmt.Errorf("waiting for %q: %w; tail: %q", marker, ctx.Err(), w.Tail(400))
		}
	}
}

// Tail returns the last n bytes seen.
func (w *watcher) Tail(n int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf[max(0, len(w.buf)-n):])
}
