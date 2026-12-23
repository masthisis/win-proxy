package settings

import (
	"testing"

	"github.com/neurorift/neurorift/internal/nr"
)

// TestSanitizeCustomGroups covers the custom-group normalization (#198):
// trimming, reserved/duplicate names dropped, type and strategy whitelists,
// per-type field hygiene (url-test owns tolerance, load-balance owns
// strategy, select carries no health-check knobs), regex filters dropped
// when they do not compile, exclude-type kept to plain tokens, factory
// output stays an empty list.
func TestSanitizeCustomGroups(t *testing.T) {
	got := sanitizeCustomGroups([]CustomGroup{
		{Name: " HK Pool ", Type: "load-balance", Strategy: "consistent-hashing", Filter: "(?i)hk|hongkong", Enabled: true},
		{Name: "HK Pool", Type: "select", Enabled: true},                            // duplicate name — dropped
		{Name: "DIRECT", Type: "select", Enabled: true},                             // reserved — dropped
		{Name: nr.GroupAutoSelect, Type: "url-test", Enabled: true},                 // built-in — dropped
		{Name: "", Type: "select", Enabled: true},                                   // empty — dropped
		{Name: "Auto", Type: "relay", Enabled: true},                                // removed from the core — falls back to select
		{Name: "LB Bad", Type: "load-balance", Strategy: "lightgbm", Enabled: true}, // unknown strategy — cleared
		{Name: "UT", Type: "url-test", Tolerance: 99999, IntervalSec: 5, URL: "ftp://x", Enabled: true},
		{Name: "BadRegex", Type: "url-test", Filter: "([a", Enabled: true},
		{Name: "Typed", Type: "url-test", ExcludeType: " Shadowsocks | Hysteria2 | shadowsocks | re.gex ", Enabled: true},
		{Name: "Sel Knobs", Type: "select", IntervalSec: 600, URL: "https://x/y", Tolerance: 100, Strategy: "round-robin", Enabled: true},
		{Name: "Disabled", Type: "url-test", Enabled: false},
	})
	byName := map[string]CustomGroup{}
	for _, g := range got {
		byName[g.Name] = g
	}
	if len(got) != 8 {
		t.Fatalf("want 8 surviving rows, got %d: %+v", len(got), got)
	}
	lb := byName["HK Pool"]
	if lb.Type != "load-balance" || lb.Strategy != "consistent-hashing" || lb.Filter != "(?i)hk|hongkong" {
		t.Errorf("load-balance row mangled: %+v", lb)
	}
	if lb.Tolerance != 0 {
		t.Errorf("non-url-test tolerance must be zeroed: %+v", lb)
	}
	autofallback := byName["Auto"]
	if autofallback.Type != "select" {
		t.Errorf("relay must fall back to select: %+v", autofallback)
	}
	if s := byName["LB Bad"].Strategy; s != "" {
		t.Errorf("unknown strategy must be cleared, got %q", s)
	}
	ut := byName["UT"]
	if ut.Tolerance != 50 || ut.IntervalSec != 300 || ut.URL != "" {
		t.Errorf("url-test clamps wrong: %+v (tolerance %d interval %d url %q)", ut, ut.Tolerance, ut.IntervalSec, ut.URL)
	}
	if f := byName["BadRegex"].Filter; f != "" {
		t.Errorf("non-compiling regex must be dropped, got %q", f)
	}
	if et := byName["Typed"].ExcludeType; et != "Shadowsocks|Hysteria2" {
		t.Errorf("exclude-type must keep word tokens, dedupe case-insensitively and drop the rest, got %q", et)
	}
	sel := byName["Sel Knobs"]
	if sel.IntervalSec != 0 || sel.URL != "" || sel.Tolerance != 0 || sel.Strategy != "" {
		t.Errorf("select must carry no auto-decide knobs: %+v", sel)
	}
	if d := byName["Disabled"]; d.Name != "Disabled" || d.Enabled {
		t.Errorf("disabled row must survive untouched: %+v", d)
	}

	if out := sanitizeCustomGroups(nil); len(out) != 0 {
		t.Errorf("nil must sanitize to an empty list, got %+v", out)
	}
}

// TestSanitizeCustomGroups_Cap32 proves the list never grows without bound.
func TestSanitizeCustomGroups_Cap32(t *testing.T) {
	in := make([]CustomGroup, 0, 40)
	for i := 0; i < 40; i++ {
		in = append(in, CustomGroup{Name: string(rune('a'+i%26)) + string(rune('a'+i/26)) + "-g", Type: "select", Enabled: true})
	}
	if got := sanitizeCustomGroups(in); len(got) != 32 {
		t.Errorf("cap 32 exceeded: %d", len(got))
	}
}

// TestCustomGroups_NeedsConfigReload proves a group edit triggers the
// engine reapply path (config regeneration), like every other generation
// input.
func TestCustomGroups_NeedsConfigReload(t *testing.T) {
	base := Default()
	with := base
	with.CustomGroups = []CustomGroup{{Name: "G", Type: "select", Enabled: true}}
	if !NeedsConfigReload(base, with) {
		t.Fatal("adding a custom group must trigger a config reload")
	}
	if NeedsConfigReload(with, with) {
		t.Fatal("identical groups must not trigger a reload")
	}
	changed := with
	changed.CustomGroups = []CustomGroup{{Name: "G", Type: "url-test", Enabled: true}}
	if !NeedsConfigReload(with, changed) {
		t.Fatal("a type change must trigger a reload")
	}
}
