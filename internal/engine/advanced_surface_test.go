package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/settings"
)

// fixture builds a ConfigGen over temp dirs with ONE active nodes-kind
// profile, and installs the given settings document as authoritative.
func fixture(t *testing.T, s settings.Settings, enhance string) *ConfigGen {
	t.Helper()
	dir := t.TempDir()
	log := testLogger()
	b := bus.New(log)
	set := settings.NewManager(filepath.Join(dir, "settings.json"), b, log)
	if _, err := set.Replace(s); err != nil {
		t.Fatalf("install settings: %v", err)
	}
	regPath := filepath.Join(dir, "profiles.json")
	reg := profile.Registry{
		Profiles: []profile.Profile{{ID: "p1", Name: "Sub", Kind: profile.KindNodes, Enhance: enhance}},
		ActiveID: "p1",
	}
	data, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	profs := profile.NewManager(regPath, filepath.Join(dir, "providers"), filepath.Join(dir, "clash"), b, set, log)
	return &ConfigGen{Settings: set, Profiles: profs}
}

// genNodes builds a nodes-kind runtime config with one active subscription
// so the generated-group paths run.
func genNodes(t *testing.T, s settings.Settings) string {
	t.Helper()
	out, err := fixture(t, s, "").Generate()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return out
}

func TestTunAdvancedSurface_Emitted(t *testing.T) {
	s := settings.Default()
	s.Tun.Enable = true
	s.Tun.Stack = "gvisor"
	s.Tun.MTU = 1400
	s.Tun.StrictRoute = true
	s.Tun.EIN = true
	s.Tun.CongestionController = "bbr"
	s.Tun.RouteExcludeAddress = []string{"192.168.50.0/24", "10.8.0.0/16"}
	out := genNodes(t, s)
	for _, want := range []string{
		"mtu: 1400", "strict-route: true", "endpoint-independent-nat: true",
		"congestion-controller: bbr", "192.168.50.0/24", "10.8.0.0/16",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("tun surface missing %q", want)
		}
	}
}

func TestTunAdvancedSurface_DefaultByteStable(t *testing.T) {
	// Zero-valued advanced fields must NOT change the tun block (#176
	// contract: defaults stay identical to the pre-#176 output).
	s := settings.Default()
	s.Tun.Enable = true
	out := genNodes(t, s)
	seg := out[strings.Index(out, "tun:"):]
	seg = seg[:strings.Index(seg, "\nproxy-providers")+1]
	for _, banned := range []string{"mtu", "strict-route", "endpoint-independent", "congestion-controller", "route-exclude"} {
		if strings.Contains(seg, banned) {
			t.Errorf("default tun block unexpectedly contains %q:\n%s", banned, seg)
		}
	}
}

func TestLANHardening_EmittedOnlyWithAllowLan(t *testing.T) {
	s := settings.Default()
	s.AllowLan = true
	s.LAN = settings.LAN{
		AllowedIPs:       []string{"192.168.1.0/24"},
		DisallowedIPs:    []string{"192.168.1.66/32"},
		Authentication:   []string{"home:S3cret"},
		SkipAuthPrefixes: []string{"192.168.1.0/24"},
	}
	out := genNodes(t, s)
	for _, want := range []string{
		"lan-allowed-ips", "192.168.1.0/24", "lan-disallowed-ips",
		"authentication", "home:S3cret", "skip-auth-prefixes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lan hardening missing %q", want)
		}
	}
	// With allow-lan OFF none of the knobs may appear (even if set).
	s2 := settings.Default()
	s2.AllowLan = false
	s2.LAN = s.LAN
	out2 := genNodes(t, s2)
	for _, banned := range []string{"lan-allowed-ips", "authentication", "skip-auth-prefixes", "home:S3cret"} {
		if strings.Contains(out2, banned) {
			t.Errorf("lan knob %q leaked without allow-lan", banned)
		}
	}
}

