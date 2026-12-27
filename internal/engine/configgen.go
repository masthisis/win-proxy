package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/rulescript"
	"github.com/neurorift/neurorift/internal/settings"
	"github.com/neurorift/neurorift/internal/yamlx"
	"gopkg.in/yaml.v3"
)

// ConfigGen produces the mihomo runtime configuration.
//
// STRATEGY (two shapes, one overlay):
//
//   - "nodes" profiles (URI subscriptions / proxies-only YAML):
//     a fully app-owned config is generated. Nodes live in file
//     proxy-providers (hot-updatable), groups are generated with
//     include-all so they track provider changes automatically.
//
//   - "clash"/"local" profiles (full Clash YAML):
//     the user document is loaded as a yaml.Node tree, the app overlay is
//     spliced in (controller, ports, speed-test listener + hidden group),
//     everything else the user wrote (dns, sniffer, rules, groups...) is
//     preserved verbatim. This is what makes NeuroRift a drop-in CFW
//     replacement for existing setups.
//
// The overlay ALWAYS guarantees:
//   - external-controller on 127.0.0.1:<port> with our secret,
//   - the nr-speedtest listener routed through the hidden ⚡ NR SpeedTest
//     selector (used by the throughput tester),
//   - store-selected: true so node choices survive restarts.
type ConfigGen struct {
	Settings *settings.Manager
	Profiles *profile.Manager
}

// Generate renders the runtime config YAML text for the active profile
// (or the idle config when no profile is active).
func (g *ConfigGen) Generate() (string, error) {
	s := g.Settings.Get()
	active, hasActive := g.Profiles.Active()

	if hasActive && (active.Kind == profile.KindClash || active.Kind == profile.KindLocal) {
		return g.generateClash(s, active)
	}
	return g.generateNodes(s, active, hasActive)
}

// GenerateSafe renders the settings-only config while deliberately IGNORING
// every profile. This is the safe-mode fallback (owner order 2026-12-21:
// the engine must come up no matter what) — when the core deterministically
// rejects the normal config (parse error), the Manager restarts the core
// against this document so the user keeps a working tunnel and a clear
// explanation instead of a crash-loop.
func (g *ConfigGen) GenerateSafe() (string, error) {
	return g.generateNodes(g.Settings.Get(), profile.Summary{}, false)
}

// appProviders builds the file proxy-provider map for EVERY nodes-kind
// profile (issue #42): all imported subscriptions stay loaded so the Test
// Center can latency/speed-test any of them. Only the ACTIVE profile gets
// health-check enabled — inactive providers must not generate background
// URL-test traffic. Every provider carries the global node-defaults
// `override` block (issue #96) so settings ride config-side.
func (g *ConfigGen) appProviders(s settings.Settings, activeID string) *yamlx.OMap {
	providers := newOMap()
	for _, p := range g.Profiles.List() {
		if p.Kind != profile.KindNodes {
			continue
		}
		prov := newOMap().
			Set("type", "file").
			Set("path", g.Profiles.ProviderPathFor(p.ID)).
			Set("interval", 60) // re-read file periodically as a safety net
		if p.ID == activeID {
			prov.Set("health-check", newOMap().
				Set("enable", true).
				Set("url", s.Test.URL).
				Set("interval", 300))
		}
		// Per-provider override: the global node defaults (#96) plus this
		// profile's name shaping (#213). providerOverride returns a fresh
		// map on every call, so per-profile additions can never leak from
		// one provider to the next.
		ov := nameShapeOverride(p, providerOverride(s))
		if ov != nil && ov.Len() > 0 {
			prov.Set("override", ov)
		}
		providers.Set(providerName(p.ID), prov)
	}
	return providers
}

// nameShapeOverride adds the per-subscription node-name disambiguation
// fields (#213) to a provider override block: additional-prefix /
// additional-suffix (fixed strings) and proxy-name {pattern, target} (regex
// rename, Go regexp — the pattern was validated at set time). Fields unset
// on the profile are never emitted, so with no shaping configured the
// override block is exactly what #96 generated — byte-identical output.
func nameShapeOverride(p profile.Profile, ov *yamlx.OMap) *yamlx.OMap {
	if p.NamePrefix == "" && p.NameSuffix == "" && p.NamePattern == "" {
		return ov // untouched — nil stays nil, #96 output unchanged
	}
	if ov == nil {
		ov = newOMap()
	}
	if p.NamePrefix != "" {
		ov.Set("additional-prefix", p.NamePrefix)
	}
	if p.NameSuffix != "" {
		ov.Set("additional-suffix", p.NameSuffix)
	}
	if p.NamePattern != "" {
		ov.Set("proxy-name", newOMap().
			Set("pattern", p.NamePattern).
			Set("target", p.NameTarget))
	}
	return ov
}

// providerOverride renders mihomo's provider override block from the global
// node defaults (issue #96). Verified against mihomo v1.19.34
// adapter/provider/override.go (typed fields) and override_expr.go (the
// yq-subset expression engine). Returns nil when nothing is forced so the
// generated config stays minimal.
func providerOverride(s settings.Settings) *yamlx.OMap {
	ov := newOMap()
	// Typed fields (adapter/provider/override.go overrideSchema). NOTE:
	// override.Apply unconditionally writes each present field, so a
	// `false` here would clobber subscription nodes that already carry
	// udp/skip-cert-verify — the toggles therefore only force when ON
	// ("off" leaves nodes exactly as the subscription shipped them).
	if s.Nodes.UDP {
		ov.Set("udp", true)
	}
	if s.Nodes.IPVersion != "" {
		ov.Set("ip-version", s.Nodes.IPVersion)
	}
	if s.Nodes.SkipCertVerify {
		ov.Set("skip-cert-verify", true)
	}

	// Expression fields (override-expr, evaluated in order per node):
	var exprs []any
	if s.Nodes.ClientFingerprint != "" {
		// Quoted path: the field name contains a dash. Types without
		// the field (wireguard, hysteria2...) ignore it silently —
		// mihomo's structure decoder walks struct fields, not data
		// keys (common/structure/structure.go).
		exprs = append(exprs, fmt.Sprintf(`."client-fingerprint" = %q`, s.Nodes.ClientFingerprint))
	}
	if s.Nodes.SmuxEnable {
		// sing-mux wrapping happens for every type (adapter/parser.go
		// reads mapping["smux"] after the type switch), but multiplexing
		// only makes sense over TCP transports — select() guards the
		// UDP-only outbounds so a WireGuard/Hysteria2/TUIC node is
		// never wrapped.
		mux := map[string]any{
			"enabled":  true,
			"protocol": s.Nodes.SmuxProtocol,
		}
		if s.Nodes.SmuxMaxConnections > 0 {
			mux["max-connections"] = s.Nodes.SmuxMaxConnections
		}
		if s.Nodes.SmuxPadding {
			mux["padding"] = true
		}
		muxJSON, _ := json.Marshal(mux)
		exprs = append(exprs, "(select("+muxTypesGuard+") | .smux) = "+string(muxJSON))
	}
	if k := kcpOverride(s.KCP); k != "" {
		// Only when the KCP section deviates from the factory
		// defaults: factory configs must stay byte-identical to
		// pre-#96 output (zero-regression on existing setups).
		exprs = append(exprs, "(select(.network == \"kcp\" or .network == \"mkcp\") | .\"mkcp-opts\") *= "+k)
	}
	if len(exprs) > 0 {
		ov.Set("override-expr", exprs)
	}
	if ov.Len() == 0 {
		return nil // nothing forced — omit the block entirely
	}
	return ov
}

// muxTypesGuard is the select() predicate for mux-eligible proxy types:
// everything EXCEPT the UDP/loopback-only outbounds (sing-mux streams ride a
// TCP-like stream dial; wrapping those types would only break them).
var muxTypesGuard = strings.Join([]string{
	".type != \"wireguard\"", ".type != \"hysteria\"", ".type != \"hysteria2\"",
	".type != \"tuic\"", ".type != \"mieru\"", ".type != \"masque\"",
	".type != \"dns\"", ".type != \"easytier\"", ".type != \"zerotier\"",
	".type != \"tailscale\"", ".type != \"openvpn\"",
}, " and ")

