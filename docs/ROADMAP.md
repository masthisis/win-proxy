# Roadmap — implementation plan for every open issue

Standing priority rule from the repo owner: **user-reported bugs first (any
author), then the owner's own requested features (label `user-requested`) in
the order below, then agent-filed research items.** Every item ships through
the standard workflow: issue → branch → PR → CI → squash-merge, followed by a
release train (version bump, changelog, tag). This file is kept in sync
whenever issues close.

Released: v3.6.0 (2026-12-27) — the OS stays out of your way, and the core
gets a face: the editable system-proxy bypass list (#218, PR #220) —
Settings → General editor for the OS-level ProxyOverride list the backend
always wrote (enable path + guard re-apply), with restore-defaults binding,
save-time sanitization (trim / case-insensitive dedupe / cap 128) and
immediate re-apply under a lease we own — and the mihomo web dashboard
(#219, PR #221) — Settings → Core select (metacubexd / zashboard) + Open
dashboard button; configgen emits external-ui/-name/-url with the
mirror-prefixed gh-pages zip only when selected; off = byte-identical
config, pinned.
v3.5.0 (2026-12-27) — your own ports, your own names: custom
inbound listeners (#212, PR #214) — extra mixed/socks/http ports with
per-listener auth, bind-collision sanitation and an open-relay warning —
and per-subscription node-name disambiguation (#213, PR #215) — provider
override additional-prefix/suffix + proxy-name regex rename so same-named
nodes from different subscriptions stop colliding — plus the mihomo
v1.19.36 core bump (PR #216, Naive in/outbound + share-link fixes).
v3.4.0 (2026-12-24) — the rules, live: a Rules view (#204, PR
#205) joins the desktop nav and the compact Traffic tab — the ordered live
rule list from `GET /rules` with hit counters, search, sort-by-hits and
en/fa labels, closing the last standard diagnostic surface the competitors
had; ships with the Wails v3.1.0 → v3.2.0 toolchain refresh (PR #206).
v3.3.0 (2026-12-24) — full tray control (#201, PR #202):
TUN checkbox (hotkey path), per-group node switching and profile switching
straight from the tray, menu rebuilt from live state with core-API-backed
radio sync. v3.2.0 (2026-12-23) — custom proxy-groups (#198, PR
#199): user-defined select/url-test/fallback/load-balance groups with node
filters and health-check tuning, generated into every config and usable as
routing targets; schema verified against the bundled core v1.19.35 (relay
removed, smart Alpha-only). v3.0.0 (2026-12-17) — the stability release, built directly on the
owner's standing orders ("start in ANY SITUATION", "no other app may block
it", "when I close it, nothing stays behind"): the startup health wait
survives transient core crashes through the supervised-restart window instead
of failing on the first exit; startup errors now quote the core's own last
console lines (and give the antivirus hint on silent deaths); AV-quarantined
or spawn-denied core binaries self-heal through a re-download + one retry;
foreign port squatters are dodged automatically by moving to a persisted
free port; a final shutdown sweep terminates any of our leftover core
processes after the normal stop paths. Bundled mihomo bumped to v1.19.35 and
the compact close-all now confirms first. v2.0.1 (2026-11-30) — XHTTP hotfix: Xray "splithttp"-named
configs (dead in mihomo, healthy in v2rayNG) connect (#149, PR #150);
v2.0.0 (2026-11-30) — the cross-platform era: Linux + macOS
parity builds (#19, PR #145); v1.20.0 country bypass presets (#131);
v1.19.0 (2026-11-30) — one-file portable backup & restore +
NeuroRift brand identity (#132); v1.18.1 stability hotfix (#135); v1.18.0
(2026-11-30) true mobile compact design (#128). v1.17.0 (2026-11-25) — Stitch Adaptive Cockpit redesign (#123),
country routing picker (#122), traffic-widget schema fix (#121). v1.16.0 —
scriptable rules (#17). v1.15.0 — proxy chains (前置/落地, #107). v1.14.0 (2026-11-24) —
awesome-tools client parity: share links + QR (#102), backup & restore
(#103), IP-CIDR/GEOIP overrides (#104), UWP loopback exemption (#105), geo
database manager (#106). v1.13.0 (2026-11-24)
— v2rayNG settings parity (#96) + custom subscription headers (#75);
v1.12.0 WireGuard import; v1.11.0 (2026-11-22) PAC mode; v1.10.0 TUN service
complete (#14 done); v1.9.0 TUN service foundation; v1.8.0 sing-box import.

### 0-duodecies. #219 — mihomo web dashboard via external-ui

> **LANDED — ships in v3.6.0 (PR #221).** Settings → Core gains a dashboard
> select (Off / metacubexd / zashboard) + an Open dashboard button opening
> `http://127.0.0.1:<controller>/ui/` with host/port/secret pre-filled.
> configgen emits `external-ui: ui` + `external-ui-name` + `external-ui-url`
> only when a dashboard is chosen; the gh-pages zip URL carries the user's
> `GhProxyPrefix` because the core performs the download itself on first
> start (same mirror discipline as the geox mirrors, #106). Schema verified
> against wiki.metacubex.one/en/config/general/. Off = byte-identical
> config, pinned by a test.

### 0-undecies-bis. #218 — editable system-proxy bypass list

> **LANDED — ships in v3.6.0 (PR #220).** Settings → General gains the
> bypass editor for `bypassDomains` — the OS-level ProxyOverride list the
> backend always wrote (enable path + proxy-guard re-apply) without any UI.
> One entry per line, Windows ProxyOverride syntax; Restore defaults via
> `SettingsService.DefaultBypassDomains()` (one source of truth with
> `settings.Default()`). Save-time sanitization: trim, drop empties/
> oversized, case-insensitive dedupe (first wins), cap 128. Saving while
> the system proxy is on re-applies the registry value immediately — only
> under a lease we own (server-string ownership check), guard expectation
> kept in sync. en/fa complete.

### 0-decies. #212 — custom inbound listeners

> **LANDED — ships in v3.5.0 (PR #214).** Settings → Ports gains a list
> editor for extra mixed/socks/http inbound ports (mihomo `listeners`
> schema: name/type/listen/port/udp/users; verified against
> wiki.metacubex.one/en/config/inbound/listeners/ + /mixed/). Per-listener
> credentials emit a `users` list; without credentials the `users` key is
> omitted so the global `authentication` block (#155) applies with
> core-default semantics. The sanitizer drops rows the core could never
> bind (unknown kind, out-of-range port, non-IP listen, collision with an
> app-managed port or another enabled listener) — safe mode must never be
> reachable from a settings typo. Empty list → byte-identical config.
> Complements #155 (which hardens the main port only).

### 0-undecies. #213 — per-subscription node-name disambiguation

> **LANDED — ships in v3.5.0 (PR #215).** Every profile can shape its
> node names via the mihomo provider override block:
> additional-prefix / additional-suffix for fixed strings, proxy-name
> {pattern, target} for regex renames (Go regexp, compile-checked at
> save). Per-profile by design — a global prefix cannot disambiguate.
> Same-named nodes from different subscriptions stop colliding in group
> display, store-selected persistence and the Test Center. Unset fields
> never emit (byte-identical output when unused).

### 0-novies. #201 — tray parity: TUN toggle, per-group node switching, profile switching

> **LANDED — ships in v3.3.0 (PR #202).** The tray menu now matches Clash
> Verge Rev / FlClash / v2rayN: TUN checkbox (exact hotkey path —
> `Tun.Enable` flip + `Settings.Replace`), Profiles submenu (radio per
> profile, checked = active, click switches), Groups submenu (one submenu
> per visible group from the live core API, radio per node, checked =
> current, click → `SelectProxy`); omitted entirely while the core is
> down. Everything rebuilds from live state on a 300 ms debounced path
> (`core:status`/`proxy:mode`/`settings:changed`/`groups:refresh`/
> `profiles:changed`) — one code path, no checkmark drift; mode radios now
> also sync from the core (previously tray-only-settable). Data gathering
> (GetGroups/GetMode HTTP) stays off the UI thread; `SetMenu` marshals
> internally (wails v3.1.0 `InvokeSync`). Labels follow
> `settings.Language` (en/fa, fa wording matches i18n.ts). Pure
> projections live in `internal/tray` (unit-tested on every platform).

### 0-octies. #198 — custom proxy-groups (select/url-test/fallback/load-balance)

> **LANDED — ships in v3.2.0 (PR #199).** Settings → Routing gains custom
> proxy-groups: user-defined groups generated into every config beyond the
> built-in trio, with mihomo `filter`/`exclude-filter`/`exclude-type` node
> filters, per-group health-check URL + interval, url-test `tolerance` and
> load-balance `strategy` (round-robin / consistent-hashing /
> sticky-sessions). Membership is scoped like the built-ins (CFW semantics,
> #42): active provider (+ union providers + chain entries) on nodes
> profiles, include-all on clash documents; groups join clash documents'
> own lists. Sanitizer drops reserved/duplicate names, unknown
> types/strategies, non-compiling regexes and malformed exclude-type
> tokens — generation can never break from a settings edit; rows colliding
> with generated chain entries are skipped at generation. Verified against
> the bundled core (v1.19.35 `adapter/outboundgroup`): four stable types
> only — relay was removed from the core ("please using dialer-proxy
> instead"), smart groups are Alpha-only. Groups ride
> `NeedsConfigReload`; UI rows are type-conditional (en+fa); every group
> auto-appears as a routing target because target pickers read live groups
> from the core API.

### 0-septies. #132 — one-file portable backup & restore (Throne parity)

> **LANDED — ships in v1.19.0 (PR #141).** Single `*.nrbackup` JSON file
> (settings + all profiles + materialized content) with atomic write and a
> full-replace restore (content re-decode, corrupt entries skipped with a
> count, settings hot-applied); native `.nrbackup` pick dialog, Settings
> Backup section (en+fa), round-trip tested in `backup_test.go`. Supersedes
> the v1.14.0 zip backup with a portable single file. The NeuroRift logo,
icon set and README identity ship in the same release.

### 0-sexies. #139 — WireGuard configuration import & management

> **LANDED — shipped as v1.12.0 (commit 07d888f, closes the #91 precursor);
> re-verified against #139's full contract on 2026-11-30.** Standard
> wg-quick `.conf` files (paste, clipboard, file picker, QR) import as
> native mihomo `wireguard` nodes: single-peer simplified syntax,
> multi-peer full `peers:` syntax, AmneziaWG `amnezia-wg-option`,
> DNS→remote-dns-resolve, MTU, PSK, keepalive, IPv6 addresses, endpoint
> domains; nodes join the Proxies view, latency testing and url-test
> groups; wg-quick export back out via Share (#102). OpenVPN stays out of
> scope (owner decision 2026-11-23).

### 0-quinquies. #121–#123 — owner chat directives 2026-11-25

> **LANDED — ships in v1.17.0 (PRs #124/#125/#126).** Traffic up/down
> widget fixed (mihomo /traffic emits {"up","down"} — old decoder read
> in/out and silently decoded zeros; proven live 0 → 6.29 MB/s), country
> routing picker over the GeoIP database (250 ISO countries + LAN, EN/FA
> names, DIRECT or any group/node; GEOIP rules proven on the real core),
> and the Stitch Adaptive Cockpit redesign implemented from the owner's
> exported design template (compact + desktop layouts, light/dark/system
> themes, bundled Alatsi/Instrument Sans/Spline Sans Mono, hero connect
> card, Traffic tab) with zero feature removal.

### 0-quater. #102–#106 — awesome-tools Windows client parity (owner chat directive 2026-11-24)

> **LANDED — ships in v1.14.0 (PRs #109/#110).** Owner directive: research
> the Windows clients on v2ray.com's awesome-tools page and implement the
> features/best practices NeuroRift lacks. Shipped: share links + QR
> import/export (right-click a node → link + QR; Scan QR from screen/file;
> pure-Go codecs, round-trip tested per scheme + two real parser fixes),
> backup & restore (marker-guarded zip, safety copy, app relaunch),
> IP-CIDR + GEOIP routing-override types (domain-before-IP ordering),
> UWP loopback exemption (CheckNetIsolation per AppContainer SID, one
> elevated child), geo database manager (mirror presets — also now emitted
> for clash-kind configs — + update-now). Research follow-up: #108
> (per-proxy traffic accounting). #107 (proxy chains / 前置代理) is the
> next user-requested implementation.

### 0-ter. #75 — subscription custom request headers

> **LANDED — ships in v1.13.0 (PR #98).** The User-Agent half shipped in
> v1.12.0; this lands the custom-header half: per-subscription extra fetch
> headers (`Authorization`/`Cookie`/...) applied after the defaults, capped
> and sanitized so a malformed entry can never break a fetch. UI EN/FA.

### 0-bis. #96 — v2rayNG settings parity (owner chat directive 2026-11-24)

> **LANDED — ships in v1.13.0 (PR #97).** Owner directive:
> implement ALL v2rayNG settings NeuroRift lacks, per official protocol docs
> + mihomo core. Lands as: Connection defaults (UDP / IP-version strategy /
> skip-cert-verify / uTLS fingerprint / sing-mux + KCP defaults) riding on
> the mihomo provider `override` block (incl. override-expr, verified in the
> bundled v1.19.34); DNS mode (fake-ip | redir-host) + AAAA toggle; traffic
> sniffing (sniffer block); bypass-mainland-China routing preset. Non-goals
> with reasons: TLS fragment (Xray-core-only feature — mihomo cannot model
> it), per-app VPN split tunneling (Android-only; Windows gets TUN +
> process-name routing rules).

### 0. WireGuard configuration import (owner chat directive 2026-11-23)

> **LANDED (branch feat/wireguard-import), ships in v1.12.0.** Standard
> wg-quick `.conf` files import as native mihomo `wireguard` nodes that
> fully join speed testing, url-test auto-switching, rules and traffic.
> Single-peer → simplified syntax; multi-peer → full `peers:` syntax;
> AmneziaWG parameters mapped; schema verified against the mihomo wiki and
> proven against the real core in the integration suite. **OpenVPN stays a
> rejected non-goal** (mihomo cannot model it as a node — owner decision
> 2026-11-23).

## User-requested queue (in order)

### 1. #107 — proxy chains (前置/落地 proxy via mihomo dialer-proxy)

> **LANDED — ships in v1.15.0.** Right-click a node chip → "Route via…"
> picks the front node; the chain materializes as a static `proxies:`
> entry `<A> via <B>` carrying `dialer-proxy` (provider fronts get a
> static `via: <B>` backing copy — verified against mihomo v1.19.34
> source: `config/utils.go validateDialerProxies` and
> `component/proxydialer` resolve ONLY static proxies/groups). Entries
> join Node Select + NR Auto on nodes-kind profiles and stay referenceable
> from clash-doc rules/groups. Re-derived from live node maps on every
> generation (subscription updates picked up automatically); stale
> endpoints are skipped; derived-name collisions are refused (mihomo
> rejects duplicate names). Settings → Proxy chains lists/removes chains.
> Acceptance: `TestProxyChain_TwoHops` proves the chain END-TO-END on the
> real core (latency through front → landing → upstream, and traversal
> proven by killing the front — the chain must die with it).

### 2. #14 — TUN service mode (no UAC prompt on every launch)

> **Issue #14 is CLOSED** (verified 2026-12-02) — the closed contract is the
> Stage-1+2 delivery (service foundation + core handoff, shipped v1.9.0/v1.10.0).
> Stage 3 below is *not* part of the closed contract; items there would need
> their own owner-ordered issues before any work.

Staged delivery; each stage is a shippable, compiling, tested increment.

- **Stage 1 — service foundation.** `neurorift.exe` doubles as a Windows
  service (`neurorift.exe service run`, x/sys/windows/svc). New
  `internal/nrservice`: versioned length-prefixed JSON protocol over a local
  named pipe (`\\.\pipe\neurorift-service`, max 64 KiB frames), pipe DACL
  `D:P(A;;GA;;;SY)(A;;GA;;;IU)` (SYSTEM + interactive users only), and
  path-pinning validation (the service will only ever spawn
  `<install>\core\mihomo.exe` with `<data>\neurorift-runtime.yaml` — no
  arbitrary command execution, even from a pipe client). Install/uninstall =
  one-time elevated self-relaunch (`service install|uninstall`), service
  start type automatic (delayed). GUI: Settings card (status / install /
  uninstall) + i18n (en/fa). No per-launch UAC exists anymore for anything
  the service will own.
- **Stage 2 — core handoff: SHIPPED in v1.10.0 (#82, closes #14).** The
  service supervises the path-pinned core as LocalSystem with an owner
  session watchdog (GUI gone → core stopped after 5 s) and crash-loop
  discipline; the engine picks service mode when TUN is on and the service
  is alive, with the local runner as fallback.
- **Stage 3 — hardening (still open, follow-ups).** Ship core console
  lines over the pipe (service currently discards the child stdout), NSIS
  post-install option to pre-register the service, TROUBLESHOOTING
  section, crash-loop reporting piped into the service-side status.

### 3. #15 — PAC mode alongside system proxy

> **SHIPPED in v1.11.0 (2026-11-23, PR #84).** `internal/pacserve` listener +
> `AutoConfigURL` switch, tri-state `proxyMode` (off/system/pac), tray radios,
> TitleBar cycler, Settings card with PAC script editor. Remaining polish
> (system-proxy test button, PAC per-profile override) tracked as follow-ups.

Third proxy mode next to Off / System Proxy: the app serves a generated PAC
file on a loopback-only listener and points WinINet at it via
`AutoconfigURL` (the existing per-user switch in
`internal/platform/platform_windows.go`). User-editable PAC with DIRECT
defaults for LAN/private ranges; port configurable + collision-checked;
mode switch live without restart; mode enum + event documented in
CONTRACT.md.

### 4. #17 — Scriptable rules

> **LANDED — ships in v1.16.0.** User JavaScript snippets compile to mihomo
> rule lines (AND/OR/NOT logic rules included) in `internal/rulescript`
> (engine choice: goja — ecosystem parity with Clash Verge Rev/Surge/Loon
> scripts, justified in the PR; sandbox: no I/O bindings, run budget +
> call-stack caps, output caps, determinism enforced by a double run).
> Scripts render below the routing overrides and above the catch-all in
> both config shapes; save flow compiles before storing (validate-before-
> apply, line-precise errors); generation re-bounds each compile and skips
> broken/stale scripts. Settings → Rule scripts UI (EN/FA) with live
> validation. Verified mihomo has NO time-based rule type — schedule
> routing becomes a separate research issue.

### 5. #19 — Linux + macOS parity builds

> **TRANCHHE 1 LANDED — ships in v2.0.0.** System proxy on Linux
> (gsettings — every glib desktop; KDE reported unsupported rather than
> half-written) and macOS (networksetup per service), both under the full
> #135 proxy-lease discipline (snapshot-once, restore-on-disable, crash
> recovery, foreign-proxy respect — shared flow in lease.go,
> fake-backend tested on every platform). PDEATHSIG child guarantee on
> Linux (the job-object counterpart; the core dies with the GUI whatever
> kills the GUI) + stale-core sweeps (/proc on Linux, pgrep on macOS).
> Autostart rides Wails v3's AutostartManager (XDG desktop file on Linux,
> LaunchAgent on macOS — verified present in v3.1.0). CI test matrix
> (Ubuntu + macOS legs), Release builds: Linux x64 tar.gz + macOS
> arm64/amd64 zips + checksums-all-platforms.txt. TUN parity (Linux
> /dev/net/tun root guidance, macOS utun) and KDE kioslaverc remain
> documented follow-ups.

### 6. #73 — Android (research track, separate product)

> **Issue #73 is CLOSED** (verified 2026-12-02) — the research plan lives on
> the issue; nothing here is queued for this repository.

Not implementable inside this Wails v3 desktop codebase. Plan posted on the
issue: sibling repository (`neurorift-android`), Kotlin app embedding the
mihomo core via gomobile in front of Android `VpnService`; desktop roadmap
(#14–#19) first. Interim: any mihomo-based Android client works with the
same subscriptions.

## Agent-filed backlog

> **2026-12-23 — backlog sweep shipped.** Owner order "resolve all the
> issues and merge all the prs — no issue or PR stays open after you are
> done": the whole implementable research backlog went out in **#182**
> (merged as 530ea98) and the last two bugs in **#195** / **#196**. Every
> issue and PR on the repository is closed; nothing is left open.
>
> **2026-12-24 — standing order continues.** The same sweep model applies to
> every cycle: research gaps are filed (`research` + `enhancement`), then
> implemented and shipped under the owner's "resolve all the pending things"
> order — #204 (rules view) went out in PR #205 the same cycle it was filed.
> New gaps keep entering the same flow.

Shipped from the research backlog (all closed, links point at the plan that
was implemented):

- **#204 — live rules view with hit counters**: the ordered rule list from
  `GET /rules` with search / sort-by-hits / disabled flags; schema verified
  against the bundled core v1.19.35 source (`Rule.Index/Size/Extra`, absent
  extras render as "—"). Desktop nav + compact Traffic segment; en/fa.
  Runtime rule disabling (`PATCH /rules/disable`) documented as a deliberate
  non-goal on the issue.
- **#175 — auto-group node filtering**: filter/exclude-filter regexes on the
  generated Auto Select group, regex-validated at save; byte-identical
  output when the fields are empty.
- **#176 — TUN advanced surface**: mtu / strict-route / endpoint-independent-
  nat / congestion-controller / route-exclude-address (dns-mode and mips
  stayed out per the schema caveats on the issue); defaults byte-stable.
- **#172 — one-click import via URL scheme**: `neurorift://` handler, opt-in
  `clash://install-config` (never hijacks another client), URL forwarded
  through the single-instance WM_COPYDATA channel, first-launch import.
- **#155 — LAN sharing hardening**: lan-allowed-ips / lan-disallowed-ips /
  authentication / skip-auth-prefixes, emitted only with allow-lan.
- **#152 — DNS override surface**: hosts, nameserver-policy, extra
  fake-ip-filter entries behind one shared builder on both generation paths.
- **#153 — global hotkeys**: RegisterHotKey on a dedicated pump thread —
  proxy / TUN / show-hide / mode-cycle; re-applied on settings change,
  invalid combos dropped, never fatal.
- **#119 — schedule-based routing**: edge-triggered time-window actions
  (switch-profile / set-mode) with midnight-wrapping windows and
  retry-on-failure (`internal/schedule`).
- **#114 — per-profile enhancement chain**: YAML merge doc (prepend/append
  rules|proxies|proxy-groups + top-level overrides), applied LAST, fails
  closed on malformed input.
- **#115 — rule-providers management**: provider emission on both generation
  paths plus RULE-SET rules with stale-target filtering — a dangling
  reference can never reach the core (v3.0.1 stability contract).

Closed earlier with their outcomes on the issue:

- **#100 — TLS ClientHello fragmentation**: decided NON-GOAL for the
  client (mihomo has no TLS-fragment dialer; Xray-core only) — upstream
  watch documented on the issue.
- **#108 — per-proxy traffic accounting**: verified feasible from the
  live `/connections` delta totals; outcome documented on the issue.
- **#76 — pause sampling while the window is hidden**: shipped in #80.

The queue is empty again. New gaps discovered in future cycles get filed as
`research` + `enhancement` and then follow the same sweep flow — implemented
and shipped under the owner's standing "resolve all the pending things"
order, so the repository ends every cycle with nothing open.

## Non-goals

- Converting sing-box groups/route rules (nodes only, per #16 decision).
- Bundling extra cores (Xray/sing-box runtimes) — mihomo covers the schema.
- Auto-starting the core at boot before the GUI ever ran.
- TLS fragment / ClientHello splitting (#96): Xray-core-only feature; mihomo
  has no fragment field anywhere in its schema (verified v1.19.34 source).
- Per-app VPN split tunneling (#96): Android-only concept — on Windows the
  equivalent is TUN + process-name routing overrides (#50).