func TestDNSAdvancedSurface(t *testing.T) {
	s := settings.Default()
	s.DNS.Hosts = map[string]string{"router.home": "192.168.1.1", "ads.example.com": "0.0.0.0"}
	s.DNS.NameserverPolicy = map[string]string{"+.bank.example": "https://doh.bank/dns-query"}
	s.DNS.FakeIPFilterExtra = []string{"+.bank.example", "time.windows.com"}
	out := genNodes(t, s)
	for _, want := range []string{
		"hosts:", "router.home", "192.168.1.1",
		"nameserver-policy:", "+.bank.example", "https://doh.bank/dns-query",
		"+.bank.example",      // also in fake-ip-filter
		"+.market.xiaomi.com", // default filter entry survives
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dns surface missing %q", want)
		}
	}
}

func TestAutoGroupFilters(t *testing.T) {
	s := settings.Default()
	s.Routing.AutoFilter = "(?i)IEPL|HK"
	s.Routing.AutoExcludeFilter = "(?i)expired|剩余"
	out := genNodes(t, s)
	if !strings.Contains(out, "filter: (?i)IEPL|HK") {
		t.Error("auto filter missing")
	}
	if !strings.Contains(out, "exclude-filter: (?i)expired|剩余") {
		t.Error("auto exclude-filter missing")
	}
	// Filters belong on Auto Select only — the hidden speed-test group and
	// Node Select must stay unfiltered (Test Center sees everything).
	speedSeg := out[strings.Index(out, nr.GroupSpeedTest):]
	speedSeg = speedSeg[:strings.Index(speedSeg, "proxy-groups")+1]
	if strings.Contains(speedSeg, "exclude-filter") {
		t.Error("speed-test group must never be filtered")
	}
}

func TestRuleProviders_EmittedAndRouted(t *testing.T) {
	s := settings.Default()
	s.RuleProviders = []settings.RuleProvider{
		{Name: "ai", Behavior: "domain", Format: "yaml", URL: "https://example.com/ai.yaml", IntervalH: 12, Target: nr.GroupNodeSelect},
		{Name: "tg-cidr", Behavior: "ipcidr", Format: "mrs", URL: "https://example.com/tg.mrs", IntervalH: 24, Target: "DIRECT", ViaProxy: true},
		{Name: "stale", Behavior: "classical", Format: "text", URL: "https://example.com/x", Target: "NO-SUCH-GROUP"},
	}
	out := genNodes(t, s)
	for _, want := range []string{
		"rule-providers:", "ai:", "behavior: domain", "format: yaml",
		"path: ./rule-providers/ai.yaml", "interval: 43200",
		"proxy:", // via-proxy fetch
		"RULE-SET,ai,",
		"RULE-SET,tg-cidr,DIRECT",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rule-provider surface missing %q", want)
		}
	}
	// A dangling target must be skipped, never emitted (core would reject
	// the whole config — v3.0.1 stability contract).
	if strings.Contains(out, "RULE-SET,stale") {
		t.Error("stale-target RULE-SET rule leaked into the config")
	}
}

func TestEnhanceMerge_NodesPath(t *testing.T) {
	s := settings.Default()
	g := fixture(t, s, "prepend-rules:\n  - DOMAIN,example.com,DIRECT\nappend-proxy-groups:\n  - name: My Group\n    type: select\n    proxies: [DIRECT]\nlog-level: warning\n")
	out, err := g.Generate()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if !strings.Contains(out, "DOMAIN,example.com,DIRECT") {
		t.Error("prepended rule missing")
	}
	if !strings.Contains(out, "My Group") {
		t.Error("appended group missing")
	}
	if !strings.Contains(out, "log-level: warning") {
		t.Error("top-level override missing")
	}
	// Prepend semantics: the user rule must come BEFORE the MATCH catch-all.
	ri := strings.Index(out, "DOMAIN,example.com,DIRECT")
	mi := strings.Index(out, "MATCH,")
	if ri < 0 || mi < 0 || ri > mi {
		t.Error("prepended rule must precede MATCH")
	}
}

func TestEnhanceMerge_MalformedFailsClosed(t *testing.T) {
	s := settings.Default()
	g := fixture(t, s, ":::not yaml[[[")
	if _, err := g.Generate(); err == nil {
		t.Fatal("malformed merge document must fail generation, never reach the core")
	}
}