// kcpOverride renders the mkcp-opts mapping literal from the KCP settings;
// "" when the section matches the factory defaults (keep generated configs
// minimal — issue #96).
func kcpOverride(k settings.KCP) string {
	if k == settings.Default().KCP {
		return ""
	}
	m := map[string]any{}
	m["mtu"] = k.MTU
	m["tti"] = k.TTI
	if k.UplinkCapacity > 0 {
		m["uplink-capacity"] = k.UplinkCapacity
	}
	if k.DownlinkCapacity > 0 {
		m["downlink-capacity"] = k.DownlinkCapacity
	}
	m["congestion"] = k.Congestion
	if k.WriteBufferMB > 0 {
		m["write-buffer"] = k.WriteBufferMB
	}
	if k.ReadBufferMB > 0 {
		m["read-buffer"] = k.ReadBufferMB
	}
	if k.Seed != "" {
		m["seed"] = k.Seed
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// ---------------------------------------------------------------- nodes ----

func (g *ConfigGen) generateNodes(s settings.Settings, active profile.Summary, hasActive bool) (string, error) {
	root := newOrderedRoot()

	root.Set("mode", s.Mode)
	root.Set("mixed-port", s.Ports.Mixed)
	root.Set("allow-lan", s.AllowLan)
	if s.AllowLan {
		root.Set("bind-address", "*")
	} else {
		root.Set("bind-address", "127.0.0.1")
	}
	applyLAN(root, s)
	root.Set("ipv6", true)
	root.Set("log-level", s.Log.CoreLevel)
	root.Set("external-controller", fmt.Sprintf("127.0.0.1:%d", s.Ports.Controller))
	root.Set("secret", s.ControllerSecret)
	// Web dashboard (#219): when the user picked one, the core serves it
	// from the controller port and downloads the zip itself on first start
	// (into <coreDir>/ui — external-ui is relative to the core's -d dir).
	if u := dashboardUIURL(s.Core.Dashboard, s.Core.GhProxyPrefix); u != "" {
		root.Set("external-ui", "ui")
		root.Set("external-ui-name", s.Core.Dashboard)
		root.Set("external-ui-url", u)
	}
	root.Set("unified-delay", true)
	root.Set("tcp-concurrent", true)
	root.Set("geodata-mode", false)
	root.Set("geo-auto-update", true)
	root.Set("geo-update-interval", 168) // hours
	root.Set("geox-url", geoMirrors(s.Geo.Mirror))
	root.Set("profile", newOMap().
		Set("store-selected", true).
		Set("store-fake-ip", true))
	root.Set("listeners", listenerArray(s))

	if sn := snifferNode(s); sn != nil {
		root.Set("sniffer", sn)
	}

	applyDNS(root, s)

	if s.Tun.Enable {
		root.Set("tun", tunBlock(s))
	}

	// Providers: EVERY nodes-kind subscription is loaded so any of them can
	// be tested from the Test Center (#42). Routing groups stay scoped to the
	// ACTIVE provider (CFW semantics).
	id := ""
	if hasActive {
		id = active.ID
	}
	providers := g.appProviders(s, id)
	if providers.Len() > 0 {
		root.Set("proxy-providers", providers)
	}
	// Rule-providers (#115): curated rule-sets mihomo fetches and
	// hot-updates itself, routed via generated RULE-SET rules.
	if provs := ruleProvidersOMap(s); provs != nil {
		root.Set("rule-providers", provs)
	}

	// Proxy chains (#107): materialize the user's two-hop chains as static
	// dialer-proxy entries (provider fronts get "via: ..." backing copies —
	// mihomo resolves dialer-proxy against static proxies/groups only).
	chainList, chainEntries := chainProxies(s, g.nodesChainSource())
	if len(chainList) > 0 {
		root.Set("proxies", chainList)
	}

	// Generated groups. The hidden speed-test group covers every provider
	// node (+ DIRECT); the user-facing selectors are scoped to the active
	// provider via `use` (issue #42: other subscriptions stay testable but
	// never leak into routing).
	var customUse []any
	groups := []any{
		newOMap().
			Set("name", nr.GroupSpeedTest).
			Set("type", "select").
			Set("include-all", true),
	}
	if hasActive && active.Kind == profile.KindNodes {
		// Issue #48 (#8): union-enabled subscriptions join the routing
		// groups alongside the active provider.
		use := []any{providerName(active.ID)}
		for _, p := range g.Profiles.List() {
			if p.Union && p.ID != active.ID && p.Kind == profile.KindNodes {
				use = append(use, providerName(p.ID))
			}
		}
		customUse = use
		// Chain entries (#107) join both routing groups explicitly —
		// they are static proxies and `use` only pulls provider nodes.
		selectorProxies := []any{"DIRECT"}
		for _, c := range chainEntries {
			selectorProxies = append(selectorProxies, c)
		}
		groups = append(groups,
			newOMap().
				Set("name", nr.GroupNodeSelect).
				Set("type", "select").
				Set("proxies", selectorProxies).
				Set("use", use),
		)
		auto := newOMap().
			Set("name", nr.GroupAutoSelect).
			Set("type", "url-test").
			Set("use", use).
			Set("interval", 300).
			Set("tolerance", 50).
			Set("lazy", true)
		applyAutoFilters(auto, s)
		if len(chainEntries) > 0 {
			auto.Set("proxies", chainEntriesAsAny(chainEntries))
		}
		groups = append(groups, auto)
	} else {
		groups = append(groups,
			newOMap().
				Set("name", nr.GroupNodeSelect).
				Set("type", "select").
				Set("include-all", true),
			newOMap().
				Set("name", nr.GroupAutoSelect).
				Set("type", "url-test").
				Set("include-all", true).
				Set("interval", 300).
				Set("tolerance", 50).
				Set("lazy", true),
		)
	}
	// Custom proxy-groups (#198): user-defined select/url-test/fallback/
	// load-balance groups generated after the built-ins — scoped like them
	// (active-provider members when a nodes profile is live, include-all
	// otherwise) so a custom group never leaks another subscription into
	// routing; rows colliding with a generated chain entry are skipped.
	groups = append(groups, customGroupNodes(s, hasActive && active.Kind == profile.KindNodes, customUse, chainEntries)...)
	root.Set("proxy-groups", groups)

	// Rules: LAN direct block, then the user's routing overrides (#50)
	// and rule scripts (#17), then the country bypass (#131) right above
	// the catch-all — user rules always win over the blanket bypass.
	rules := lanRules()
	rules = append(rules, g.overrideRuleNodes(s, g.providerTargets())...)
	rules = append(rules, ruleProviderRules(s, g.providerTargets())...)
	rules = append(rules, scriptRuleNodes(s, g.providerTargets())...)
	rules = append(rules, bypassRules(s)...)
	rules = append(rules, "MATCH,"+nr.GroupNodeSelect)
	root.Set("rules", rules)

	// Per-profile enhancement chain (#114): the merge document is applied
	// LAST — it shapes the final config (prepend/append lists, top-level
	// overrides) exactly like Clash Verge Rev's merge chain.
	if err := applyEnhanceNodes(root, active.Enhance); err != nil {
		return "", fmt.Errorf("enhancement merge: %w", err)
	}

	return marshalRoot(root)
}

// ---------------------------------------------------------------- clash ----

func (g *ConfigGen) generateClash(s settings.Settings, active profile.Summary) (string, error) {
	raw, err := os.ReadFile(g.Profiles.ClashPathFor(active.ID))
	if err != nil {
		return "", fmt.Errorf("read clash profile: %w", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", fmt.Errorf("parse clash profile: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return "", fmt.Errorf("empty clash profile")
	}
	rootMap := doc.Content[0]
	if rootMap.Kind != yaml.MappingNode {
		return "", fmt.Errorf("clash profile root is not a mapping")
	}

	// XHTTP naming (user-reported: configs healthy in v2rayNG were dead
	// here): Xray writes the transport as `network: splithttp`, mihomo
	// implements it as `network: xhttp` only and silently falls back to
	// raw TCP+TLS otherwise. Rewrite the naming on the user's proxies
	// in place; every other key stays verbatim (profile.NormalizeXHTTPSeq).
	profile.NormalizeXHTTPSeq(mapListValue(rootMap, "proxies"))

	setStr := func(key, val string) { setMapKey(rootMap, key, scalarNode(val)) }
	setStr("mode", s.Mode)
	setInt := func(key string, val int) { setMapKey(rootMap, key, scalarIntNode(val)) }
	setInt("mixed-port", s.Ports.Mixed)
	setStr("log-level", s.Log.CoreLevel)
	setStr("external-controller", fmt.Sprintf("127.0.0.1:%d", s.Ports.Controller))
	setStr("secret", s.ControllerSecret)
	// Web dashboard (#219), same contract as the nodes path.
	if u := dashboardUIURL(s.Core.Dashboard, s.Core.GhProxyPrefix); u != "" {
		setStr("external-ui", "ui")
		setStr("external-ui-name", s.Core.Dashboard)
		setStr("external-ui-url", u)
	}
	// allow-lan / bind-address
	setMapKey(rootMap, "allow-lan", scalarBool(s.AllowLan))
	bind := "127.0.0.1"
	if s.AllowLan {
		bind = "*"
	}
	setStr("bind-address", bind)
	applyLANClash(rootMap, s)
	setMapKey(rootMap, "unified-delay", scalarBool(true))
	setMapKey(rootMap, "tcp-concurrent", scalarBool(true))
	// profile: store-selected
	setMapKey(rootMap, "profile", yamlNodeFrom(newOMap().
		Set("store-selected", true).
		Set("store-fake-ip", true)))

	// Geodata management (#106): same mirrored sources + auto-update for
	// clash-kind profiles (previously these rode mihomo defaults, which
	// point at plain GitHub — unreachable from censored networks).
	setMapKey(rootMap, "geodata-mode", scalarBool(false))
	setMapKey(rootMap, "geo-auto-update", scalarBool(true))
	setMapKey(rootMap, "geo-update-interval", scalarIntNode(168))
	setMapKey(rootMap, "geox-url", yamlNodeFrom(geoMirrors(s.Geo.Mirror)))

	// DNS: override only when the user asked for it.
	if s.DNS.Override {
		setMapKey(rootMap, "dns", dnsNode(s))
	}

	if sn := snifferNode(s); sn != nil {
		setMapKey(rootMap, "sniffer", yamlNodeFrom(sn))
	}

	if s.Tun.Enable {
		setMapKey(rootMap, "tun", tunNode(s))
	}

	// Inject our speed-test group into the user's proxy-groups.
	groups := mapListValue(rootMap, "proxy-groups")
	groups = append([]*yaml.Node{yamlNodeFrom(newOMap().
		Set("name", nr.GroupSpeedTest).
		Set("type", "select").
		Set("include-all", true))}, groups...)
	// Custom proxy-groups (#198): NeuroRift-managed groups join the user's
	// own list with include-all semantics (the active document owns its
	// routing; app providers ride along for #42 testability). Chain-entry
	// collisions are guarded the same way as in the nodes path.
	if _, clashEntries := chainProxies(s, clashChainSource(rootMap, g)); len(s.CustomGroups) > 0 {
		for _, gm := range customGroupNodes(s, false, nil, clashEntries) {
			groups = append(groups, yamlNodeFrom(gm))
		}
	}
	setMapKey(rootMap, "proxy-groups", &yaml.Node{
		Kind:    yaml.SequenceNode,
		Tag:     "!!seq",
		Content: groups,
	})

	// Inject the speed-test listener, then the app's custom listeners
	// (#212); the user document's own listeners are preserved between the
	// two (their ports can collide with ours — safe mode catches a bind
	// failure, and the settings sanitizer can not see user YAML).
	listeners := mapListValue(rootMap, "listeners")
	listeners = append([]*yaml.Node{yamlNodeFrom(speedtestListener(s))}, listeners...)
	if appListeners := settingsListenerNodes(s); len(appListeners) > 0 {
		listeners = append(listeners, appListeners...)
	}
	setMapKey(rootMap, "listeners", &yaml.Node{
		Kind:    yaml.SequenceNode,
		Tag:     "!!seq",
		Content: listeners,
	})

	// Issue #42: inject EVERY app file-provider into the user document so
	// imported subscriptions stay testable from the Test Center while a
	// clash profile is active. User-defined providers are never touched.
	if providers := g.appProviders(s, active.ID); providers.Len() > 0 {
		provsNode := mapMapValue(rootMap, "proxy-providers")
		if provsNode == nil {
			provsNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		for _, name := range providers.Keys() {
			if mappingHasKey(provsNode, name) {
				continue // never overwrite user keys
			}
			v, _ := providers.Get(name)
			provsNode.Content = append(provsNode.Content,
				scalarNode(name), yamlNodeFrom(v))
		}
		setMapKey(rootMap, "proxy-providers", provsNode)
	}

	// Proxy chains (#107): materialize static dialer-proxy entries into the
	// document's own proxies list (created when absent). The doc's proxies
	// back fronts directly (they are static — mihomo's dialer-proxy
	// resolution sees them); provider fronts get "via: ..." backing copies.
	// Chain entries are NOT spliced into the user's groups: the document
	// owns its groups — chains are reachable via GLOBAL, rules and the
	// speed-test group, and referenceable from user groups by name.
	if chainList, _ := chainProxies(s, clashChainSource(rootMap, g)); len(chainList) > 0 {
		merged := mapListValue(rootMap, "proxies")
		for _, pm := range chainList {
			merged = append(merged, yamlNodeFrom(pm))
		}
		setMapKey(rootMap, "proxies", &yaml.Node{
			Kind:    yaml.SequenceNode,
			Tag:     "!!seq",
			Content: merged,
		})
	}

	// Ensure some rules exist; an empty rules list is a config error.
	if rules := mapListValue(rootMap, "rules"); len(rules) == 0 {
		setMapKey(rootMap, "rules", yamlNodeFrom(defaultRules()))
	}

	// Issue #50: the user's routing overrides are spliced in right after
	// the leading LAN block so local traffic keeps going direct while
	// everything else respects the overrides before any profile rule;
	// the country bypass (#131) is spliced before the terminal MATCH.
	g.spliceOverrideRules(s, rootMap)

	// Rule-providers (#115): merge provider entries without touching user
	// keys, then splice their RULE-SET rules before the terminal MATCH —
	// user rules keep winning (same contract as the bypass block).
	g.spliceRuleProviders(s, rootMap)

	// Repair the shape mismatches real-world panels emit and mihomo
	// FATALLY rejects (user report 2026-12-21, v3.0.0 crash-loop: a panel
	// shipped http-opts.headers[User-Agent] as a plain string). Runs on
	// every generation, so already-stored broken profiles heal in place.
	normalizeProxiesNode(rootMap)

	// Per-profile enhancement chain (#114): applied after every splice so
	// the merge document always shapes the FINAL document.
	if err := applyEnhanceClash(rootMap, active.Enhance); err != nil {
		return "", fmt.Errorf("enhancement merge: %w", err)
	}

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// ---------------- enhancement chain (merge documents, #114) ----------------
//
// Clash Verge Rev's signature power-user surface, ported: every profile can
// carry a YAML merge document applied on TOP of the generated/spliced
// config at every generation. Semantics:
//
//      prepend-rules / append-rules               -> rules
//      prepend-proxies / append-proxies           -> proxies
//      prepend-proxy-groups / append-proxy-groups -> proxy-groups
//      <any other key>                            -> top-level override (set)
//
// The document is data-only (no script execution): no interpreter, no
// attack surface, deterministic output. Generation FAILS on a malformed
// document — a half-applied config must never reach the core (v3.0.1
// stability contract); the error is surfaced in the UI instead.

// maxEnhanceBytes caps one merge document (64 KiB like the PAC script).
const maxEnhanceBytes = 64 * 1024

// enhanceListKeys maps merge-doc keys onto the config list key they touch.
var enhanceListKeys = map[string]string{
	"prepend-rules":        "rules",
	"append-rules":         "rules",
	"prepend-proxies":      "proxies",
	"append-proxies":       "proxies",
	"prepend-proxy-groups": "proxy-groups",
	"append-proxy-groups":  "proxy-groups",
}

// parseEnhance parses + validates a merge document; nil = empty (no-op).
func parseEnhance(doc string) (map[string]any, error) {
	doc = strings.TrimSpace(doc)
	if doc == "" {
		return nil, nil
	}
	if len(doc) > maxEnhanceBytes {
		return nil, fmt.Errorf("merge document too large (%d > %d bytes)", len(doc), maxEnhanceBytes)
	}
	var m map[string]any
	if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
		return nil, fmt.Errorf("parse merge document: %w", err)
	}
	if m == nil {
		return nil, nil
	}
	return m, nil
}

// applyEnhanceNodes applies a merge document to the generated OMap config.
func applyEnhanceNodes(root *yamlx.OMap, doc string) error {
	patch, err := parseEnhance(doc)
	if err != nil || patch == nil {
		return err
	}
	prepends := map[string][]any{}
	appends := map[string][]any{}
	// Deterministic output: sorted keys; list merges after overrides.
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := patch[k]
		if base, ok := enhanceListKeys[k]; ok {
			list := toAnyItems(v)
			if strings.HasPrefix(k, "prepend-") {
				prepends[base] = append(prepends[base], list...)
			} else {
				appends[base] = append(appends[base], list...)
			}
			continue
		}
		root.Set(k, v)
	}
	for _, base := range []string{"rules", "proxies", "proxy-groups"} {
		pre, app := prepends[base], appends[base]
		if len(pre) == 0 && len(app) == 0 {
			continue
		}
		var existing []any
		if cur, ok := root.Get(base); ok {
			existing, _ = cur.([]any)
		}
		merged := make([]any, 0, len(pre)+len(existing)+len(app))
		merged = append(merged, pre...)
		merged = append(merged, existing...)
		merged = append(merged, app...)
		root.Set(base, merged)
	}
	return nil
}

// applyEnhanceClash applies a merge document to a spliced clash document.
func applyEnhanceClash(rootMap *yaml.Node, doc string) error {
	patch, err := parseEnhance(doc)
	if err != nil || patch == nil {
		return err
	}
	prepends := map[string][]any{}
	appends := map[string][]any{}
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := patch[k]
		if base, ok := enhanceListKeys[k]; ok {
			list := toAnyItems(v)
			if strings.HasPrefix(k, "prepend-") {
				prepends[base] = append(prepends[base], list...)
			} else {
				appends[base] = append(appends[base], list...)
			}
			continue
		}
		setMapKey(rootMap, k, yamlNodeFrom(v))
	}
	for _, base := range []string{"rules", "proxies", "proxy-groups"} {
		pre, app := prepends[base], appends[base]
		if len(pre) == 0 && len(app) == 0 {
			continue
		}
		existing := mapListValue(rootMap, base)
		merged := make([]*yaml.Node, 0, len(pre)+len(existing)+len(app))
		for _, item := range pre {
			merged = append(merged, yamlNodeFrom(item))
		}
		merged = append(merged, existing...)
		for _, item := range app {
			merged = append(merged, yamlNodeFrom(item))
		}
		setMapKey(rootMap, base, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: merged})
	}
	return nil
}

// toAnyItems normalizes a merge-doc list value into []any (nil = []).
func toAnyItems(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	if v == nil {
		return nil
	}
	return []any{v}
}

// ------------------------------------------------------------- chains ------
//
// Proxy chains (#107, v2rayN 前置/落地代理 parity): the user dials node A
// THROUGH node B. mihomo models this with `dialer-proxy: B` on a copy of A.
//
// CORE CONSTRAINT (verified against mihomo v1.19.34 source): dialer-proxy
// resolves ONLY against the config's static `proxies:` entries and groups —
// config/utils.go validateDialerProxies fails the WHOLE config otherwise,
// and component/proxydialer resolves by name through tunnel.Proxies() (the
// static map; provider nodes never enter it). Therefore BOTH endpoints of a
// chain whose nodes live in a provider must be materialized as static
// proxies: the landing gets a copy named "<A> via <B>" carrying
// dialer-proxy, and a provider-front gets a plain static copy named
// "via: <B>" to back the reference. Names already present in the pool are
// never reused (mihomo rejects duplicate names); a chain whose derived
// names would collide is skipped entirely.

const (
	// chainNameSep joins "<landing> via <front>" in the derived entry name.
	chainNameSep = " via "
	// frontCopyPrefix marks the static backing copy of a provider front.
	frontCopyPrefix = "via: "
)

// chainEntriesAsAny converts the derived entry names to the []any shape
// the group builders expect.
func chainEntriesAsAny(names []string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out
}

// chainNames derives the two materialized names for a chain.
func chainNames(node, via string) (entry, front string) {
	return node + chainNameSep + via, frontCopyPrefix + via
}

// chainSource is the per-generation environment for chain materialization:
// the addressable node-name pool, the raw-node resolver and the set of
// names that are ALREADY static proxies in the target config (fronts
// there need no backing copy).
type chainSource struct {
	pool    map[string]bool
	resolve func(name string) map[string]any
	static  map[string]bool
}

// chainProxies materializes static proxy maps for the user's chains.
// Returns the ordered proxy list (front copies first, then entries) and
// the derived entry names in the same order as s.ProxyChains (skipping
// the stale ones — the UI keeps them but they cost nothing until their
// endpoints reappear, mirroring stale routing overrides #50).
func chainProxies(s settings.Settings, src chainSource) (proxies []any, entries []string) {
	if len(s.ProxyChains) == 0 {
		return nil, nil
	}
	frontCopies := map[string]bool{}
	for _, c := range s.ProxyChains {
		if !src.pool[c.Node] || !src.pool[c.Via] {
			continue // stale endpoint — skip, keep for later re-derivation
		}
		entry, front := chainNames(c.Node, c.Via)
		if src.pool[entry] || src.pool[front] {
			continue // a real node already owns that name — refuse to shadow
		}
		landing := src.resolve(c.Node)
		if landing == nil {
			continue
		}
		// Front backing copy: only when the front is not already a static
		// proxy of this config (clash-kind docs carry their own proxies;
		// provider fronts must be copied).
		if !src.static[c.Via] && !frontCopies[c.Via] {
			fm := src.resolve(c.Via)
			if fm == nil {
				continue
			}
			fc := copyNodeMap(fm)
			fc["name"] = front
			proxies = append(proxies, fc)
			frontCopies[c.Via] = true
		}
		entryMap := copyNodeMap(landing)
		entryMap["name"] = entry
		entryMap["dialer-proxy"] = front
		proxies = append(proxies, entryMap)
		entries = append(entries, entry)
	}
	return proxies, entries
}

// copyNodeMap deep-copies a raw node map (mutation of one entry must never
// leak into the materialized provider file).
func copyNodeMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+2)
	for k, v := range in {
		if m, ok := v.(map[string]any); ok {
			out[k] = copyNodeMap(m)
			continue
		}
		if s, ok := v.([]any); ok {
			cp := make([]any, len(s))
			for i, item := range s {
				if m, ok := item.(map[string]any); ok {
					cp[i] = copyNodeMap(m)
				} else {
					cp[i] = item
				}
			}
			out[k] = cp
			continue
		}
		out[k] = v
	}
	return out
}

