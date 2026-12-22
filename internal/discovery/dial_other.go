//go:build !linux && !windows

package discovery

import "errors"

func bindToAdapter(uintptr, Network) error { return errors.ErrUnsupported }
