package engine

import (
	"strings"
	"testing"

	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/settings"
)

// TestGenerateNodes_NameShape (issue #213): per-subscription name shaping
// lands in that provider's override block — prefix/suffix as
// additional-prefix/additional-suffix, the regex rename as proxy-name
// {pattern,target} — and two providers with different prefixes emit two
// distinct blocks (no cross-provider leak).
func TestGenerateNodes_NameShape(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub A", Kind: profile.KindNodes,
			NamePrefix: "[A] ", NamePattern: "HK-\\d+", NameTarget: "HK"},
		profile.Profile{ID: "bbbb", Name: "Sub B", Kind: profile.KindNodes,
			NameSuffix: " #B"},
		profile.Profile{ID: "cccc", Name: "Sub C", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "additional-prefix: '[A] '") {
		t.Errorf("provider A prefix missing:\n%s", out)
	}
	if !strings.Contains(out, "pattern: HK-") || !strings.Contains(out, "target: HK") {
		t.Errorf("provider A proxy-name rename missing:\n%s", out)
	}
	if !strings.Contains(out, "additional-suffix: ' #B'") {
		t.Errorf("provider B suffix missing:\n%s", out)
	}
	// Provider C has no shaping: it must carry neither piece.
	if got := strings.Count(out, "additional-prefix"); got != 1 {
		t.Errorf("additional-prefix must appear exactly once (provider A), got %d", got)
	}
	if got := strings.Count(out, "additional-suffix"); got != 1 {
		t.Errorf("additional-suffix must appear exactly once (provider B), got %d", got)
	}
}

// TestGenerateNodes_NameShapeEmptyIsByteIdentical (issue #213): with no
// name shaping and factory node defaults, no override block exists at all
// — the config is exactly what shipped before #213.
func TestGenerateNodes_NameShapeEmptyIsByteIdentical(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "override:") ||
		strings.Contains(out, "additional-prefix") ||
		strings.Contains(out, "proxy-name") {
		t.Errorf("no override block may exist without shaping or forced defaults:\n%s", out)
	}
}

// TestGenerateNodes_NameShapeWithGlobalDefaults (issue #213): per-profile
// shaping and the #96 global defaults coexist in one block — the global
// part must not be lost when a profile adds its own fields.
func TestGenerateNodes_NameShapeWithGlobalDefaults(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes, NamePrefix: "[X] "},
	)
	st := gen.Settings.Get()
	st.Nodes = settings.Nodes{UDP: true}
	gen.Settings.Replace(st)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ov := providerBlock(t, out)
	if !strings.Contains(ov, "udp: true") || !strings.Contains(ov, "additional-prefix: '[X] '") {
		t.Errorf("global and per-profile override fields must coexist:\n%s", ov)
	}
}