// nodesChainSource builds the chain environment for generated "nodes"
// configs: every app provider node is addressable (same pool as provider
// targets #42), nothing is static until we materialize it.
func (g *ConfigGen) nodesChainSource() chainSource {
	pool := map[string]bool{}
	for _, p := range g.Profiles.List() {
		if p.Kind != profile.KindNodes {
			continue
		}
		if names, err := g.Profiles.NodeNames(p.ID); err == nil {
			for _, n := range names {
				pool[n] = true
			}
		}
	}
	return chainSource{
		pool:    pool,
		resolve: func(name string) map[string]any { m, _ := g.Profiles.NodeMapFor(name); return m },
		static:  map[string]bool{},
	}
}

// clashChainSource builds the chain environment for a user clash document:
// the doc's own proxies are static (dialer-proxy can reference them
// directly), provider nodes join the pool but need front copies.
func clashChainSource(rootMap *yaml.Node, g *ConfigGen) chainSource {
	pool := map[string]bool{}
	static := map[string]bool{}
	for _, item := range mapListValue(rootMap, "proxies") {
		if item.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(item.Content); i += 2 {
			if item.Content[i].Value == "name" && item.Content[i+1].Value != "" {
				name := item.Content[i+1].Value
				pool[name] = true
				static[name] = true
			}
		}
	}
	for _, p := range g.Profiles.List() {
		if p.Kind != profile.KindNodes {
			continue
		}
		if names, err := g.Profiles.NodeNames(p.ID); err == nil {
			for _, n := range names {
				pool[n] = true
			}
		}
	}
	return chainSource{
		pool:    pool,
		resolve: func(name string) map[string]any { m, _ := g.Profiles.NodeMapFor(name); return m },
		static:  static,
	}
}

