package discovery

import (
	"context"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/settings"
)

type lab struct {
	*Manager
	mu   sync.Mutex
	nets []Network
	ctx  context.Context
}

func (l *lab) setNetworks(n ...Network) { l.mu.Lock(); l.nets = n; l.mu.Unlock() }

// loopNet plays a hotspot on loopback: the "phone" is 127.0.0.<gw>.
func loopNet(gw string) Network {
	return Network{Name: "lo", Index: 1, IP: netip.MustParseAddr("127.0.0.1"),
		Prefix: netip.MustParsePrefix("127.0.0.1/32"), Gateway: netip.MustParseAddr(gw)}
}

func newLab(t *testing.T, testURL string, known, wide []int) *lab {
	t.Helper()
	b := bus.New(nil)
	set := settings.NewManager(filepath.Join(t.TempDir(), "settings.json"), b, nil)
	s := set.Get()
	s.Test.URL = testURL
	if _, err := set.Replace(s); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	l := &lab{Manager: NewManager(set, b, nil), ctx: ctx}
	l.Source = func() ([]Network, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.nets, nil }
	l.own = func() map[netip.Addr]bool { return map[netip.Addr]bool{netip.MustParseAddr("127.0.0.1"): true} }
	l.known, l.wide = known, wide
	l.poll, l.settle, l.round = 20*time.Millisecond, time.Millisecond, 50*time.Millisecond
	return l
}

func (l *lab) waitFor(t *testing.T, what string, ok func(State) bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok(l.List(l.ctx)) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s; state %+v", what, l.List(l.ctx))
}

func suggested(st State) int {
	n := 0
	for _, p := range st.Proxies {
		if p.Suggest {
			n++
		}
	}
	return n
}

func freePort(t *testing.T, ip string) int {
	t.Helper()
	ln := fakeProxy{}.listen(t, ip+":0")
	defer ln.Close()
	return int(netip.MustParseAddrPort(ln.Addr().String()).Port())
}

// The proxy is started after joining, dismissed, and finally stopped.
func TestLateProxyIsFoundDismissedAndForgotten(t *testing.T) {
	t.Parallel()
	const phone = "127.0.0.2"
	port := freePort(t, phone)
	l := newLab(t, internet(t), []int{port}, nil)
	l.setNetworks(loopNet(phone))
	go l.Run(l.ctx)
	time.Sleep(150 * time.Millisecond)
	if n := len(l.List(l.ctx).Proxies); n != 0 {
		t.Fatalf("found %d proxies before any was started", n)
	}

	addr := netip.AddrPortFrom(netip.MustParseAddr(phone), uint16(port)).String()
	ln := fakeProxy{socks: true, http: true}.listen(t, addr)
	l.waitFor(t, "late proxy", func(s State) bool { return suggested(s) == 1 && s.Proxies[0].Gateway })

	l.Dismiss(l.ctx, addr)
	time.Sleep(200 * time.Millisecond) // several re-checks
	if st := l.List(l.ctx); len(st.Proxies) != 1 || suggested(st) != 0 {
		t.Fatalf("dismissed proxy must stay listed but not suggested: %+v", st)
	}

	ln.Close()
	l.waitFor(t, "removal", func(s State) bool { return len(s.Proxies) == 0 })
}

func TestWideScanFindsCustomPort(t *testing.T) {
	t.Parallel()
	const phone = "127.0.0.3"
	ln := fakeProxy{http: true}.listen(t, phone+":0")
	port := int(netip.MustParseAddrPort(ln.Addr().String()).Port())
	l := newLab(t, internet(t), []int{freePort(t, phone)}, []int{port})
	l.setNetworks(loopNet(phone))
	go l.Run(l.ctx)
	l.waitFor(t, "custom port", func(s State) bool { return suggested(s) == 1 })
}

