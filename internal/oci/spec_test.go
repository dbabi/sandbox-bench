package oci

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSpecShape(t *testing.T) {
	b, err := Spec(Options{Rootfs: "/r", Args: []string{"sleep", "inf"}, CgroupsPath: "/sandbox-bench/a", Hostname: "a"})
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Root struct {
			Path     string
			Readonly bool
		}
		Process struct{ Args []string }
		Linux   struct {
			CgroupsPath string
			Namespaces  []struct{ Type string }
		}
		Mounts []struct{ Destination string }
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Root.Path != "/r" || !s.Root.Readonly || s.Process.Args[0] != "sleep" || s.Linux.CgroupsPath != "/sandbox-bench/a" {
		t.Fatalf("bad spec %s", b)
	}
	hasNet := false
	for _, n := range s.Linux.Namespaces {
		hasNet = hasNet || n.Type == "network"
	}
	if !hasNet {
		t.Fatal("sandbox must get its own (empty) network namespace")
	}
	if s.Mounts[len(s.Mounts)-1].Destination != "/tmp" {
		t.Fatal("want a tmpfs /tmp on the read-only rootfs")
	}
}

func TestSpecRejects(t *testing.T) {
	if _, err := Spec(Options{Rootfs: "rel", Args: []string{"x"}}); err == nil {
		t.Fatal("relative rootfs accepted")
	}
	if _, err := Spec(Options{Rootfs: "/r"}); err == nil {
		t.Fatal("empty args accepted")
	}
}

func TestWriteBundle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "b")
	if err := WriteBundle(dir, Options{Rootfs: "/r", Args: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
}