// ---------------------------------------------------------------- helpers --

func newOrderedRoot() *yamlx.OMap { return yamlx.NewOMap() }
func newOMap() *yamlx.OMap        { return yamlx.NewOMap() }

func marshalRoot(root *yamlx.OMap) (string, error) {
	out, err := yaml.Marshal(root)
	if err != nil {
		return "", fmt.Errorf("render config: %w", err)
	}
	return string(out), nil
}

func speedtestListener(s settings.Settings) *yamlx.OMap {
	return newOMap().
		Set("name", nr.ListenerSpeedTest).
		Set("type", "mixed").
		Set("listen", "127.0.0.1").
		Set("port", s.Ports.SpeedTest).
		// Route this listener straight into the hidden speed-test group,
		// bypassing rules entirely (mihomo listener `proxy` field).
		Set("proxy", nr.GroupSpeedTest)
}

// listenerArray builds the generated `listeners` array (#212): the hidden
// speed-test listener first, then the user's custom inbound listeners in
// settings order. With no custom listeners the array is exactly what this
// function emitted before #212 existed — byte-identical output, the standing
// discipline for every generation surface.
func listenerArray(s settings.Settings) []any {
	nodes := []any{speedtestListener(s)}
	n := 0
	for _, l := range s.Listeners {
		if !l.Enabled {
			continue
		}
		n++
		nodes = append(nodes, userListenerNode(l, fmt.Sprintf("nr-in-%d", n)))
	}
	return nodes
}

