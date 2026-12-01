//go:build unix

package hack

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// ciFakes stand in for the tools whose versions ci-bench.sh records, and for ls, which probes
// /dev/kvm: with FAKE_KVM set it lists the device as that line, and without it there is none.
var ciFakes = map[string]string{
	"skopeo": "#!/bin/sh\necho 'skopeo version 1.21.0-fake'\n",
	"umoci":  "#!/bin/sh\necho 'umoci version 0.6.0-fake'\necho 'commit: fake'\n",
	"ls": `#!/bin/sh
[ "$*" = "-l /dev/kvm" ] || { echo "fake ls: unexpected $*" >&2; exit 2; }
[ -n "$FAKE_KVM" ] || { echo "ls: cannot access '/dev/kvm': No such file or directory" >&2; exit 2; }
echo "$FAKE_KVM"
`,
}

type ciBench struct{ root, out, state, path string }

// newCIBench makes a checkout with ci-bench.sh and a fake sbbench, and puts ciFakes on PATH.
func newCIBench(t *testing.T) *ciBench {
	t.Helper()
	c := &ciBench{root: checkout(t, "ci-bench.sh"), state: t.TempDir()}
	c.out = filepath.Join(c.root, "results/ci")
	write(t, filepath.Join(c.root, "bin/sbbench-linux-arm64"), fakeSbbench)
	_, c.path = fakes(t, ciFakes)
	return c
}

func (c *ciBench) start(t *testing.T, out string, env ...string) *proc {
	t.Helper()
	return start(t, append([]string{c.path, "FAKE_STATE=" + c.state}, env...), filepath.Join(c.root, "hack/ci-bench.sh"), out)
}

// ciCalls is the matrix ci-bench.sh runs, as sbbench calls: two rounds in which runc, crun and runsc
// take turns, 10 starts at a time, so each has 20 recorded warm starts per workload; then cold starts
// and one burst of 10 for exec and python; then density and the report.
func ciCalls(bin, out string) []string {
	calls := []string{bin + " env"}
	for range 2 {
		for _, w := range []string{"exec", "python", "node"} {
			for _, rt := range []string{"runc", "crun", "runsc"} {
				calls = append(calls, fmt.Sprintf("%s run -runtime %s -workload %s -n 10 -warmup 1 -timeout 180s -out %s/latency.jsonl", bin, rt, w, out))
			}
		}
	}
	for _, w := range []string{"exec", "python"} {
		for _, rt := range []string{"runc", "crun", "runsc"} {
			calls = append(calls,
				fmt.Sprintf("%s run -runtime %s -workload %s -n 5 -warmup 0 -cold -timeout 180s -out %s/latency.jsonl", bin, rt, w, out),
				fmt.Sprintf("%s run -runtime %s -workload %s -n 1 -warmup 0 -parallel 10 -timeout 180s -out %s/latency.jsonl", bin, rt, w, out))
		}
	}
	for _, rt := range []string{"runc", "crun", "runsc"} {
		calls = append(calls, fmt.Sprintf("%s density -runtime %s -workload python -max 20 -timeout 180s -out %s/density.jsonl", bin, rt, out))
	}
	return append(calls, fmt.Sprintf("%s report %s/latency.jsonl %s/density.jsonl", bin, out, out))
}

