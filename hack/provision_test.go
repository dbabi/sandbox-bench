package hack

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// These tests run provision.sh on the test machine, never in the VM. They source it, point its
// state, install dir and sb-init at temp paths, and put fakes first on PATH for every command
// that would change the system or use the network. Each fake logs its arguments.

// provisionFakes maps a command to the sh body of its fake. Each fake first logs "<command> <args>" to $LOG.
var provisionFakes = map[string]string{
	// curl -fsSL -o <dest> <url> serves $SRV/<url basename>. A <basename>.cut marker next to it cuts
	// the transfer short, like a dropped connection: 10 bytes, then curl's partial-file exit code.
	"curl": `out= url=
while [ $# -gt 0 ]; do case $1 in -o) out=$2; shift ;; -*) ;; *) url=$1 ;; esac; shift; done
src=$SRV/${url##*/}
[ -f "$src" ] || exit 22
if [ -e "$src.cut" ]; then head -c 10 "$src" > "$out"; exit 18; fi
cp "$src" "$out"`,
	// skopeo copy --override-arch arm64 docker://<ref> oci:<dir>:latest records the ref it copied.
	"skopeo": `dir=${5#oci:}; dir=${dir%:latest}; mkdir -p "$dir"; echo "$4" > "$dir/ref"`,
	// umoci unpack --image <dir>:latest <bundle>. Like umoci, it makes rootfs/ before it can fail.
	"umoci": `mkdir -p "$4/rootfs"; [ ! -e "$SRV/umoci.fail" ] || exit 1; cp "${3%:latest}/ref" "$4/rootfs/ref"`,
	// git -C <dir> init|fetch|checkout: checkout leaves the fetched commit in <dir>/commit.
	"git":        `case $3 in fetch) echo "$8" > "$2/.fetched" ;; checkout) mv "$2/.fetched" "$2/commit" ;; esac`,
	"unsquashfs": `mkdir -p "$3/sbin"`,                                                           // -q -d <dir> <squashfs>
	"truncate":   `: > "$3"`,                                                                     // -s 1G <image>
	"mkfs.ext4":  `[ -x "$3/sbin/sb-agent" ] && cat "$3/sbin/sb-init" "$3/sbin/sb-agent" > "$5"`, // -q -d <dir> -F <image>: init, then the executable agent
	"runc":       `echo runc version test`,
	"crun":       `echo crun version test`,
	"apt-get":    ``,
	"apt-mark":   ``,
	"systemctl":  ``,
	"snap":       ``,
}

// Test pins name the served files, so the script's real pins stay untouched.
const (
	gvisorRelease = "test.1"
	fcVersion     = "v0.0.1-test"
	fcKernel      = "vmlinux-test"
)

type provision struct {
	dir  string            // fakes, served files, state and install dir
	vars map[string]string // shell assignments made after sourcing provision.sh
}

