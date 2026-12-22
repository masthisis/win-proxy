package discovery

// netinfo.go — which local networks is this machine connected to?
//
// Only adapters with an IPv4 default gateway count. That covers Wi-Fi,
// Ethernet and USB tethering (which shows up as Ethernet) and leaves out
// host-only and container bridges. The gateway is always the one the OS
// reports: phones do not reliably use x.x.x.1.

import (
	"net"
	"net/netip"
)

// Network is one connected IPv4 network.
type Network struct {
	Name    string
	Index   int
	IP      netip.Addr   // this machine's address
	Prefix  netip.Prefix // the on-link subnet
	Gateway netip.Addr   // the hotspot phone, or the router
}

// Key identifies a connection to a network. It changes when the adapter,
// the address or the gateway changes.
func (n Network) Key() string {
	return n.Name + "|" + n.IP.String() + "|" + n.Gateway.String()
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// scannable keeps discovery on private networks: it must never contact
// addresses on the public internet.
func scannable(a netip.Addr) bool {
	return a.Is4() && (a.IsPrivate() || cgnat.Contains(a))
}

func (n Network) usable() bool {
	return scannable(n.IP) && scannable(n.Gateway) && n.Gateway != n.IP
}

// localAddrs returns this machine's own addresses, which are never probed:
// with allow-lan on, the app would otherwise discover itself.
func localAddrs() map[netip.Addr]bool {
	own := map[netip.Addr]bool{}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return own
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(ipn.IP); ok {
				own[ip.Unmap()] = true
			}
		}
	}
	return own
}

// peers lists the other hosts to check: the subnet, limited to the /24
// around this machine so a large campus network is never swept.
func (n Network) peers(own map[netip.Addr]bool) []netip.Addr {
	bits := max(n.Prefix.Bits(), 24)
	p := netip.PrefixFrom(n.IP, bits).Masked()
	var out []netip.Addr
	for a := p.Addr(); p.Contains(a); a = a.Next() {
		last := !p.Contains(a.Next())
		if bits < 31 && (a == p.Addr() || last) {
			continue // network and broadcast address
		}
		if a != n.Gateway && a != n.IP && !own[a] {
			out = append(out, a)
		}
	}
	return out
}