func TestCIBench(t *testing.T) {
	const device = "crw-rw---- 1 root kvm 10, 232 Dec  7 05:20 /dev/kvm"
	for _, tc := range []struct{ name, kvm, want string }{
		{"with /dev/kvm", device, "# kvm: " + device},
		{"without /dev/kvm", "", "# kvm: no /dev/kvm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCIBench(t)
			// The directory is given through hack/.., and commands.txt names it by its absolute path.
			p := c.start(t, c.root+"/hack/../results/ci", "FAKE_KVM="+tc.kvm)
			if code := p.wait(t); code != 0 {
				t.Fatalf("exit %d\nstderr:\n%s", code, &p.stderr)
			}
			bin, out := filepath.Join(c.root, "bin/sbbench-linux-arm64"), c.out
			calls := ciCalls(bin, out)
			if got := lines(t, filepath.Join(c.state, "calls")); !slices.Equal(got, calls) {
				t.Errorf("sbbench calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(calls, "\n"))
			}

			// commands.txt: what ran and what it ran with, then every call and where its output went.
			want := []string{
				"# sha256 " + sum(t, bin) + "  " + bin,
				"# sha256 " + sum(t, filepath.Join(c.root, "hack/ci-bench.sh")) + "  " + c.root + "/hack/ci-bench.sh",
				"# skopeo version 1.21.0-fake",
				"# umoci version 0.6.0-fake",
				tc.want,
				calls[0] + " > " + out + "/env.json",
			}
			// calls: env, the run blocks, three density runs, the report.
			n := len(calls)
			want = append(want, calls[1:n-4]...)
			for _, d := range calls[n-4 : n-1] {
				want = append(want, d+" 2>> "+out+"/density.txt")
			}
			want = append(want, calls[n-1]+" > "+out+"/report.md")
			cmds := lines(t, filepath.Join(out, "commands.txt"))
			if !regexp.MustCompile(`^# sandbox-bench CI run, started \S+$`).MatchString(cmds[0]) ||
				!regexp.MustCompile(`^# finished \S+ status=0$`).MatchString(cmds[len(cmds)-1]) {
				t.Errorf("commands.txt starts with %q and ends with %q", cmds[0], cmds[len(cmds)-1])
			}
			if got := cmds[1 : len(cmds)-1]; !slices.Equal(got, want) {
				t.Errorf("commands.txt:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}

			for f, want := range map[string]string{
				"env.json":  `{"fake": "env"}` + "\n",
				"report.md": "# fake report of " + out + "/latency.jsonl " + out + "/density.jsonl\n",
			} {
				if got := read(t, filepath.Join(out, f)); got != want {
					t.Errorf("%s is %q, want %q", f, got, want)
				}
			}
			// density's summaries are on the terminal, and kept in density.txt.
			summary := "sbbench: fake/python: 5 sandboxes (max)"
			if got := lines(t, filepath.Join(out, "density.txt")); !slices.Equal(got, []string{summary, summary, summary}) {
				t.Errorf("density.txt is %q", got)
			}
			if n := strings.Count(p.stderr.String(), summary); n != 3 {
				t.Errorf("%d density summaries on stderr, want 3:\n%s", n, &p.stderr)
			}
			if want := "done: " + out + "/report.md\n"; p.stdout.String() != want {
				t.Errorf("stdout is %q, want %q", &p.stdout, want)
			}
			entries, err := os.ReadDir(out)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if want := []string{"commands.txt", "density.jsonl", "density.txt", "env.json", "latency.jsonl", "report.md"}; !slices.Equal(names, want) {
				t.Errorf("%s holds %q, want %q", out, names, want)
			}
		})
	}
}

func TestCIBenchUsedDir(t *testing.T) {
	c := newCIBench(t)
	old := filepath.Join(c.out, "latency.jsonl")
	write(t, old, "old\n")
	p := c.start(t, c.out)
	if code := p.wait(t); code != 1 || !strings.Contains(p.stderr.String(), c.out+" already has files") {
		t.Fatalf("exit %d, stderr:\n%s", code, &p.stderr)
	}
	if exists(filepath.Join(c.state, "calls")) {
		t.Error("sbbench ran")
	}
	if got := read(t, old); got != "old\n" || exists(filepath.Join(c.out, "commands.txt")) {
		t.Errorf("the directory changed: latency.jsonl is %q", got)
	}
}

// TestCIBenchFinishedLine checks that a failed run, and one that bench.yml's timeout stops, still
// end commands.txt with the finished line.
func TestCIBenchFinishedLine(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    []string
		signal syscall.Signal // sent to the process group once the first run blocks
		status int
	}{
		{"failed", []string{"FAKE_FAIL=run"}, 0, 1},
		// SIGTERM to the whole process group, as bench.yml's timeout(1) sends it
		{"timed out", []string{"FAKE_FIRST_RUN=block"}, syscall.SIGTERM, 143},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCIBench(t)
			p := c.start(t, c.out, tc.env...)
			if tc.signal != 0 {
				waitFor(t, filepath.Join(c.state, "blocked"), 0)
				if err := syscall.Kill(-p.cmd.Process.Pid, tc.signal); err != nil {
					t.Fatal(err)
				}
			}
			if code := p.wait(t); code != tc.status {
				t.Fatalf("exit %d, want %d\nstderr:\n%s", code, tc.status, &p.stderr)
			}
			cmds := lines(t, filepath.Join(c.out, "commands.txt"))
			if last := cmds[len(cmds)-1]; !regexp.MustCompile(fmt.Sprintf(`^# finished \S+ status=%d$`, tc.status)).MatchString(last) {
				t.Errorf("commands.txt ends with %q", last)
			}
			if exists(filepath.Join(c.out, "report.md")) {
				t.Error("a report was written")
			}
		})
	}
}

// workflowSteps returns each named step's values in a workflow file, such as run and
// timeout-minutes, by step name. It reads one-line values and drops their comments, which is all
// bench.yml needs.
func workflowSteps(t *testing.T, path string) map[string]map[string]string {
	t.Helper()
	steps, name := map[string]map[string]string{}, ""
	kv := regexp.MustCompile(`^([\w-]+): (.+?)(?: #.*)?$`)
	for _, l := range strings.Split(read(t, path), "\n") {
		l = strings.TrimSpace(l)
		if s, ok := strings.CutPrefix(l, "- "); ok { // a new step, or another list item
			l, name = s, ""
		}
		switch m := kv.FindStringSubmatch(l); {
		case m == nil:
		case m[1] == "name":
			name, steps[m[2]] = m[2], map[string]string{}
		case name != "":
			steps[name][m[1]] = m[2]
		}
	}
	return steps
}

