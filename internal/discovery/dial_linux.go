//go:build linux

package discovery

import "golang.org/x/sys/unix"

func bindToAdapter(fd uintptr, n Network) error {
	return unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, n.Name)
}
