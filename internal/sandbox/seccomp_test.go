package sandbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// specRuntime keeps a copy of each bundle's config.json, because Stop removes the bundle.
const specRuntime = `#!/bin/sh
while [ "$1" = --root ]; do shift 2; done
case $1 in
create) cp "$3/config.json" "$FAKE_SPEC" ;;
esac
`

// Workload.Seccomp reaches the bundle: no profile by default, and the named one otherwise.
func TestOCISeccompBundle(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakert")
	if err := os.WriteFile(bin, []byte(specRuntime), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(dir, "config.json")
	t.Setenv("FAKE_SPEC", spec)
	o := &OCI{Label: "fake", Bin: bin, StateDir: dir, BundleDir: filepath.Join(dir, "b"), CgroupRoot: dir, CgroupName: "cg"}
	// start returns the linux section of the bundle that a sandbox with this profile got.
	start := func(seccomp string) (map[string]json.RawMessage, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second) // an upper bound for a shell script on a loaded host
		defer cancel()
		_ = os.Remove(spec)
		var tm Timer
		sb, err := o.Start(ctx, "sb", Workload{Args: []string{"sleep", "inf"}, Rootfs: "/r", Seccomp: seccomp}, &tm)
		if err != nil {
			return nil, err
		}
		_ = sb.Stop(ctx) // cleanup only: the fake implements create alone, and this test checks the bundle
		var s struct{ Linux map[string]json.RawMessage }
		b, err := os.ReadFile(spec)
		if err == nil {
			err = json.Unmarshal(b, &s)
		}
		return s.Linux, err
	}
	t.Run("none", func(t *testing.T) {
		linux, err := start("")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := linux["seccomp"]; ok {
			t.Fatal("bundle has a seccomp profile without Workload.Seccomp")
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if _, err := start("unconfined"); err == nil || !strings.Contains(err.Error(), `unknown seccomp profile "unconfined"`) {
			t.Fatalf("want the bundle writer to refuse the name, got %v", err)
		}
	})
	t.Run("default", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Docker's profile is resolved against the running Linux kernel")
		}
		linux, err := start("default")
		if err != nil {
			t.Fatal(err)
		}
		var p struct{ DefaultAction string }
		if err := json.Unmarshal(linux["seccomp"], &p); err != nil || p.DefaultAction != "SCMP_ACT_ERRNO" {
			t.Fatalf("linux.seccomp %s (%v), want Docker's default", linux["seccomp"], err)
		}
	})
}
