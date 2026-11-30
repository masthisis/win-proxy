package platform

// lease_nix_test.go — the unix-likes lease flow (issue #19, v2.0.0) proven
// with a fake backend: snapshot-once, restore-on-disable, crash recovery,
// foreign-proxy respect. Runs on every platform (pure logic).

import (
	"errors"
	"path/filepath"
	"testing"
)

// fakeBackend records every operation and simulates OS state.
type fakeBackend struct {
	state SysProxyState
	pac   string

	applied  []string // server values apply() installed
	cleared  int
	restored []SysProxyState
	pacSets  []string

	failApply error
}

func (f *fakeBackend) get() (SysProxyState, error) { return f.state, nil }

func (f *fakeBackend) preState() (SysProxyState, []ServiceSnapshot) {
	return f.state, nil
}

func (f *fakeBackend) apply(server, bypass string) error {
	if f.failApply != nil {
		return f.failApply
	}
	f.applied = append(f.applied, server)
	f.state = SysProxyState{Enabled: true, Server: server, Bypass: bypass}
	return nil
}

func (f *fakeBackend) clear() error {
	f.cleared++
	f.state.Enabled = false
	return nil
}

func (f *fakeBackend) restore(snap *ProxySnapshot) error {
	f.restored = append(f.restored, SysProxyState{
		Enabled: snap.PrevEnabled, Server: snap.PrevServer, Bypass: snap.PrevBypass,
	})
	f.state = SysProxyState{Enabled: snap.PrevEnabled, Server: snap.PrevServer, Bypass: snap.PrevBypass}
	return nil
}

func (f *fakeBackend) pacGet() (string, error) { return f.pac, nil }

func (f *fakeBackend) pacSet(url string) error {
	f.pacSets = append(f.pacSets, url)
	f.pac = url
	return nil
}

func newLeaseTest(t *testing.T) *fakeBackend {
	t.Helper()
	SetSnapshotDir(t.TempDir())
	return &fakeBackend{}
}

// TestLease_SnapshotOnce: the FIRST enable records the pre-state; repeated
// toggles never clobber it, and the disable restores exactly it.
func TestLease_SnapshotOnce(t *testing.T) {
	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: true, Server: "10.0.0.1:3128", Bypass: "corp.local"}

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(leaseSetSystemProxy(f, true, "127.0.0.1:7897", "localhost"))
	// Toggle off/on again: the pre-state must stay the original one.
	must(leaseSetSystemProxy(f, false, "127.0.0.1:7897", ""))
	must(leaseSetSystemProxy(f, true, "127.0.0.1:7897", "localhost"))
	must(leaseSetSystemProxy(f, false, "127.0.0.1:7897", ""))

	if len(f.restored) != 2 {
		t.Fatalf("expected 2 restores, got %d", len(f.restored))
	}
	got := f.restored[1]
	if got.Server != "10.0.0.1:3128" || got.Bypass != "corp.local" || !got.Enabled {
		t.Fatalf("restore wrote %v, want the original corporate proxy", got)
	}
	if f.state.Server != "10.0.0.1:3128" {
		t.Fatalf("final state = %v, want the user's original proxy", f.state)
	}
	if loadSnapshot() != nil {
		t.Fatalf("lease must be cleared after a clean disable")
	}
}

// TestLease_DisableWithoutLease: no snapshot = plain disable (legacy path).
func TestLease_DisableWithoutLease(t *testing.T) {
	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: true, Server: "127.0.0.1:7897"}

	if err := leaseSetSystemProxy(f, false, "127.0.0.1:7897", ""); err != nil {
		t.Fatal(err)
	}
	if f.cleared != 1 {
		t.Fatalf("expected a plain clear, got %d", f.cleared)
	}
	if f.state.Enabled {
		t.Fatalf("proxy must be off after the plain clear")
	}
}

// TestLease_CrashRecovery: a lease that survived a crash is recovered at
// the next boot — the user's pre-state is written back.
func TestLease_CrashRecovery(t *testing.T) {
	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: false, Server: "", Bypass: ""}

	if err := leaseSetSystemProxy(f, true, "127.0.0.1:7897", "localhost"); err != nil {
		t.Fatal(err)
	}
	// Crash: the lease survives, the proxy is still ours.
	if err := leaseRecover(f); err != nil {
		t.Fatal(err)
	}
	if f.state.Enabled || f.state.Server != "" {
		t.Fatalf("recovery must restore the no-proxy pre-state, got %v", f.state)
	}
	if loadSnapshot() != nil {
		t.Fatalf("lease must be dropped after recovery")
	}
}

// TestLease_ForeignProxyRespected: a proxy that took over after we crashed
// is left untouched; the lease is simply dropped.
func TestLease_ForeignProxyRespected(t *testing.T) {
	f := newLeaseTest(t)
	if err := leaseSetSystemProxy(f, true, "127.0.0.1:7897", ""); err != nil {
		t.Fatal(err)
	}
	// While we were dead, another tool installed its own proxy.
	f.state = SysProxyState{Enabled: true, Server: "192.168.1.5:8080"}

	if err := leaseRecover(f); err != nil {
		t.Fatal(err)
	}
	if f.state.Server != "192.168.1.5:8080" || !f.state.Enabled {
		t.Fatalf("the foreign proxy must stay untouched, got %v", f.state)
	}
	if loadSnapshot() != nil {
		t.Fatalf("the stale lease must be dropped")
	}
}

// TestLease_PACClearedAfterCrash: a PAC URL we set must not outlive a
// crashed session when there was no PAC before us.
func TestLease_PACClearedAfterCrash(t *testing.T) {
	f := newLeaseTest(t)
	if err := leaseSetSystemProxy(f, true, "127.0.0.1:7897", ""); err != nil {
		t.Fatal(err)
	}
	f.pac = "http://127.0.0.1:7899/proxy.pac" // we had set PAC, then died

	if err := leaseRecover(f); err != nil {
		t.Fatal(err)
	}
	if f.pac != "" {
		t.Fatalf("PAC must be cleared after recovery, got %q", f.pac)
	}
}

// TestLease_ApplyFailure: a failing apply never leaves a stale lease
// thinking it owns a proxy it could not write.
func TestLease_ApplyFailure(t *testing.T) {
	f := newLeaseTest(t)
	f.failApply = errors.New("boom")

	if err := leaseSetSystemProxy(f, true, "127.0.0.1:7897", ""); err == nil {
		t.Fatal("apply error must surface")
	}
	if len(f.applied) != 0 {
		t.Fatalf("no apply may succeed, got %v", f.applied)
	}
	// The lease file exists (written before apply) — the next disable or
	// boot recovery handles it; nothing crashes.
	if err := leaseSetSystemProxy(f, false, "127.0.0.1:7897", ""); err != nil {
		t.Fatal(err)
	}
}

func TestLeasePathIsolation(t *testing.T) {
	// SetSnapshotDir with "" disables the bookkeeping entirely.
	SetSnapshotDir("")
	defer SetSnapshotDir(filepath.Join(t.TempDir(), "x"))
	f := &fakeBackend{state: SysProxyState{Enabled: true, Server: "10.0.0.1:3128"}}
	if err := leaseSetSystemProxy(f, true, "127.0.0.1:7897", ""); err != nil {
		t.Fatal(err)
	}
	if err := leaseSetSystemProxy(f, false, "127.0.0.1:7897", ""); err != nil {
		t.Fatal(err)
	}
	if f.cleared != 1 {
		t.Fatalf("without a lease dir the legacy plain disable must run, got %d clears", f.cleared)
	}
}
