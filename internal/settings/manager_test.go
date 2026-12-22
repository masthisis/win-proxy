package settings

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/neurorift/neurorift/internal/bus"
)

// TestNewManager_MigratesLegacySettings verifies that a settings.json
// written before the self-updater (#13) — no "updates" block — gets the
// default Updates (autoCheck on) instead of the JSON zero value (off).
func TestNewManager_MigratesLegacySettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	legacy := `{"language":"en","mode":"rule"}`
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(path, nil, nil)
	got := m.Get()
	if !got.Updates.AutoCheck {
		t.Fatalf("legacy settings must migrate to autoCheck=true, got %+v", got.Updates)
	}
	if got.Updates.IncludePrerelease {
		t.Fatalf("includePrerelease must default to false")
	}
	if got.Mode != "rule" || got.Language != "en" {
		t.Fatalf("legacy fields must survive migration: %+v", got)
	}
}

// TestDefault_IncludesUpdateDefaults pins the factory defaults.
func TestDefault_IncludesUpdateDefaults(t *testing.T) {
	d := Default()
	if !d.Updates.AutoCheck || d.Updates.IncludePrerelease {
		t.Fatalf("default updates = %+v", d.Updates)
	}
}

func TestProxyModeAndPACValidation(t *testing.T) {
	// Invalid proxyMode falls back to legacy (empty), valid ones stick.
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"off", "off"},
		{"system", "system"},
		{"pac", "pac"},
		{"bogus", ""},
	} {
		s := Default()
		s.ProxyMode = tc.in
		s.validate()
		if s.ProxyMode != tc.want {
			t.Errorf("proxyMode %q -> %q, want %q", tc.in, s.ProxyMode, tc.want)
		}
	}

	// PAC port out of range resets to the default; in-range sticks.
	s := Default()
	s.PAC.Port = 80 // privileged and below the clamp floor
	s.validate()
	if s.PAC.Port != 7899 {
		t.Fatalf("PAC port 80 -> %d, want default 7899", s.PAC.Port)
	}
	s = Default()
	s.PAC.Port = 18123
	s.validate()
	if s.PAC.Port != 18123 {
		t.Fatalf("PAC port 18123 -> %d, want unchanged", s.PAC.Port)
	}

	// An oversized user script falls back to the built-in default (empty).
	s = Default()
	s.PAC.Script = strings.Repeat("x", 64*1024+1)
	s.validate()
	if s.PAC.Script != "" {
		t.Fatal("oversized PAC script must reset to the default")
	}
}

// TestSanitizeRoutingOverrides_IPTypes (issue #104): ip-cidr rows need a
// valid CIDR, geoip rows a two-letter country code or LAN/PRIVATE; rows
// that would break the core config are dropped, not corrected.
func TestSanitizeRoutingOverrides_IPTypes(t *testing.T) {
	got := sanitizeRoutingOverrides([]RoutingOverride{
		{Pattern: "10.0.0.0/8", Type: "ip-cidr", Target: "DIRECT"},
		{Pattern: "bogus", Type: "ip-cidr", Target: "DIRECT"},
		{Pattern: "fd00::/8", Type: "ip-cidr", Target: "DIRECT"},
		{Pattern: " ir ", Type: "geoip", Target: "DIRECT"},
		{Pattern: "USA", Type: "geoip", Target: "DIRECT"},
		{Pattern: "lan", Type: "geoip", Target: "DIRECT"},
	})
	if len(got) != 4 {
		t.Fatalf("want 4 overrides (bogus CIDR + 3-letter geoip dropped), got %d: %+v", len(got), got)
	}
	for _, o := range got {
		switch o.Type {
		case "ip-cidr":
			if o.Pattern != "10.0.0.0/8" && o.Pattern != "fd00::/8" {
				t.Errorf("unexpected ip-cidr %q", o.Pattern)
			}
		case "geoip":
			if o.Pattern != "ir" && o.Pattern != "lan" {
				t.Errorf("unexpected geoip %q (want trimmed/lowercase kept as-is)", o.Pattern)
			}
		}
	}
}

// TestNewManager_MigratesLegacyBypassCN (issue #131): a settings.json
// written before the routing.bypass list — flat "bypassCN": true (#96) —
// migrates to routing.bypass ["cn"], and the dead flat flag is cleared so
// the migration never re-fires (an all-off list is final).
func TestNewManager_MigratesLegacyBypassCN(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	legacy := `{"language":"en","mode":"rule","bypassCN":true}`
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	b := bus.New(slog.Default())
	m := NewManager(path, b, nil)
	got := m.Get()
	if len(got.Routing.Bypass) != 1 || got.Routing.Bypass[0] != "cn" {
		t.Fatalf("legacy bypassCN must migrate to routing.bypass [cn], got %v", got.Routing.Bypass)
	}
	if got.BypassCN {
		t.Fatalf("the legacy flat flag must be cleared after migration")
	}
	// Saving and reloading keeps the migrated state (idempotent).
	if _, err := m.Replace(got); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(path, nil, nil)
	if len(m2.Get().Routing.Bypass) != 1 || m2.Get().Routing.Bypass[0] != "cn" {
		t.Fatalf("migrated bypass must survive save+reload, got %v", m2.Get().Routing.Bypass)
	}
}

// TestNewManager_AllOffBypassStaysOff (issue #131): an explicitly emptied
// bypass list must NOT be resurrected by the legacy flag (cleared on the
// first validate pass).
func TestNewManager_AllOffBypassStaysOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	st := Default()
	st.Routing.Bypass = []string{}
	st.BypassCN = false // simulate an already-migrated, all-off document
	if err := os.WriteFile(path, []byte(toJSON(st)), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(path, nil, nil)
	if len(m.Get().Routing.Bypass) != 0 {
		t.Fatalf("all-off bypass must stay off, got %v", m.Get().Routing.Bypass)
	}
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// TestDiscoveryDefaultsOnAndStaysOff (issue #181): documents from older
// versions get LAN discovery, and switching it off survives a restart.
func TestDiscoveryDefaultsOnAndStaysOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"language":"en"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(path, bus.New(nil), nil)
	s := m.Get()
	if s.Discovery.Disabled {
		t.Fatal("must be on for existing installs")
	}
	s.Discovery.Disabled = true
	if _, err := m.Replace(s); err != nil {
		t.Fatal(err)
	}
	if !NewManager(path, bus.New(nil), nil).Get().Discovery.Disabled {
		t.Fatal("off was lost on restart")
	}
}

// Two writers changing different fields must both win (issue #187).
func TestUpdateKeepsConcurrentEdits(t *testing.T) {
	m := NewManager(filepath.Join(t.TempDir(), "settings.json"), bus.New(slog.Default()), nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if _, _, err := m.Update(func(s *Settings) {
				s.ProxyChains = append(slices.Clone(s.ProxyChains), ProxyChain{
					ID: fmt.Sprint("c", i), Node: fmt.Sprint("n", i), Via: "front",
				})
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(m.Get().ProxyChains); n != 20 {
		t.Fatalf("%d of 20 concurrent edits survived", n)
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// The parent "folder" is a file, so every save fails.
	m := NewManager(filepath.Join(blocker, "settings.json"), bus.New(slog.Default()), nil)
	before := m.Get().Mode
	next := m.Get()
	next.Mode = "global"
	got, err := m.Replace(next)
	if err == nil {
		t.Fatal("save must fail")
	}
	if got.Mode != before || m.Get().Mode != before {
		t.Fatalf("unsaved mode kept: returned %q, current %q, want %q", got.Mode, m.Get().Mode, before)
	}
}
