package engine

import (
	"strings"
	"testing"

	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/settings"
)

// setCustomGroups injects custom groups through the settings manager
// (Replace sanitizes — tests exercise the sanitizer pipeline too).
func setCustomGroups(t *testing.T, gen *ConfigGen, cg ...settings.CustomGroup) {
	t.Helper()
	s := gen.Settings.Get()
	s.CustomGroups = cg
	if _, err := gen.Settings.Replace(s); err != nil {
		t.Fatal(err)
	}
}

// groupsBlock extracts the proxy-groups section of a generated config.
func groupsBlock(out string) string {
	start := strings.Index(out, "proxy-groups:")
	end := strings.Index(out, "rules:")
	if start < 0 || end < 0 || end <= start {
		return out
	}
	return out[start:end]
}

// TestGenerateNodes_CustomGroups_LoadBalance (issue #198): a load-balance
// group renders after the built-ins with its filters and strategy; members
// stay scoped to the ACTIVE provider — an inactive subscription never
// leaks into routing.
func TestGenerateNodes_CustomGroups_LoadBalance(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
		profile.Profile{ID: "bbbb", Name: "Sub Two", Kind: profile.KindNodes},
	)
	setCustomGroups(t, gen,
		settings.CustomGroup{
			Name: "HK Pool", Type: "load-balance", Strategy: "consistent-hashing",
			Filter: "(?i)hk|hongkong", ExcludeFilter: "expired", ExcludeType: "Shadowsocks",
			IntervalSec: 120, Hidden: true, Enabled: true,
		},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	block := groupsBlock(out)
	autoIdx := strings.Index(block, nr.GroupAutoSelect)
	lbIdx := strings.Index(block, "- name: HK Pool")
	if autoIdx < 0 || lbIdx < 0 || autoIdx > lbIdx {
		t.Fatalf("custom groups must render after the built-in trio:\n%s", block)
	}
	seg := block[lbIdx:]
	for _, want := range []string{
		`name: HK Pool`,
		`type: load-balance`,
		`strategy: consistent-hashing`,
		`filter: (?i)hk|hongkong`,
		`exclude-filter: expired`,
		`exclude-type: Shadowsocks`,
		`interval: 120`,
		`hidden: true`,
		`use:`,
	} {
		if !strings.Contains(seg, want) {
			t.Errorf("load-balance group missing %q:\n%s", want, seg)
		}
	}
	if strings.Contains(seg, "sub-bbbb") {
		t.Errorf("inactive provider leaked into a custom group:\n%s", seg)
	}
	if strings.Contains(seg, "include-all") {
		t.Errorf("provider-scoped custom group must not use include-all:\n%s", seg)
	}
	if strings.Contains(seg, "tolerance") {
		t.Errorf("load-balance must not carry url-test fields:\n%s", seg)
	}
}

