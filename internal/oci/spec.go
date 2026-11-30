// Package oci writes minimal OCI runtime bundles. The spec mirrors the defaults of
// `runc spec`, plus a network namespace with no interfaces and a tmpfs /tmp, so runc,
// crun and runsc all get the same sandbox shape. Like `runc spec`, it has no seccomp
// profile unless Options.Seccomp names one.
package oci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Options describe one sandbox.
type Options struct {
	Rootfs      string   // absolute path; shared read-only by every sandbox
	Args        []string // init process
	Env         []string
	CgroupsPath string // e.g. /sandbox-bench/<id>
	Hostname    string
	Seccomp     string // seccomp profile: "" for none, "default" for Docker's (see CheckSeccomp)
}

type spec struct {
	OCIVersion string  `json:"ociVersion"`
	Process    process `json:"process"`
	Root       root    `json:"root"`
	Hostname   string  `json:"hostname"`
	Mounts     []mount `json:"mounts"`
	Linux      linux   `json:"linux"`
}

type process struct {
	Terminal        bool                `json:"terminal"`
	User            user                `json:"user"`
	Args            []string            `json:"args"`
	Env             []string            `json:"env"`
	Cwd             string              `json:"cwd"`
	Capabilities    map[string][]string `json:"capabilities"`
	Rlimits         []rlimit            `json:"rlimits"`
	NoNewPrivileges bool                `json:"noNewPrivileges"`
}

type user struct {
	UID int `json:"uid"`
	GID int `json:"gid"`
}

type rlimit struct {
	Type string `json:"type"`
	Hard uint64 `json:"hard"`
	Soft uint64 `json:"soft"`
}

type root struct {
	Path     string `json:"path"`
	Readonly bool   `json:"readonly"`
}

type mount struct {
	Destination string   `json:"destination"`
	Type        string   `json:"type"`
	Source      string   `json:"source"`
	Options     []string `json:"options,omitempty"`
}

type namespace struct {
	Type string `json:"type"`
}

type linux struct {
	Namespaces    []namespace `json:"namespaces"`
	CgroupsPath   string      `json:"cgroupsPath"`
	MaskedPaths   []string    `json:"maskedPaths"`
	ReadonlyPaths []string    `json:"readonlyPaths"`
	Seccomp       *seccomp    `json:"seccomp,omitempty"`
}

// The capability set and masked paths are those `runc spec` (runc 1.3) emits.
// The seccomp profile is resolved for this capability set too.
var defaultCaps = []string{"CAP_AUDIT_WRITE", "CAP_KILL", "CAP_NET_BIND_SERVICE"}

// Spec renders config.json for o.
func Spec(o Options) ([]byte, error) {
	if !filepath.IsAbs(o.Rootfs) {
		return nil, fmt.Errorf("rootfs %q must be absolute", o.Rootfs)
	}
	if len(o.Args) == 0 {
		return nil, fmt.Errorf("no init args")
	}
	s := spec{
		OCIVersion: "1.0.2",
		Process: process{
			User: user{}, Args: o.Args, Env: o.Env, Cwd: "/",
			Capabilities: map[string][]string{
				"bounding": defaultCaps, "effective": defaultCaps, "permitted": defaultCaps,
			},
			Rlimits:         []rlimit{{Type: "RLIMIT_NOFILE", Hard: 1024, Soft: 1024}},
			NoNewPrivileges: true,
		},
		Root:     root{Path: o.Rootfs, Readonly: true},
		Hostname: o.Hostname,
		Mounts: []mount{
			{"/proc", "proc", "proc", nil},
			{"/dev", "tmpfs", "tmpfs", []string{"nosuid", "strictatime", "mode=755", "size=65536k"}},
			{"/dev/pts", "devpts", "devpts", []string{"nosuid", "noexec", "newinstance", "ptmxmode=0666", "mode=0620"}},
			{"/dev/shm", "tmpfs", "shm", []string{"nosuid", "noexec", "nodev", "mode=1777", "size=65536k"}},
			{"/dev/mqueue", "mqueue", "mqueue", []string{"nosuid", "noexec", "nodev"}},
			{"/sys", "sysfs", "sysfs", []string{"nosuid", "noexec", "nodev", "ro"}},
			{"/sys/fs/cgroup", "cgroup", "cgroup", []string{"nosuid", "noexec", "nodev", "relatime", "ro"}},
			{"/tmp", "tmpfs", "tmpfs", []string{"nosuid", "nodev", "mode=1777", "size=65536k"}},
		},
		Linux: linux{
			Namespaces:  []namespace{{"pid"}, {"network"}, {"ipc"}, {"uts"}, {"mount"}, {"cgroup"}},
			CgroupsPath: o.CgroupsPath,
			MaskedPaths: []string{"/proc/acpi", "/proc/asound", "/proc/kcore", "/proc/keys", "/proc/latency_stats",
				"/proc/timer_list", "/proc/timer_stats", "/proc/sched_debug", "/sys/firmware", "/proc/scsi"},
			ReadonlyPaths: []string{"/proc/bus", "/proc/fs", "/proc/irq", "/proc/sys", "/proc/sysrq-trigger"},
		},
	}
	if o.Seccomp != "" {
		p, err := seccompProfile(o.Seccomp)
		if err != nil {
			return nil, err
		}
		s.Linux.Seccomp = p
	}
	return json.MarshalIndent(s, "", "  ")
}

// WriteBundle writes dir/config.json.
func WriteBundle(dir string, o Options) error {
	b, err := Spec(o)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.json"), b, 0o600)
}