// TestBenchWorkflow checks what the bench job may do: read the repository and nothing more, run on
// a pull request only when the job itself changes, and run only actions pinned by commit, at the
// commits ci.yml uses. It also checks that the bench stops itself before the step's time is up.
func TestBenchWorkflow(t *testing.T) {
	t.Parallel()
	yml := read(t, "../.github/workflows/bench.yml")
	for _, want := range []string{
		"\npermissions:\n  contents: read\njobs:\n",
		"\n  pull_request:\n    paths: [.github/workflows/bench.yml, hack/ci-bench.sh, hack/ci-integration.sh, hack/provision.sh, 'cmd/**', 'internal/**', go.mod]\n",
	} {
		if !strings.Contains(yml, want) {
			t.Errorf("bench.yml lacks %q", want)
		}
	}
	if regexp.MustCompile(`:\s*write\b`).MatchString(yml) {
		t.Error("bench.yml grants a write permission")
	}
	uses := regexp.MustCompile(`(?m)^\s+(?:- )?uses: ([\w./-]+)@(\S+)(?: # (v\S+))?$`)
	ci := map[string][]string{}
	for _, m := range uses.FindAllStringSubmatch(read(t, "../.github/workflows/ci.yml"), -1) {
		ci[m[1]] = m[2:]
	}
	got := uses.FindAllStringSubmatch(yml, -1)
	if n := strings.Count(yml, "uses:"); n != len(got) {
		t.Errorf("%d uses: lines, %d of them in the form action@ref # version", n, len(got))
	}
	for _, m := range got {
		if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(m[2]) || m[3] == "" {
			t.Errorf("%q is not pinned by commit with its version beside it", strings.TrimSpace(m[0]))
		}
		if pin, ok := ci[m[1]]; ok && !slices.Equal(pin, m[2:]) {
			t.Errorf("%s is at %q, but ci.yml has it at %q", m[1], m[2:], pin)
		}
	}

	for path, step := range map[string]string{
		"../.github/workflows/bench.yml": "integration test",
		"../.github/workflows/ci.yml":    "dead-VMM integration test, as root",
	} {
		want := map[string]string{
			"integration test":                   `hack/ci-integration.sh '^TestIntegration$/^(runc|crun|runsc)$' TestIntegration`,
			"dead-VMM integration test, as root": `hack/ci-integration.sh '^TestIntegrationFirecrackerDeadVMM$' TestIntegrationFirecrackerDeadVMM`,
		}[step]
		if got := workflowSteps(t, path)[step]["run"]; got != want {
			t.Errorf("%s: step %q runs %q, want %q", path, step, got, want)
		}
	}

	// The runner signals only the step's shell when the step's time is up, never the root
	// processes under sudo. So timeout runs inside sudo, and it must be done, with its grace
	// before SIGKILL, within the step's timeout-minutes.
	bench := workflowSteps(t, "../.github/workflows/bench.yml")["bench"]
	m := regexp.MustCompile(`^sudo timeout -k (\d+)m (\d+)m hack/ci-bench\.sh "\$RUNNER_TEMP/bench"$`).FindStringSubmatch(bench["run"])
	if m == nil {
		t.Fatalf("the bench step runs %q, not sudo timeout -k <grace>m <limit>m hack/ci-bench.sh", bench["run"])
	}
	grace, _ := strconv.Atoi(m[1])
	limit, _ := strconv.Atoi(m[2])
	if step, err := strconv.Atoi(bench["timeout-minutes"]); err != nil || limit+grace >= step {
		t.Errorf("timeout gives the bench %d+%d minutes, but the step's timeout-minutes is %q", limit, grace, bench["timeout-minutes"])
	}
}

// installStep runs a bench.yml step's run line against provision.sh's fakes in p, and returns its
// output.
func installStep(t *testing.T, p *provision, name string) ([]byte, error) {
	t.Helper()
	run := workflowSteps(t, "../.github/workflows/bench.yml")[name]["run"]
	if run == "" {
		t.Fatalf("bench.yml has no step %q with a run line", name)
	}
	// The steps source hack/provision.sh from the checkout. This copy keeps its pins, but puts the
	// state and install directories in p, and takes the sha512 of the fake gVisor release.
	root := t.TempDir()
	write(t, filepath.Join(root, "hack/provision.sh"), read(t, "provision.sh")+
		"STATE='"+p.path("state")+"' BIN='"+p.path("bin")+"' GVISOR_SHA512="+p.vars["GVISOR_SHA512"]+"\n")
	p.write(t, "fakebin/sudo", "#!/bin/sh\necho \"sudo $*\" >> \"$LOG\"\nexec \"$@\"\n")
	cmd := exec.Command("bash", "-e", "-c", run) // as GitHub runs a step
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+p.path("fakebin")+":"+os.Getenv("PATH"), "LOG="+p.path("log"), "SRV="+p.path("srv"))
	return cmd.CombinedOutput()
}