// userListenerNode renders one custom listener per the verified mihomo
// schema (wiki.metacubex.one/en/config/inbound/listeners/ + /mixed/):
// common name/type/listen/port; `udp` only for the UDP-capable kinds
// (mixed/socks — http has no udp field); `users` omitted entirely when no
// credentials are configured so the listener inherits the global
// `authentication` block (#155) with core-default semantics.
func userListenerNode(l settings.ListenerSetting, name string) *yamlx.OMap {
	n := newOMap().
		Set("name", name).
		Set("type", l.Kind).
		Set("listen", l.Listen).
		Set("port", l.Port)
	if l.Kind != "http" && l.UDP {
		n.Set("udp", true)
	}
	if len(l.Users) > 0 {
		users := make([]any, 0, len(l.Users))
		for _, u := range l.Users {
			users = append(users, newOMap().
				Set("username", u.Username).
				Set("password", u.Password))
		}
		n.Set("users", users)
	}
	return n
}

// settingsListenerNodes renders the enabled custom listeners (#212) as raw
// yaml nodes for the clash-merge path, mirroring listenerArray's naming.
func settingsListenerNodes(s settings.Settings) []*yaml.Node {
	var out []*yaml.Node
	n := 0
	for _, l := range s.Listeners {
		if !l.Enabled {
			continue
		}
		n++
		out = append(out, yamlNodeFrom(userListenerNode(l, fmt.Sprintf("nr-in-%d", n))))
	}
	return out
}

// providerName maps a profile id to the provider key used in the config.
func providerName(profileID string) string { return "sub-" + profileID }

// ProviderNameFor exposes the provider key (used by the engine to trigger
// provider refreshes after subscription updates).
func ProviderNameFor(profileID string) string { return providerName(profileID) }

// defaultRules: LAN stays direct, everything else goes through Node Select.
// Deliberately dependency-light (no geosite needed for the default profile).
func defaultRules() []any {
	return append(lanRules(), "MATCH,"+nr.GroupNodeSelect)
}

// lanRules is the private-address direct block shared by every config shape.
func lanRules() []any {
	return []any{
		"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		"IP-CIDR,169.254.0.0/16,DIRECT,no-resolve",
		"IP-CIDR,224.0.0.0/4,DIRECT,no-resolve",
		"IP-CIDR6,fe80::/10,DIRECT,no-resolve",
	}
}

// ---------------------------------------------------------------- #50 ----

// overrideRulePrefix maps a settings.RoutingOverride match type to the
// mihomo rule prefix. ip-cidr/geoip join as of #104 (v2rayN custom routing
// + Mellow IP rules parity).
var overrideRulePrefix = map[string]string{
	"domain-suffix":  "DOMAIN-SUFFIX",
	"domain":         "DOMAIN",
	"domain-keyword": "DOMAIN-KEYWORD",
	"process-name":   "PROCESS-NAME",
	"ip-cidr":        "IP-CIDR",
	"geoip":          "GEOIP",
}

// isIPOverride reports whether the match type targets IP-space.
func isIPOverride(t string) bool { return t == "ip-cidr" || t == "geoip" }

// overrideRuleStrings renders the user's routing overrides (#50 / #10,
// #104) as mihomo rule strings. Rules whose target does not exist in the
// generated config are skipped: mihomo refuses to load a config referencing
// an unknown proxy, and one stale override must never take the engine down.
//
// Ordering (#104): domain-type overrides emit first, IP-type last, each
// class preserving the user's relative order — domain matches need no DNS
// resolution, IP rules would otherwise force needless lookups for host
// names that a domain rule would have caught earlier.
func overrideRuleStrings(s settings.Settings, validTargets map[string]bool) []string {
	if len(s.RoutingOverrides) == 0 {
		return nil
	}
	domain := make([]string, 0, len(s.RoutingOverrides))
	ips := make([]string, 0, len(s.RoutingOverrides))
	for _, o := range s.RoutingOverrides {
		if !validTargets[o.Target] {
			continue
		}
		prefix, ok := overrideRulePrefix[o.Type]
		if !ok {
			prefix = "DOMAIN-SUFFIX"
		}
		line := fmt.Sprintf("%s,%s,%s", prefix, o.Pattern, o.Target)
		if o.Type == "ip-cidr" && strings.Contains(o.Pattern, ":") {
			// IPv6 CIDRs use their own mihomo rule prefix.
			line = fmt.Sprintf("IP-CIDR6,%s,%s", o.Pattern, o.Target)
		}
		if o.Type == "geoip" {
			line = fmt.Sprintf("GEOIP,%s,%s", strings.ToUpper(o.Pattern), o.Target)
		}
		if isIPOverride(o.Type) {
			ips = append(ips, line)
		} else {
			domain = append(domain, line)
		}
	}
	return append(domain, ips...)
}

// overrideRuleNodes is the []any variant used by generateNodes.
func (g *ConfigGen) overrideRuleNodes(s settings.Settings, validTargets map[string]bool) []any {
	lines := overrideRuleStrings(s, validTargets)
	if lines == nil {
		return nil
	}
	out := make([]any, len(lines))
	for i, l := range lines {
		out[i] = l
	}
	return out
}

// scriptRuleStrings renders the enabled rule scripts (#17) as mihomo rule
// strings. Compile errors SKIP the script silently at generation time —
// the save flow surfaces compile errors interactively, and one broken
// script must never take the engine down (the same philosophy as stale
// routing overrides #50). Rules whose policy does not exist in the
// generated config are skipped too (generation-time target filtering, same
// as overrides). Ordering: scripts render BELOW the routing overrides and
// ABOVE the catch-all MATCH, in script list order.
func scriptRuleStrings(s settings.Settings, validTargets map[string]bool) []string {
	if len(s.RuleScripts) == 0 {
		return nil
	}
	var out []string
	for _, sc := range s.RuleScripts {
		if !sc.Enabled || strings.TrimSpace(sc.Source) == "" {
			continue
		}
		rules, err := compileScriptBounded(sc.Source, scriptCompileBudget)
		if err != nil {
			continue // a broken script must never break the config
		}
		for _, r := range rules {
			if !validTargets[rulescript.RulePolicy(r)] {
				continue
			}
			out = append(out, r)
		}
	}
	return out
}

// scriptCompileBudget bounds one script compile during config generation:
// the save flow already compiled the source (typically <10 ms), so a
// compile that still runs past this budget is pathological — skip it and
// keep the config apply fast. The underlying goja runtime self-interrupts
// within its own 2 s budget, so the skipped goroutine never leaks.
const scriptCompileBudget = 1500 * time.Millisecond

// compileScriptBounded runs rulescript.Compile with a wall-clock cap.
func compileScriptBounded(source string, budget time.Duration) ([]string, error) {
	type result struct {
		rules []string
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		r, e := rulescript.Compile(source)
		ch <- result{r, e}
	}()
	select {
	case r := <-ch:
		return r.rules, r.err
	case <-time.After(budget):
		return nil, fmt.Errorf("script compile exceeded %s — skipped", budget)
	}
}

// scriptRuleNodes is the []any variant used by generateNodes.
func scriptRuleNodes(s settings.Settings, validTargets map[string]bool) []any {
	lines := scriptRuleStrings(s, validTargets)
	if lines == nil {
		return nil
	}
	out := make([]any, len(lines))
	for i, l := range lines {
		out[i] = l
	}
	return out
}

// providerTargets lists every name a generated "nodes" config can legally
// route to: the built-in groups plus every provider node (issue #42 loads
// all subscriptions as providers, so all their nodes are addressable).
func (g *ConfigGen) providerTargets() map[string]bool {
	targets := map[string]bool{
		"DIRECT": true, "REJECT": true,
		nr.GroupSpeedTest: true, nr.GroupNodeSelect: true, nr.GroupAutoSelect: true,
	}
	for _, p := range g.Profiles.List() {
		if p.Kind != profile.KindNodes {
			continue
		}
		if names, err := g.Profiles.NodeNames(p.ID); err == nil {
			for _, n := range names {
				targets[n] = true
			}
		}
	}
	return targets
}

// clashDocTargets lists every name a user clash document can legally route
// to: its own proxies/groups plus the app-injected providers' nodes.
func (g *ConfigGen) clashDocTargets(rootMap *yaml.Node) map[string]bool {
	targets := map[string]bool{"DIRECT": true, "REJECT": true, nr.GroupSpeedTest: true}
	for _, key := range []string{"proxies", "proxy-groups"} {
		for _, item := range mapListValue(rootMap, key) {
			if item.Kind != yaml.MappingNode {
				continue
			}
			for i := 0; i+1 < len(item.Content); i += 2 {
				if item.Content[i].Value == "name" && item.Content[i+1].Value != "" {
					targets[item.Content[i+1].Value] = true
				}
			}
		}
	}
	for _, p := range g.Profiles.List() {
		if p.Kind != profile.KindNodes {
			continue
		}
		if names, err := g.Profiles.NodeNames(p.ID); err == nil {
			for _, n := range names {
				targets[n] = true
			}
		}
	}
	return targets
}

