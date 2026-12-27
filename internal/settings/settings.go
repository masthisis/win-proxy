// Package settings defines the application settings model and its manager.
//
// The model is a plain serializable struct; the frontend receives and submits
// the whole document (documented contract in docs/CONTRACT.md). The Manager
// validates on save, persists atomically (internal/xjson) and notifies the
// rest of the system through the event bus ("settings:changed").
//
// AI-DEVELOPER NOTES:
//   - To add a setting: extend the struct AND Default(), list it in
//     validate() if it needs bounds, and document it in docs/CONTRACT.md.
//     The engine reacts to changes by re-generating the mihomo config.
package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/rulescript"
)

// Ports groups the local listening ports managed by the app.
type Ports struct {
	// Mixed is the main HTTP+SOCKS inbound port of mihomo (default 7897).
	Mixed int `json:"mixed"`
	// Controller is the mihomo external-controller API port (default 9097).
	Controller int `json:"controller"`
	// SpeedTest is the dedicated speed-test inbound port (default 19097).
	SpeedTest int `json:"speedTest"`
}

// Test holds latency / speed-test parameters.
type Test struct {
	// URL used for latency (URL-test) probes. Should be a fast 204 endpoint.
	URL string `json:"url"`
	// TimeoutMS per latency probe.
	TimeoutMS int `json:"timeoutMs"`
	// SpeedURL is the download endpoint for throughput tests.
	SpeedURL string `json:"speedUrl"`
	// SpeedUploadURL receives POST bodies for upload tests.
	SpeedUploadURL string `json:"speedUploadUrl"`
	// SpeedStreams is the number of parallel download connections (1..16).
	SpeedStreams int `json:"speedStreams"`
	// SpeedMaxSeconds caps each throughput measurement.
	SpeedMaxSeconds int `json:"speedMaxSeconds"`
	// SpeedMaxMB caps data per measurement (per test, not per stream).
	SpeedMaxMB int `json:"speedMaxMb"`
	// UploadTest enables the upload phase of speed tests.
	UploadTest bool `json:"uploadTest"`
}

// ProxyGuard configures the system-proxy watchdog (issue #47).
type ProxyGuard struct {
	// Enable re-applies the system proxy when another app tampers with
	// it while the engine runs (default off).
	Enable bool `json:"enable"`
	// IntervalSec is the polling interval (default 10, min 3, max 300).
	IntervalSec int `json:"intervalSec"`
	// KillSwitch removes the system proxy when the engine dies while
	// the proxy is on (default off).
	KillSwitch bool `json:"killSwitch"`
}

// RoutingOverride is one user-defined routing rule that takes precedence
// over the profile's own rules (issue #50 / #10). Pattern semantics depend
// on Type; Target is a node name, group name, DIRECT or REJECT.
// RuleScript is one user-authored JavaScript snippet (#17, scriptable
// rules). The snippet runs in a sandboxed interpreter at config generation
// and its output — validated rule lines — is rendered below the routing
// overrides and above the catch-all. Preview holds the last successful
// compile output (display only; never fed back into generation).
type RuleScript struct {
	// ID is stable across renames; generated on first save when empty.
	ID string `json:"id"`
	// Name is the display label (required, unique).
	Name string `json:"name"`
	// Enabled scripts are compiled and rendered on every generation.
	Enabled bool `json:"enabled"`
	// Source is the JavaScript body. It must return a rule string, an
	// array of rule strings, or nothing (see internal/rulescript).
	Source string `json:"source"`
	// Preview is the last successful compile output — display only.
	Preview []string `json:"preview"`
}

type RoutingOverride struct {
	// Pattern is the matched value: domain, domain suffix, domain
	// keyword, process name, IP CIDR or GEOIP country code
	// (e.g. "openai.com", "telegram.exe", "10.0.0.0/8", "CN").
	Pattern string `json:"pattern"`
	// Type is the match type: domain-suffix | domain | domain-keyword |
	// process-name | ip-cidr | geoip (#104).
	Type string `json:"type"`
	// Target is the routing destination: node, group, DIRECT or REJECT.
	Target string `json:"target"`
}

// Routing is the country-bypass preset group (#131, Throne parity).
type Routing struct {
	// Bypass lists countries whose domestic traffic stays DIRECT:
	// values "cn" | "ir" | "ru" (case-insensitive, order preserved —
	// rendered in list order). Each selected country injects
	// GEOSITE,<category>,DIRECT + GEOIP,<CC>,DIRECT rules immediately
	// before the terminal MATCH rule, never before user rules — an
	// explicit user routing override always wins over the blanket
	// bypass (least surprise).
	Bypass []string `json:"bypass"`
	// AutoFilter (#175): regex include-filter on the GENERATED Auto Select
	// url-test group (mihomo proxy-group `filter`) — keep only matching
	// node names. Empty = all nodes.
	AutoFilter string `json:"autoFilter"`
	// AutoExcludeFilter (#175): regex exclude-filter (mihomo
	// `exclude-filter`) on the same group — prune junk prefixes/dead
	// relays the subscription ships. Empty = nothing excluded.
	AutoExcludeFilter string `json:"autoExcludeFilter"`
}

// RuleProvider is one mihomo rule-provider (#115) together with the
// routing target its generated RULE-SET rule points at. Curated rule-sets
// (blackmatrix7, meta-rules-dat) attach to routing without hand-editing
// static rules; mihomo fetches and hot-updates them itself.
type RuleProvider struct {
	// Name is the provider key ([A-Za-z0-9_-]+, must be unique).
	Name string `json:"name"`
	// Behavior: domain | ipcidr | classical (mihomo required field).
	Behavior string `json:"behavior"`
	// Format: yaml | text | mrs.
	Format string `json:"format"`
	// URL of the rule-set (http/https; required).
	URL string `json:"url"`
	// IntervalH is the auto-update interval in hours (1..168; 0 = 24h).
	IntervalH int `json:"intervalH"`
	// Target is where matched traffic goes ("DIRECT", a group, a node).
	Target string `json:"target"`
	// ViaProxy fetches the rule-set through Node Select instead of DIRECT
	// (mihomo provider `proxy` field) — for censored networks where raw
	//.githubusercontent is unreachable.
	ViaProxy bool `json:"viaProxy"`
}

// CustomGroup is one user-defined proxy-group (#198): a first-class mihomo
// group — select / url-test / fallback / load-balance, the stable core set
// (relay was removed from the core; smart exists only in Alpha) — generated
// into every config beyond the built-in trio, with node include/exclude
// filters, its own health-check URL and interval, url-test tolerance and
// load-balance strategy. Groups show up in the Proxies view and are
// immediately usable as routing targets (overrides, rule-providers, rule
// scripts, country routing pickers list live groups from the core API).
type CustomGroup struct {
	// Name is the group label shown in the Proxies view. Unique; never
	// a built-in group name or a core policy name (DIRECT, REJECT,
	// GLOBAL, …) — reserved rows are dropped by the sanitizer, and the
	// generator additionally skips names that collide with generated
	// chain entries.
	Name string `json:"name"`
	// Type: select | url-test | fallback | load-balance (mihomo
	// v1.19.x stable set). Unknown types fall back to select.
	Type string `json:"type"`
	// Filter is the mihomo `filter` regex on member node names
	// (backtick separates alternatives); empty = every member node.
	Filter string `json:"filter"`
	// ExcludeFilter is the mihomo `exclude-filter` regex — prunes
	// junk prefixes / dead relays the subscription ships.
	ExcludeFilter string `json:"excludeFilter"`
	// ExcludeType prunes members by node type ("Shadowsocks|Http",
	// plain tokens split on |, no regex — mihomo semantics).
	ExcludeType string `json:"excludeType"`
	// URL overrides the group health-check URL; empty = the provider
	// health-check URL (the app's test URL) as the core resolves it.
	URL string `json:"url"`
	// IntervalSec is the health-check interval in seconds
	// (30..86400; 0 = core default 300, only meaningful for the
	// auto-deciding types, never emitted for select).
	IntervalSec int `json:"intervalSec"`
	// Tolerance is the url-test switch tolerance in ms (0..1000;
	// 0 = omit — the core then switches on any measured gain).
	Tolerance int `json:"tolerance"`
	// Strategy is the load-balance strategy: round-robin |
	// consistent-hashing | sticky-sessions (core default round-robin
	// when omitted).
	Strategy string `json:"strategy"`
	// IncludeDirect prepends DIRECT to a select group's member list
	// (one-click "browse locally, proxy on demand" groups).
	IncludeDirect bool `json:"includeDirect"`
	// Hidden sets the mihomo `hidden` flag — third-party dashboards
	// keep the group out of their lists; NeuroRift still shows it.
	Hidden bool `json:"hidden"`
	// Enabled gates inclusion in generated configs without deleting
	// the row (disabled rows survive in settings untouched).
	Enabled bool `json:"enabled"`
}