// TestBenchWorkflowInstalls runs the bench job's install steps with provision.sh's fakes. They must
// install runsc, and unpack both images where sbbench looks for them, at provision.sh's own pins.
// A failed pull must fail its step and leave no stamp.
// The runner builds the getppid rootfs the way provision.sh does, from the helper it built.
func TestBenchWorkflowInstallsGetppid(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "bin/sb-getppid-linux-arm64"), "getppid built on the runner\n")
	run := workflowSteps(t, "../.github/workflows/bench.yml")["install the getppid rootfs"]["run"]
	write(t, filepath.Join(root, "hack/provision.sh"), read(t, "provision.sh")+"STATE='"+p.path("state")+"'\n")
	p.write(t, "fakebin/sudo", "#!/bin/sh\nexec \"$@\"\n")
	cmd := exec.Command("bash", "-e", "-c", run)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+p.path("fakebin")+":"+os.Getenv("PATH"), "LOG="+p.path("log"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("step %q: %v\n%s", run, err, out)
	}
	if got := p.read(t, "state/images/getppid/rootfs/sb-getppid"); got != "getppid built on the runner" {
		t.Errorf("sb-getppid = %q", got)
	}
}

func TestBenchWorkflowInstalls(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	pin := p.pins(t, "GVISOR_RELEASE", "PY_IMAGE", "NODE_IMAGE")
	for _, name := range []string{"install runsc", "pull and unpack the images"} {
		if out, err := installStep(t, p, name); err != nil {
			t.Fatalf("step %q: %v\n%s", name, err, out)
		}
	}
	for rel, want := range map[string]string{
		"state/stamps/gvisor":            pin["GVISOR_RELEASE"],
		"state/images/python/rootfs/ref": "docker://" + pin["PY_IMAGE"],
		"state/images/node/rootfs/ref":   "docker://" + pin["NODE_IMAGE"],
		"state/images/python.digest":     strings.SplitN(pin["PY_IMAGE"], "@", 2)[1],
		"state/images/node.digest":       strings.SplitN(pin["NODE_IMAGE"], "@", 2)[1],
	} {
		if got := p.read(t, rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	for _, f := range []string{"bin/runsc", "bin/gvisor-bin/gvisor_sentry"} {
		if !p.exists(f) {
			t.Errorf("%s not installed", f)
		}
	}
	log := lines(t, p.path("log"))
	for _, c := range []struct {
		prefix, sub string
		n           int
	}{
		{"sudo bash -ec ", "", 2}, // each step, as root
		{"curl ", "/release/" + pin["GVISOR_RELEASE"] + "/aarch64/gvisor.tar.bz2", 1},
		{"skopeo copy --override-arch arm64 docker://" + pin["PY_IMAGE"] + " ", "", 1},
		{"skopeo copy --override-arch arm64 docker://" + pin["NODE_IMAGE"] + " ", "", 1},
	} {
		if n := count(log, c.prefix, c.sub); n != c.n {
			t.Errorf("%q%q ran %d times, want %d:\n%s", c.prefix, c.sub, n, c.n, strings.Join(log, "\n"))
		}
	}

	// bash ignores -e in a function that runs before && or ||. A pull that failed there would go on,
	// leave an empty rootfs/ where sbbench looks, and stamp the image as done.
	for name, ref := range map[string]string{"python": "PY_IMAGE", "node": "NODE_IMAGE"} {
		t.Run("failed "+name+" pull", func(t *testing.T) {
			t.Parallel()
			p := newProvision(t)
			// skopeo fails this pull, as a Docker Hub rate limit would
			p.write(t, "fakebin/skopeo", "#!/bin/sh\necho \"skopeo $*\" >> \"$LOG\"\n"+
				`[ "$4" != "docker://`+pin[ref]+`" ] || { echo 'fake skopeo: toomanyrequests' >&2; exit 1; }`+"\n"+
				provisionFakes["skopeo"]+"\n")
			if out, err := installStep(t, p, "pull and unpack the images"); err == nil {
				t.Fatalf("the step passed:\n%s", out)
			}
			for _, rel := range []string{"state/stamps/image-" + name, "state/images/" + name, "state/images/" + name + ".digest"} {
				if p.exists(rel) {
					t.Errorf("%s is there after the failed pull", rel)
				}
			}
		})
	}
}
