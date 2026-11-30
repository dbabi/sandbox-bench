package oci

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	dockerDefaultCommit = "4b8214fc4971e06172938a1f1554ccff6647ee80"
	dockerDefaultSHA256 = "6416b47770785a41ac59073cdc77d9fe98517df2799dc83ef207e622de3053f6"
)

// The embedded profile is upstream's file, byte for byte, and NOTICE names that file.
func TestDockerDefaultPinned(t *testing.T) {
	sum := sha256.Sum256(dockerDefault)
	if got := hex.EncodeToString(sum[:]); got != dockerDefaultSHA256 {
		t.Fatalf("seccomp/default.json sha256 %s, want %s: update NOTICE, the comment on dockerDefault and this test with the file", got, dockerDefaultSHA256)
	}
	notice, err := os.ReadFile("seccomp/NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{dockerDefaultCommit, dockerDefaultSHA256, "Apache License, Version 2.0"} {
		if !strings.Contains(string(notice), s) {
			t.Errorf("NOTICE does not mention %s", s)
		}
	}
}

func resolveDocker(profile []byte, goarch, release string, caps []string) (*seccomp, error) {
	p, err := decodeDocker(profile)
	if err != nil {
		return nil, err
	}
	return p.resolve(goarch, release, caps)
}

// rules returns the rules that name syscall.
func rules(p *seccomp, syscall string) []seccompRule {
	var out []seccompRule
	for _, r := range p.Syscalls {
		if slices.Contains(r.Names, syscall) {
			out = append(out, r)
		}
	}
	return out
}

// allowed reports whether a rule allows syscall whatever its arguments.
func allowed(p *seccomp, syscall string) bool {
	return slices.ContainsFunc(rules(p, syscall), func(r seccompRule) bool {
		return r.Action == "SCMP_ACT_ALLOW" && len(r.Args) == 0
	})
}

func TestResolveDockerDefault(t *testing.T) {
	for _, c := range []struct {
		goarch, archOnly, otherArchOnly string
		arches                          []string
	}{
		{"arm64", "arm_fadvise64_64", "arch_prctl", []string{"SCMP_ARCH_AARCH64", "SCMP_ARCH_ARM"}},
		{"amd64", "arch_prctl", "arm_fadvise64_64", []string{"SCMP_ARCH_X86_64", "SCMP_ARCH_X86", "SCMP_ARCH_X32"}},
	} {
		t.Run(c.goarch, func(t *testing.T) {
			p, err := resolveDocker(dockerDefault, c.goarch, "6.8.0-151-generic", defaultCaps)
			if err != nil {
				t.Fatal(err)
			}
			if p.DefaultAction != "SCMP_ACT_ERRNO" || p.DefaultErrnoRet == nil || *p.DefaultErrnoRet != 1 {
				t.Fatalf("default %s errno %v, want SCMP_ACT_ERRNO with EPERM (1)", p.DefaultAction, p.DefaultErrnoRet)
			}
			if !slices.Equal(p.Architectures, c.arches) {
				t.Errorf("architectures %v, want %v", p.Architectures, c.arches)
			}
			// ptrace is allowed from kernel 4.8 on, without CAP_SYS_PTRACE.
			for _, s := range []string{"read", "execve", "ptrace", c.archOnly} {
				if !allowed(p, s) {
					t.Errorf("%s is not allowed", s)
				}
			}
			if len(rules(p, c.otherArchOnly)) != 0 {
				t.Errorf("%s is in the %s profile", c.otherArchOnly, c.goarch)
			}
			// The spec grants none of the capabilities that unlock these.
			for _, s := range []string{"chroot", "mount", "reboot", "bpf", "kcmp", "init_module"} {
				if len(rules(p, s)) != 0 {
					t.Errorf("%s is in the profile, but the spec does not grant its capability", s)
				}
			}
			// Without CAP_SYS_ADMIN, clone may not make namespaces, and clone3 fails with ENOSYS
			// so that libc falls back to clone.
			cl := rules(p, "clone")
			if len(cl) != 1 || len(cl[0].Args) != 1 || cl[0].Args[0].Op != "SCMP_CMP_MASKED_EQ" || cl[0].Args[0].Index != 0 {
				t.Errorf("clone rules %+v, want one with a flags mask on argument 0", cl)
			}
			c3 := rules(p, "clone3")
			if len(c3) != 1 || c3[0].Action != "SCMP_ACT_ERRNO" || c3[0].ErrnoRet == nil || *c3[0].ErrnoRet != 38 {
				t.Errorf("clone3 rules %+v, want SCMP_ACT_ERRNO with ENOSYS (38)", c3)
			}
		})
	}
}

