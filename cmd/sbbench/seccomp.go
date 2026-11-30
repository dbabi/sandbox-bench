package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"

	"github.com/dbabi/sandbox-bench/internal/oci"
)

// seccompFlag adds -seccomp to run and density.
func (c *common) seccompFlag(fs *flag.FlagSet) {
	fs.StringVar(&c.seccomp, "seccomp", "", `seccomp profile in the bundle, runc and crun only: "default" (Docker's) or "" (none)`)
}

// checkSeccomp refuses -seccomp unless the host kernel filters the sandbox's syscalls with
// the profile, so every record with the field measures one mechanism. The pinned runsc
// (release-20261123.2, --oci-seccomp on by default) enforces a bundle's profile inside its
// Sentry instead.
func checkSeccomp(rt, name string) error {
	switch rt {
	case "runc", "crun":
		return oci.CheckSeccomp(name)
	case "runsc", "runsc-kvm":
		return errors.New("-seccomp is for runc and crun only: runsc enforces a bundle's profile inside gVisor's Sentry, not as a host seccomp filter")
	case "firecracker", "firecracker-restore", "lima":
		return fmt.Errorf("-seccomp is for runc and crun only: %s boots a VM and has no OCI bundle", rt)
	}
	return fmt.Errorf("-seccomp is for runc and crun only, not %q", rt)
}

// tagSeccomp adds "seccomp":name to every record written through w.
// shortcut: the records get the field here because internal/bench was not part of this
// change; give bench.Record, DensityStep and DensitySummary a seccomp field when that
// package next changes, and drop this writer.
func tagSeccomp(w io.WriteCloser, name string) io.WriteCloser {
	v, _ := json.Marshal(name) // a string always marshals
	return withField{w, slices.Concat([]byte(`,"seccomp":`), v)}
}

// withField adds field at the end of every JSON object written through it. bench writes each
// record with one Write of one whole line, and withField refuses anything else.
type withField struct {
	io.WriteCloser
	field []byte // `,"key":value`
}

func (f withField) Write(p []byte) (int, error) {
	if len(p) < 4 || p[0] != '{' || !bytes.HasSuffix(p, []byte("}\n")) {
		return 0, fmt.Errorf("not one JSON object per write: %.80q", p)
	}
	if _, err := f.WriteCloser.Write(slices.Concat(p[:len(p)-2], f.field, []byte("}\n"))); err != nil {
		return 0, err
	}
	return len(p), nil
}