// Hotkeys are global OS hotkeys (#153 — Windows RegisterHotKey; working
// while ANY app has focus). An empty combo = key not registered.
type Hotkeys struct {
	// Enable gates ALL hotkey registration (off = nothing registered).
	Enable bool `json:"enable"`
	// Combos, format "mod+mod+key": ctrl|alt|shift|win + a single letter
	// or digit. ToggleProxy toggles the OS proxy lease, ToggleTUN toggles
	// TUN mode, ShowHide shows/hides the window, CycleMode rotates
	// rule→global→direct.
	ToggleProxy string `json:"toggleProxy"`
	ToggleTun   string `json:"toggleTun"`
	ShowHide    string `json:"showHide"`
	CycleMode   string `json:"cycleMode"`
}

// ScheduleWindow is one active window of a schedule rule (#119). Days are
// 0=Sunday..6=Saturday (mihomo has NO time-shaped rule — the client owns
// time); From/To are local "HH:MM"; To < From wraps past midnight.
type ScheduleWindow struct {
	Days []int  `json:"days"`
	From string `json:"from"`
	To   string `json:"to"`
}

// ScheduleRule applies ONE action when the local clock ENTERS any of its
// windows (edge-triggered once per window start — not continuously).
type ScheduleRule struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Enabled bool             `json:"enabled"`
	Windows []ScheduleWindow `json:"windows"`
	// Action: "switch-profile" (uses ProfileID) | "set-mode" (uses Mode).
	Action    string `json:"action"`
	ProfileID string `json:"profileId"`
	Mode      string `json:"mode"`
}

// URLScheme configures the one-click import handlers (#172).
type URLScheme struct {
	// ClashInstallOptIn registers the ecosystem-standard clash:// scheme
	// too. Opt-in: another app may already own it (Clash Verge, FlClash),
	// and silently stealing a shared scheme is hostile.
	ClashInstallOptIn bool `json:"clashInstallOptIn"`
}

// ProxyChain is one user-defined two-hop chain (issue #107, v2rayN
// 前置/落地代理 parity): the landing node `Node` is dialed THROUGH the
// front node `Via` (mihomo `dialer-proxy`). At config generation the
// landing node's map is copied into a static `proxies:` entry named
// "<Node> via <Via>" carrying dialer-proxy; when the front is a provider
// node (invisible to mihomo's dialer-proxy resolution, which only sees
// static proxies and groups) a static copy named "via: <Via>" backs it.
// One chain per landing node; stale endpoints are skipped at generation.
type ProxyChain struct {
	// ID is a stable identifier for UI deletion (assigned on save).
	ID string `json:"id"`
	// Node is the landing node name (the exit / 落地).
	Node string `json:"node"`
	// Via is the front node name (the entry relay / 前置).
	Via string `json:"via"`
}

// Failover configures the automatic node-switching watchdog.
type Failover struct {
	Enable      bool `json:"enable"`
	IntervalSec int  `json:"intervalSec"` // probe interval (min 15)
	TimeoutMS   int  `json:"timeoutMs"`   // probe timeout
	Strikes     int  `json:"strikes"`     // consecutive failures before switch
	CooldownSec int  `json:"cooldownSec"` // no re-switch window after a switch
}

// PAC configures the PAC proxy mode (issue #15).
type PAC struct {
	// Port is the loopback PAC listener port (default 7899). When the
	// configured port is taken at enable time an ephemeral port is used
	// for this session (not persisted; the next enable retries).
	Port int `json:"port"`
	// Script is the user-editable PAC file body ("" = the built-in
	// default, regenerated from the current mixed port). Custom scripts
	// own their PROXY line entirely.
	Script string `json:"script"`
}

// Core configures mihomo binary management.
type Core struct {
	// Channel is "stable" (latest release) or "alpha" (latest prerelease).
	Channel string `json:"channel"`
	// AutoUpdate enables background self-update of the core.
	AutoUpdate bool `json:"autoUpdate"`
	// UpdateIntervalH is the core update check interval in hours.
	UpdateIntervalH int `json:"updateIntervalH"`
	// GhProxyPrefix is an optional mirror prefix for github downloads,
	// e.g. "https://gh-proxy.com/" — critical for censored networks.
	GhProxyPrefix string `json:"ghProxyPrefix"`
	// Dashboard selects the web dashboard served by the core itself at
	// http://127.0.0.1:<controller>/ui/ (#219): "" (off, default),
	// "metacubexd" or "zashboard". The core downloads the dashboard zip on
	// first start — the baked download URL honors GhProxyPrefix.
	Dashboard string `json:"dashboard"`
}

// DNS controls the generated mihomo dns block.
type DNS struct {
	// Override replaces the profile-provided dns block with our own.
	Override bool `json:"override"`
	// Nameservers is the ordered resolver list (DoH/DoT/plain accepted).
	Nameservers []string `json:"nameservers"`
	// Mode is the mihomo enhanced-mode (v2rayNG domain strategy parity,
	// issue #96): "fake-ip" (default, snappy, per-IP rules see fake IPs) or
	// "redir-host" (real resolution, what v2rayNG calls UseIP behavior).
	Mode string `json:"mode"`
	// IPv6 toggles AAAA usage in the DNS layer (mihomo dns.ipv6). Off
	// matches v2rayNG "UseIPv4"; on = dual-stack resolution.
	IPv6 bool `json:"ipv6"`
	// Hosts (#152): static domain→IP (or domain) mappings — mihomo
	// dns.hosts. Bank/gov domains pinned off fake-ip, ad-blocking, LAN
	// names.
	Hosts map[string]string `json:"hosts"`
	// NameserverPolicy (#152): per-domain resolvers — mihomo
	// nameserver-policy ("domain": "https://…" or plain IP). Split DNS:
	// node/subscription domains through another resolver than general
	// traffic.
	NameserverPolicy map[string]string `json:"nameserverPolicy"`
	// FakeIPFilterExtra (#152): user fake-ip-filter entries APPENDED to
	// the built-in defaults — domains that must always resolve real IPs
	// (banking, government, STUN).
	FakeIPFilterExtra []string `json:"fakeIpFilterExtra"`
}

// Nodes are global defaults forced onto EVERY node of app-managed providers
// (subscription imports; issue #96 — v2rayNG core-settings parity). They ride
// on mihomo's provider `override` block (incl. override-expr), so they are
// applied config-side: hot on regeneration, no provider rewrites. Clash-kind
// profiles own their proxies verbatim — defaults never touch user documents.
type Nodes struct {
	// UDP forces udp: on all nodes of app-managed providers (v2rayNG
	// "allow UDP over proxy" toggle).
	UDP bool `json:"udp"`
	// IPVersion forces ip-version on all nodes ("" = core default dual).
	// Values: dual | ipv4 | ipv6 | ipv4-prefer | ipv6-prefer.
	IPVersion string `json:"ipVersion"`
	// SkipCertVerify forces skip-cert-verify on all nodes (v2rayNG
	// allowInsecure). Self-signed server certs stop failing.
	SkipCertVerify bool `json:"skipCertVerify"`
	// ClientFingerprint sets the uTLS fingerprint per node (v2rayNG TLS
	// fingerprint; "" = leave nodes as-is). Values: chrome | firefox |
	// safari | ios | android | edge | 360 | qq | random. mihomo's global
	// field is deprecated upstream — this is injected per-proxy.
	ClientFingerprint string `json:"clientFingerprint"`
	// SmuxEnable enables sing-mux on TCP-capable nodes (v2rayNG mux).
	SmuxEnable bool `json:"smuxEnable"`
	// SmuxProtocol is the multiplexing protocol: smux | yamux | h2mux.
	SmuxProtocol string `json:"smuxProtocol"`
	// SmuxMaxConnections caps concurrent mux connections (0 = core default).
	SmuxMaxConnections int `json:"smuxMaxConnections"`
	// SmuxPadding enables obfuscation padding on mux streams.
	SmuxPadding bool `json:"smuxPadding"`
}

