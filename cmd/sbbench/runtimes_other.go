//go:build !linux

package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/dbabi/sandbox-bench/internal/bench"
	"github.com/dbabi/sandbox-bench/internal/sandbox"
)

// Off Linux only the Lima baseline runs; it drives the VM from the macOS host.
func host() bench.Host {
	return bench.Host{DropCaches: func() error { return errors.New("-cold needs Linux") }}
}

func newRuntime(c *common) (sandbox.Runtime, error) {
	if c.runtime == "lima" {
		return &sandbox.Lima{Label: "lima-vz", Bin: "limactl", Instance: c.lima}, nil
	}
	return nil, fmt.Errorf("runtime %q needs Linux; run sbbench inside the VM", c.runtime)
}

func cmdSnapshot(context.Context, []string) error { return errors.New("snapshot needs Linux") }

func filterPrograms(int) ([][]sockFilter, error) { return nil, errors.New("filter needs Linux") }

func probeCalls() map[string]seccompData { return nil }
