package platform

import (
	"path/filepath"
	"testing"
)

func TestProxySnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	SetSnapshotDir(dir)
	defer SetSnapshotDir("")

	if loadSnapshot() != nil {
		t.Fatalf("fresh dir must have no lease")
	}

	want := ProxySnapshot{
		OurServer:   "127.0.0.1:7897",
		PrevEnabled: true,
		PrevServer:  "proxy.corp.example:8080",
		PrevBypass:  "localhost;<local>",
	}
	saveSnapshot(want)
	got := loadSnapshot()
	if got == nil {
		t.Fatalf("lease not persisted")
	}
	if got.OurServer != want.OurServer || got.PrevServer != want.PrevServer ||
		got.PrevBypass != want.PrevBypass || got.PrevEnabled != want.PrevEnabled {
		t.Fatalf("round trip mismatch: %+v", got)
	}

	clearSnapshot()
	if loadSnapshot() != nil {
		t.Fatalf("clearSnapshot must remove the lease")
	}
}

func TestProxySnapshotLeaseFileLocation(t *testing.T) {
	dir := t.TempDir()
	SetSnapshotDir(dir)
	defer SetSnapshotDir("")
	saveSnapshot(ProxySnapshot{OurServer: "127.0.0.1:7897"})
	if loadSnapshot() == nil {
		t.Fatalf("expected lease at %s", filepath.Join(dir, "proxy-snapshot.json"))
	}
}

func TestRestoreDecision(t *testing.T) {
	snap := &ProxySnapshot{OurServer: "127.0.0.1:7897"}

	cases := []struct {
		name string
		cur  SysProxyState
		want bool
	}{
		{"still ours", SysProxyState{Enabled: true, Server: "127.0.0.1:7897"}, true},
		{"ours but disabled", SysProxyState{Enabled: false, Server: "127.0.0.1:7897"}, true},
		{"blank server", SysProxyState{Enabled: false, Server: ""}, true},
		{"foreign live proxy", SysProxyState{Enabled: true, Server: "10.0.0.5:3128"}, false},
	}
	for _, c := range cases {
		if got := restoreDecision(c.cur, snap); got != c.want {
			t.Errorf("%s: restoreDecision = %v, want %v", c.name, got, c.want)
		}
	}

	if restoreDecision(SysProxyState{}, nil) {
		t.Errorf("nil snapshot must never restore")
	}
}