// Geo configures the geodata mirror preset (issue #106).
type Geo struct {
	// Mirror selects the geox-url source mihomo downloads geoip/geosite/
	// mmdb/ASN data from: "" | "jsdelivr" (testingcf, default), "fastly",
	// "ghproxy" or "direct". Different CDNs are reachable in different
	// censored networks — v2rayN exposes the same choice for its GEO files.
	Mirror string `json:"mirror"`
}

// UI holds the shell appearance preferences (issue #123).
type UI struct {
	// Theme selects the color scheme: "dark" (default) | "light" |
	// "system" (follow the OS preference). Empty upgrades to "dark".
	Theme string `json:"theme"`
	// Layout selects the window shell: "compact" (default — widget-like,
	// bottom tab bar, per the Stitch design) | "desktop" (nav rail
	// cockpit). Empty upgrades to "compact".
	Layout string `json:"layout"`
}

// sanitizeUI normalizes the appearance preferences (#123): unknown values
// fall back to the design's defaults instead of breaking the shell.
func sanitizeUI(u UI) UI {
	switch u.Theme {
	case "dark", "light", "system":
	default:
		u.Theme = "dark"
	}
	switch u.Layout {
	case "compact", "desktop":
	default:
		u.Layout = "compact"
	}
	return u
}

// geoMirrorPresets maps the settings value to the URL prefix used for
// every geodata file. Empty selects the default jsdelivr mirror.
var geoMirrorPresets = map[string]string{
	"":         "https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/",
	"jsdelivr": "https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/",
	"fastly":   "https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/",
	"ghproxy":  "https://gh-proxy.com/https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/",
	"direct":   "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/",
}

// GeoMirrorBase exposes the preset prefix for the config generator (the
// engine package builds the full geox-url block from it).
func GeoMirrorBase(mirror string) string {
	if base, ok := geoMirrorPresets[mirror]; ok {
		return base
	}
	return geoMirrorPresets[""]
}

// KCP carries v2rayNG's mKCP defaults, applied to vmess nodes whose network
// is kcp/mkcp (issue #96). mihomo models mKCP per node via mkcp-opts.
type KCP struct {
	// MTU of the underlying UDP datagrams (300..1400).
	MTU int `json:"mtu"`
	// TTI is the transmission time interval in ms (10..100).
	TTI int `json:"tti"`
	// UplinkCapacity in MB/s (0 = dynamic defaults; Xray semantics).
	UplinkCapacity int `json:"uplinkCapacity"`
	// DownlinkCapacity in MB/s.
	DownlinkCapacity int `json:"downlinkCapacity"`
	// Congestion enables the KCP congestion control.
	Congestion bool `json:"congestion"`
	// WriteBufferMB / ReadBufferMB are the KCP socket buffers.
	WriteBufferMB int `json:"writeBufferMb"`
	ReadBufferMB  int `json:"readBufferMb"`
	// Seed is the optional obfuscation seed ("" = none).
	Seed string `json:"seed"`
}

// Sniffer configures mihomo's traffic sniffer (v2rayNG sniffing parity,
// issue #96). Sniffed domains make domain rules work under TUN even when
// apps connect by IP.
type Sniffer struct {
	// Enable emits the sniffer block (off = config keeps whatever the
	// profile shipped, matching v2rayNG's default-off).
	Enable bool `json:"enable"`
	// TLS / HTTP / QUIC select the protocols to sniff.
	TLS  bool `json:"tls"`
	HTTP bool `json:"http"`
	QUIC bool `json:"quic"`
	// OverrideDest replaces the connection target with the sniffed
	// domain (v2rayNG "route only for sniffed" is the complement —
	// without override, sniffed domains only enrich rule matching).
	OverrideDest bool `json:"overrideDest"`
}

// Tun controls the transparent proxy interface (requires admin on Windows).
type Tun struct {
	Enable bool   `json:"enable"`
	Stack  string `json:"stack"` // system | gvisor | mixed
	// MTU overrides the TUN interface MTU (#176; 0 = core default 9000).
	// Clamped 1280..65535 when non-zero.
	MTU int `json:"mtu"`
	// StrictRoute (#176) leak-proofing: mihomo tun.strict-route — keeps
	// traffic inside the tunnel even when routes look conflicting.
	StrictRoute bool `json:"strictRoute"`
	// EIN (#176): endpoint-independent-nat — gaming/voip NAT behavior
	// (meaningful on the gvisor stack).
	EIN bool `json:"ein"`
	// CongestionController (#176): "" (core default) | "bbr" | "cubic".
	CongestionController string `json:"congestionController"`
	// RouteExcludeAddress (#176): CIDRs kept OUT of the TUN routing table
	// — corporate/VPN subnets that must never enter the tunnel.
	RouteExcludeAddress []string `json:"routeExcludeAddress"`
}

// LAN hardens the LAN-sharing surface (#155). With allow-lan on, the mixed
// port is an unauthenticated relay for the whole network unless scoped:
// these four knobs map 1:1 onto mihomo's schema and all four are optional
// (empty list = mihomo default for that knob).
type LAN struct {
	// AllowedIPs: mihomo lan-allowed-ips — CIDRs that may use the LAN
	// listener. Empty = every address (mihomo default).
	AllowedIPs []string `json:"allowedIps"`
	// DisallowedIPs: mihomo lan-disallowed-ips — checked BEFORE the
	// allowed list; handy for carving one device out.
	DisallowedIPs []string `json:"disallowedIps"`
	// Authentication: mihomo `authentication` entries "user:pass" —
	// inbounds then require basic auth for non-exempt peers.
	Authentication []string `json:"authentication"`
	// SkipAuthPrefixes: CIDRs exempt from authentication — typically the
	// user's own trusted subnet.
	SkipAuthPrefixes []string `json:"skipAuthPrefixes"`
}

// ListenerUser is one per-listener credential (#212): mihomo listener
// `users` entries. A listener without users falls back to the global
// `authentication` block (#155); a listener with users authenticates
// against exactly that list.
type ListenerUser struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// ListenerSetting is one user-defined inbound listener (#212): an extra
// mixed/socks/http port generated beyond the app-managed ones. Names are
// auto-assigned at generation time (nr-in-N) so rows can never collide
// with core policy names or each other.
type ListenerSetting struct {
	// Kind: mixed | socks | http (mihomo listener types; anything else
	// is dropped by the sanitizer).
	Kind string `json:"kind"`
	// Port is the inbound port (1024..65535). Rows colliding with an
	// app-managed port (mixed / controller / speed-test / PAC) or with
	// another enabled listener are dropped — the core would refuse to
	// bind and safe-mode would take the whole config down.
	Port int `json:"port"`
	// Listen is the bind address; "" = 127.0.0.1. Any valid IP literal
	// is accepted (0.0.0.0 exposes the port on every interface — the UI
	// warns to pair it with authentication).
	Listen string `json:"listen"`
	// UDP enables UDP relaying for mixed/socks listeners (http has no
	// udp field in the schema; the generator never emits it there).
	UDP bool `json:"udp"`
	// Enabled gates emission without deleting the row (same discipline
	// as custom groups #198: disabled rows survive settings untouched).
	Enabled bool `json:"enabled"`
	// Users are per-listener credentials (max 32, non-empty after trim,
	// deduplicated). Empty = the listener inherits the global
	// authentication block; on 0.0.0.0 with no users and no global auth
	// it is an open relay — UI warns, generator stays honest to input.
	Users []ListenerUser `json:"users"`
}

// Subscription holds defaults for subscription auto-updating.
type Subscription struct {
	// DefaultIntervalH applies to new subscriptions (0 = manual only).
	DefaultIntervalH int `json:"defaultIntervalH"`
	// UpdateViaProxy fetches subscription content through the mixed port.
	UpdateViaProxy bool `json:"updateViaProxy"`
}

// Log configures logging verbosity.
type Log struct {
	// AppLevel is the slog level for the app log (debug|info|warn|error).
	AppLevel string `json:"appLevel"`
	// CoreLevel is the mihomo log level (debug|info|warning|error|silent).
	CoreLevel string `json:"coreLevel"`
}

// Updates configures the application self-update checker (#13).
type Updates struct {
	// AutoCheck enables the background check (launch + daily). It only
	// checks and notifies — install always needs explicit consent.
	AutoCheck bool `json:"autoCheck"`
	// IncludePrerelease also considers -rc/-beta releases.
	IncludePrerelease bool `json:"includePrerelease"`
}

// Reporting configures automatic problem reports to GitHub (#36).
type Reporting struct {
	// Enable turns on automatic capture+send of problem reports
	// (panics, boot stalls, crash-loops). Manual and test reports are
	// always allowed regardless of this flag.
	Enable bool `json:"enable"`
	// GithubToken is a fine-grained personal access token with
	// "Issues: read & write" on the project repository. Stored locally
	// in settings.json only; never logged, never sent elsewhere.
	GithubToken string `json:"githubToken"`
}

