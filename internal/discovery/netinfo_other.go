//go:build !linux && !windows

package discovery

func networks() ([]Network, error) { return nil, nil }