// Docker's conditions, on the real profile: a kernel, an arch and capabilities change it.
func TestResolveDockerDefaultConditions(t *testing.T) {
	old, err := resolveDocker(dockerDefault, "arm64", "4.4.0-210-generic", defaultCaps)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules(old, "ptrace")) != 0 {
		t.Error("ptrace is allowed on kernel 4.4; Docker allows it from 4.8 on")
	}
	admin, err := resolveDocker(dockerDefault, "arm64", "6.8", append(slices.Clone(defaultCaps), "CAP_SYS_ADMIN"))
	if err != nil {
		t.Fatal(err)
	}
	if !allowed(admin, "mount") || !allowed(admin, "clone") || !allowed(admin, "clone3") {
		t.Error("CAP_SYS_ADMIN must allow mount, clone and clone3 without conditions")
	}
	if len(rules(admin, "clone")) != 1 || len(rules(admin, "clone3")) != 1 {
		t.Errorf("with CAP_SYS_ADMIN the clone mask and the clone3 ENOSYS rules must be gone: %+v %+v", rules(admin, "clone"), rules(admin, "clone3"))
	}
}

// Each condition of Docker's format, one rule apiece. The rule name says which must survive.
func TestResolveDockerFilters(t *testing.T) {
	profile := []byte(`{"defaultAction": "SCMP_ACT_ERRNO", "syscalls": [
		{"names": ["plain"], "action": "SCMP_ACT_ALLOW", "comment": "no conditions"},
		{"names": ["inc_arch"], "action": "SCMP_ACT_ALLOW", "includes": {"arches": ["amd64", "x32"]}},
		{"names": ["inc_caps_all"], "action": "SCMP_ACT_ALLOW", "includes": {"caps": ["CAP_KILL", "CAP_SYS_ADMIN"]}},
		{"names": ["inc_cap"], "action": "SCMP_ACT_ALLOW", "includes": {"caps": ["CAP_KILL"]}},
		{"names": ["inc_kernel"], "action": "SCMP_ACT_ALLOW", "includes": {"minKernel": "5.10"}},
		{"names": ["exc_arch"], "action": "SCMP_ACT_ALLOW", "excludes": {"arches": ["arm64"]}},
		{"names": ["exc_caps_any"], "action": "SCMP_ACT_ALLOW", "excludes": {"caps": ["CAP_SYS_ADMIN", "CAP_KILL"]}},
		{"names": ["exc_kernel"], "action": "SCMP_ACT_ALLOW", "excludes": {"minKernel": "5.10"}},
		{"names": ["both"], "action": "SCMP_ACT_ERRNO", "errnoRet": 38, "includes": {"arches": ["arm64"]}, "excludes": {"caps": ["CAP_SYS_ADMIN"]},
		 "args": [{"index": 1, "value": 255, "valueTwo": 1, "op": "SCMP_CMP_MASKED_EQ"}]}
	]}`)
	for _, c := range []struct {
		goarch, kernel string
		caps           []string
		want           []string
	}{
		{"arm64", "6.8.0", []string{"CAP_KILL"}, []string{"plain", "inc_cap", "inc_kernel", "both"}},
		{"amd64", "5.4.0", nil, []string{"plain", "inc_arch", "exc_arch", "exc_caps_any", "exc_kernel"}},
		{"amd64", "5.10", []string{"CAP_KILL", "CAP_SYS_ADMIN"}, []string{"plain", "inc_arch", "inc_caps_all", "inc_cap", "inc_kernel", "exc_arch"}},
	} {
		p, err := resolveDocker(profile, c.goarch, c.kernel, c.caps)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range p.Syscalls {
			got = append(got, r.Names...)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s, kernel %s, caps %v: rules %v, want %v", c.goarch, c.kernel, c.caps, got, c.want)
		}
		if b := rules(p, "both"); len(b) == 1 {
			r := b[0]
			if r.Action != "SCMP_ACT_ERRNO" || r.ErrnoRet == nil || *r.ErrnoRet != 38 ||
				!slices.Equal(r.Args, []seccompArg{{Index: 1, Value: 255, ValueTwo: 1, Op: "SCMP_CMP_MASKED_EQ"}}) {
				t.Errorf("rule not passed through as is: %+v", r)
			}
		}
	}
}