// Discovery configures the search for proxies on the local network (#181).
type Discovery struct {
	// Disabled turns automatic scanning off. The flag is inverted on
	// purpose: documents written before #181 load as "on", and a saved
	// "off" can never be mistaken for a missing block.
	Disabled bool `json:"disabled"`
}

// WindowGeometry persists the main window geometry (issue #44). Written by
// the debounced window hooks in main.go; read once at startup to restore
// size, position and maximised state. `Set` distinguishes "never persisted"
// (use defaults) from a genuine zero geometry.
type WindowGeometry struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Maximised bool `json:"maximised"`
	Set       bool `json:"set"`
}

// Settings is the complete, JSON-serializable settings document.
type Settings struct {
	Language           string `json:"language"` // en | fa
	StartMinimized     bool   `json:"startMinimized"`
	AutoConnect        bool   `json:"autoConnect"` // start engine on launch
	SystemProxyOnStart bool   `json:"systemProxyOnStart"`
	AllowLan           bool   `json:"allowLan"`
	Mode               string `json:"mode"` // rule | global | direct
	// ProxyMode is the OS proxy mode (#15): off | system | pac. The empty
	// string means "legacy install" — startup behavior then derives from
	// SystemProxyOnStart only (pre-#15 documents stay valid as-is).
	ProxyMode    string       `json:"proxyMode"`
	Ports        Ports        `json:"ports"`
	Test         Test         `json:"test"`
	Failover     Failover     `json:"failover"`
	Core         Core         `json:"core"`
	DNS          DNS          `json:"dns"`
	Tun          Tun          `json:"tun"`
	Subscription Subscription `json:"subscription"`
	Log          Log          `json:"log"`
	// PAC configures the PAC proxy mode (#15): loopback listener port +
	// the optional user script (empty = built-in default).
	PAC PAC `json:"pac"`
	// Nodes are global per-node defaults for app-managed providers
	// (issue #96): udp / ip-version / skip-cert-verify / uTLS / smux.
	Nodes Nodes `json:"nodes"`
	// KCP are the mKCP defaults for vmess kcp-transport nodes (#96).
	KCP KCP `json:"kcp"`
	// Sniffer configures mihomo traffic sniffing (#96).
	Sniffer Sniffer `json:"sniffer"`
	// RoutingOverrides are injected as high-priority rules into every
	// generated runtime config, right after the LAN block (#50).
	RoutingOverrides []RoutingOverride `json:"routingOverrides"`
	// ProxyChains are user-defined two-hop node chains (#107): landing
	// node dialed through a front node via mihomo dialer-proxy.
	ProxyChains []ProxyChain `json:"proxyChains"`
	// RuleScripts are user JavaScript snippets compiled to rule lines
	// (#17): rendered below the routing overrides, above the catch-all.
	RuleScripts []RuleScript `json:"ruleScripts"`
	// Routing holds the country-bypass presets (#131): one click keeps
	// China / Iran / Russia domestic traffic DIRECT (Throne parity).
	// Injected immediately before the terminal MATCH rule — never
	// before user rules.
	Routing Routing `json:"routing"`
	// BypassCN is the legacy flat China bypass bool (#96). Read-only
	// migration input for Routing.Bypass (#131); validate() always
	// clears it once the list form is authoritative.
	BypassCN bool `json:"bypassCN,omitempty"`
	// Geo selects the geodata mirror preset and drives the manual
	// "update geo now" action (issue #106).
	Geo Geo `json:"geo"`
	// UI holds the appearance preferences of the redesigned shell (#123):
	// window layout mode (compact widget vs desktop cockpit) and the color
	// theme. Frontend-only — never triggers a core restart or reload.
	UI         UI             `json:"ui"`
	ProxyGuard ProxyGuard     `json:"proxyGuard"`
	Updates    Updates        `json:"updates"`
	Discovery  Discovery      `json:"discovery"` // LAN proxy discovery (#181)
	Reporting  Reporting      `json:"reporting"`
	Window     WindowGeometry `json:"window"` // main-window geometry (#44)
	// ControllerSecret authenticates the local mihomo API (auto-generated).
	ControllerSecret string `json:"controllerSecret"`
	// BypassDomains is the OS-level system-proxy bypass list (Windows
	// ProxyOverride syntax: "<local>", "127.*", "*.corp.example.com"), joined
	// with ';' and written whenever our system proxy is enabled — both the
	// enable path and every proxy-guard re-apply. Editable in Settings (#218).
	BypassDomains []string `json:"bypassDomains"`
	// LAN hardens allow-lan (#155): scoped CIDRs + inbound auth.
	LAN LAN `json:"lan"`
	// Listeners are user-defined inbound listeners (#212): extra
	// mixed/socks/http ports generated beyond the app-managed ones.
	Listeners []ListenerSetting `json:"listeners"`
	// RuleProviders are mihomo rule-sets + their RULE-SET targets (#115).
	RuleProviders []RuleProvider `json:"ruleProviders"`
	// Hotkeys are global OS hotkeys (#153, Windows first).
	Hotkeys Hotkeys `json:"hotkeys"`
	// Schedule is the time-window action layer (#119).
	Schedule []ScheduleRule `json:"schedule"`
	// URLScheme configures one-click import handlers (#172).
	URLScheme URLScheme `json:"urlScheme"`
	// CustomGroups are user-defined proxy-groups (#198): select/url-test/
	// fallback/load-balance groups generated beyond the built-in trio,
	// with node filters and health-check tuning; every group is a valid
	// routing target everywhere targets are picked.
	CustomGroups []CustomGroup `json:"customGroups"`
}

// Default returns the factory settings.
func Default() Settings {
	return Settings{
		Language:           "en",
		StartMinimized:     false,
		AutoConnect:        true,
		SystemProxyOnStart: false,
		AllowLan:           false,
		Mode:               "rule",
		ProxyMode:          "", // legacy installs derive startup from systemProxyOnStart
		Ports:              Ports{Mixed: 7897, Controller: 9097, SpeedTest: 19097},
		Test: Test{
			URL:             "https://www.gstatic.com/generate_204",
			TimeoutMS:       5000,
			SpeedURL:        "https://speed.cloudflare.com/__down?bytes=50000000",
			SpeedUploadURL:  "https://speed.cloudflare.com/__up",
			SpeedStreams:    4,
			SpeedMaxSeconds: 15,
			SpeedMaxMB:      50,
			UploadTest:      true,
		},
		Failover: Failover{
			Enable:      true,
			IntervalSec: 60,
			TimeoutMS:   5000,
			Strikes:     3,
			CooldownSec: 120,
		},
		Core: Core{
			Channel:         "stable",
			AutoUpdate:      true,
			UpdateIntervalH: 24,
			GhProxyPrefix:   "",
			Dashboard:       "", // off until the user picks one (#219)
		},
		DNS: DNS{
			Override: true,
			Nameservers: []string{
				"https://dns.cloudflare.com/dns-query",
				"https://dns.google/dns-query",
			},
			Mode: "fake-ip",
			// IPv6 off by default (user report 2026-11): AAAA
			// resolution on broken-v6 home links stalls
			// connections — v2rayNG ships the same default
			// ("UseIPv4"). Users with working IPv6 opt in.
			IPv6: false,
		},
		Nodes: Nodes{
			SmuxProtocol: "smux",
		},
		KCP: KCP{
			MTU:              1350,
			TTI:              50,
			UplinkCapacity:   5,
			DownlinkCapacity: 20,
			Congestion:       false,
			WriteBufferMB:    2,
			ReadBufferMB:     2,
		},
		Sniffer:          Sniffer{Enable: false, TLS: true, HTTP: true, QUIC: false, OverrideDest: false},
		Tun:              Tun{Enable: false, Stack: "mixed"},
		Subscription:     Subscription{DefaultIntervalH: 24, UpdateViaProxy: false},
		Log:              Log{AppLevel: "info", CoreLevel: "info"},
		PAC:              PAC{Port: 7899, Script: ""},
		RoutingOverrides: []RoutingOverride{},
		Routing:          Routing{Bypass: []string{}},
		RuleScripts:      []RuleScript{},
		UI:               UI{Theme: "dark", Layout: "compact"},
		ProxyGuard:       ProxyGuard{Enable: false, IntervalSec: 10, KillSwitch: false},
		Updates:          Updates{AutoCheck: true, IncludePrerelease: false},
		Reporting:        Reporting{Enable: true, GithubToken: ""},
		ControllerSecret: "",
		Hotkeys: Hotkeys{
			Enable:      false,
			ToggleProxy: "ctrl+alt+p",
			ToggleTun:   "ctrl+alt+t",
			ShowHide:    "ctrl+alt+n",
			CycleMode:   "ctrl+alt+m",
		},
		Schedule:      []ScheduleRule{},
		RuleProviders: []RuleProvider{},
		CustomGroups:  []CustomGroup{},
		BypassDomains: DefaultBypassDomains(),
	}
}

