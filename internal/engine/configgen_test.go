package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/settings"
)

// newGenForTest builds a ConfigGen against a real profile manager whose
// registry contains the given profiles (nodes materialized as provider
// files), mirroring production wiring closely enough for config-shape tests.
func newGenForTest(t *testing.T, activeID string, profiles ...profile.Profile) *ConfigGen {
	t.Helper()
	dir := t.TempDir()
	providers := filepath.Join(dir, "providers")
	clashDir := filepath.Join(dir, "clash")
	for _, d := range []string{providers, clashDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	regPath := filepath.Join(dir, "profiles.json")
	settingsPath := filepath.Join(dir, "settings.json")

	log := testLogger()
	b := bus.New(log)
	set := settings.NewManager(settingsPath, b, log)
	profs := profile.NewManager(regPath, providers, clashDir, b, set, log)

	reg := profile.Registry{Profiles: profiles, ActiveID: activeID}
	for _, p := range profiles {
		if p.Kind == profile.KindNodes {
			if err := profile.WriteProviderFile(profs.ProviderPathFor(p.ID), []profile.Node{
				{Name: "n-" + p.ID, Raw: map[string]any{"name": "n-" + p.ID, "type": "ss", "server": "x", "port": 1, "cipher": "aes-128-gcm", "password": "p"}},
			}); err != nil {
				t.Fatal(err)
			}
		} else {
			clashYaml := "proxies:\n  - name: u1\n    type: ss\n    server: s\n    port: 1\n    cipher: aes-128-gcm\n    password: p\nrules:\n  - MATCH,DIRECT\n"
			if err := os.WriteFile(profs.ClashPathFor(p.ID), []byte(clashYaml), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(regPath, mustJSON(t, reg), 0o644); err != nil {
		t.Fatal(err)
	}
	profs2 := profile.NewManager(regPath, providers, clashDir, b, set, log)
	return &ConfigGen{Settings: set, Profiles: profs2}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestGenerateNodes_DeclaresAllProviders (issue #42): EVERY nodes-kind
// profile must appear as a file provider so the Test Center can test any
// imported subscription — not just the active one.
func TestGenerateNodes_DeclaresAllProviders(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
		profile.Profile{ID: "bbbb", Name: "Sub Two", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sub-aaaa", "sub-bbbb"} {
		if !strings.Contains(out, want+":") {
			t.Errorf("generated config missing provider %q for an inactive subscription (issue #42):\n%s", want, out)
		}
	}
	// Only the ACTIVE provider gets health-check enabled.
	if strings.Count(out, "health-check") != 1 {
		t.Errorf("expected exactly 1 health-check (active provider only), got %d\n%s", strings.Count(out, "health-check"), out)
	}
}

// TestGenerateNodes_ScopesRoutingGroupsToActiveProvider (issue #42): Node
// Select and NR Auto must `use` ONLY the active provider; the hidden
// speed-test group stays include-all so it covers every subscription.
func TestGenerateNodes_ScopesRoutingGroupsToActiveProvider(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
		profile.Profile{ID: "bbbb", Name: "Sub Two", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	// The proxy-groups block must reference ONLY the active provider; the
	// inactive subscription appears solely under proxy-providers.
	groupsStart := strings.Index(out, "proxy-groups:")
	rulesStart := strings.Index(out, "rules:")
	if groupsStart < 0 || rulesStart < 0 || rulesStart <= groupsStart {
		t.Fatalf("malformed config (no proxy-groups/rules):\n%s", out)
	}
	groupsBlock := out[groupsStart:rulesStart]
	if !strings.Contains(groupsBlock, "sub-aaaa") {
		t.Errorf("routing groups do not reference the active provider:\n%s", groupsBlock)
	}
	if strings.Contains(groupsBlock, "sub-bbbb") {
		t.Errorf("inactive provider leaked into a routing group:\n%s", groupsBlock)
	}
	if !strings.Contains(groupsBlock, "include-all: true") {
		t.Errorf("hidden speed-test group lost include-all:\n%s", groupsBlock)
	}
	speedTestIdx := strings.Index(out, "NR SpeedTest")
	nodeSelectIdx := strings.Index(out, "Node Select")
	if speedTestIdx < 0 || nodeSelectIdx < 0 || speedTestIdx > nodeSelectIdx {
		t.Errorf("expected the hidden speed-test group (include-all) before Node Select:\n%s", out)
	}
}

// TestGenerateClash_InjectsAppProviders (issue #42): with a clash profile
// active, every app subscription provider is injected into the user's
// document (without touching user-defined provider keys).
func TestGenerateClash_InjectsAppProviders(t *testing.T) {
	gen := newGenForTest(t, "cccc",
		profile.Profile{ID: "cccc", Name: "Clashy", Kind: profile.KindClash},
		profile.Profile{ID: "bbbb", Name: "Sub Two", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "sub-bbbb:") {
		t.Errorf("app provider sub-bbbb not injected into the clash document:\n%s", out)
	}
	if !strings.Contains(out, "⚡ NR SpeedTest") {
		t.Errorf("hidden speed-test group missing from the clash document:\n%s", out)
	}
}

// TestGenerateNodes_UnionProviders (issue #48 / #8): union-enabled
// subscriptions join the routing groups of the active profile.
func TestGenerateNodes_UnionProviders(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
		profile.Profile{ID: "bbbb", Name: "Sub Two", Kind: profile.KindNodes, Union: true},
		profile.Profile{ID: "cccc", Name: "Sub Three", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	groupsStart := strings.Index(out, "proxy-groups:")
	rulesStart := strings.Index(out, "rules:")
	groupsBlock := out[groupsStart:rulesStart]
	if !strings.Contains(groupsBlock, "sub-aaaa") || !strings.Contains(groupsBlock, "sub-bbbb") {
		t.Errorf("union provider sub-bbbb missing from routing groups:\n%s", groupsBlock)
	}
	if strings.Contains(groupsBlock, "sub-cccc") {
		t.Errorf("non-union inactive provider leaked into routing groups:\n%s", groupsBlock)
	}
}

// setOverrides installs routing overrides through the real settings manager.
func setOverrides(t *testing.T, gen *ConfigGen, ov ...settings.RoutingOverride) {
	t.Helper()
	s := gen.Settings.Get()
	s.RoutingOverrides = ov
	if _, err := gen.Settings.Replace(s); err != nil {
		t.Fatal(err)
	}
}

// TestGenerateNodes_RoutingOverrides (issue #50 / #10): overrides are
// injected after the LAN block and before the MATCH catch-all; targets that
// do not exist in the config are skipped instead of breaking the core.
func TestGenerateNodes_RoutingOverrides(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
	)
	setOverrides(t, gen,
		settings.RoutingOverride{Pattern: "openai.com", Type: "domain-suffix", Target: "n-aaaa"},
		settings.RoutingOverride{Pattern: "stale.example", Type: "domain", Target: "ghost-node"},
		settings.RoutingOverride{Pattern: "telegram.exe", Type: "process-name", Target: "DIRECT"},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	rulesStart := strings.Index(out, "rules:")
	rulesBlock := out[rulesStart:]
	if !strings.Contains(rulesBlock, "DOMAIN-SUFFIX,openai.com,n-aaaa") {
		t.Errorf("override rule missing from nodes config:\n%s", rulesBlock)
	}
	if strings.Contains(rulesBlock, "stale.example") {
		t.Errorf("stale-target override must be skipped, not emitted:\n%s", rulesBlock)
	}
	if !strings.Contains(rulesBlock, "PROCESS-NAME,telegram.exe,DIRECT") {
		t.Errorf("process-name override missing:\n%s", rulesBlock)
	}
	// Order: LAN block first, then overrides, then MATCH.
	lan := strings.Index(rulesBlock, "IP-CIDR,10.0.0.0/8")
	ovr := strings.Index(rulesBlock, "DOMAIN-SUFFIX,openai.com")
	match := strings.Index(rulesBlock, "MATCH,")
	if !(lan < ovr && ovr < match) {
		t.Errorf("override rules must sit between the LAN block and MATCH (lan=%d ovr=%d match=%d):\n%s", lan, ovr, match, rulesBlock)
	}
}

// TestGenerateClash_RoutingOverrides (issue #50 / #10): overrides are
// spliced into a user clash document after its leading LAN-direct rules and
// before the user's own rules.
func TestGenerateClash_RoutingOverrides(t *testing.T) {
	gen := newGenForTest(t, "cccc",
		profile.Profile{ID: "cccc", Name: "Clashy", Kind: profile.KindClash},
	)
	setOverrides(t, gen,
		settings.RoutingOverride{Pattern: "example.org", Type: "domain-suffix", Target: "DIRECT"},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	// The test clash doc has "rules: [MATCH,DIRECT]" — the override must be
	// emitted, and the user's MATCH must stay last.
	if !strings.Contains(out, "DOMAIN-SUFFIX,example.org,DIRECT") {
		t.Errorf("override rule missing from clash document:\n%s", out)
	}
	if !strings.Contains(out, "MATCH,DIRECT") {
		t.Errorf("user's trailing MATCH rule lost:\n%s", out)
	}
}

// ---------------------------------------------------------------- #96 ----

// TestGenerateNodes_NodeDefaultsOverride (issue #96): the global node
// defaults ride on mihomo's provider override block — typed fields for
// udp/ip-version/skip-cert-verify, override-expr for uTLS/mux/kcp.
func TestGenerateNodes_NodeDefaultsOverride(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	st := gen.Settings.Get()
	st.Nodes = settings.Nodes{
		UDP:                true,
		IPVersion:          "ipv4-prefer",
		SkipCertVerify:     true,
		ClientFingerprint:  "chrome",
		SmuxEnable:         true,
		SmuxProtocol:       "yamux",
		SmuxMaxConnections: 4,
		SmuxPadding:        true,
	}
	gen.Settings.Replace(st)

	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ov := providerBlock(t, out)
	for _, want := range []string{"udp: true", "ip-version: ipv4-prefer", "skip-cert-verify: true"} {
		if !strings.Contains(ov, want) {
			t.Errorf("override block missing %q:\n%s", want, ov)
		}
	}
	for _, want := range []string{
		`."client-fingerprint" = "chrome"`,
		`.smux) = {"enabled":true,"max-connections":4,"padding":true,"protocol":"yamux"}`,
		"select(", ".type != \"wireguard\"",
	} {
		if !strings.Contains(ov, want) {
			t.Errorf("override-expr missing %q:\n%s", want, ov)
		}
	}
}

// providerBlock extracts the proxy-providers override block from generated
// config text (helper for the #96 tests).
func providerBlock(t *testing.T, cfg string) string {
	t.Helper()
	i := strings.Index(cfg, "override:")
	if i < 0 {
		t.Fatalf("no override block in config:\n%s", cfg)
	}
	return cfg[i:]
}

// TestGenerateNodes_NodeDefaultsOff_LeavesNodesAlone (issue #96): with
// factory settings nothing is forced — no override block at all, so
// subscription nodes keep their own udp/skip-cert-verify values.
func TestGenerateNodes_NodeDefaultsOff_LeavesNodesAlone(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "override:") {
		t.Errorf("factory settings must not emit an override block:\n%s", out)
	}
	if strings.Contains(out, "override-expr") {
		t.Errorf("factory settings must not emit override-expr:\n%s", out)
	}
}

// TestGenerateNodes_DNSModeAndIPv6 (issue #96): the dns block honors the
// settings mode (fake-ip | redir-host) and the AAAA toggle.
func TestGenerateNodes_DNSModeAndIPv6(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	st := gen.Settings.Get()
	st.DNS.Mode = "redir-host"
	st.DNS.IPv6 = false
	gen.Settings.Replace(st)

	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	dnsBlock := out[strings.Index(out, "dns:"):]
	if !strings.Contains(dnsBlock, "enhanced-mode: redir-host") {
		t.Errorf("dns mode not applied:\n%s", out)
	}
	if strings.Contains(dnsBlock, "ipv6: true") {
		t.Errorf("dns ipv6 must be off:\n%s", dnsBlock)
	}
}

// TestGenerateNodes_Sniffer (issue #96): sniffer block emitted only when
// enabled, with the selected protocols (mihomo RawSniffer schema).
func TestGenerateNodes_Sniffer(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "sniffer:") {
		t.Errorf("sniffer must be absent when disabled:\n%s", out)
	}

	st := gen.Settings.Get()
	st.Sniffer = settings.Sniffer{Enable: true, TLS: true, HTTP: true, QUIC: true, OverrideDest: true}
	gen.Settings.Replace(st)
	out, err = gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"sniffer:",
		"override-destination: true",
		"parse-pure-ip: true",
		"TLS:", "HTTP:", "QUIC:",
		"ports:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sniffer block missing %q:\n%s", want, out)
		}
	}
}

// TestGenerateNodes_Bypass (issue #131): enabled countries render their
// bypass blocks immediately before the terminal MATCH — never before the
// user's overrides (an explicit override always wins over the blanket
// bypass). Iran/Russia use the category-ir/category-ru geosite names
// (verified against v2fly domain-list-community).
func TestGenerateNodes_Bypass(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	st := gen.Settings.Get()
	st.RoutingOverrides = []settings.RoutingOverride{{Pattern: "example.org", Type: "domain-suffix", Target: "DIRECT"}}
	st.Routing.Bypass = []string{"cn", "ir", "ru"}
	gen.Settings.Replace(st)

	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	lan := strings.Index(out, "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve")
	ovr := strings.Index(out, "DOMAIN-SUFFIX,example.org,DIRECT")
	cn := strings.Index(out, "GEOSITE,cn,DIRECT")
	cnip := strings.Index(out, "GEOIP,CN,DIRECT,no-resolve")
	ir := strings.Index(out, "GEOSITE,category-ir,DIRECT")
	irip := strings.Index(out, "GEOIP,IR,DIRECT,no-resolve")
	ru := strings.Index(out, "GEOSITE,category-ru,DIRECT")
	ruip := strings.Index(out, "GEOIP,RU,DIRECT,no-resolve")
	match := strings.Index(out, "MATCH,")
	for _, i := range []int{cn, cnip, ir, irip, ru, ruip} {
		if i < 0 {
			t.Fatalf("bypass rules missing:\n%s", out)
		}
	}
	// User rules first, blanket bypass last (right above MATCH), in list order.
	if !(lan < ovr && ovr < cn && cn < cnip && cnip < ir && ir < irip && irip < ru && ru < ruip && ruip < match) {
		t.Errorf("rule order wrong (lan=%d ovr=%d cn=%d cnip=%d ir=%d irip=%d ru=%d ruip=%d match=%d):\n%s",
			lan, ovr, cn, cnip, ir, irip, ru, ruip, match, out)
	}
}

// TestGenerateClash_ParityInjection (issue #96): clash documents get the
// sniffer, CN bypass and provider override injected the same way — without
// touching the user's own proxies.
func TestGenerateClash_ParityInjection(t *testing.T) {
	gen := newGenForTest(t, "cccc",
		profile.Profile{ID: "cccc", Name: "Clashy", Kind: profile.KindClash},
		profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
	)
	st := gen.Settings.Get()
	st.Sniffer = settings.Sniffer{Enable: true, TLS: true}
	st.Routing.Bypass = []string{"cn"}
	st.Nodes = settings.Nodes{UDP: true, ClientFingerprint: "firefox"}
	gen.Settings.Replace(st)

	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "sniffer:") {
		t.Errorf("sniffer not injected into clash doc:\n%s", out)
	}
	if !strings.Contains(out, "GEOSITE,cn,DIRECT") {
		t.Errorf("CN bypass not injected into clash doc:\n%s", out)
	}
	if !strings.Contains(out, `."client-fingerprint" = "firefox"`) {
		t.Errorf("provider override-expr missing:\n%s", out)
	}
	if !strings.Contains(out, "name: u1") {
		t.Errorf("user's own proxy must stay verbatim:\n%s", out)
	}
}

// TestGenerateNodes_IPOverrides (issue #104): ip-cidr and geoip override
// types emit with the right prefixes (IP-CIDR6 for IPv6), domain-type
// overrides stay ahead of IP-type overrides, and GEOIP patterns are
// upper-cased.
func TestGenerateNodes_IPOverrides(t *testing.T) {
	gen := newGenForTest(t, "aaaa",
		profile.Profile{ID: "aaaa", Name: "Sub One", Kind: profile.KindNodes},
	)
	setOverrides(t, gen,
		settings.RoutingOverride{Pattern: "2001:db8::/32", Type: "ip-cidr", Target: "n-aaaa"},
		settings.RoutingOverride{Pattern: "openai.com", Type: "domain-suffix", Target: "n-aaaa"},
		settings.RoutingOverride{Pattern: "10.0.8.0/24", Type: "ip-cidr", Target: "DIRECT"},
		settings.RoutingOverride{Pattern: "ir", Type: "geoip", Target: "DIRECT"},
		settings.RoutingOverride{Pattern: "not-a-cidr", Type: "ip-cidr", Target: "DIRECT"},
	)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	rulesBlock := out[strings.Index(out, "rules:"):]
	for _, want := range []string{
		"IP-CIDR6,2001:db8::/32,n-aaaa",
		"IP-CIDR,10.0.8.0/24,DIRECT",
		"GEOIP,IR,DIRECT",
		"DOMAIN-SUFFIX,openai.com,n-aaaa",
	} {
		if !strings.Contains(rulesBlock, want) {
			t.Errorf("missing rule %q in:\n%s", want, rulesBlock)
		}
	}
	if strings.Contains(rulesBlock, "not-a-cidr") {
		t.Errorf("invalid CIDR must not be emitted (sanitize drops it):\n%s", rulesBlock)
	}
	// Ordering (#104): domain overrides before IP overrides.
	if dom := strings.Index(rulesBlock, "DOMAIN-SUFFIX,openai.com"); dom < 0 {
		t.Fatalf("domain override missing")
	}
	if dom, ip6 := strings.Index(rulesBlock, "DOMAIN-SUFFIX,openai.com"), strings.Index(rulesBlock, "IP-CIDR6,2001:db8"); !(dom < ip6) {
		t.Errorf("domain-type overrides must precede IP-type overrides:\n%s", rulesBlock)
	}
}

// TestGenerateClash_BypassPlacement (issue #131): in a clash document the
// bypass block is spliced immediately before the terminal MATCH rule (the
// user's own rules keep winning over the blanket bypass); a document whose
// rules have no MATCH gets the block appended at the end.
func TestGenerateClash_BypassPlacement(t *testing.T) {
	gen := newGenForTest(t, "cccc",
		profile.Profile{ID: "cccc", Name: "Clashy", Kind: profile.KindClash},
	)
	st := gen.Settings.Get()
	st.Routing.Bypass = []string{"ir"}
	gen.Settings.Replace(st)

	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ir := strings.Index(out, "GEOSITE,category-ir,DIRECT")
	match := strings.Index(out, "MATCH,DIRECT")
	if ir < 0 || match < 0 || !(ir < match) {
		t.Fatalf("bypass must sit before the terminal MATCH (ir=%d match=%d):\n%s", ir, match, out)
	}

	// No MATCH in the user's rules: the block is appended at the end.
	noMatch := "proxies:\n  - name: u1\n    type: ss\n    server: s\n    port: 1\n    cipher: aes-128-gcm\n    password: p\nrules:\n  - DOMAIN-SUFFIX,example.org,u1\n"
	if err := os.WriteFile(gen.Profiles.ClashPathFor("cccc"), []byte(noMatch), 0o644); err != nil {
		t.Fatal(err)
	}
	out2, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	user := strings.Index(out2, "DOMAIN-SUFFIX,example.org,u1")
	ir2 := strings.Index(out2, "GEOSITE,category-ir,DIRECT")
	if user < 0 || ir2 < 0 || !(user < ir2) {
		t.Fatalf("without MATCH the bypass must append after user rules (user=%d ir=%d):\n%s", user, ir2, out2)
	}
}

// TestGenerateClash_SplithttpNormalized (user-reported): a full Clash
// document carrying Xray-style `network: splithttp` proxies — healthy in
// v2rayNG, dead here because mihomo implements the transport as "xhttp"
// only — must be rewritten during the splice while everything else stays
// verbatim.
func TestGenerateClash_SplithttpNormalized(t *testing.T) {
	gen := newGenForTest(t, "cccc",
		profile.Profile{ID: "cccc", Name: "Clashy", Kind: profile.KindClash},
	)
	doc := `proxies:
  - name: xnode
    type: vless
    server: s.example
    port: 443
    uuid: 11111111-2222-4333-8444-555555555555
    encryption: mlkem768x25519plus.native.0rtt.--AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
    network: splithttp
    splithttp-opts:
      path: /
      host: cdn.example
    tls: true
    servername: cdn.example
rules:
  - MATCH,DIRECT
`
	if err := os.WriteFile(gen.Profiles.ClashPathFor("cccc"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "splithttp") {
		t.Fatalf("generated clash config still contains splithttp:\n%s", out)
	}
	if !strings.Contains(out, "network: xhttp") || !strings.Contains(out, "xhttp-opts:") {
		t.Fatalf("generated clash config missing xhttp naming:\n%s", out)
	}
	if !strings.Contains(out, "mlkem768x25519plus") || !strings.Contains(out, "cdn.example") {
		t.Fatalf("normalization dropped user fields:\n%s", out)
	}
	if !strings.Contains(out, "name: xnode") {
		t.Fatalf("user proxy lost from output:\n%s", out)
	}
}