// bypassCountries maps a settings.Routing.Bypass country code (#131) to
// its DIRECT rules. GEOSITE category names verified against v2fly
// domain-list-community: plain "ir"/"ru" categories do NOT exist — a wrong
// name aborts the whole mihomo config load, hence category-ir/-ru. GEOSITE
// needs the geosite database (geo-auto-update + mirrored geox-url are
// always emitted); GEOIP needs the country mmdb. `no-resolve` keeps IP
// rules from triggering DNS resolution for domain-based connections.
var bypassCountries = map[string][]string{
	"cn": {"GEOSITE,cn,DIRECT", "GEOIP,CN,DIRECT,no-resolve"},
	"ir": {"GEOSITE,category-ir,DIRECT", "GEOIP,IR,DIRECT,no-resolve"},
	"ru": {"GEOSITE,category-ru,DIRECT", "GEOIP,RU,DIRECT,no-resolve"},
}

// bypassRules renders the enabled country-bypass blocks (#131, supersedes
// the flat CN-only #96), list order preserved. Injection point per the
// issue contract: immediately before the terminal MATCH rule — never
// before user rules, so an explicit routing override always wins over the
// blanket bypass.
func bypassRules(s settings.Settings) []any {
	out := make([]any, 0, 2*len(s.Routing.Bypass))
	for _, c := range s.Routing.Bypass {
		for _, r := range bypassCountries[c] {
			out = append(out, r)
		}
	}
	return out
}

// spliceOverrideRules inserts the override rules into a clash document's
// rules sequence, right after the leading LAN-direct block (#50). The
// country bypass block (#131) is spliced separately, immediately before
// the terminal MATCH rule (see spliceBypassRules).
func (g *ConfigGen) spliceOverrideRules(s settings.Settings, rootMap *yaml.Node) {
	var lines []any
	for _, l := range overrideRuleStrings(s, g.clashDocTargets(rootMap)) {
		lines = append(lines, l)
	}
	for _, l := range scriptRuleStrings(s, g.clashDocTargets(rootMap)) {
		lines = append(lines, l)
	}
	if len(lines) > 0 {
		rules := mapListValue(rootMap, "rules")
		insert := len(rules)
		for i, r := range rules {
			if !isLanDirectRule(r.Value) {
				insert = i
				break
			}
		}
		merged := make([]*yaml.Node, 0, len(lines)+len(rules))
		merged = append(merged, rules[:insert]...)
		for _, l := range lines {
			merged = append(merged, scalarNode(fmt.Sprint(l)))
		}
		merged = append(merged, rules[insert:]...)
		setMapKey(rootMap, "rules", &yaml.Node{
			Kind:    yaml.SequenceNode,
			Tag:     "!!seq",
			Content: merged,
		})
	}
	g.spliceBypassRules(s, rootMap)
}

// spliceBypassRules inserts the country-bypass block (#131) immediately
// before the document's TERMINAL MATCH rule — user rules keep winning
// over the blanket bypass (least surprise, per the issue contract). A
// document without a MATCH gets the block appended at the end (its last
// rule was already the effective catch-all).
func (g *ConfigGen) spliceBypassRules(s settings.Settings, rootMap *yaml.Node) {
	block := bypassRules(s)
	if len(block) == 0 {
		return
	}
	rules := mapListValue(rootMap, "rules")
	insert := len(rules)
	for i, r := range rules {
		if strings.HasPrefix(r.Value, "MATCH,") {
			insert = i
			break
		}
	}
	merged := make([]*yaml.Node, 0, len(block)+len(rules))
	merged = append(merged, rules[:insert]...)
	for _, l := range block {
		merged = append(merged, scalarNode(fmt.Sprint(l)))
	}
	merged = append(merged, rules[insert:]...)
	setMapKey(rootMap, "rules", &yaml.Node{
		Kind:    yaml.SequenceNode,
		Tag:     "!!seq",
		Content: merged,
	})
}

// isLanDirectRule reports whether a rule line is a private-address DIRECT
// rule (the "LAN block" overrides are inserted after).
func isLanDirectRule(v string) bool {
	return (strings.HasPrefix(v, "IP-CIDR,") || strings.HasPrefix(v, "IP-CIDR6,")) &&
		strings.HasSuffix(v, ",DIRECT")
}

// applyDNS emits the app-owned dns block for "nodes" configs. Mode/IPv6
// honor the settings (issue #96): fake-ip|redir-host + AAAA toggle.
func applyDNS(root *yamlx.OMap, s settings.Settings) {
	root.Set("dns", dnsOMap(s))
}

// dnsOMap builds the app-owned dns block shared by BOTH generation paths.
// The #152 surface: hosts mappings, per-domain nameserver-policy and user
// fake-ip-filter entries appended to the built-in defaults.
func dnsOMap(s settings.Settings) *yamlx.OMap {
	filter := []string{
		"*.lan", "*.local", "*.localdomain",
		"time.*.com", "ntp.*.com", "+.market.xiaomi.com",
	}
	filter = append(filter, s.DNS.FakeIPFilterExtra...)
	dns := newOMap().
		Set("enable", true).
		Set("listen", "127.0.0.1:1053").
		Set("ipv6", s.DNS.IPv6).
		Set("enhanced-mode", s.DNS.Mode).
		Set("fake-ip-range", "198.18.0.1/16").
		Set("fake-ip-filter", filter).
		Set("default-nameserver", defaultNameservers()).
		Set("proxy-server-nameserver", proxyServerNameservers()).
		Set("nameserver", dnsNameservers(s))
	if len(s.DNS.Hosts) > 0 {
		dns.Set("hosts", s.DNS.Hosts)
	}
	if len(s.DNS.NameserverPolicy) > 0 {
		dns.Set("nameserver-policy", s.DNS.NameserverPolicy)
	}
	return dns
}

// defaultNameservers bootstraps the DoH hostnames inside the nameserver
// list (mihomo requires plain IPs here). Quad9 joins the legacy pair: on
// censored networks 1.1.1.1 and 8.8.8.8 are both commonly black-holed —
// the more bootstrap resolvers survive, the likelier the DoH names resolve
// at boot (user report 2026-11: "configs healthy on mobile in the exact
// same network" did not connect here).
func defaultNameservers() []string {
	return []string{"9.9.9.9", "1.1.1.1", "8.8.8.8"}
}

// proxyServerNameservers resolves proxy-server hostnames via the OS
// resolver first — exactly what mobile clients on the same network do. This
// is the fix for domain-based nodes failing to connect while the same
// subscription works on a phone: plain-UDP 1.1.1.1/8.8.8.8 bootstrap is
// typically blocked or poisoned on censored ISP links (mihomo wiki:
// proxy-server-nameserver is used solely for resolving proxy node domains).
func proxyServerNameservers() []string {
	return []string{"system", "1.1.1.1", "8.8.8.8"}
}

// dnsNameservers prepends the OS resolver to the user list: the ISP DNS is
// the one guaranteed to answer on the current network, and with fake-ip
// only DIRECT-routed domains ever resolve locally — proxied domains are
// resolved remotely through the tunnel.
func dnsNameservers(s settings.Settings) []string {
	out := make([]string, 0, len(s.DNS.Nameservers)+1)
	out = append(out, "system")
	out = append(out, s.DNS.Nameservers...)
	return out
}

// snifferNode renders mihomo's sniffer block (issue #96). Schema verified
// against mihomo v1.19.34 RawSniffer (config/config.go): enable,
// override-destination, force-dns-mapping, parse-pure-ip and per-protocol
// `sniff` entries with port lists. nil = do not emit (profile keeps its own).
func snifferNode(s settings.Settings) *yamlx.OMap {
	if !s.Sniffer.Enable {
		return nil
	}
	sniff := newOMap()
	if s.Sniffer.TLS {
		sniff.Set("TLS", newOMap().Set("ports", []string{"443", "8443"}))
	}
	if s.Sniffer.HTTP {
		sniff.Set("HTTP", newOMap().Set("ports", []string{"80", "8080-8880"}))
	}
	if s.Sniffer.QUIC {
		sniff.Set("QUIC", newOMap().Set("ports", []string{"443", "8443"}))
	}
	node := newOMap().
		Set("enable", true).
		Set("override-destination", s.Sniffer.OverrideDest).
		Set("force-dns-mapping", true).
		Set("parse-pure-ip", true)
	if sniff.Len() > 0 {
		node.Set("sniff", sniff)
	}
	return node
}