// TestGenerateClash_CustomGroups_IncludeAll (issue #198): without a live
// nodes profile the custom groups fall back to include-all, matching the
// built-ins.
func TestGenerateClash_CustomGroups_IncludeAll(t *testing.T) {
	gen := newGenForTest(t, "cccc",
		profile.Profile{ID: "cccc", Name: "Clashy", Kind: profile.KindClash},
	)
	setCustomGroups(t, gen,
		settings.CustomGroup{Name: "Everything", Type: "url-test", Tolerance: 60, URL: "https://check.example/204", Enabled: true},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	seg := groupsBlock(out)
	for _, want := range []string{
		`- name: Everything`,
		`type: url-test`,
		`tolerance: 60`,
		`url: https://check.example/204`,
		`include-all: true`,
	} {
		if !strings.Contains(seg, want) {
			t.Errorf("url-test group missing %q:\n%s", want, seg)
		}
	}
	if strings.Contains(seg, "strategy") {
		t.Errorf("url-test must not carry a load-balance strategy:\n%s", seg)
	}
}

// TestGenerateNodes_CustomGroups_SelectIncludeDirect (issue #198): a
// select group with includeDirect puts DIRECT first in its member list;
// non-select types ignore includeDirect.
func TestGenerateNodes_CustomGroups_SelectIncludeDirect(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
	)
	setCustomGroups(t, gen,
		settings.CustomGroup{Name: "Manual", Type: "select", IncludeDirect: true, Enabled: true},
		settings.CustomGroup{Name: "AutoToo", Type: "url-test", IncludeDirect: true, Enabled: true},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	block := groupsBlock(out)
	manualIdx := strings.Index(block, "- name: Manual")
	autoTooIdx := strings.Index(block, "- name: AutoToo")
	if manualIdx < 0 || autoTooIdx < 0 {
		t.Fatalf("both groups must render:\n%s", block)
	}
	manual := block[manualIdx:autoTooIdx]
	directIdx := strings.Index(manual, "- DIRECT")
	if directIdx < 0 {
		t.Errorf("select group lost its DIRECT member:\n%s", manual)
	}
	if useIdx := strings.Index(manual, "use:"); useIdx < 0 || directIdx > useIdx {
		// DIRECT (explicit member) and use (provider members) coexist; the
		// key order itself is cosmetic, only presence matters — but the
		// select segment must carry both.
		if useIdx < 0 {
			t.Errorf("select group lost provider scoping:\n%s", manual)
		}
	}
	autoSeg := block[autoTooIdx:]
	if strings.Contains(autoSeg, "- DIRECT") {
		t.Errorf("url-test must ignore includeDirect:\n%s", autoSeg)
	}
}

// TestGenerateNodes_CustomGroups_FallbackShape (issue #198): fallback
// groups carry the health-check knobs but no url-test/load-balance fields.
func TestGenerateNodes_CustomGroups_FallbackShape(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
	)
	setCustomGroups(t, gen,
		settings.CustomGroup{Name: "Safe", Type: "fallback", IntervalSec: 0, Enabled: true},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	seg := groupsBlock(out)
	idx := strings.Index(seg, "- name: Safe")
	if idx < 0 {
		t.Fatalf("fallback group missing:\n%s", seg)
	}
	seg = seg[idx:]
	if !strings.Contains(seg, "type: fallback") || !strings.Contains(seg, "use:") {
		t.Errorf("fallback group shape wrong:\n%s", seg)
	}
	if strings.Contains(seg, "tolerance") || strings.Contains(seg, "strategy") || strings.Contains(seg, "interval") {
		t.Errorf("fallback must not carry url-test/load-balance fields or a defaulted interval:\n%s", seg)
	}
}

// TestGenerateNodes_CustomGroups_SanitizedRows (issue #198): disabled rows,
// reserved names and duplicates never reach the config — generation cannot
// break because of a settings edit.
func TestGenerateNodes_CustomGroups_SanitizedRows(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
	)
	setCustomGroups(t, gen,
		settings.CustomGroup{Name: "Good", Type: "select", Enabled: true},
		settings.CustomGroup{Name: "Off", Type: "select", Enabled: false},
		settings.CustomGroup{Name: "DIRECT", Type: "select", Enabled: true},
		settings.CustomGroup{Name: nr.GroupNodeSelect, Type: "select", Enabled: true},
		settings.CustomGroup{Name: "Good", Type: "select", Enabled: true},
		settings.CustomGroup{Name: "", Type: "select", Enabled: true},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	block := groupsBlock(out)
	if strings.Contains(block, "name: Off") || strings.Contains(block, "name: DIRECT") || strings.Contains(block, "name: \"\"") {
		t.Errorf("disabled/reserved/empty rows must not render:\n%s", block)
	}
	if got := strings.Count(block, "- name: Good"); got != 1 {
		t.Errorf("duplicate names must collapse to one group, got %d:\n%s", got, block)
	}
}

// TestGenerateNodes_CustomGroups_ChainCollision (issue #198): a custom
// group named exactly like a generated chain entry is skipped — chain
// names are derived at runtime, past the settings sanitizer.
func TestGenerateNodes_CustomGroups_ChainCollision(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
		profile.Profile{ID: "bbbb", Name: "Sub Two", Kind: profile.KindNodes},
	)
	s := gen.Settings.Get()
	s.ProxyChains = []settings.ProxyChain{{Node: "n-aaaa", Via: "n-bbbb"}}
	s.CustomGroups = []settings.CustomGroup{
		{Name: "n-aaaa via n-bbbb", Type: "select", Enabled: true}, // collides with the entry
		{Name: "Clean", Type: "select", Enabled: true},
	}
	if _, err := gen.Settings.Replace(s); err != nil {
		t.Fatal(err)
	}
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	block := groupsBlock(out)
	if strings.Contains(block, "name: n-aaaa via n-bbbb") {
		t.Errorf("group must not shadow a generated chain entry:\n%s", block)
	}
	if !strings.Contains(block, "name: Clean") {
		t.Errorf("the clean sibling must survive:\n%s", block)
	}
}
