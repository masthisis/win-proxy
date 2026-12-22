//go:build windows

package discovery

import (
	"fmt"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Adapter types that are tunnels, never a physical network: PPP, software
// loopback, virtual (Wintun: mihomo's TUN, WireGuard) and tunnel.
var tunnelTypes = map[uint32]bool{23: true, 24: true, 53: true, 131: true}

func networks() ([]Network, error) {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS | windows.GAA_FLAG_SKIP_ANYCAST |
		windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(16 << 10)
	var buf []uint64 // 8-byte aligned, as the adapter structs require
	for try := 0; ; try++ {
		buf = make([]uint64, (size+7)/8)
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err == windows.ERROR_NO_DATA {
			return nil, nil
		}
		if err != windows.ERROR_BUFFER_OVERFLOW || try == 3 {
			return nil, fmt.Errorf("list network adapters: %w", err)
		}
	}

	var out []Network
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp || tunnelTypes[a.IfType] {
			continue
		}
		name := windows.UTF16PtrToString(a.FriendlyName)
	addresses:
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			ip, ok := netip.AddrFromSlice(u.Address.IP())
			if !ok {
				continue
			}
			ip = ip.Unmap()
			prefix, err := ip.Prefix(int(u.OnLinkPrefixLength))
			if err != nil {
				continue
			}
			for g := a.FirstGatewayAddress; g != nil; g = g.Next {
				gw, ok := netip.AddrFromSlice(g.Address.IP())
				if !ok || !prefix.Contains(gw.Unmap()) {
					continue
				}
				n := Network{Name: name, Index: int(a.IfIndex), IP: ip, Prefix: prefix, Gateway: gw.Unmap()}
				if n.usable() {
					out = append(out, n)
					continue addresses
				}
			}
		}
	}
	return out, nil
}