// defaultBypassDomains is the factory system-proxy bypass list (#218):
// loopback + RFC1918 ranges + Windows' own <local> token. Kept in one place
// so the UI's restore-defaults action and the factory settings cannot drift.
var defaultBypassDomains = []string{
	"localhost", "127.*", "10.*", "172.16.*", "172.17.*", "172.18.*",
	"172.19.*", "172.2*.*", "172.30.*", "172.31.*", "192.168.*", "<local>",
}

// DefaultBypassDomains returns a copy of the factory bypass list (#218) so
// callers can freely mutate the result without touching the defaults.
func DefaultBypassDomains() []string { return slices.Clone(defaultBypassDomains) }

// validate clamps every bounded field to a sane range. It never fails;
// invalid values fall back to their defaults.
func (s *Settings) validate() {
	d := Default()
	clampPort := func(v *int, def int) {
		if *v < 1024 || *v > 65535 {
			*v = def
		}
	}
	clampPort(&s.Ports.Mixed, d.Ports.Mixed)
	clampPort(&s.Ports.Controller, d.Ports.Controller)
	clampPort(&s.Ports.SpeedTest, d.Ports.SpeedTest)

	if s.Test.URL == "" {
		s.Test.URL = d.Test.URL
	}
	s.Test.TimeoutMS = clampInt(s.Test.TimeoutMS, 1000, 30000, d.Test.TimeoutMS)
	if s.Test.SpeedURL == "" {
		s.Test.SpeedURL = d.Test.SpeedURL
	}
	if s.Test.SpeedUploadURL == "" {
		s.Test.SpeedUploadURL = d.Test.SpeedUploadURL
	}
	s.Test.SpeedStreams = clampInt(s.Test.SpeedStreams, 1, 16, d.Test.SpeedStreams)
	s.Test.SpeedMaxSeconds = clampInt(s.Test.SpeedMaxSeconds, 3, 60, d.Test.SpeedMaxSeconds)
	s.Test.SpeedMaxMB = clampInt(s.Test.SpeedMaxMB, 1, 1024, d.Test.SpeedMaxMB)

	s.Failover.IntervalSec = clampInt(s.Failover.IntervalSec, 15, 3600, d.Failover.IntervalSec)
	s.Failover.TimeoutMS = clampInt(s.Failover.TimeoutMS, 1000, 30000, d.Failover.TimeoutMS)
	s.Failover.Strikes = clampInt(s.Failover.Strikes, 1, 10, d.Failover.Strikes)
	s.Failover.CooldownSec = clampInt(s.Failover.CooldownSec, 0, 3600, d.Failover.CooldownSec)

	if s.Core.Channel != "alpha" {
		s.Core.Channel = "stable"
	}
	s.Core.UpdateIntervalH = clampInt(s.Core.UpdateIntervalH, 1, 24*14, d.Core.UpdateIntervalH)
	// Dashboard selector (#219): anything unknown is off.
	switch s.Core.Dashboard {
	case "", "metacubexd", "zashboard":
	default:
		s.Core.Dashboard = ""
	}

	switch s.Tun.Stack {
	case "system", "gvisor", "mixed":
	default:
		s.Tun.Stack = d.Tun.Stack
	}
	if s.Tun.MTU != 0 {
		s.Tun.MTU = clampInt(s.Tun.MTU, 1280, 65535, 0)
	}
	switch s.Tun.CongestionController {
	case "", "bbr", "cubic":
	default:
		s.Tun.CongestionController = ""
	}
	s.Tun.RouteExcludeAddress = sanitizeStrings(s.Tun.RouteExcludeAddress, 64, 64)
	// LAN hardening (#155): keep only well-formed entries.
	s.LAN.AllowedIPs = sanitizeStrings(s.LAN.AllowedIPs, 64, 64)
	s.LAN.DisallowedIPs = sanitizeStrings(s.LAN.DisallowedIPs, 64, 64)
	s.LAN.SkipAuthPrefixes = sanitizeStrings(s.LAN.SkipAuthPrefixes, 64, 64)
	auth := make([]string, 0, len(s.LAN.Authentication))
	for _, a := range s.LAN.Authentication {
		a = strings.TrimSpace(a)
		u, p, ok := strings.Cut(a, ":")
		if ok && u != "" && p != "" {
			auth = append(auth, a)
		}
		if len(auth) >= 32 {
			break
		}
	}
	s.LAN.Authentication = auth
	s.DNS.FakeIPFilterExtra = sanitizeStrings(s.DNS.FakeIPFilterExtra, 256, 128)
	s.DNS.Hosts = sanitizeStringMap(s.DNS.Hosts, 256)
	s.DNS.NameserverPolicy = sanitizeStringMap(s.DNS.NameserverPolicy, 256)
	// #175: group filters are regexes — an invalid regex would make the
	// core reject the whole group, so drop it here instead.
	s.Routing.AutoFilter = sanitizeRegex(s.Routing.AutoFilter)
	s.Routing.AutoExcludeFilter = sanitizeRegex(s.Routing.AutoExcludeFilter)
	s.RuleProviders = sanitizeRuleProviders(s.RuleProviders)
	s.CustomGroups = sanitizeCustomGroups(s.CustomGroups)
	s.Listeners = sanitizeListeners(s.Listeners, s.Ports, s.PAC.Port)
	// Bypass list (#218): trim, dedupe (case-insensitive, first wins) and
	// cap — the list becomes a single ProxyOverride registry string.
	s.BypassDomains = sanitizeBypassDomains(s.BypassDomains)
	// Dashboard selector (#219): anything unknown is off.
	switch s.Core.Dashboard {
	case "", "metacubexd", "zashboard":
	default:
		s.Core.Dashboard = ""
	}
	s.Hotkeys.ToggleProxy = sanitizeCombo(s.Hotkeys.ToggleProxy)
	s.Hotkeys.ToggleTun = sanitizeCombo(s.Hotkeys.ToggleTun)
	s.Hotkeys.ShowHide = sanitizeCombo(s.Hotkeys.ShowHide)
	s.Hotkeys.CycleMode = sanitizeCombo(s.Hotkeys.CycleMode)
	s.Schedule = sanitizeSchedule(s.Schedule)
	switch s.Mode {
	case "rule", "global", "direct":
	default:
		s.Mode = d.Mode
	}
	switch s.ProxyMode {
	case "off", "system", "pac":
	case "":
		// Legacy documents keep deriving startup behavior from
		// systemProxyOnStart (pre-#15 installs).
	default:
		s.ProxyMode = ""
	}
	clampPort(&s.PAC.Port, d.PAC.Port)
	if len(s.PAC.Script) > maxPACScriptBytes {
		// An oversized script falls back to the built-in default;
		// saving settings must never fail because of one field.
		s.PAC.Script = ""
	}
	switch s.Language {
	case "en", "fa":
	default:
		s.Language = "en"
	}
	switch s.Log.AppLevel {
	case "debug", "info", "warn", "error":
	default:
		s.Log.AppLevel = d.Log.AppLevel
	}
	switch s.Log.CoreLevel {
	case "debug", "info", "warning", "error", "silent":
	default:
		s.Log.CoreLevel = d.Log.CoreLevel
	}
	if len(s.DNS.Nameservers) == 0 {
		s.DNS.Nameservers = d.DNS.Nameservers
	}
	switch s.DNS.Mode {
	case "fake-ip", "redir-host":
	default:
		s.DNS.Mode = d.DNS.Mode
	}

	switch s.Nodes.IPVersion {
	case "", "dual", "ipv4", "ipv6", "ipv4-prefer", "ipv6-prefer":
	default:
		s.Nodes.IPVersion = ""
	}
	switch s.Nodes.ClientFingerprint {
	case "", "chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random":
	default:
		s.Nodes.ClientFingerprint = ""
	}
	switch s.Nodes.SmuxProtocol {
	case "smux", "yamux", "h2mux":
	default:
		s.Nodes.SmuxProtocol = d.Nodes.SmuxProtocol
	}
	s.Nodes.SmuxMaxConnections = clampInt(s.Nodes.SmuxMaxConnections, 0, 64, 0)

	// Issue #106: unknown mirror values fall back to the default CDN.
	if _, ok := geoMirrorPresets[s.Geo.Mirror]; !ok {
		s.Geo.Mirror = d.Geo.Mirror
	}

	s.KCP.MTU = clampInt(s.KCP.MTU, 300, 1400, d.KCP.MTU)
	s.KCP.TTI = clampInt(s.KCP.TTI, 10, 100, d.KCP.TTI)
	s.KCP.UplinkCapacity = clampInt(s.KCP.UplinkCapacity, 0, 1000, d.KCP.UplinkCapacity)
	s.KCP.DownlinkCapacity = clampInt(s.KCP.DownlinkCapacity, 0, 1000, d.KCP.DownlinkCapacity)
	s.KCP.WriteBufferMB = clampInt(s.KCP.WriteBufferMB, 0, 512, d.KCP.WriteBufferMB)
	s.KCP.ReadBufferMB = clampInt(s.KCP.ReadBufferMB, 0, 512, d.KCP.ReadBufferMB)
	if len(s.KCP.Seed) > 256 {
		s.KCP.Seed = ""
	}
	if s.Subscription.DefaultIntervalH < 0 || s.Subscription.DefaultIntervalH > 24*30 {
		s.Subscription.DefaultIntervalH = d.Subscription.DefaultIntervalH
	}
	s.RoutingOverrides = sanitizeRoutingOverrides(s.RoutingOverrides)
	s.Routing.Bypass = sanitizeBypass(s.Routing.Bypass)
	// #131: the legacy flat bypassCN (#96) is consumed by the manager
	// migration before validate() ever runs with it; clear it so the
	// saved document stops carrying the dead flag.
	s.BypassCN = false
	s.UI = sanitizeUI(s.UI)
	s.ProxyChains = sanitizeProxyChains(s.ProxyChains)
	s.RuleScripts = sanitizeRuleScripts(s.RuleScripts)
	s.ProxyGuard.IntervalSec = clampInt(s.ProxyGuard.IntervalSec, 3, 300, d.ProxyGuard.IntervalSec)
}

