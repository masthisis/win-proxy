//go:build windows

package discovery

import (
	"math/bits"

	"golang.org/x/sys/windows"
)

// ipUnicastIf is IP_UNICAST_IF (ws2ipdef.h). For IPv4 it takes the adapter
// index in network byte order.
const ipUnicastIf = 31

func bindToAdapter(fd uintptr, n Network) error {
	idx := bits.ReverseBytes32(uint32(n.Index))
	return windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIf, int(int32(idx)))
}
