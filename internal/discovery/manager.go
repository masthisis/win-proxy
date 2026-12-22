// Package discovery finds HTTP and SOCKS5 proxies that other devices share
// on the local network — typically a phone running v2rayNG while this
// machine uses its hotspot — so the UI can suggest them (issue #181).
//
// DESIGN: Manager.Run polls the adapter list (a local read, no traffic) and
// runs one worker per connected network. Workers scan in stages, from cheap
// and likely to wide, and keep re-checking so that a proxy started after
// joining the network is found too.
//
// AI-DEVELOPER NOTES:
//   - An open port is never evidence of a proxy, see probe.go.
//   - Nothing is saved here. Accepting a suggestion is Connector's job.
//   - List() may call the core API; never call it while holding mu.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/settings"
)

// knownPorts are the usual LAN ports of v2rayNG/v2rayN (10808, 10809),
// NekoBox (2080), Clash clients (7890, 7891, 7897-7899), Hiddify (12334,
// 12338), Every Proxy (1080, 8080) and common custom choices.
var knownPorts = []int{
	10808, 10809, 1085, 2080, 7890, 7891, 7897, 7898, 7899,
	12334, 12338, 1080, 1082, 8080,
}

// widePorts is every port from 1024 to 20000 that knownPorts misses, the
// ranges people actually pick first: the wide scan has a time limit.
func widePorts() []int {
	seen := map[int]bool{}
	for _, p := range knownPorts {
		seen[p] = true
	}
	var out []int
	for _, r := range [][2]int{{10000, 12999}, {1024, 3200}, {7000, 9100}, {1024, 20000}} {
		for p := r[0]; p <= r[1]; p++ {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

const (
	gatewayDialTimeout = 1500 * time.Millisecond // a phone may be waking up
	// Windows retries refused connections, so there a closed port costs
	// the full timeout: 19000 ports / 256 * 400 ms is about 30 s.
	scanDialTimeout = 400 * time.Millisecond
	wideParallel    = 256
	peerParallel    = 64
	wideBudget      = 60 * time.Second
	peersEvery      = 10 // re-check rounds between two peer scans
	maxMisses       = 2
)

// Proxy is one discovered proxy.
type Proxy struct {
	// ID is "ip:port".
	ID    string `json:"id"`
	IP    string `json:"ip"`
	Port  int    `json:"port"`
	Socks bool   `json:"socks"`
	HTTP  bool   `json:"http"`
	// NeedsAuth: it asks for a username and password.
	NeedsAuth bool `json:"needsAuth"`
	// Verified: a real internet request went through it.
	Verified  bool `json:"verified"`
	LatencyMS int  `json:"latencyMs"`
	// Gateway: the device is the hotspot or router of this network.
	Gateway bool   `json:"gateway"`
	Network string `json:"network"` // adapter name
	// Saved: already a node of the "LAN proxies" profile.
	Saved bool `json:"saved"`
	// InUse: the current connection already uses it.
	InUse bool `json:"inUse"`
	// Suggest: worth showing in the banner.
	Suggest bool `json:"suggest"`
}

// State is the payload of discovery:changed.
type State struct {
	Scanning bool    `json:"scanning"`
	Proxies  []Proxy `json:"proxies"`
}

// Usage describes what the user already does with an endpoint.
type Usage struct {
	Saved bool // a node of the "LAN proxies" profile
	Known bool // a node of the user's own active profile: do not suggest it
	InUse bool // currently selected in the running core
}

type entry struct {
	finding
	addr   netip.AddrPort
	net    Network
	misses int
}

type worker struct {
	net    Network
	cancel context.CancelFunc
}

// Manager finds proxies and keeps the current list.
type Manager struct {
	settings *settings.Manager
	bus      *bus.Bus
	log      *slog.Logger

	// Usage relates an endpoint to the user's profiles. Optional; set it
	// before Run.
	Usage func(ctx context.Context, ip string, port int) Usage

	// Source lists the connected networks; tests replace it.
	Source func() ([]Network, error)

	// Replaceable in this package's tests.
	own                 func() map[netip.Addr]bool
	known, wide         []int
	poll, settle, round time.Duration

	scanMu sync.Mutex // one scan at a time

	mu        sync.Mutex
	workers   map[string]*worker
	found     map[string]*entry // by network key + "|" + ip:port
	wideDone  map[string]bool   // network keys already scanned widely
	dismissed map[string]bool   // same keys as found
	scans     int
}

// NewManager builds the manager; Run starts it.
func NewManager(s *settings.Manager, b *bus.Bus, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		settings: s, bus: b, log: log,
		Source: networks, own: localAddrs,
		known: knownPorts, wide: widePorts(),
		poll: 5 * time.Second, settle: 2 * time.Second, round: 30 * time.Second,
		workers: map[string]*worker{}, found: map[string]*entry{},
		wideDone: map[string]bool{}, dismissed: map[string]bool{},
	}
}

// Run follows network changes until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(m.poll)
	defer t.Stop()
	for {
		m.sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// sync starts workers for new networks and stops those of networks that
// are gone, or all of them when the feature is off.
func (m *Manager) sync(ctx context.Context) {
	nets, err := m.Source()
	if err != nil {
		m.log.Debug("discovery: network list unavailable", "err", err)
		return // unknown is not the same as disconnected
	}
	off := m.settings.Get().Discovery.Disabled
	present := map[string]bool{}
	for _, n := range nets {
		present[n.Key()] = true
	}

	m.mu.Lock()
	for key, w := range m.workers {
		if off || !present[key] {
			w.cancel()
			delete(m.workers, key)
		}
	}
	changed := false
	for id, e := range m.found {
		if !present[e.net.Key()] {
			delete(m.found, id)
			changed = true
		}
	}
	if !off {
		for _, n := range nets {
			if m.workers[n.Key()] == nil {
				wctx, cancel := context.WithCancel(ctx)
				m.workers[n.Key()] = &worker{net: n, cancel: cancel}
				go m.watch(wctx, n)
			}
		}
	}
	m.mu.Unlock()
	if changed {
		m.emit(ctx)
	}
}

// watch scans one network and keeps its results fresh.
func (m *Manager) watch(ctx context.Context, n Network) {
	if !sleep(ctx, m.settle) {
		return
	}
	m.scan(ctx, n, true, false)
	for i := 1; sleep(ctx, m.round); i++ {
		m.recheck(ctx, n)
		if !m.gatewayFound(n) {
			m.scan(ctx, n, i%peersEvery == 0, false)
		}
		m.emit(ctx) // "in use" may have changed
	}
}

// ScanNow runs a full scan of every connected network, also when automatic
// discovery is off, and returns the result.
func (m *Manager) ScanNow(ctx context.Context) (State, error) {
	nets, err := m.Source()
	if err != nil {
		return State{}, err
	}
	if len(nets) == 0 {
		return State{}, errors.New("not connected to a local network")
	}
	for _, n := range nets {
		m.recheck(ctx, n)
		m.scan(ctx, n, true, true)
	}
	return m.List(ctx), ctx.Err()
}

// scan runs the stages on one network. The wide stage runs once per network
// unless forced, and only while the gateway has no result.
func (m *Manager) scan(ctx context.Context, n Network, peers, force bool) {
	m.scanMu.Lock()
	defer m.scanMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	m.setScanning(ctx, 1)
	defer m.setScanning(ctx, -1)

	b := &boundDialer{net: n}
	own := m.own()
	if !own[n.Gateway] {
		m.probeAll(ctx, n, b.dial(gatewayDialTimeout), targets([]netip.Addr{n.Gateway}, m.known), len(m.known))
	}
	if peers {
		m.probeAll(ctx, n, b.dial(scanDialTimeout), targets(n.peers(own), m.known), peerParallel)
	}
	if own[n.Gateway] || m.gatewayFound(n) || ctx.Err() != nil {
		return
	}
	// Inside an unbypassed TUN every port may look open: do not go wide.
	if b.unbound.Load() && m.settings.Get().Tun.Enable {
		return
	}
	m.mu.Lock()
	skip := m.wideDone[n.Key()] && !force
	m.mu.Unlock()
	if skip {
		return
	}
	wctx, cancel := context.WithTimeout(ctx, wideBudget)
	defer cancel()
	start := time.Now()
	m.probeAll(wctx, n, b.dial(scanDialTimeout), targets([]netip.Addr{n.Gateway}, m.wide), wideParallel)
	if ctx.Err() == nil {
		m.mu.Lock()
		m.wideDone[n.Key()] = true
		m.mu.Unlock()
		m.log.Info("discovery: wide gateway scan finished", "took", time.Since(start).Round(time.Millisecond))
	}
}

func targets(hosts []netip.Addr, ports []int) []netip.AddrPort {
	out := make([]netip.AddrPort, 0, len(hosts)*len(ports))
	for _, p := range ports { // port first: likely ports of all hosts early
		for _, h := range hosts {
			out = append(out, netip.AddrPortFrom(h, uint16(p)))
		}
	}
	return out
}

// probeAll probes the targets with a fixed number of goroutines.
func (m *Manager) probeAll(ctx context.Context, n Network, dial dialFunc, list []netip.AddrPort, parallel int) {
	testURL := m.settings.Get().Test.URL
	next := make(chan netip.AddrPort)
	var wg sync.WaitGroup
	for range min(parallel, len(list)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range next {
				if f := probe(ctx, dial, t.String(), testURL); f.isProxy() && ctx.Err() == nil {
					m.record(ctx, n, t, f)
				}
			}
		}()
	}
	for _, t := range list {
		select {
		case next <- t:
			continue
		case <-ctx.Done():
		}
		break
	}
	close(next)
	wg.Wait()
}

func foundKey(n Network, t netip.AddrPort) string { return n.Key() + "|" + t.String() }

// record stores a result and announces it when it says something new.
func (m *Manager) record(ctx context.Context, n Network, t netip.AddrPort, f finding) {
	m.mu.Lock()
	id := foundKey(n, t)
	old := m.found[id]
	m.found[id] = &entry{finding: f, addr: t, net: n}
	m.mu.Unlock()
	if old == nil {
		m.log.Info("discovery: proxy found", "addr", t.String(), "socks", f.socks, "http", f.http,
			"needsAuth", f.needsAuth, "verified", f.verified)
	}
	if old == nil || old.finding != f {
		m.emit(ctx)
	}
}

// recheck refreshes known results and drops proxies that stopped answering.
func (m *Manager) recheck(ctx context.Context, n Network) {
	m.mu.Lock()
	var list []netip.AddrPort
	for _, e := range m.found {
		if e.net.Key() == n.Key() {
			list = append(list, e.addr)
		}
	}
	m.mu.Unlock()

	dial := (&boundDialer{net: n}).dial(gatewayDialTimeout)
	for _, t := range list {
		f := probe(ctx, dial, t.String(), m.settings.Get().Test.URL)
		if ctx.Err() != nil {
			return
		}
		if f.isProxy() {
			m.record(ctx, n, t, f)
			continue
		}
		m.mu.Lock()
		gone := false
		if e := m.found[foundKey(n, t)]; e != nil {
			if e.misses++; e.misses >= maxMisses {
				delete(m.found, foundKey(n, t))
				gone = true
			}
		}
		m.mu.Unlock()
		if gone {
			m.emit(ctx)
		}
	}
}

func (m *Manager) gatewayFound(n Network) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.found {
		// Recognised but without internet does not count: the right
		// proxy may be on another port.
		if e.net.Key() == n.Key() && e.addr.Addr() == n.Gateway && (e.verified || e.needsAuth) {
			return true
		}
	}
	return false
}

// List returns the current results, best first.
func (m *Manager) List(ctx context.Context) State {
	m.mu.Lock()
	st := State{Scanning: m.scans > 0, Proxies: []Proxy{}}
	seen := map[string]bool{}
	for id, e := range m.found {
		if seen[e.addr.String()] {
			continue // same device reachable through two adapters
		}
		seen[e.addr.String()] = true
		st.Proxies = append(st.Proxies, Proxy{
			ID: e.addr.String(), IP: e.addr.Addr().String(), Port: int(e.addr.Port()),
			Socks: e.socks, HTTP: e.http, NeedsAuth: e.needsAuth,
			Verified: e.verified, LatencyMS: e.latencyMS,
			Gateway: e.addr.Addr() == e.net.Gateway, Network: e.net.Name,
			Suggest: (e.verified || e.needsAuth) && !m.dismissed[id],
		})
	}
	m.mu.Unlock()

	for i := range st.Proxies {
		p := &st.Proxies[i]
		if m.Usage != nil {
			u := m.Usage(ctx, p.IP, p.Port)
			p.Saved, p.InUse = u.Saved, u.InUse
			p.Suggest = p.Suggest && !u.InUse && !u.Known
		}
	}
	sort.Slice(st.Proxies, func(i, j int) bool {
		a, b := st.Proxies[i], st.Proxies[j]
		if a.Verified != b.Verified {
			return a.Verified
		}
		if a.Gateway != b.Gateway {
			return a.Gateway
		}
		return a.ID < b.ID
	})
	return st
}

// Dismiss hides a suggestion on this network until the app restarts.
func (m *Manager) Dismiss(ctx context.Context, id string) {
	m.mu.Lock()
	for key, e := range m.found {
		if e.addr.String() == id {
			m.dismissed[key] = true
		}
	}
	m.mu.Unlock()
	m.emit(ctx)
}

// Link checks a discovered proxy, with the given login if it needs one, and
// returns its share link. SOCKS5 is preferred because it also carries UDP.
func (m *Manager) Link(ctx context.Context, id, user, pass string) (string, error) {
	m.mu.Lock()
	var e *entry
	for _, x := range m.found {
		if x.addr.String() == id {
			c := *x
			e = &c
			break
		}
	}
	m.mu.Unlock()
	if e == nil {
		return "", fmt.Errorf("%s is no longer available", id)
	}
	if e.needsAuth && user == "" {
		return "", errors.New("this proxy needs a username and password")
	}
	if !e.needsAuth {
		user, pass = "", ""
	}
	dial := (&boundDialer{net: e.net}).dial(gatewayDialTimeout)
	f := e.verify(ctx, dial, id, user, pass, m.settings.Get().Test.URL)
	if !f.verified {
		if e.needsAuth {
			return "", errors.New("the proxy did not accept this login, or it has no internet connection")
		}
		return "", errors.New("the proxy answers but has no internet connection")
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(e.addr.Addr().String(), strconv.Itoa(int(e.addr.Port()))), Fragment: "LAN " + id}
	if f.socks {
		u.Scheme = "socks5"
	}
	if user != "" {
		u.User = url.UserPassword(user, pass)
	}
	return u.String(), nil
}

func (m *Manager) setScanning(ctx context.Context, d int) {
	m.mu.Lock()
	m.scans += d
	m.mu.Unlock()
	m.emit(ctx)
}

func (m *Manager) emit(ctx context.Context) {
	// Detached: the last event of a cancelled scan must still be complete.
	m.bus.Emit(nr.EventDiscovery, m.List(context.WithoutCancel(ctx)))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
