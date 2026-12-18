# Roadmap — implementation plan for every open issue

Standing priority rule from the repo owner: **user-reported bugs first (any
author), then the owner's own requested features (label `user-requested`) in
the order below, then agent-filed research items.** Every item ships through
the standard workflow: issue → branch → PR → CI → squash-merge, followed by a
release train (version bump, changelog, tag). This file is kept in sync
whenever issues close.

Released: v3.0.0 (2026-12-17) — the stability release, built directly on the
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
> recovery, foreign-proxy respect — shared flow in lease_nix.go,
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

## Agent-filed backlog (after the user-requested set, or as small
companion items when a cycle has capacity left)

- **#175 — auto-group node filtering** (filter/exclude-filter regexes
  on the generated routing groups; FlClash / CVR parity) — filed
  2026-12-18 after verifying no `filter`/`exclude-filter` exists anywhere
  in the tree; schema verified from wiki.metacubex.one/en/config/
  proxy-groups (filter/exclude-filter apply to `use` provider groups,
  exclude-type does not — documented limitation); hidden speed-test group
  stays include-all so Test Center parity (#42) holds; byte-identical
  output when the filter fields are empty.
- **#176 — TUN advanced surface** (mips stack, MTU, strict-route,
  dns-mode, EIN, congestion-controller, route-exclude-address) — filed
  2026-12-18 after verifying `settings.Tun` is `{Enable, Stack}` only and
  `tunBlock()` hardcodes auto-route/auto-redirect/dns-hijack; full field
  list verified from wiki.metacubex.one/en/config/inbound/tun (mips is
  now the wiki-recommended stack; strict-route adds Windows DNS-leak
  firewall rules with a VirtualBox caveat → opt-in; congestion-controller
  is mips-only); byte-identical output when untouched.
- **#172 — one-click import via URL scheme** (neurorift:// own handler +
  opt-in clash://install-config; Verge Rev / FlClash / v2rayN parity) —
  filed 2026-12-18 after verifying no URL-scheme handling exists anywhere
  in the tree; scheme format + registry pattern verified from
  clashvergerev.com/en/guide/url_schemes; activation forwarding reuses the
  #32-fixed single-instance event window (WM_COPYDATA on the FindWindow-
  visible hidden window); clash:// registration default OFF so we never
  hijack another client's handler; confirmation dialog always runs.
- **#155 — LAN sharing hardening** (authentication / IP allowlist for
  allow-lan, open-relay risk today) — filed 2026-12-01 after verifying the
  repo emits `bind-address: "*"` with NO authentication/lan-allowed-ips
  anywhere; full mihomo schema (lan-allowed-ips, lan-disallowed-ips,
  authentication, skip-auth-prefixes) from wiki.metacubex.one/en/config/
  general on the issue; mode-none keeps today's output byte-identical.
- **#152 — DNS override panel** (nameserver-policy / hosts / fake-ip-filter
  editor, Clash Verge Rev + v2rayN parity) — filed 2026-12-01 with the full
  verified schema from wiki.metacubex.one/en/config/dns (nameserver-policy
  domain/geosite/rule-set forms, fallback-filter, hosts, fake-ip-filter
  modes). Split DNS is the top power-feature gap for the #131 preset
  audiences; configgen splices the user block only when the master toggle is
  on (byte-identical output when off).
- **#153 — global hotkeys** (toggle system proxy / TUN / show-hide window,
  v2rayN parity) — filed 2026-12-01; Windows RegisterHotKey + bus dispatch
  through the existing tray-action paths, macOS Carbon / Linux XGrabKey
  paths, conflict surfacing, unregisters on exit.
- **#119 — schedule-based routing** (time-window actions: profiles/mode/
  scripts; filed 2026-11-25 as the #17 follow-up — verified mihomo has no
  time-based rule type, so time routing must be client-side; acceptance
  criteria incl. DST tests and wake-recovery on the issue).
- **#114 — per-profile enhancement chain** (YAML merge docs + config
  scripts, Clash Verge Rev parity) — filed 2026-11-25 with a full plan
  (merge semantics, goja sandbox, configgen hook, two-layer validation).
  Refined 2026-12-02: CVR's exact merge semantics verified from their
  main-branch source (deep merge with dns-shallow-extend + hosts-replace
  exceptions; prepend-/append-/delete-by-name sequence operators with
  auto-add-to-first-select-group; chain order merge→script→rules→proxies→
  groups→global merge→global script). The last big config-shaping gap vs
  competitors.
- **#115 — rule-providers management** (mihomo rule-sets .mrs/yaml/text +
  RULE-SET rules GUI) — filed 2026-11-25, schema verified against
  mihomo v1.19.34 rules/provider/parse.go; carries health badges via the
  provider API.
- **#100 — TLS ClientHello fragmentation** — no mihomo support; Xray-core
  only, sidecar/upstream paths documented on the issue.
- **#108 — per-proxy traffic accounting** (mihomo external controller
  surface; v2rayN server-statistics parity).
- **#76 — pause traffic sampling / chart work while the window is hidden**
  (frontend-only; Clash Verge Rev's CPU fix). Visibility-gated ring-buffer
  pushes in `store.ts`.

## Non-goals

- Converting sing-box groups/route rules (nodes only, per #16 decision).
- Bundling extra cores (Xray/sing-box runtimes) — mihomo covers the schema.
- Auto-starting the core at boot before the GUI ever ran.
- TLS fragment / ClientHello splitting (#96): Xray-core-only feature; mihomo
  has no fragment field anywhere in its schema (verified v1.19.34 source).
- Per-app VPN split tunneling (#96): Android-only concept — on Windows the
  equivalent is TUN + process-name routing overrides (#50).