func TestResolveDockerRejects(t *testing.T) {
	for _, c := range []struct{ name, profile, goarch, kernel, want string }{
		{"arch", `{"defaultAction": "SCMP_ACT_ERRNO"}`, "riscv64", "6.8", "GOARCH"},
		{"kernel release", `{"defaultAction": "SCMP_ACT_ERRNO"}`, "arm64", "Linux", "kernel release"},
		{"unknown field", `{"defaultAction": "SCMP_ACT_ERRNO", "flags": ["SECCOMP_FILTER_FLAG_LOG"]}`, "arm64", "6.8", "flags"},
		{"unknown rule field", `{"defaultAction": "SCMP_ACT_ERRNO", "syscalls": [{"name": "read", "action": "SCMP_ACT_ALLOW"}]}`, "arm64", "6.8", "name"},
		{"no default action", `{"syscalls": []}`, "arm64", "6.8", "defaultAction"},
		{"bad minKernel", `{"defaultAction": "SCMP_ACT_ERRNO", "syscalls": [{"names": ["x"], "action": "SCMP_ACT_ALLOW", "includes": {"minKernel": "four"}}]}`, "arm64", "6.8", "minKernel"},
	} {
		_, err := resolveDocker([]byte(c.profile), c.goarch, c.kernel, defaultCaps)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error about %s", c.name, err, c.want)
		}
	}
}

func fixKernel(t *testing.T, release string, err error) {
	t.Helper()
	old := kernelRelease
	kernelRelease = func() (string, error) { return release, err }
	t.Cleanup(func() { kernelRelease = old })
}

func TestSpecSeccomp(t *testing.T) {
	if _, ok := seccompArches[runtime.GOARCH]; !ok {
		t.Skipf("no seccomp profile for GOARCH %s", runtime.GOARCH)
	}
	fixKernel(t, "6.8.0-151-generic\n", nil) // as /proc/sys/kernel/osrelease has it
	o := Options{Rootfs: "/r", Args: []string{"sleep", "inf"}}
	var s struct {
		Linux map[string]json.RawMessage
	}
	b, err := Spec(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Linux["seccomp"]; ok {
		t.Fatal("a spec without Options.Seccomp has a seccomp profile")
	}
	o.Seccomp = "default"
	if b, err = Spec(o); err != nil {
		t.Fatal(err)
	}
	var p struct{ Linux struct{ Seccomp *seccomp } }
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	want, err := resolveDocker(dockerDefault, runtime.GOARCH, "6.8", defaultCaps)
	if err != nil {
		t.Fatal(err)
	}
	if p.Linux.Seccomp == nil || p.Linux.Seccomp.DefaultAction != "SCMP_ACT_ERRNO" ||
		!slices.Equal(p.Linux.Seccomp.Architectures, want.Architectures) || len(p.Linux.Seccomp.Syscalls) != len(want.Syscalls) {
		t.Fatalf("linux.seccomp is not Docker's default for %s: %s", runtime.GOARCH, b)
	}
	if err := CheckSeccomp("default"); err != nil {
		t.Fatal(err)
	}
	o.Seccomp = "unconfined"
	if _, err := Spec(o); err == nil || !strings.Contains(err.Error(), "unknown seccomp profile") {
		t.Fatalf("want an unknown profile error, got %v", err)
	}
}

func TestCheckSeccompNoKernel(t *testing.T) {
	fixKernel(t, "", errors.New("no /proc here"))
	if err := CheckSeccomp("default"); err == nil || !strings.Contains(err.Error(), "no /proc here") {
		t.Fatalf("want the kernel release error, got %v", err)
	}
}
