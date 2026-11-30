package platform

// lease_nix.go — the shared "system proxy lease" flow for the unix-likes
// (issue #19, v2.0.0). Windows already carries the full lease discipline
// (platform_windows.go + proxystate.go, hotfix #135); Linux and macOS get
// the exact same contract through a small per-OS backend:
//
//   - enabling snapshots whatever the user had before us (once — repeated
//     toggles never clobber the recorded pre-state);
//   - disabling restores that snapshot instead of leaving our dead
//     127.0.0.1:<port> behind;
//   - a session that dies dirty is recovered at the next boot;
//   - a foreign proxy that took over in the meantime is never touched.
//
// Pure logic, no build tag: it compiles everywhere and is unit-tested on
// every platform via fake backends (lease_nix_test.go); only the backends
// themselves are per-OS.

import "time"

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

// leaseSetSystemProxy is the setSystemProxy entry for unix backends.
func leaseSetSystemProxy(b proxyBackend, enabled bool, server, bypass string) error {
	if !enabled {
		return leaseDisable(b)
	}
	// Lease the user's current settings: only record the FIRST enable (a
	// snapshot already on disk holds the true pre-state) so repeated toggles
	// cannot clobber it.
	if loadSnapshot() == nil {
		prev, services := b.preState()
		pac, _ := b.pacGet()
		saveSnapshot(ProxySnapshot{
			TakenAt:     time.Now(),
			OurServer:   server,
			PrevEnabled: prev.Enabled,
			PrevServer:  prev.Server,
			PrevBypass:  prev.Bypass,
			PrevPAC:     pac,
			Services:    services,
		})
	}
	return b.apply(server, bypass)
}

// leaseDisable is the disable path: when we hold a lease and the OS still
// carries OUR values, the user's pre-NeuroRift settings are written back
// verbatim. No lease = plain disable.
func leaseDisable(b proxyBackend) error {
	snap := loadSnapshot()
	if snap == nil {
		return b.clear()
	}
	cur, _ := b.get()
	if !restoreDecision(cur, snap) {
		clearSnapshot() // foreign proxy is live — keep it, drop our lease
		return b.clear()
	}
	if err := b.restore(snap); err != nil {
		return err
	}
	clearSnapshot()
	return nil
}

// leaseRecover runs once at boot: a surviving lease means the last session
// enabled our proxy and died before disabling it (crash, force kill). Put
// the user's original settings back; a foreign proxy that took over in the
// meantime is respected and the lease simply dropped.
func leaseRecover(b proxyBackend) error {
	snap := loadSnapshot()
	if snap == nil {
		return nil
	}
	cur, err := b.get()
	if err != nil {
		return err
	}
	if !restoreDecision(cur, snap) {
		clearSnapshot()
		return nil
	}
	if err := leaseDisable(b); err != nil {
		return err
	}
	// The PAC URL must not outlive a crashed session either.
	if snap.PrevPAC == "" {
		if url, err := b.pacGet(); err == nil && url != "" {
			_ = b.pacSet("")
		}
	}
	return nil
}
