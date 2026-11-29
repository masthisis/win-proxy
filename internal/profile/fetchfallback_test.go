package profile

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/settings"
)

// newFetchTestManager builds a manager for fetchSubscription tests with a
// wired engine probe.
func newFetchTestManager(t *testing.T, mutate func(*settings.Settings), engineUp bool) *Manager {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := bus.New(log)
	set := settings.NewManager(filepath.Join(dir, "settings.json"), b, log)
	if mutate != nil {
		s := set.Get()
		mutate(&s)
		if _, err := set.Replace(s); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(
		filepath.Join(dir, "registry.json"),
		filepath.Join(dir, "providers"),
		filepath.Join(dir, "clash"),
		b, set, log)
	m.SetProbeEngine(func() bool { return engineUp })
	return m
}

// deadPortURL reserves a loopback port, closes the listener and returns an
// http URL on it — a guaranteed-refused address.
func deadPortURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String() + "/sub"
	_ = l.Close()
	return url
}

// srvPort extracts the numeric port of an httptest server.
func srvPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// OWNER REPORT 2026-11-29 ("could not update the subscription directly when
// the app is running"): with UpdateViaProxy enabled and the engine down,
// the configured mixed-port fetch hit a dead port and the update failed
// even though a direct fetch would succeed. The direct fallback must win.
func TestFetchSubscription_ProxyDownDirectFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies: []"))
	}))
	defer srv.Close()

	m := newFetchTestManager(t, func(s *settings.Settings) {
		s.Subscription.UpdateViaProxy = true
		s.Ports.Mixed = deadPortProbe(t)
	}, false)

	resp, err := m.fetchSubscription(context.Background(), srv.URL, "", nil)
	if err != nil {
		t.Fatalf("direct fallback must succeed after the dead mixed port: %v", err)
	}
	if resp.Body != "proxies: []" {
		t.Fatalf("unexpected body: %q", resp.Body)
	}
}

// OWNER REPORT 2026-11-29: on censored networks (or under TUN) the direct
// path fails while the tunnel works. When the engine is up, a failed direct
// fetch must be retried through the mixed port.
func TestFetchSubscription_DirectDownEngineUpProxyFallback(t *testing.T) {
	// The "tunnel": an HTTP proxy simulator. Plain-HTTP targets are fetched
	// with an absolute URI against the proxy host itself.
	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies: []"))
	}))
	defer tunnel.Close()

	closedURL := deadPortURL(t) // direct target that refuses

	m := newFetchTestManager(t, func(s *settings.Settings) {
		s.Subscription.UpdateViaProxy = false
		s.Ports.Mixed = srvPort(t, tunnel)
	}, true)

	resp, err := m.fetchSubscription(context.Background(), closedURL, "", nil)
	if err != nil {
		t.Fatalf("mixed-port fallback must succeed when the engine is up: %v", err)
	}
	if resp.Body != "proxies: []" {
		t.Fatalf("unexpected body: %q", resp.Body)
	}
}

// With the engine down AND the direct path failing, there is no working
// route — the configured-path error must come back.
func TestFetchSubscription_BothDownReportsError(t *testing.T) {
	closedURL := deadPortURL(t)
	m := newFetchTestManager(t, nil, false)

	if _, err := m.fetchSubscription(context.Background(), closedURL, "", nil); err == nil {
		t.Fatal("expected an error when every route is down")
	}
}

// deadPortProbe is a settings-compatible dead mixed port: the URL is not
// needed here, only the refusal, so any closed loopback port works. It
// reuses deadPortURL and discards the URL part.
func deadPortProbe(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}