func tunBlock(s settings.Settings) *yamlx.OMap {
	t := newOMap().
		Set("enable", true).
		Set("stack", s.Tun.Stack).
		Set("auto-route", true).
		Set("auto-redirect", true).
		Set("dns-hijack", []string{"any:53"})
	// Advanced TUN surface (#176): leak-proofing, MTU tuning, BBR,
	// gaming/voip NAT and overlapping-subnet exclusion. Every knob is
	// optional — the default output is byte-identical to pre-#176.
	if s.Tun.MTU > 0 {
		t.Set("mtu", s.Tun.MTU)
	}
	if s.Tun.StrictRoute {
		t.Set("strict-route", true)
	}
	if s.Tun.EIN {
		t.Set("endpoint-independent-nat", true)
	}
	if s.Tun.CongestionController != "" {
		t.Set("congestion-controller", s.Tun.CongestionController)
	}
	if len(s.Tun.RouteExcludeAddress) > 0 {
		t.Set("route-exclude-address", toAnySlice(s.Tun.RouteExcludeAddress))
	}
	return t
}

// toAnySlice widens []string to []any for the group/list builders.
func toAnySlice(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// applyLAN emits the LAN hardening knobs (#155) on the generated config:
// scoping which LAN hosts may relay and (optionally) requiring inbound
// auth. Emitted only when allow-lan is on — with LAN sharing off these
// keys are meaningless and would only bloat the config.
func applyLAN(root *yamlx.OMap, s settings.Settings) {
	if !s.AllowLan {
		return
	}
	if len(s.LAN.AllowedIPs) > 0 {
		root.Set("lan-allowed-ips", toAnySlice(s.LAN.AllowedIPs))
	}
	if len(s.LAN.DisallowedIPs) > 0 {
		root.Set("lan-disallowed-ips", toAnySlice(s.LAN.DisallowedIPs))
	}
	if len(s.LAN.Authentication) > 0 {
		root.Set("authentication", toAnySlice(s.LAN.Authentication))
	}
	if len(s.LAN.SkipAuthPrefixes) > 0 {
		root.Set("skip-auth-prefixes", toAnySlice(s.LAN.SkipAuthPrefixes))
	}
}

// applyLANClash is the yaml.Node variant for spliced clash documents.
func applyLANClash(rootMap *yaml.Node, s settings.Settings) {
	if !s.AllowLan {
		return
	}
	for key, list := range map[string][]string{
		"lan-allowed-ips":    s.LAN.AllowedIPs,
		"lan-disallowed-ips": s.LAN.DisallowedIPs,
		"authentication":     s.LAN.Authentication,
		"skip-auth-prefixes": s.LAN.SkipAuthPrefixes,
	} {
		if len(list) > 0 {
			setMapKey(rootMap, key, yamlNodeFrom(list))
		}
	}
}

// applyAutoFilters sets the user's regex include/exclude filters (#175) on
// the generated Auto Select group. mihomo applies filter/exclude-filter
// when materializing group members from providers.
func applyAutoFilters(auto *yamlx.OMap, s settings.Settings) {
	if s.Routing.AutoFilter != "" {
		auto.Set("filter", s.Routing.AutoFilter)
	}
	if s.Routing.AutoExcludeFilter != "" {
		auto.Set("exclude-filter", s.Routing.AutoExcludeFilter)
	}
}

// customGroupNodes renders the user's custom proxy-groups (#198) after the
// built-ins. Membership follows the built-in routing groups' scoping (CFW
// semantics, #42): with a live nodes profile, members come from the active
// provider (+ union providers) and the chain entries; otherwise include-all.
// Filters always pass through. Rows whose name collides with a generated
// chain entry are skipped — the settings sanitizer already blocks the
// built-ins and core policy names, but chain names are derived at runtime.
func customGroupNodes(s settings.Settings, providerScoped bool, use []any, chainEntries []string) []any {
	if len(s.CustomGroups) == 0 {
		return nil
	}
	chain := map[string]bool{}
	for _, c := range chainEntries {
		chain[c] = true
	}
	out := make([]any, 0, len(s.CustomGroups))
	for _, cg := range s.CustomGroups {
		if !cg.Enabled || cg.Name == "" || chain[cg.Name] {
			continue
		}
		gm := newOMap().
			Set("name", cg.Name).
			Set("type", cg.Type)
		// Explicit members: chain entries when provider-scoped (static
		// proxies are invisible to `use`), plus DIRECT for select groups —
		// kept ahead so it is the initial selection, matching Node Select.
		var members []any
		if providerScoped && len(chainEntries) > 0 {
			members = chainEntriesAsAny(chainEntries)
		}
		if cg.IncludeDirect && cg.Type == "select" {
			members = append([]any{"DIRECT"}, members...)
		}
		if len(members) > 0 {
			gm.Set("proxies", members)
		}
		if providerScoped {
			gm.Set("use", use)
		} else {
			gm.Set("include-all", true)
		}
		if cg.Filter != "" {
			gm.Set("filter", cg.Filter)
		}
		if cg.ExcludeFilter != "" {
			gm.Set("exclude-filter", cg.ExcludeFilter)
		}
		if cg.ExcludeType != "" {
			gm.Set("exclude-type", cg.ExcludeType)
		}
		if cg.Type != "select" {
			if cg.URL != "" {
				gm.Set("url", cg.URL)
			}
			if cg.IntervalSec > 0 {
				gm.Set("interval", cg.IntervalSec)
			}
			if cg.Type == "url-test" && cg.Tolerance > 0 {
				gm.Set("tolerance", cg.Tolerance)
			}
			if cg.Type == "load-balance" && cg.Strategy != "" {
				gm.Set("strategy", cg.Strategy)
			}
		}
		if cg.Hidden {
			gm.Set("hidden", true)
		}
		out = append(out, gm)
	}
	return out
}

// ruleProvidersOMap renders the rule-providers block (#115); nil = none.
func ruleProvidersOMap(s settings.Settings) *yamlx.OMap {
	if len(s.RuleProviders) == 0 {
		return nil
	}
	provs := newOMap()
	for _, r := range s.RuleProviders {
		entry := newOMap().
			Set("type", "http").
			Set("behavior", r.Behavior).
			Set("format", r.Format).
			Set("url", r.URL).
			Set("path", "./rule-providers/"+r.Name+"."+r.Format).
			Set("interval", r.IntervalH*3600)
		if r.ViaProxy {
			entry.Set("proxy", nr.GroupNodeSelect)
		}
		provs.Set(r.Name, entry)
	}
	return provs
}

// ruleProviderRules renders the RULE-SET lines whose target exists in the
// current generation. Stale targets (deleted group/node) are skipped — a
// dangling reference would make the core reject the WHOLE config, which
// violates the v3.0.1 stability contract.
func ruleProviderRules(s settings.Settings, valid map[string]bool) []any {
	out := make([]any, 0, len(s.RuleProviders))
	for _, r := range s.RuleProviders {
		if valid[r.Target] {
			out = append(out, "RULE-SET,"+r.Name+","+r.Target)
		}
	}
	return out
}

// spliceRuleProviders merges the rule-providers block into a spliced clash
// document (never overwriting user keys) and inserts their RULE-SET rules
// before the terminal MATCH, targets validated against the document.
func (g *ConfigGen) spliceRuleProviders(s settings.Settings, rootMap *yaml.Node) {
	if len(s.RuleProviders) == 0 {
		return
	}
	valid := g.clashDocTargets(rootMap)
	lines := make([]string, 0, len(s.RuleProviders))
	for _, r := range s.RuleProviders {
		if valid[r.Target] {
			lines = append(lines, "RULE-SET,"+r.Name+","+r.Target)
		}
	}
	if provs := ruleProvidersOMap(s); provs != nil {
		provsNode := mapMapValue(rootMap, "rule-providers")
		if provsNode == nil {
			provsNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		for _, name := range provs.Keys() {
			if mappingHasKey(provsNode, name) {
				continue // never overwrite user provider keys
			}
			v, _ := provs.Get(name)
			provsNode.Content = append(provsNode.Content, scalarNode(name), yamlNodeFrom(v))
		}
		setMapKey(rootMap, "rule-providers", provsNode)
	}
	if len(lines) > 0 {
		spliceRulesBeforeMatch(rootMap, lines)
	}
}

// spliceRulesBeforeMatch inserts rule lines immediately before the
// document's terminal MATCH rule (or appends when no MATCH exists).
func spliceRulesBeforeMatch(rootMap *yaml.Node, lines []string) {
	rules := mapListValue(rootMap, "rules")
	insert := len(rules)
	for i, r := range rules {
		if strings.HasPrefix(r.Value, "MATCH,") {
			insert = i
			break
		}
	}
	merged := make([]*yaml.Node, 0, len(lines)+len(rules))
	merged = append(merged, rules[:insert]...)
	for _, l := range lines {
		merged = append(merged, scalarNode(l))
	}
	merged = append(merged, rules[insert:]...)
	setMapKey(rootMap, "rules", &yaml.Node{
		Kind:    yaml.SequenceNode,
		Tag:     "!!seq",
		Content: merged,
	})
}

// dashboardUIs (#219) maps the settings selector to the dashboard's
// gh-pages zip. Schema verified against wiki.metacubex.one/en/config/general/:
// the core downloads external-ui-url into external-ui (subdir
// external-ui-name) when the directory is missing and serves it at
// <external-controller>/ui.
var dashboardUIs = map[string]string{
	"metacubexd": "https://github.com/MetaCubeX/metacubexd/archive/refs/heads/gh-pages.zip",
	"zashboard":  "https://github.com/Zephyruso/zashboard/archive/refs/heads/gh-pages.zip",
}

// dashboardUIURL returns the download URL for the selected dashboard with the
// user's mirror prefix baked in (the core performs the download, so the
// prefix must be part of the generated URL — same discipline as the geox
// mirrors). "" when off or the selector is unknown; the unknown case is
// belt-and-braces, settings.validate() already resets it to off.
func dashboardUIURL(sel, mirror string) string {
	u, ok := dashboardUIs[sel]
	if !ok {
		return ""
	}
	if p := strings.TrimSuffix(strings.TrimSpace(mirror), "/"); p != "" && strings.HasPrefix(p, "http") {
		return p + "/" + u
	}
	return u
}

// geoMirrors returns the geodata URLs for the configured mirror preset
// (issue #106). The default is the testingcf jsdelivr mirror — reachable
// from most censored networks; fastly/gh-proxy/direct cover the rest.
func geoMirrors(mirror string) *yamlx.OMap {
	base := settings.GeoMirrorBase(mirror)
	return newOMap().
		Set("geoip", base+"geoip-lite.dat").
		Set("geosite", base+"geosite.dat").
		Set("mmdb", base+"country-lite.mmdb").
		Set("asn", base+"GeoLite2-ASN.mmdb")
}

// --- yaml.Node manipulation helpers (clash splicing) ----------------------

func scalarNode(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func scalarIntNode(v int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(v)}
}

func scalarBool(v bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(v)}
}

// yamlNodeFrom converts any marshalable value into a yaml.Node subtree.
func yamlNodeFrom(v any) *yaml.Node {
	data, err := yaml.Marshal(v)
	if err != nil {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}
	}
	var n yaml.Node
	_ = yaml.Unmarshal(data, &n)
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		return n.Content[0]
	}
	return &n
}

