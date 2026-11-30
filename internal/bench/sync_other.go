//go:build !linux

package bench

import "errors"

func syncFS() error { return errors.New("dropping caches needs Linux") }
