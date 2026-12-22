//go:build linux

package discovery

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
)

// networks reads the main routing table. mihomo's TUN routes live in a
// separate table, so starting the engine does not look like a new network.
func networks() ([]Network, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []Network
	seen := map[string]bool{}
	for _, r := range parseDefaultRoutes(f) {
		ifc, err := net.InterfaceByName(r.dev)
		if err != nil || ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Contains(r.gateway) {
				continue
			}
			n := Network{Name: r.dev, Index: ifc.Index, IP: p.Addr(), Prefix: p.Masked(), Gateway: r.gateway}
			if n.usable() && !seen[n.Key()] {
				seen[n.Key()] = true
				out = append(out, n)
			}
		}
	}
	return out, nil
}

type defaultRoute struct {
	dev     string
	gateway netip.Addr
}

// parseDefaultRoutes extracts default routes from /proc/net/route, whose
// addresses are little-endian hex.
func parseDefaultRoutes(r io.Reader) []defaultRoute {
	var out []defaultRoute
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		raw, err := hex.DecodeString(f[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], binary.LittleEndian.Uint32(raw))
		if gw := netip.AddrFrom4(b); !gw.IsUnspecified() {
			out = append(out, defaultRoute{dev: f[0], gateway: gw})
		}
	}
	return out
}