// sanitizeRoutingOverrides normalizes the override list: trims patterns,
// fixes the match type, drops malformed rows and caps the list length
// (mihomo evaluates rules top-down; an absurd list only slows matching).
func sanitizeRoutingOverrides(in []RoutingOverride) []RoutingOverride {
	out := make([]RoutingOverride, 0, len(in))
	for _, o := range in {
		o.Pattern = strings.TrimSpace(o.Pattern)
		o.Target = strings.TrimSpace(o.Target)
		switch o.Type {
		case "domain-suffix", "domain", "domain-keyword", "process-name":
		case "ip-cidr":
			// Issue #104: IP rules — the pattern must be a valid CIDR
			// (IPv4 or IPv6); anything else would produce a config the
			// core refuses to load.
			if _, _, err := net.ParseCIDR(o.Pattern); err != nil {
				continue
			}
		case "geoip":
			// Issue #104: GEOIP — ISO country code or the reserved
			// keywords mihomo documents (LAN / private ranges).
			if !validGeoIPPattern(o.Pattern) {
				continue
			}
		default:
			o.Type = "domain-suffix"
		}
		if o.Pattern == "" || o.Target == "" {
			continue
		}
		out = append(out, o)
	}
	if len(out) > 200 {
		out = out[:200]
	}
	if out == nil {
		out = []RoutingOverride{}
	}
	return out
}

// sanitizeBypass normalizes the routing.bypass list (#131): trim +
// lowercase, allowlist cn/ir/ru, order preserved, duplicates dropped.
// Anything else on the wire (a stale UI, an edited file) is dropped — a
// wrong category name would abort the whole mihomo config load.
func sanitizeBypass(in []string) []string {
	out := make([]string, 0, 3)
	seen := map[string]bool{}
	for _, c := range in {
		c = strings.ToLower(strings.TrimSpace(c))
		switch c {
		case "cn", "ir", "ru":
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// sanitizeProxyChains normalizes the chain list: trims names, drops
// malformed rows (empty names, node == via — dialing through itself),
// keeps one chain per landing node (the derived entry name would collide)
// and caps the list (each chain costs a static proxy + health state in
// the core).
func sanitizeProxyChains(in []ProxyChain) []ProxyChain {
	out := make([]ProxyChain, 0, len(in))
	seen := map[string]bool{}
	for _, c := range in {
		c.Node = strings.TrimSpace(c.Node)
		c.Via = strings.TrimSpace(c.Via)
		c.ID = strings.TrimSpace(c.ID)
		if c.Node == "" || c.Via == "" || c.Node == c.Via || seen[c.Node] {
			continue
		}
		if c.ID == "" {
			c.ID = ChainID(c.Node, c.Via)
		}
		seen[c.Node] = true
		out = append(out, c)
	}
	if len(out) > 64 {
		out = out[:64]
	}
	if out == nil {
		out = []ProxyChain{}
	}
	return out
}

// ChainID derives a stable UI id from the pair (stable as long as the
// pair is unchanged — enough for the delete button, which sends the id
// of the row it renders). Exported for the service layer, which must
// mint the same id when replacing a chain's front (#107).
func ChainID(node, via string) string {
	h := sha256.Sum256([]byte(node + "\x00" + via))
	return hex.EncodeToString(h[:6])
}

// validGeoIPPattern accepts ISO 3166-1 alpha-2 country codes (case-
// insensitive) plus mihomo's reserved GEOIP keywords. Upper-cased for
// emission — GEOIP wants "CN", "US", "LAN", "PRIVATE".
func validGeoIPPattern(p string) bool {
	p = strings.ToUpper(strings.TrimSpace(p))
	switch p {
	case "LAN", "PRIVATE":
		return true
	}
	if len(p) != 2 {
		return false
	}
	for _, r := range p {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func clampInt(v, lo, hi, def int) int {
	if v < lo || v > hi {
		return def
	}
	return v
}

// maxPACScriptBytes caps the user-editable PAC file (64 KiB is far
// more than any sane FindProxyForURL needs).
const maxPACScriptBytes = 64 * 1024

// ProbeInterval returns the failover probe cadence.
func (s Settings) ProbeInterval() time.Duration {
	return time.Duration(s.Failover.IntervalSec) * time.Second
}

// sanitizeRuleScripts normalizes the script list: trims names, enforces
// the caps (count, source bytes, preview lines), keeps names unique and
// generates missing IDs. Compilation itself happens in the save flow and
// at generation time — sanitize only guards document shape.
func sanitizeRuleScripts(in []RuleScript) []RuleScript {
	out := make([]RuleScript, 0, len(in))
	seenNames := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, sc := range in {
		sc.Name = strings.TrimSpace(sc.Name)
		sc.ID = strings.TrimSpace(sc.ID)
		if sc.ID == "" {
			sc.ID = RuleScriptID(sc.Name)
		}
		if seenIDs[sc.ID] || sc.Name == "" || seenNames[sc.Name] {
			continue
		}
		if len(sc.Source) > rulescript.MaxSourceBytes {
			sc.Source = sc.Source[:rulescript.MaxSourceBytes]
		}
		if len(sc.Preview) > MaxRuleScriptPreviewLines {
			sc.Preview = sc.Preview[:MaxRuleScriptPreviewLines]
		}
		seenIDs[sc.ID] = true
		seenNames[sc.Name] = true
		out = append(out, sc)
	}
	if len(out) > 32 {
		out = out[:32]
	}
	if out == nil {
		out = []RuleScript{}
	}
	return out
}

// MaxRuleScriptPreviewLines caps the stored compile preview (display only;
// generation always recompiles from source, so the preview can be short).
const MaxRuleScriptPreviewLines = 64

// RuleScriptID derives a stable id from the script name.
func RuleScriptID(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "rs-" + hex.EncodeToString(sum[:6])
}

// NeedsConfigReload reports which sensitive areas changed between two
// settings documents (drives engine reconfiguration decisions).
func NeedsConfigReload(a, b Settings) bool {
	return a.Ports.Mixed != b.Ports.Mixed ||
		a.AllowLan != b.AllowLan ||
		a.DNS.Override != b.DNS.Override ||
		!slicesEqual(a.DNS.Nameservers, b.DNS.Nameservers) ||
		a.DNS.Mode != b.DNS.Mode ||
		a.DNS.IPv6 != b.DNS.IPv6 ||
		a.DNS.Override != b.DNS.Override ||
		!stringMapEqual(a.DNS.Hosts, b.DNS.Hosts) ||
		!stringMapEqual(a.DNS.NameserverPolicy, b.DNS.NameserverPolicy) ||
		!slicesEqual(a.DNS.FakeIPFilterExtra, b.DNS.FakeIPFilterExtra) ||
		a.Tun.Enable != b.Tun.Enable ||
		a.Tun.Stack != b.Tun.Stack ||
		a.Tun.MTU != b.Tun.MTU ||
		a.Tun.StrictRoute != b.Tun.StrictRoute ||
		a.Tun.EIN != b.Tun.EIN ||
		a.Tun.CongestionController != b.Tun.CongestionController ||
		!slicesEqual(a.Tun.RouteExcludeAddress, b.Tun.RouteExcludeAddress) ||
		!lanEqual(a.LAN, b.LAN) ||
		!ruleProvidersEqual(a.RuleProviders, b.RuleProviders) ||
		a.Log.CoreLevel != b.Log.CoreLevel ||
		a.Test.URL != b.Test.URL ||
		a.Test.TimeoutMS != b.Test.TimeoutMS ||
		!slicesEqual(a.Routing.Bypass, b.Routing.Bypass) ||
		a.Nodes != b.Nodes ||
		a.Sniffer != b.Sniffer ||
		!kcpEqual(a.KCP, b.KCP) ||
		!routingOverridesEqual(a.RoutingOverrides, b.RoutingOverrides) ||
		!proxyChainsEqual(a.ProxyChains, b.ProxyChains) ||
		!ruleScriptsEqual(a.RuleScripts, b.RuleScripts) ||
		!customGroupsEqual(a.CustomGroups, b.CustomGroups) ||
		!listenersEqual(a.Listeners, b.Listeners)
}

// proxyChainsEqual compares two chain lists (order must match — the
// generated config materializes chains in list order).
func proxyChainsEqual(a, b []ProxyChain) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// kcpEqual compares two KCP documents (struct is comparable minus nothing;
// kept as a named func so future pointer fields don't silently compare).
func kcpEqual(a, b KCP) bool { return a == b }

// routingOverridesEqual compares two override lists (order matters — the
// list is injected top-down into the rules).
func routingOverridesEqual(a, b []RoutingOverride) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ruleScriptsEqual compares two script lists. Preview is DERIVED state
// (refreshed on save) — comparing it would trigger spurious config
// reloads; ID, name, enabled flag and source define behavior.
func ruleScriptsEqual(a, b []RuleScript) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Name != b[i].Name ||
			a[i].Enabled != b[i].Enabled || a[i].Source != b[i].Source {
			return false
		}
	}
	return true
}

// customGroupsEqual compares two custom-group lists (order must match —
// the generated config materializes groups in list order). Every field is
// behavior, so a plain element-wise compare is correct here.
func customGroupsEqual(a, b []CustomGroup) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// listenersEqual compares two listener lists (order must match — the
// generated config emits listeners in list order, and nr-in-N names follow
// it). Users are behavior, so they compare element-wise too.
func listenersEqual(a, b []ListenerSetting) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].Port != b[i].Port ||
			a[i].Listen != b[i].Listen || a[i].UDP != b[i].UDP ||
			a[i].Enabled != b[i].Enabled || len(a[i].Users) != len(b[i].Users) {
			return false
		}
		for j := range a[i].Users {
			if a[i].Users[j] != b[i].Users[j] {
				return false
			}
		}
	}
	return true
}