// setMapKey sets root[key] = value (replacing or appending) on a mapping node.
func setMapKey(root *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			root.Content[i+1] = value
			return
		}
	}
	root.Content = append(root.Content, scalarNode(key), value)
}

// mapListValue reads a sequence-valued key from a mapping node.
func mapListValue(root *yaml.Node, key string) []*yaml.Node {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key && root.Content[i+1].Kind == yaml.SequenceNode {
			return root.Content[i+1].Content
		}
	}
	return nil
}

// --- transport-shape normalization (panel bug-proofing) -------------------
//
// Real-world panels emit transport options with the wrong Go types and
// mihomo refuses the whole config ("Parse config error: ... is not a
// slice"). The coercions mirror internal/profile/normalize.go and our own
// parser output; they only reshape provably-wrong values, never drop data.
// Applies to the inline `proxies` of spliced clash profiles — provider
// files are normalized where they are written (internal/profile/emit.go).

// normalizeProxiesNode repairs every proxy entry in rootMap["proxies"].
func normalizeProxiesNode(rootMap *yaml.Node) {
	for _, p := range mapListValue(rootMap, "proxies") {
		normalizeProxyNode(p)
	}
}

// normalizeProxyNode reshapes one proxy entry in place.
func normalizeProxyNode(p *yaml.Node) {
	if p == nil || p.Kind != yaml.MappingNode {
		return
	}
	// alpn: "h2,http/1.1" -> ["h2", "http/1.1"] (any proxy type).
	if alpn := mapValueNode(p, "alpn"); alpn != nil && alpn.Kind == yaml.ScalarNode && strings.TrimSpace(alpn.Value) != "" {
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, part := range strings.Split(alpn.Value, ",") {
			if t := strings.TrimSpace(part); t != "" {
				seq.Content = append(seq.Content, scalarNode(t))
			}
		}
		*alpn = *seq
	}
	net := ""
	if n := mapValueNode(p, "network"); n != nil && n.Kind == yaml.ScalarNode {
		net = n.Value
	}
	var optsKey string
	switch net {
	case "http":
		optsKey = "http-opts"
	case "h2", "http2":
		optsKey = "h2-opts"
	case "ws":
		optsKey = "ws-opts"
	case "httpupgrade":
		optsKey = "httpupgrade-opts"
	case "splithttp":
		optsKey = "splithttp-opts"
	default:
		return
	}
	opts := mapValueNode(p, optsKey)
	if opts == nil || opts.Kind != yaml.MappingNode {
		return
	}
	switch net {
	case "http":
		coerceScalarToList(opts, "path")
		if headers := mapValueNode(opts, "headers"); headers != nil && headers.Kind == yaml.MappingNode {
			coerceHeaderValues(headers, true) // values must be []string
		}
	case "h2", "http2":
		coerceScalarToList(opts, "host")
	case "ws":
		if headers := mapValueNode(opts, "headers"); headers != nil && headers.Kind == yaml.MappingNode {
			coerceHeaderValues(headers, false) // values must be string
		}
	case "httpupgrade", "splithttp":
		if host := mapValueNode(opts, "host"); host != nil && host.Kind == yaml.SequenceNode {
			if joined := joinScalarSeq(host); joined != "" {
				*host = *scalarNode(joined)
			}
		}
	}
}

// mapValueNode returns the value node for key on a mapping node (nil if
// absent).
func mapValueNode(root *yaml.Node, key string) *yaml.Node {
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1]
		}
	}
	return nil
}

// coerceScalarToList wraps a plain string value at m[key] into a
// one-element sequence (mihomo []string fields).
func coerceScalarToList(m *yaml.Node, key string) {
	v := mapValueNode(m, key)
	if v == nil || v.Kind != yaml.ScalarNode || v.Value == "" {
		return
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{scalarNode(v.Value)}}
	*v = *seq
}

// coerceHeaderValues fixes every header value inside a headers mapping.
// toSlice=true: string -> ["..."] (http-opts/h2-opts, mihomo []string).
// toSlice=false: ["a","b"] -> "a, b" (ws-opts, mihomo string).
func coerceHeaderValues(headers *yaml.Node, toSlice bool) {
	for i := 1; i < len(headers.Content); i += 2 {
		v := headers.Content[i]
		switch {
		case toSlice && v.Kind == yaml.ScalarNode && v.Value != "":
			headers.Content[i] = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq",
				Content: []*yaml.Node{scalarNode(v.Value)}}
		case !toSlice && v.Kind == yaml.SequenceNode:
			if joined := joinScalarSeq(v); joined != "" {
				headers.Content[i] = scalarNode(joined)
			}
		}
	}
}

// joinScalarSeq joins a sequence of scalar nodes into one comma-separated
// string ("" when nothing usable).
func joinScalarSeq(seq *yaml.Node) string {
	parts := make([]string, 0, len(seq.Content))
	for _, item := range seq.Content {
		if item.Kind == yaml.ScalarNode && strings.TrimSpace(item.Value) != "" {
			parts = append(parts, item.Value)
		}
	}
	return strings.Join(parts, ", ")
}

// mapMapValue reads a mapping-valued key from a mapping node (nil when the
// key is absent or not a mapping).
func mapMapValue(root *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key && root.Content[i+1].Kind == yaml.MappingNode {
			return root.Content[i+1]
		}
	}
	return nil
}

// mappingHasKey reports whether a mapping node already contains key.
func mappingHasKey(root *yaml.Node, key string) bool {
	if root == nil {
		return false
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return true
		}
	}
	return false
}

// dnsNode builds the dns block as a yaml.Node for clash splicing
// (identical content to the nodes path — one builder, no drift).
func dnsNode(s settings.Settings) *yaml.Node {
	return yamlNodeFrom(dnsOMap(s))
}

// tunNode builds the tun block as a yaml.Node for clash splicing.
func tunNode(s settings.Settings) *yaml.Node { return yamlNodeFrom(tunBlock(s)) }

// ValidateHint returns a human hint when a profile kind needs special notes.
func ValidateHint(kind profile.Kind) string {
	if kind == profile.KindClash {
		return "Clash profile: rules & groups come from the profile file"
	}
	return ""
}
