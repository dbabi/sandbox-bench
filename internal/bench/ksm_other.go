//go:build !linux

package bench

import "errors"

func mergeAny() error { return errors.New("KSM needs Linux") }
