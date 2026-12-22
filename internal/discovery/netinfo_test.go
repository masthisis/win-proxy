package discovery

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
)

// Runs against the real machine: every reported network must be coherent,
// and binding a socket to its adapter must be accepted by the OS. It sends
// one connection attempt to a local port, nothing to the network.
func TestNetworksOnThisMachine(t *testing.T) {
	nets, err := networks()
	if err != nil {
		t.Fatal(err)
	}
	own := localAddrs()
	for _, n := range nets {
		t.Logf("adapter index %d, /%d", n.Index, n.Prefix.Bits())
		if !n.usable() || !own[n.IP] || !n.Prefix.Contains(n.Gateway) || n.Index == 0 {
			t.Errorf("incoherent network: %+v", n)
		}
		ln, err := net.Listen("tcp4", netip.AddrPortFrom(n.IP, 0).String())
		if err != nil {
			t.Fatal(err)
		}
		b := &boundDialer{net: n}
		if c, err := b.dial(time.Second)(context.Background(), "tcp4", ln.Addr().String()); err == nil {
			c.Close()
		}
		ln.Close()
		if b.unbound.Load() {
			t.Errorf("the OS refused to bind to adapter %d", n.Index)
		}
	}
}
