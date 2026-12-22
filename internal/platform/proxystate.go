package platform

// proxystate.go — the persisted "system proxy lease" (user report 2026-11:
// "it messed up my entire pc internet").
//
// Before overwriting the WinINET proxy settings we snapshot whatever the
// user had (ProxyServer/ProxyOverride/AutoConfigURL, enabled flag) into
// proxy-snapshot.json inside the app data dir. Disabling the proxy restores
// that snapshot instead of leaving our dead 127.0.0.1:<port> strings in the
// registry. If the app dies before the disable (crash, Task-Manager kill),
// the snapshot survives — the next boot's RecoverSystemProxy() puts the
// user's original settings back.
//
// The file itself is tiny cross-platform JSON so the logic is testable on
// every platform; only the registry access stays behind the Windows build
// tag.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// ProxySnapshot records the pre-NeuroRift system proxy state plus what we
// overwrote it with, so a later restore can tell "ours" from "foreign".
type ProxySnapshot struct {
	TakenAt time.Time `json:"takenAt"`

	// OurServer is the 127.0.0.1:<mixed-port> entry we wrote.
	OurServer string `json:"ourServer"`
	// OurPACURL is the PAC AutoConfigURL we wrote ("" when we never set PAC).
	OurPACURL string `json:"ourPacUrl"`

	// Prev* is the state found before we enabled anything.
	PrevEnabled bool   `json:"prevEnabled"`
	PrevServer  string `json:"prevServer"`
	PrevBypass  string `json:"prevBypass"`
	PrevPAC     string `json:"prevPac"`

	// Services holds per-network-service snapshots on platforms where the
	// proxy is configured per service (macOS networksetup; issue #19).
	// Nil wherever a single user-level proxy exists — the scalar Prev*
	// fields are authoritative there.
	Services []ServiceSnapshot `json:"services,omitempty"`
}

// ServiceSnapshot is the pre-NeuroRift proxy state of one network service
// (macOS: "Wi-Fi", "Ethernet", ...). Mirrors the scalar Prev* fields.
type ServiceSnapshot struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Server  string `json:"server"`
	Bypass  string `json:"bypass"`
	PAC     string `json:"pac"`
}

// snapshotPath is set by SetSnapshotDir; "" keeps the lease in memory only.
var snapshotPath string

// lease is this process's copy. The file only exists for crash recovery, so
// a full disk must not make us forget what to clean up.
var lease *ProxySnapshot

// SetSnapshotDir points the proxy lease at dir (the app data root). Call
// once at boot, before any proxy operation.
func SetSnapshotDir(dir string) {
	lease = nil
	if dir == "" {
		snapshotPath = ""
		return
	}
	snapshotPath = filepath.Join(dir, "proxy-snapshot.json")
}

// saveSnapshot stores the lease. Writing the file is best effort: a failure
// only loses crash recovery.
func saveSnapshot(s ProxySnapshot) {
	lease = &s
	if snapshotPath == "" {
		return
	}
	data, err := json.MarshalIndent(&s, "", "  ")
	if err != nil {
		return
	}
	tmp := snapshotPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, snapshotPath)
}

// loadSnapshot returns the pending lease, or nil when none exists.
func loadSnapshot() *ProxySnapshot {
	if lease != nil {
		return lease
	}
	if snapshotPath == "" {
		return nil
	}
	data, err := os.ReadFile(snapshotPath)
	if err != nil {
		return nil
	}
	var s ProxySnapshot
	if json.Unmarshal(data, &s) != nil {
		return nil
	}
	return &s
}

// clearSnapshot removes the lease file (we restored, or it is obsolete).
func clearSnapshot() {
	lease = nil
	if snapshotPath != "" {
		_ = os.Remove(snapshotPath)
	}
}

// restoreDecision reports whether the current registry state is still ours
// to clean up (or neutral), i.e. a foreign proxy has NOT taken over in the
// meantime. Pure function — unit-tested on every platform.
func restoreDecision(cur SysProxyState, snap *ProxySnapshot) bool {
	if snap == nil {
		return false
	}
	if cur.Enabled && cur.Server != "" && cur.Server != snap.OurServer {
		// Another app installed its own live proxy after we crashed:
		// leave it alone.
		return false
	}
	return true
}
