//go:build unix

package hack

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestSbInit runs the guest init on the test machine, with /proc/cmdline and /sbin/sb-agent
// moved into a temp dir and fakes for the commands it runs. The agent mode must hand over
// to the agent, with a PATH and without a word on the console. The serial python workload
// must keep its handshake.
func TestSbInit(t *testing.T) {
	dir := t.TempDir()
	cmdline, agent := filepath.Join(dir, "cmdline"), filepath.Join(dir, "sb-agent")
	initSh := strings.NewReplacer("/proc/cmdline", cmdline, "/sbin/sb-agent", agent).Replace(read(t, "../vm/sb-init"))
	write(t, filepath.Join(dir, "sb-init"), initSh)
	write(t, agent, "#!/bin/sh\necho \"sb-agent PATH=$PATH\"\n")
	_, path := fakes(t, map[string]string{
		"mount":   "#!/bin/sh\necho \"mount $*\"\n",
		"stty":    "#!/bin/sh\n",
		"python3": "#!/bin/sh\necho \"python3 $*\"\n",
	})
	mounts := "mount -t proc proc /proc\nmount -t sysfs sys /sys\nmount -t tmpfs tmp /tmp\n"
	for _, tc := range []struct{ cmdline, want string }{
		{"console=ttyS0 reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python",
			mounts + "SB_BOOTED\npython3 -u -i -q\n"},
		{"reboot=k panic=1 pci=off quiet init=/sbin/sb-init sb.workload=python sb.agent=vsock 8250.nr_uarts=0",
			mounts + "sb-agent PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"},
	} {
		write(t, cmdline, tc.cmdline+"\n")
		p, code := run(t, []string{path}, filepath.Join(dir, "sb-init"))
		if code != 0 || p.stdout.String() != tc.want {
			t.Errorf("%s: exit %d, stdout %q, want %q\nstderr:\n%s", tc.cmdline, code, &p.stdout, tc.want, &p.stderr)
		}
	}
}