// listenerMaxUsers caps per-listener credentials (same ceiling as the #155
// global authentication list — these are LAN-sharing credentials, not bulk data).
const listenerMaxUsers = 32

// sanitizeListeners validates the user listener list (#212): drops rows the
// core could never accept (unknown kind, out-of-range port, non-IP listen
// address) and rows that would collide at bind time (an app-managed port or
// another enabled listener) — a collision would make the core refuse the
// whole config and drop us into safe mode, which is strictly worse than not
// emitting the listener. Users are trimmed, deduplicated and capped.
func sanitizeListeners(in []ListenerSetting, ports Ports, pacPort int) []ListenerSetting {
	if len(in) == 0 {
		return []ListenerSetting{}
	}
	reserved := map[int]bool{
		ports.Mixed:      true,
		ports.Controller: true,
		ports.SpeedTest:  true,
	}
	if pacPort > 0 {
		reserved[pacPort] = true
	}
	out := make([]ListenerSetting, 0, len(in))
	for _, l := range in {
		switch l.Kind {
		case "mixed", "socks", "http":
		default:
			continue
		}
		if l.Port < 1024 || l.Port > 65535 || reserved[l.Port] {
			continue
		}
		// Per-kind hygiene: http has no udp field in the listener schema,
		// so a stale toggle from a switched kind never leaks into the
		// config (same discipline as custom groups' per-type knobs).
		if l.Kind == "http" {
			l.UDP = false
		}
		l.Listen = strings.TrimSpace(l.Listen)
		if l.Listen == "" {
			l.Listen = "127.0.0.1"
		} else if net.ParseIP(l.Listen) == nil {
			continue // only literal addresses are bindable
		}
		seen := map[string]bool{}
		users := make([]ListenerUser, 0, len(l.Users))
		for _, u := range l.Users {
			u.Username = strings.TrimSpace(u.Username)
			u.Password = strings.TrimSpace(u.Password)
			if u.Username == "" || u.Password == "" || len(u.Username) > 64 || len(u.Password) > 128 {
				continue
			}
			if seen[u.Username] {
				continue
			}
			seen[u.Username] = true
			users = append(users, u)
			if len(users) >= listenerMaxUsers {
				break
			}
		}
		l.Users = users
		out = append(out, l)
		if l.Enabled {
			// An enabled listener reserves its port for the rows
			// that follow; disabled rows bind nothing and never
			// reserve.
			reserved[l.Port] = true
		}
		if len(out) >= 16 {
			break
		}
	}
	return out
}

// slicesEqual compares two string slices (order sensitive).
func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---- sanitizers for the #115/#119/#152/#153/#155/#175/#176 surfaces ----

// sanitizeStrings trims entries, drops empties, enforces per-entry and list
// length caps. Order is preserved.
func sanitizeStrings(in []string, maxEntries, maxLen int) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || len(v) > maxLen {
			continue
		}
		out = append(out, v)
		if len(out) >= maxEntries {
			break
		}
	}
	return out
}

// sanitizeBypassDomains (#218) prepares the OS bypass list: trims entries,
// drops empties and oversized ones, dedupes case-insensitively (first wins —
// the user's spelling is kept) and caps the list. The whole list is joined
// with ';' into the single ProxyOverride registry value, so a runaway list
// would bloat that value for no benefit.
func sanitizeBypassDomains(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || len(v) > 253 {
			continue
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
		if len(out) >= 128 {
			break
		}
	}
	return out
}