func newProvision(t *testing.T) *provision {
	t.Helper()
	for _, c := range []string{"bash", "tar", "bzip2", "sha256sum", "sha512sum"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skipf("needs %s: %v", c, err)
		}
	}
	p := &provision{dir: t.TempDir()}
	for name, body := range provisionFakes {
		p.write(t, "fakebin/"+name, "#!/bin/sh\necho \""+name+" $*\" >> \"$LOG\"\n"+body+"\n")
	}
	p.write(t, "sb-init", "#!/bin/sh\necho init v1\n")
	p.write(t, "sb-agent-linux-arm64", "agent v1\n") // the names in the VM, which the build hint is made from
	p.write(t, "sb-getppid-linux-arm64", "getppid v1\n")
	p.write(t, "build/runsc", "#!/bin/sh\necho 'runsc version release-"+gvisorRelease+"'\necho 'spec: 1.2.1'\n")
	p.write(t, "build/gvisor-bin/gvisor_sentry", "#!/bin/sh\n")
	fc := "release-" + fcVersion + "-aarch64"
	p.write(t, "build/"+fc+"/firecracker-"+fcVersion+"-aarch64", "#!/bin/sh\necho 'Firecracker "+fcVersion+"'\n")
	p.tar(t, "srv/gvisor.tar.bz2", "-cjf", "runsc", "gvisor-bin")
	p.tar(t, "srv/firecracker-"+fcVersion+"-aarch64.tgz", "-czf", fc)
	p.vars = map[string]string{
		"STATE": p.path("state"), "BIN": p.path("bin"), "SB_INIT": p.path("sb-init"), "SB_AGENT": p.path("sb-agent-linux-arm64"), "SB_GETPPID": p.path("sb-getppid-linux-arm64"),
		"GVISOR_RELEASE": gvisorRelease, "FC_VERSION": fcVersion, "FC_KERNEL": fcKernel,
		"GVISOR_SHA512":      p.sum(t, sha512.New, "srv/gvisor.tar.bz2"),
		"FC_SHA256":          p.sum(t, sha256.New, "srv/firecracker-"+fcVersion+"-aarch64.tgz"),
		"FC_KERNEL_SHA256":   p.serve(t, fcKernel, "kernel"),
		"FC_SQUASHFS_SHA256": p.serve(t, "ubuntu-24.04.squashfs", "squashfs"),
	}
	if err := os.MkdirAll(p.path("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *provision) path(rel string) string { return filepath.Join(p.dir, rel) }

func (p *provision) write(t *testing.T, rel, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p.path(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.path(rel), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (p *provision) read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(p.path(rel))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func (p *provision) exists(rel string) bool {
	_, err := os.Stat(p.path(rel))
	return err == nil
}

// tar packs files from build/ into an archive, as a release would ship them.
func (p *provision) tar(t *testing.T, rel, mode string, files ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p.path(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("tar", append([]string{mode, p.path(rel), "-C", p.path("build")}, files...)...)
	cmd.Env = append(os.Environ(), "COPYFILE_DISABLE=1") // no macOS ._ files
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
}

func (p *provision) sum(t *testing.T, h func() hash.Hash, rel string) string {
	t.Helper()
	b, err := os.ReadFile(p.path(rel))
	if err != nil {
		t.Fatal(err)
	}
	s := h()
	s.Write(b)
	return hex.EncodeToString(s.Sum(nil))
}

// serve puts a file where the fake curl finds it and returns its sha256.
func (p *provision) serve(t *testing.T, name, content string) string {
	t.Helper()
	p.write(t, "srv/"+name, content)
	s := sha256.Sum256([]byte(content))
	return hex.EncodeToString(s[:])
}

// bash runs a script after sourcing provision.sh, with the fakes first on PATH.
// The script name goes in $1, not $0, so provision.sh does not run main by itself.
func (p *provision) bash(t *testing.T, script string, args ...string) (string, error) {
	t.Helper()
	abs, err := filepath.Abs("provision.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{"-c", `source "$1"; shift; ` + script, "bash", abs}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+p.path("fakebin")+":"+p.path("bin")+":"+os.Getenv("PATH"),
		"LOG="+p.path("log"), "SRV="+p.path("srv"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// try runs provision.sh's main with p.vars and returns the commands the fakes saw.
func (p *provision) try(t *testing.T) (log []string, out string, err error) {
	t.Helper()
	keys := make([]string, 0, len(p.vars))
	for k := range p.vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "='" + strings.ReplaceAll(p.vars[k], "'", `'\''`) + "'\n")
	}
	b.WriteString("main\n")
	if err := os.Remove(p.path("log")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	out, err = p.bash(t, b.String())
	l, _ := os.ReadFile(p.path("log"))
	return strings.Split(strings.TrimSpace(string(l)), "\n"), out, err
}

func (p *provision) run(t *testing.T) []string {
	t.Helper()
	log, out, err := p.try(t)
	if err != nil {
		t.Fatalf("provision.sh: %v\n%s", err, out)
	}
	return log
}

// pins returns provision.sh's own values for the named variables.
func (p *provision) pins(t *testing.T, names ...string) map[string]string {
	t.Helper()
	out, err := p.bash(t, `for v; do printf '%s=%s\n' "$v" "${!v}"; done`, names...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	m := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		k, v, _ := strings.Cut(l, "=")
		m[k] = v
	}
	return m
}

// count returns how many logged commands start with prefix and contain sub.
func count(log []string, prefix, sub string) int {
	n := 0
	for _, l := range log {
		if strings.HasPrefix(l, prefix) && strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func TestProvisionPinsAreExact(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"GVISOR_SHA512":      `^[0-9a-f]{128}$`,
		"FC_SHA256":          `^[0-9a-f]{64}$`,
		"FC_KERNEL_SHA256":   `^[0-9a-f]{64}$`,
		"FC_SQUASHFS_SHA256": `^[0-9a-f]{64}$`,
		"FLAMEGRAPH_COMMIT":  `^[0-9a-f]{40}$`,
		"PY_IMAGE":           `^docker\.io/library/python@sha256:[0-9a-f]{64}$`,
		"NODE_IMAGE":         `^docker\.io/library/node@sha256:[0-9a-f]{64}$`,
		"RUNC_VERSION":       `^[0-9][^ =]*-[^ =]+$`,
		"CRUN_VERSION":       `^[0-9][^ =]*-[^ =]+$`,
	}
	names := make([]string, 0, len(want))
	for k := range want {
		names = append(names, k)
	}
	got := newProvision(t).pins(t, names...)
	for k, re := range want {
		if !regexp.MustCompile(re).MatchString(got[k]) {
			t.Errorf("%s=%q, want %s", k, got[k], re)
		}
	}
}

func TestProvisionInstallsPinsThenSkips(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	pin := p.pins(t, "PY_IMAGE", "NODE_IMAGE", "FLAMEGRAPH_COMMIT")
	p.run(t)
	_, pyDigest, _ := strings.Cut(pin["PY_IMAGE"], "@")
	for rel, want := range map[string]string{
		"bin/runsc":                              "#!/bin/sh\necho 'runsc version release-" + gvisorRelease + "'\necho 'spec: 1.2.1'",
		"bin/firecracker":                        "#!/bin/sh\necho 'Firecracker " + fcVersion + "'",
		"state/fc/vmlinux":                       "kernel",
		"state/fc/rootfs.ext4":                   "#!/bin/sh\necho init v1\nagent v1",
		"state/images/python/rootfs/ref":         "docker://" + pin["PY_IMAGE"],
		"state/images/node/rootfs/ref":           "docker://" + pin["NODE_IMAGE"],
		"state/images/python.digest":             pyDigest,
		"state/FlameGraph/commit":                pin["FLAMEGRAPH_COMMIT"],
		"state/images/getppid/rootfs/sb-getppid": "getppid v1",
	} {
		if got := p.read(t, rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if !p.exists("bin/gvisor-bin/gvisor_sentry") {
		t.Error("gvisor-bin not installed")
	}
	log := p.run(t)
	for _, c := range []string{"curl ", "skopeo ", "umoci ", "git ", "unsquashfs ", "mkfs.ext4 "} {
		if n := count(log, c, ""); n != 0 {
			t.Errorf("a run after a complete one ran %q %d times:\n%s", c, n, strings.Join(log, "\n"))
		}
	}
}

func TestProvisionStopsUpgradesAndHoldsRuntimes(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	pin := p.pins(t, "RUNC_VERSION", "CRUN_VERSION")
	log := p.run(t)
	mask, apt := -1, -1
	for i := len(log) - 1; i >= 0; i-- {
		if strings.HasPrefix(log[i], "systemctl mask --now ") {
			mask = i
		}
		if strings.HasPrefix(log[i], "apt-get ") {
			apt = i
		}
	}
	if mask < 0 || mask > apt {
		t.Fatalf("background upgrades not masked before apt-get runs:\n%s", strings.Join(log, "\n"))
	}
	for _, u := range []string{"apt-daily.timer", "apt-daily-upgrade.timer", "apt-daily.service",
		"apt-daily-upgrade.service", "unattended-upgrades.service"} {
		if !strings.Contains(log[mask]+" ", " "+u+" ") {
			t.Errorf("%s not masked: %s", u, log[mask])
		}
	}
	for _, c := range [][2]string{
		{"apt-get install ", " runc=" + pin["RUNC_VERSION"] + " "},
		{"apt-get install ", " crun=" + pin["CRUN_VERSION"] + " "},
		{"apt-mark hold runc crun", ""},
		{"snap refresh --hold", ""},
	} {
		if count(log, c[0], c[1]) != 1 {
			t.Errorf("no %q%q:\n%s", c[0], c[1], strings.Join(log, "\n"))
		}
	}
}

func TestProvisionRejectsWrongDownload(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	p.serve(t, fcKernel, "another kernel") // the pin still names the first one
	_, out, err := p.try(t)
	if err == nil {
		t.Fatal("a kernel that does not match its pin was accepted")
	}
	if !strings.Contains(out, "pinned "+p.vars["FC_KERNEL_SHA256"]) {
		t.Errorf("no checksum error:\n%s", out)
	}
	if p.exists("state/fc/vmlinux") {
		t.Error("the wrong kernel was installed")
	}
}

func TestProvisionRedoesInterruptedSteps(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	// What the old script left after a cut-off run, and then trusted: a truncated kernel,
	// a rootfs/ that umoci made before it failed, and a clone that never finished.
	p.write(t, "state/fc/vmlinux", "kern")
	p.write(t, "state/images/python/rootfs/.partial", "")
	p.write(t, "state/FlameGraph/.partial", "")
	pin := p.pins(t, "FLAMEGRAPH_COMMIT")
	p.run(t)
	if got := p.read(t, "state/fc/vmlinux"); got != "kernel" {
		t.Errorf("vmlinux = %q", got)
	}
	if p.exists("state/images/python/rootfs/.partial") || p.exists("state/FlameGraph/.partial") {
		t.Error("a half-finished bundle or clone was kept")
	}
	if got := p.read(t, "state/FlameGraph/commit"); got != pin["FLAMEGRAPH_COMMIT"] {
		t.Errorf("FlameGraph at %q", got)
	}

	// A dropped kernel download fails the run and leaves no vmlinux.
	if err := os.Remove(p.path("state/fc/vmlinux")); err != nil {
		t.Fatal(err)
	}
	p.write(t, "srv/"+fcKernel+".cut", "")
	if _, _, err := p.try(t); err == nil {
		t.Fatal("a cut-off download was accepted")
	}
	if p.exists("state/fc/vmlinux") {
		t.Error("a cut-off download sits at vmlinux")
	}
	if err := os.Remove(p.path("srv/" + fcKernel + ".cut")); err != nil {
		t.Fatal(err)
	}

	// An unpack that fails halfway keeps the old bundle, and the next run pulls the image again.
	old := p.read(t, "state/images/python/rootfs/ref")
	p.vars["PY_IMAGE"] = "docker.io/library/python@sha256:" + strings.Repeat("1", 64)
	p.write(t, "srv/umoci.fail", "")
	if _, _, err := p.try(t); err == nil {
		t.Fatal("a failed unpack was accepted")
	}
	if got := p.read(t, "state/images/python/rootfs/ref"); got != old {
		t.Errorf("after a failed unpack the bundle is %q, want the old %q", got, old)
	}
	if err := os.Remove(p.path("srv/umoci.fail")); err != nil {
		t.Fatal(err)
	}
	log := p.run(t)
	if n := count(log, "skopeo copy ", "docker://"+p.vars["PY_IMAGE"]+" "); n != 1 {
		t.Errorf("python pulled %d times after the failed unpack:\n%s", n, strings.Join(log, "\n"))
	}
	if n := count(log, "curl ", "/"+fcKernel); n != 0 {
		t.Errorf("a verified kernel was downloaded again %d times", n)
	}
	if got := p.read(t, "state/images/python/rootfs/ref"); got != "docker://"+p.vars["PY_IMAGE"] {
		t.Errorf("python bundle from %q", got)
	}
}

func TestProvisionReinstallsWhatDiffersFromPins(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	p.run(t)
	p.write(t, "bin/runsc", "#!/bin/sh\necho 'runsc version release-old'\n")
	p.write(t, "bin/firecracker", "#!/bin/sh\necho 'Firecracker v0.0.0'\n")
	p.write(t, "sb-init", "#!/bin/sh\necho init v2\n")
	p.vars["FLAMEGRAPH_COMMIT"] = strings.Repeat("2", 40)
	log := p.run(t)
	for _, c := range []struct {
		prefix, sub string
		n           int
	}{
		{"curl ", "/gvisor.tar.bz2", 1},
		{"curl ", "/firecracker-" + fcVersion + "-aarch64.tgz", 1},
		{"curl ", "/" + fcKernel, 0},           // verified, so kept
		{"curl ", "/ubuntu-24.04.squashfs", 0}, // cached and verified, so not downloaded again
		{"mkfs.ext4 ", "", 1},                  // rebuilt for the new sb-init
		{"git ", " " + p.vars["FLAMEGRAPH_COMMIT"], 1},
		{"skopeo ", "", 0},
	} {
		if got := count(log, c.prefix, c.sub); got != c.n {
			t.Errorf("%q%q ran %d times, want %d:\n%s", c.prefix, c.sub, got, c.n, strings.Join(log, "\n"))
		}
	}
	for rel, want := range map[string]string{
		"bin/runsc":               "release-" + gvisorRelease,
		"bin/firecracker":         "Firecracker " + fcVersion,
		"state/fc/rootfs.ext4":    "init v2",
		"state/FlameGraph/commit": p.vars["FLAMEGRAPH_COMMIT"],
	} {
		if got := p.read(t, rel); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want %q in it", rel, got, want)
		}
	}
}

// A new agent build rebuilds the rootfs from the cached squashfs, and downloads nothing.
func TestProvisionRebuildsRootfsForNewAgent(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	p.run(t)
	p.write(t, "sb-agent-linux-arm64", "agent v2\n")
	log := p.run(t)
	for _, c := range []struct {
		prefix string
		n      int
	}{{"unsquashfs ", 1}, {"mkfs.ext4 ", 1}, {"curl ", 0}, {"skopeo ", 0}} {
		if got := count(log, c.prefix, ""); got != c.n {
			t.Errorf("%q ran %d times, want %d:\n%s", c.prefix, got, c.n, strings.Join(log, "\n"))
		}
	}
	if got := p.read(t, "state/fc/rootfs.ext4"); got != "#!/bin/sh\necho init v1\nagent v2" {
		t.Errorf("rootfs.ext4 = %q", got)
	}
}

// A new getppid helper rebuilds only its rootfs, and the rootfs holds the helper, executable,
// and the bundle's mount points.
func TestProvisionRebuildsGetppidRootfs(t *testing.T) {
	t.Parallel()
	p := newProvision(t)
	p.run(t)
	p.write(t, "sb-getppid-linux-arm64", "getppid v2\n")
	log := p.run(t)
	if n := count(log, "unsquashfs ", ""); n != 0 {
		t.Errorf("a new helper rebuilt the Firecracker rootfs:\n%s", strings.Join(log, "\n"))
	}
	if got := p.read(t, "state/images/getppid/rootfs/sb-getppid"); got != "getppid v2" {
		t.Errorf("sb-getppid = %q", got)
	}
	fi, err := os.Stat(p.path("state/images/getppid/rootfs/sb-getppid"))
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("sb-getppid mode %v, %v", fi, err)
	}
	for _, d := range []string{"proc", "dev", "sys", "tmp"} {
		if !p.exists("state/images/getppid/rootfs/" + d) {
			t.Errorf("no mount point /%s", d)
		}
	}
}

// Without the agent or the getppid helper, provisioning stops before it runs anything, and
// names the build command.
func TestProvisionNeedsAgent(t *testing.T) {
	t.Parallel()
	for _, b := range []string{"sb-agent", "sb-getppid"} {
		p := newProvision(t)
		if err := os.Remove(p.path(b + "-linux-arm64")); err != nil {
			t.Fatal(err)
		}
		log, out, err := p.try(t)
		if err == nil || !strings.Contains(out, "go build -trimpath -buildvcs=false -o bin/"+b+"-linux-arm64 ./cmd/"+b) {
			t.Fatalf("no %s: err %v, output:\n%s", b, err, out)
		}
		if ran := strings.Join(log, "\n"); ran != "" {
			t.Errorf("no %s: commands ran before the check:\n%s", b, ran)
		}
	}
}
