//go:build integration

package integration

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neurorift/neurorift/internal/discovery"
	"github.com/neurorift/neurorift/internal/nr"
)

// TestDiscovery_AddAndConnect (issue #181, acceptance): accepting a found
// proxy routes traffic through it on the real core, although another
// profile was active and the engine was stopped.
func TestDiscovery_AddAndConnect(t *testing.T) {
	f := newFixture(t)
	defer f.stop()
	ctx := context.Background()

	// The "phone": a proxy that counts the tunnels it opens.
	var tunnels atomic.Int32
	inner := proxyHandler()
	ln, err := net.Listen("tcp4", "127.0.0.9:10808")
	if err != nil {
		t.Skipf("v2rayNG's default port is taken on this machine: %v", err)
	}
	phone := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			tunnels.Add(1)
		}
		inner.ServeHTTP(w, r)
	}))
	phone.Listener.Close()
	phone.Listener = ln
	phone.Start()
	defer phone.Close()
	const id = "127.0.0.9:10808"

	other, err := f.profiles.AddFromText(ctx, "http://"+f.nodeHost+"#Other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	ensureCore(t, f)

	disc := discovery.NewManager(f.set, f.bus, nil)
	disc.Source = func() ([]discovery.Network, error) {
		return []discovery.Network{{Name: "lo", Index: 1, IP: netip.MustParseAddr("127.0.0.1"),
			Prefix: netip.MustParsePrefix("127.0.0.1/32"), Gateway: netip.MustParseAddr("127.0.0.9")}}, nil
	}
	if st, err := disc.ScanNow(ctx); err != nil || len(st.Proxies) != 1 || !st.Proxies[0].Suggest {
		t.Fatalf("scan: %+v, %v", st, err)
	}
	conn := &discovery.Connector{Discovery: disc, Profiles: f.profiles, Engine: f.eng, NetTest: f.tester}
	disc.Usage = conn.Usage

	// "Add only" must leave the current profile alone.
	if _, err := conn.Add(ctx, id, "", "", false); err != nil {
		t.Fatalf("add only: %v", err)
	}
	if f.profiles.ActiveID() != other.ID {
		t.Fatal("add only switched the active profile")
	}
	if p := disc.List(ctx).Proxies[0]; !p.Saved || p.InUse || !p.Suggest {
		t.Fatalf("after add only: %+v", p)
	}

	before := tunnels.Load()
	res, err := conn.Add(ctx, id, "", "", true)
	if err != nil {
		f.dumpConsole(t)
		f.dumpFiles(t)
		t.Fatalf("add and connect: %v", err)
	}
	if !res.Connected || res.LatencyMS < 1 {
		t.Fatalf("result %+v", res)
	}
	if p := disc.List(ctx).Proxies[0]; !p.InUse || p.Suggest {
		t.Fatalf("after connecting: %+v", p)
	}

	// The proof: ordinary traffic through the main inbound uses the phone.
	if tunnels.Load() == before {
		t.Fatal("the connection check did not pass through the proxy")
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		Proxy: http.ProxyURL(mustURL("http://127.0.0.1:" + itoa(f.set.Get().Ports.Mixed)))}}
	usesPhone := func() bool {
		n := tunnels.Load()
		if resp, err := client.Get("http://nr-test.invalid/"); err == nil { // the name does not resolve
			resp.Body.Close()
		}
		return tunnels.Load() > n
	}
	if !usesPhone() {
		t.Fatal("main traffic bypassed the discovered proxy")
	}

	// Global mode ignores the node selector: the core's GLOBAL group rules.
	api := f.eng.API()
	if err := api.SetMode(ctx, "global"); err != nil {
		t.Fatal(err)
	}
	if err := api.SelectProxy(ctx, "GLOBAL", "DIRECT"); err != nil {
		t.Fatal(err)
	}
	if usesPhone() {
		t.Fatal("test setup: GLOBAL=DIRECT should bypass the proxy")
	}
	if _, err := conn.Add(ctx, id, "", "", true); err != nil {
		t.Fatalf("connect in global mode: %v", err)
	}
	if !usesPhone() {
		t.Fatal("global mode bypassed the discovered proxy")
	}

	// An endpoint of the user's own profile is not suggested, but "in use"
	// only while it is selected.
	own, err := f.profiles.AddFromText(ctx, "http://"+id+"#Mine\nhttp://"+f.nodeHost+"#Second", "Own")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.profiles.SetActive(ctx, own.ID); err != nil {
		t.Fatal(err)
	}
	for node, inUse := range map[string]bool{"Second": false, "Mine": true} {
		if !waitFor(t, 10*time.Second, "select "+node, func() bool {
			return api.SelectProxy(ctx, nr.GroupNodeSelect, node) == nil
		}) {
			t.Fatalf("cannot select %s", node)
		}
		if p := disc.List(ctx).Proxies[0]; p.InUse != inUse || p.Suggest {
			t.Fatalf("%s selected: %+v", node, p)
		}
	}
}