// sanitizeStringMap trims keys/values, drops empties, caps the size.
func sanitizeStringMap(in map[string]string, maxEntries int) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		out[k] = v
		if len(out) >= maxEntries {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// sanitizeRegex keeps a syntactically valid regex, else drops it ("" =
// feature off). An invalid regex would otherwise be rejected by the core
// at config parse time — exactly the crash-loop class v3.0.1 eliminated.
func sanitizeRegex(in string) string {
	in = strings.TrimSpace(in)
	if in == "" || len(in) > 256 {
		return ""
	}
	if _, err := regexp.Compile(in); err != nil {
		return ""
	}
	return in
}

// sanitizeRuleProviders validates every rule-provider row (#115): known
// behavior/format, http(s) URL, safe name, sane interval. Malformed rows
// are dropped, never fatal.
func sanitizeRuleProviders(in []RuleProvider) []RuleProvider {
	if len(in) == 0 {
		return []RuleProvider{}
	}
	seen := map[string]bool{}
	out := make([]RuleProvider, 0, len(in))
	for _, r := range in {
		r.Name = strings.TrimSpace(r.Name)
		r.Target = strings.TrimSpace(r.Target)
		r.URL = strings.TrimSpace(r.URL)
		if !ruleProviderNameRe.MatchString(r.Name) || seen[r.Name] {
			continue
		}
		switch r.Behavior {
		case "domain", "ipcidr", "classical":
		default:
			continue
		}
		switch r.Format {
		case "yaml", "text", "mrs":
		default:
			r.Format = "yaml"
		}
		if !strings.HasPrefix(r.URL, "http://") && !strings.HasPrefix(r.URL, "https://") {
			continue
		}
		if r.Target == "" {
			continue
		}
		if r.IntervalH <= 0 {
			r.IntervalH = 24
		}
		r.IntervalH = clampInt(r.IntervalH, 1, 24*7, 24)
		seen[r.Name] = true
		out = append(out, r)
		if len(out) >= 64 {
			break
		}
	}
	return out
}

// customGroupReserved names a custom group may never take: the generated
// built-ins (internal/nr constants), the core's implicit policies and the
// special routing targets. A collision would either shadow a group the
// engine drives itself or confuse the core's name resolution.
var customGroupReserved = map[string]bool{
	nr.GroupSpeedTest:  true,
	nr.GroupNodeSelect: true,
	nr.GroupAutoSelect: true,
	"DIRECT":           true,
	"REJECT":           true,
	"REJECT-DROP":      true,
	"PASS":             true,
	"COMPATIBLE":       true,
	"GLOBAL":           true,
}

// sanitizeCustomGroups validates every custom-group row (#198): unique
// non-reserved name, type from the stable core set (select / url-test /
// fallback / load-balance — relay was removed from the core, smart is
// Alpha-only), strategy from the core set, regex filters must compile
// (an invalid regex would make the core reject the whole config — same
// policy as #175), exclude-type kept to plain tokens, URL http(s), sane
// intervals. Malformed rows are dropped, never fatal.
func sanitizeCustomGroups(in []CustomGroup) []CustomGroup {
	if len(in) == 0 {
		return []CustomGroup{}
	}
	seen := map[string]bool{}
	out := make([]CustomGroup, 0, len(in))
	for _, g := range in {
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" || len(g.Name) > 64 || seen[g.Name] || customGroupReserved[g.Name] {
			continue
		}
		switch g.Type {
		case "url-test", "fallback", "load-balance":
		case "select":
		default:
			g.Type = "select"
		}
		// Per-type fields: url-test owns tolerance, load-balance owns
		// strategy; the other types ignore both (kept zeroed so stale
		// values from a switched type never leak into the config).
		if g.Type != "url-test" {
			g.Tolerance = 0
		}
		if g.Type != "load-balance" {
			g.Strategy = ""
		}
		if g.Strategy != "" {
			switch g.Strategy {
			case "round-robin", "consistent-hashing", "sticky-sessions":
			default:
				g.Strategy = ""
			}
		}
		if g.Type == "select" {
			// select never auto-decides; health-check knobs are noise.
			g.IntervalSec = 0
			g.URL = ""
		} else {
			if g.IntervalSec != 0 {
				g.IntervalSec = clampInt(g.IntervalSec, 30, 24*3600, 300)
			}
			g.URL = strings.TrimSpace(g.URL)
			if g.URL != "" && !strings.HasPrefix(g.URL, "http://") && !strings.HasPrefix(g.URL, "https://") {
				g.URL = ""
			}
			if g.URL != "" && len(g.URL) > 512 {
				g.URL = ""
			}
		}
		if g.Tolerance != 0 {
			g.Tolerance = clampInt(g.Tolerance, 10, 1000, 50)
		}
		g.Filter = sanitizeRegex(g.Filter)
		g.ExcludeFilter = sanitizeRegex(g.ExcludeFilter)
		g.ExcludeType = sanitizeExcludeType(g.ExcludeType)
		seen[g.Name] = true
		out = append(out, g)
		if len(out) >= 32 {
			break
		}
	}
	return out
}

// sanitizeExcludeType normalizes the mihomo `exclude-type` value: plain
// node-type tokens split on | (NO regex — core semantics), each kept to
// word characters, at most 8 tokens, 96 chars total.
func sanitizeExcludeType(in string) string {
	in = strings.TrimSpace(in)
	if in == "" {
		return ""
	}
	tokens := strings.Split(in, "|")
	out := make([]string, 0, len(tokens))
	seen := map[string]bool{}
	for _, t := range tokens {
		t = strings.TrimSpace(t)
		if t == "" || len(t) > 32 || !wordRe.MatchString(t) || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
		if len(out) >= 8 {
			break
		}
	}
	s := strings.Join(out, "|")
	if len(s) > 96 {
		return ""
	}
	return s
}

// ruleProviderNameRe: mihomo provider keys must be YAML-safe identifiers.
var ruleProviderNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// wordRe matches one plain node-type token for mihomo `exclude-type`
// (no regex metacharacters — the core splits the value on | verbatim).
var wordRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// sanitizeCombo validates one hotkey combo ("ctrl+alt+p"): 1-3 known
// modifiers + exactly one final letter/digit. Invalid combos become ""
// (not registered) instead of breaking registration.
func sanitizeCombo(in string) string {
	in = strings.ToLower(strings.TrimSpace(in))
	if in == "" {
		return ""
	}
	parts := strings.Split(in, "+")
	if len(parts) < 2 || len(parts) > 4 {
		return ""
	}
	mods := map[string]bool{}
	for _, m := range parts[:len(parts)-1] {
		switch m {
		case "ctrl", "alt", "shift", "win":
			mods[m] = true
		default:
			return ""
		}
	}
	if len(mods) == 0 {
		return ""
	}
	key := parts[len(parts)-1]
	if len(key) != 1 {
		return ""
	}
	c := key[0]
	if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
		return ""
	}
	return in
}

// sanitizeSchedule validates the schedule layer (#119): windows parse as
// HH:MM, days are 0..6, actions reference known kinds. Rows without a
// usable window or action are dropped.
func sanitizeSchedule(in []ScheduleRule) []ScheduleRule {
	if len(in) == 0 {
		return []ScheduleRule{}
	}
	out := make([]ScheduleRule, 0, len(in))
	seen := map[string]bool{}
	for _, r := range in {
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		if r.ID == "" || seen[r.ID] || !r.Enabled {
			continue
		}
		switch r.Action {
		case "switch-profile":
			if strings.TrimSpace(r.ProfileID) == "" {
				continue
			}
			r.ProfileID = strings.TrimSpace(r.ProfileID)
		case "set-mode":
			switch r.Mode {
			case "rule", "global", "direct":
			default:
				continue
			}
		default:
			continue
		}
		wins := make([]ScheduleWindow, 0, len(r.Windows))
		for _, w := range r.Windows {
			if !validHHMM(w.From) || !validHHMM(w.To) {
				continue
			}
			days := make([]int, 0, len(w.Days))
			dd := map[int]bool{}
			for _, d := range w.Days {
				if d < 0 || d > 6 || dd[d] {
					continue
				}
				dd[d] = true
				days = append(days, d)
			}
			if len(days) == 0 {
				continue
			}
			wins = append(wins, ScheduleWindow{Days: days, From: w.From, To: w.To})
			if len(wins) >= 20 {
				break
			}
		}
		if len(wins) == 0 {
			continue
		}
		r.Windows = wins
		r.Name = strings.TrimSpace(r.Name)
		if r.Name == "" {
			r.Name = r.ID
		}
		seen[r.ID] = true
		out = append(out, r)
		if len(out) >= 50 {
			break
		}
	}
	return out
}

// validHHMM accepts "HH:MM" 00:00..23:59.
func validHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	h, m := s[0:2], s[3:5]
	if !isDigits(h) || !isDigits(m) {
		return false
	}
	return h[0] <= '2' && (h[0] != '2' || h[1] <= '3')
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// stringMapEqual compares two optional string maps.
func stringMapEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// lanEqual compares LAN hardening documents (#155).
func lanEqual(a, b LAN) bool {
	return slicesEqual(a.AllowedIPs, b.AllowedIPs) &&
		slicesEqual(a.DisallowedIPs, b.DisallowedIPs) &&
		slicesEqual(a.Authentication, b.Authentication) &&
		slicesEqual(a.SkipAuthPrefixes, b.SkipAuthPrefixes)
}

// ruleProvidersEqual compares rule-provider lists (#115), order sensitive.
func ruleProvidersEqual(a, b []RuleProvider) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// NeedsCoreRestart reports whether the controller endpoint or secret changed,
// which cannot be hot-reloaded and requires a core restart.
func NeedsCoreRestart(a, b Settings) bool {
	return a.Ports.Controller != b.Ports.Controller ||
		a.ControllerSecret != b.ControllerSecret
}

func (s Settings) String() string {
	return fmt.Sprintf("settings{lang=%s mode=%s ports=%+v}", s.Language, s.Mode, s.Ports)
}
