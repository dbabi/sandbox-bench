package oci

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
)

// dockerDefault is Docker's default seccomp profile, unmodified: seccomp/default.json of
// github.com/moby/profiles at commit 4b8214fc4971e06172938a1f1554ccff6647ee80 (tag
// seccomp/v0.3.0), fetched from
// https://raw.githubusercontent.com/moby/profiles/4b8214fc4971e06172938a1f1554ccff6647ee80/seccomp/default.json
// It is Apache-2.0, Copyright The Moby Authors; seccomp/NOTICE has the details.
//
//go:embed seccomp/default.json
var dockerDefault []byte

// seccomp is the OCI linux.seccomp section.
type seccomp struct {
	DefaultAction   string        `json:"defaultAction"`
	DefaultErrnoRet *uint         `json:"defaultErrnoRet,omitempty"`
	Architectures   []string      `json:"architectures,omitempty"`
	Syscalls        []seccompRule `json:"syscalls,omitempty"`
}

// seccompRule applies Action to the named syscalls when their arguments match Args.
type seccompRule struct {
	Names    []string     `json:"names"`
	Action   string       `json:"action"`
	ErrnoRet *uint        `json:"errnoRet,omitempty"`
	Args     []seccompArg `json:"args,omitempty"`
}

type seccompArg struct {
	Index    uint   `json:"index"`
	Value    uint64 `json:"value"`
	ValueTwo uint64 `json:"valueTwo,omitempty"`
	Op       string `json:"op"`
}

// dockerProfile is Docker's profile format. It is not OCI: it lists the architectures per
// native arch, and its rules carry conditions on the arch, the container's capabilities and
// the kernel, which Docker resolves each time it creates a container.
type dockerProfile struct {
	DefaultAction   string `json:"defaultAction"`
	DefaultErrnoRet *uint  `json:"defaultErrnoRet"`
	ArchMap         []struct {
		Arch      string   `json:"architecture"`
		SubArches []string `json:"subArchitectures"`
	} `json:"archMap"`
	Syscalls []dockerRule `json:"syscalls"`
}

type dockerRule struct {
	seccompRule
	Comment  string        `json:"comment"`
	Includes *dockerFilter `json:"includes"`
	Excludes *dockerFilter `json:"excludes"`
}

type dockerFilter struct {
	Caps      []string `json:"caps"`
	Arches    []string `json:"arches"`
	MinKernel string   `json:"minKernel"` // "<version>.<major revision>", such as "4.8"
}

// seccompArches maps GOARCH to the arch name in Docker's rules and to the libseccomp arch
// that picks the archMap entry, as moby/profiles maps them (goToNative, nativeToSeccomp).
var seccompArches = map[string]struct{ native, scmp string }{
	"amd64": {"amd64", "SCMP_ARCH_X86_64"},
	"arm64": {"arm64", "SCMP_ARCH_AARCH64"},
}

func decodeDocker(profile []byte) (*dockerProfile, error) {
	var p dockerProfile
	d := json.NewDecoder(bytes.NewReader(profile))
	d.DisallowUnknownFields() // a field this converter does not handle must not vanish silently
	if err := d.Decode(&p); err != nil {
		return nil, fmt.Errorf("seccomp profile: %w", err)
	}
	if p.DefaultAction == "" {
		return nil, errors.New("seccomp profile: no defaultAction")
	}
	return &p, nil
}

// resolve turns a profile in Docker's format into an OCI linux.seccomp section, the way
// Docker's setupSeccomp does (moby/profiles seccomp/seccomp_linux.go). It keeps the archMap
// entry for goarch, and the rules whose conditions hold for goarch, for a container whose
// bounding capability set is caps, and for a kernel whose release (uname -r) is release.
// The result shares its rules with p.
func (p *dockerProfile) resolve(goarch, release string, caps []string) (*seccomp, error) {
	arch, ok := seccompArches[goarch]
	if !ok {
		return nil, fmt.Errorf("seccomp: no profile arch for GOARCH %q (have amd64 and arm64)", goarch)
	}
	var kernel [2]int
	if _, err := fmt.Sscanf(release, "%d.%d", &kernel[0], &kernel[1]); err != nil {
		return nil, fmt.Errorf("seccomp: kernel release %q: %w", release, err)
	}
	out := &seccomp{DefaultAction: p.DefaultAction, DefaultErrnoRet: p.DefaultErrnoRet}
	for _, a := range p.ArchMap {
		if a.Arch == arch.scmp {
			out.Architectures = append([]string{a.Arch}, a.SubArches...)
			break
		}
	}
	for _, r := range p.Syscalls {
		keep, err := r.applies(arch.native, caps, kernel)
		if err != nil {
			return nil, err
		}
		if keep {
			out.Syscalls = append(out.Syscalls, r.seccompRule)
		}
	}
	return out, nil
}

// applies reports whether Docker keeps the rule: no exclude condition holds, and every include
// condition does. One excluded capability in caps drops the rule; included ones must all be in caps.
func (r dockerRule) applies(arch string, caps []string, kernel [2]int) (bool, error) {
	has := func(c string) bool { return slices.Contains(caps, c) }
	if x := r.Excludes; x != nil {
		if slices.Contains(x.Arches, arch) || slices.ContainsFunc(x.Caps, has) {
			return false, nil
		}
		if x.MinKernel != "" {
			newer, err := atLeast(kernel, x.MinKernel)
			if err != nil || newer {
				return false, err
			}
		}
	}
	if in := r.Includes; in != nil {
		if len(in.Arches) > 0 && !slices.Contains(in.Arches, arch) {
			return false, nil
		}
		for _, c := range in.Caps {
			if !has(c) {
				return false, nil
			}
		}
		if in.MinKernel != "" {
			newer, err := atLeast(kernel, in.MinKernel)
			if err != nil || !newer {
				return false, err
			}
		}
	}
	return true, nil
}

// atLeast reports whether kernel is at least version v. Like Docker, it compares the
// version and the major revision only.
func atLeast(kernel [2]int, v string) (bool, error) {
	var m [2]int
	if _, err := fmt.Sscanf(v, "%d.%d", &m[0], &m[1]); err != nil {
		return false, fmt.Errorf("seccomp profile: minKernel %q: %w", v, err)
	}
	return slices.Compare(kernel[:], m[:]) >= 0, nil
}

// kernelRelease returns the running kernel's release, as uname -r prints it. Docker checks
// minKernel conditions against it. It is a variable so tests can fix it.
var kernelRelease = func() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return string(b), err
}

// CheckSeccomp reports whether Spec can add the named seccomp profile on this machine. The
// only name is "default": Docker's default profile, resolved as Docker would resolve it for
// a container with the capabilities Spec grants, on this machine's arch and kernel.
func CheckSeccomp(name string) error {
	_, err := seccompProfile(name)
	return err
}

// decodedDefault decodes dockerDefault once. Decoding is most of the work of a resolve, and
// Spec runs once per sandbox start.
var decodedDefault = sync.OnceValues(func() (*dockerProfile, error) { return decodeDocker(dockerDefault) })

func seccompProfile(name string) (*seccomp, error) {
	if name != "default" {
		return nil, fmt.Errorf("unknown seccomp profile %q: the only one is default (Docker's)", name)
	}
	p, err := decodedDefault()
	if err != nil {
		return nil, err
	}
	rel, err := kernelRelease()
	if err != nil {
		return nil, fmt.Errorf("seccomp: kernel release: %w", err)
	}
	return p.resolve(runtime.GOARCH, rel, defaultCaps)
}