func TestLeavingTheNetworkClearsResults(t *testing.T) {
	t.Parallel()
	const phone = "127.0.0.4"
	ln := fakeProxy{socks: true}.listen(t, phone+":0")
	l := newLab(t, internet(t), []int{int(netip.MustParseAddrPort(ln.Addr().String()).Port())}, nil)
	l.setNetworks(loopNet(phone))
	go l.Run(l.ctx)
	l.waitFor(t, "proxy", func(s State) bool { return suggested(s) == 1 })
	l.setNetworks()
	l.waitFor(t, "empty list", func(s State) bool { return len(s.Proxies) == 0 && !s.Scanning })
	time.Sleep(150 * time.Millisecond)
	if st := l.List(l.ctx); len(st.Proxies) != 0 {
		t.Fatalf("old scan reported into the new network: %+v", st)
	}
}

func TestOwnProxyIsNotDiscovered(t *testing.T) {
	t.Parallel()
	ln := fakeProxy{socks: true}.listen(t, "127.0.0.1:0")
	l := newLab(t, internet(t), []int{int(netip.MustParseAddrPort(ln.Addr().String()).Port())}, nil)
	l.setNetworks(loopNet("127.0.0.1"))
	st, err := l.ScanNow(l.ctx)
	if err != nil || len(st.Proxies) != 0 {
		t.Fatalf("got %+v, %v", st, err)
	}
}

func TestDisabledScansOnlyOnRequest(t *testing.T) {
	t.Parallel()
	const phone = "127.0.0.5"
	ln := fakeProxy{socks: true}.listen(t, phone+":0")
	l := newLab(t, internet(t), []int{int(netip.MustParseAddrPort(ln.Addr().String()).Port())}, nil)
	s := l.settings.Get()
	s.Discovery.Disabled = true
	if _, err := l.settings.Replace(s); err != nil {
		t.Fatal(err)
	}
	l.setNetworks(loopNet(phone))
	go l.Run(l.ctx)
	time.Sleep(150 * time.Millisecond)
	if n := len(l.List(l.ctx).Proxies); n != 0 {
		t.Fatal("scanned although disabled")
	}
	if st, err := l.ScanNow(l.ctx); err != nil || len(st.Proxies) != 1 {
		t.Fatalf("manual scan: %+v, %v", st, err)
	}
}

func TestLinkChecksThePassword(t *testing.T) {
	t.Parallel()
	const phone = "127.0.0.6"
	ln := fakeProxy{socks: true, user: "me", pass: "p@ss:1"}.listen(t, phone+":0")
	id := ln.Addr().String()
	l := newLab(t, internet(t), []int{int(netip.MustParseAddrPort(id).Port())}, nil)
	l.setNetworks(loopNet(phone))
	if st, err := l.ScanNow(l.ctx); err != nil || suggested(st) != 1 || !st.Proxies[0].NeedsAuth {
		t.Fatalf("scan: %+v, %v", st, err)
	}
	for _, pw := range []string{"", "wrong"} {
		if _, err := l.Link(l.ctx, id, "me", pw); err == nil {
			t.Errorf("password %q accepted", pw)
		} else if pw != "" && strings.Contains(err.Error(), pw) {
			t.Errorf("error leaks the password: %v", err)
		}
	}
	link, err := l.Link(l.ctx, id, "me", "p@ss:1")
	if err != nil || !strings.HasPrefix(link, "socks5://me:") {
		t.Fatalf("link %q, %v", link, err)
	}
}

func TestPeersStayWithinSlash24(t *testing.T) {
	t.Parallel()
	n := Network{IP: netip.MustParseAddr("10.1.2.3"), Prefix: netip.MustParsePrefix("10.0.0.0/8"),
		Gateway: netip.MustParseAddr("10.0.0.1")}
	got := n.peers(map[netip.Addr]bool{netip.MustParseAddr("10.1.2.9"): true})
	if len(got) != 252 { // 254 hosts minus this machine's two addresses
		t.Fatalf("%d peers", len(got))
	}
	for _, a := range got {
		if !netip.MustParsePrefix("10.1.2.0/24").Contains(a) {
			t.Fatalf("%s is outside the /24", a)
		}
	}
	for ip, want := range map[string]bool{"192.168.139.33": true, "100.64.1.1": true, "8.8.8.8": false, "198.18.0.1": false} {
		if scannable(netip.MustParseAddr(ip)) != want {
			t.Errorf("scannable(%s) != %v", ip, want)
		}
	}
}
