package platform

// lease.go — the "system proxy lease" shared by every OS (#135, #19, #189):
//
//   - the first time we touch the OS proxy or PAC setting, whatever the user
//     had is recorded; later changes never overwrite that record;
//   - releasing puts exactly that state back;
//   - a session that dies dirty is released at the next boot;
//   - settings that are not ours are never touched: without a lease there is
//     nothing to undo, and a proxy or PAC that replaced ours stays.
//
// The static proxy and the PAC URL share one lease, because enabling one
// means switching the other off.
//
// Pure logic, no build tag: it is unit-tested on every platform with a fake
// backend (lease_test.go, ownership_test.go). Only the backends are per-OS.

import (
	"errors"
	"net"
	"net/url"
	"sync"
	"time"
)

// proxyBackend is the OS adapter behind the shared lease flow.
type proxyBackend interface {
	// get reports the aggregate user-visible proxy state.
	get() (SysProxyState, error)
	// preState captures the full pre-NeuroRift state (aggregate plus any
	// per-service detail the platform needs to restore later).
	preState() (SysProxyState, []ServiceSnapshot)
	// apply installs our server ("127.0.0.1:7897") with the bypass list.
	apply(server, bypass string) error
	// clear disables the proxy without any lease bookkeeping.
	clear() error
	// restore writes a snapshotted state back.
	restore(snap *ProxySnapshot) error
	pacGet() (string, error)
	pacSet(url string) error
}

// leaseMu serializes lease changes: the UI, the proxy guard and shutdown all
// make them.
var leaseMu sync.Mutex

func setSystemProxy(enabled bool, server, bypass string) error {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	b := osProxy()
	switch {
	case b != nil:
		return leaseSetSystemProxy(b, enabled, server, bypass)
	case enabled:
		return errors.New(noProxyBackend)
	}
	return nil
}

func setPACAutoconfig(url string) error {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	if b := osProxy(); b != nil {
		return leaseSetPAC(b, url)
	}
	return errors.New(noProxyBackend)
}

func recoverSystemProxy() error {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	if b := osProxy(); b != nil {
		return leaseRecover(b)
	}
	return nil
}

func getSystemProxy() (SysProxyState, error) {
	if b := osProxy(); b != nil {
		return b.get()
	}
	return SysProxyState{}, nil
}

// leaseSetSystemProxy installs our static proxy, or releases the lease.
func leaseSetSystemProxy(b proxyBackend, enabled bool, server, bypass string) error {
	if !enabled {
		return leaseRelease(b, server)
	}
	return leaseUpdate(b, server, "", func() error {
		// A PAC URL would win over the static proxy.
		if pac, _ := b.pacGet(); pac != "" {
			if err := b.pacSet(""); err != nil {
				return err
			}
		}
		return b.apply(server, bypass)
	})
}

// leaseSetPAC installs our PAC URL and switches the static proxy off.
func leaseSetPAC(b proxyBackend, pacURL string) error {
	return leaseUpdate(b, "", pacURL, func() error {
		if cur, _ := b.get(); cur.Enabled {
			if err := b.clear(); err != nil {
				return err
			}
		}
		return b.pacSet(pacURL)
	})
}

// leaseUpdate records the user's state if we hold no lease yet, notes the
// value we are about to write ("" = unchanged) and runs write. Our own value
// must follow every change: after a port change the old one would make our
// proxy look foreign, and it would be left behind on a dead port.
func leaseUpdate(b proxyBackend, server, pacURL string, write func() error) error {
	old := loadSnapshot()
	var next ProxySnapshot
	if old != nil {
		next = *old
	} else {
		next = takeSnapshot(b, server, pacURL)
	}
	if server != "" {
		next.OurServer = server
	}
	if pacURL != "" {
		next.OurPACURL = pacURL
	}
	saveSnapshot(next)
	err := write()
	if err != nil && old != nil {
		// Keep recognising the previous value when it is still in place.
		cur, _ := b.get()
		pac, _ := b.pacGet()
		if cur.Server == old.OurServer {
			next.OurServer = old.OurServer
		}
		if pac == old.OurPACURL {
			next.OurPACURL = old.OurPACURL
		}
		saveSnapshot(next)
	}
	return err
}

// takeSnapshot captures the user's settings. Entries that an older version
// left behind without a lease are ours, not the user's.
func takeSnapshot(b proxyBackend, server, pacURL string) ProxySnapshot {
	prev, services := b.preState()
	if prev.Server == server {
		prev = SysProxyState{Bypass: prev.Bypass}
	}
	pac, _ := b.pacGet()
	if pac == pacURL || deadLoopback(pac) {
		pac = ""
	}
	return ProxySnapshot{
		TakenAt:     time.Now(),
		PrevEnabled: prev.Enabled,
		PrevServer:  prev.Server,
		PrevBypass:  prev.Bypass,
		PrevPAC:     pac,
		Services:    services,
	}
}

// deadLoopback reports a PAC URL on this machine that nobody serves.
func deadLoopback(pac string) bool {
	u, err := url.Parse(pac)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() || u.Port() == "" {
		return false
	}
	conn, err := net.DialTimeout("tcp", u.Host, 500*time.Millisecond)
	if err != nil {
		return true
	}
	_ = conn.Close()
	return false
}

// leaseRelease undoes our changes. Without a lease only a live proxy equal
// to server ("" = none), i.e. our own leftover, is switched off.
func leaseRelease(b proxyBackend, server string) error {
	cur, err := b.get()
	if err != nil {
		return err
	}
	snap := loadSnapshot()
	if snap == nil {
		if server != "" && cur.Enabled && cur.Server == server {
			return b.clear()
		}
		return nil
	}
	pac, err := b.pacGet()
	if err != nil {
		return err
	}
	ourPAC := pac != "" && pac == snap.OurPACURL
	if !restoreDecision(cur, snap) || (pac != "" && !ourPAC) {
		// Someone else took over: remove what is still ours, restore nothing.
		if cur.Enabled && cur.Server != "" && cur.Server == snap.OurServer {
			if err := b.clear(); err != nil {
				return err
			}
		}
		if ourPAC {
			if err := b.pacSet(""); err != nil {
				return err
			}
		}
		clearSnapshot()
		return nil
	}
	// The PAC goes first: on GNOME clearing it resets the whole proxy mode.
	if ourPAC {
		if err := b.pacSet(""); err != nil {
			return err
		}
	}
	if err := b.restore(snap); err != nil {
		return err
	}
	if snap.PrevPAC != "" {
		if err := b.pacSet(snap.PrevPAC); err != nil {
			return err
		}
	}
	clearSnapshot()
	return nil
}

// leaseRecover runs once at boot: a surviving lease means the last session
// died (crash, force kill) before it could release its proxy.
func leaseRecover(b proxyBackend) error {
	if loadSnapshot() == nil {
		return nil
	}
	return leaseRelease(b, "")
}
