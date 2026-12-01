//go:build !linux

package main

import "errors"

// personality has no syscall to make: the helper runs in Linux sandboxes, and elsewhere it only
// builds.
func personality() (func(), error) { return nil, errors.New("personality needs Linux") }
