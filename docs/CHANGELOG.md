# Changelog

## v3.6.0 — the OS stays out of your way, and the core gets a face

### Added: editable system-proxy bypass list (#218, PR #220)

- Settings → General gains the **System proxy bypass list** editor the
  backend always supported but never exposed: `bypassDomains` was joined
  into the Windows `ProxyOverride` registry value on every enable and on
  every proxy-guard re-apply — with no UI, keeping a NAS / intranet /
  captive-portal host off the proxy meant hand-editing the registry (the
  exact behavior the proxy-lease work fought against).
- One entry per line, Windows ProxyOverride syntax (`<local>`, `127.*`,
  `*.corp.example.com`); a **Restore defaults** button goes through a new
  `SettingsService.DefaultBypassDomains()` binding so the UI and
  `settings.Default()` share one source of truth.
- Sanitized on save (`sanitizeBypassDomains`): trim, drop empties and
  oversized entries, case-insensitive dedupe (first spelling wins),
  128-entry cap — the whole list becomes a single registry string.
- **Immediate re-apply**: saving with the system proxy enabled re-writes
  `ProxyOverride` right away — ownership checked via the server string, so
  a foreign proxy the user pointed at themselves is never touched; the
  guard expectation stays in sync. English + Persian for every new string.

### Added: the mihomo web dashboard via external-ui (#219, PR #221)

- Settings → Core gains a **Web dashboard** select — Off (default) /
  **metacubexd** / **zashboard** — and an **Open dashboard** button that
  opens `http://127.0.0.1:<controller>/ui/` with host/port/secret
  pre-filled for the dashboard login (the URL never leaves the machine).
  Every competitor ships this escape hatch (v2rayN, Clash Verge Rev,
  Nekoray); the core serves it with zero extra processes.
- Both config paths emit `external-ui` / `external-ui-name` /
  `external-ui-url` only when a dashboard is selected. The gh-pages zip URL
  carries the user's `GhProxyPrefix` — the core performs the download
  itself on first start, so the mirror must be baked into the generated
  URL (same discipline as the geox mirrors, #106).
- Dashboard off = **byte-identical config**, pinned by
  `TestDashboardOff_ByteIdenticalDiscipline` (the #212/#213 contract).
  Schema verified against wiki.metacubex.one/en/config/general/; en/fa
  complete.

## v3.5.0 — your own ports, your own names

### Added: custom inbound listeners (#212, PR #214)

- Settings → Ports gains **Custom listeners**: extra inbound ports
  (mixed / socks / http) generated into every config — authenticated LAN
  sharing entry points, per-port legacy tooling, anything the app-managed
  ports don't cover. v2rayN ships a full inbound list; NeuroRift now has
  one.
- Every row carries type, port, bind address (127.0.0.1 / 0.0.0.0), a UDP
  toggle (hidden on http — the schema has no such field) and an Enabled
  gate (disabled rows survive in settings untouched, same discipline as
  custom groups #198). Per-listener credentials (username/password
  sub-rows) authenticate exactly that listener; a listener without
  credentials falls back to the global LAN authentication (#155) — the
  `users` key is omitted entirely, never emitted empty.
- The generator drops rows the core could never bind before they can take
  the config down: unknown kinds, out-of-range ports, non-IP listen
  addresses, and anything colliding with an app-managed port (mixed /
  controller / speed-test / PAC) or another enabled listener — a bind
  collision would drop the whole config into safe mode, which is strictly
  worse than not emitting one listener. English + Persian for every new
  string; an open-relay warning reuses the #155 language when a 0.0.0.0
  listener has no credentials and no global auth.
- With no custom listeners the generated config is byte-identical to
  v3.4.0's — pinned by a test.

### Added: per-subscription node-name disambiguation (#213, PR #215)

- Profile cards gain **node-name shaping**: a fixed prefix, a fixed
  suffix, and an optional regex rename (pattern → target). "🇭🇰 IEPL 01"
  exists in almost every airport's list — with several subscriptions
  joined, same-named nodes collided in group display, in store-selected
  persistence (selections are keyed by node name) and in the Test Center
  rows. Prefixed, they don't.
- Implemented through the mihomo provider `override` block
  (`additional-prefix` / `additional-suffix` / `proxy-name` with
  `pattern`/`target`, Go regexp semantics) — the core does the renaming,
  no client-side node rewriting. Rename patterns that don't compile are
  rejected at save; the fields are per-profile, not global (a global
  prefix would be identical on every provider and could not
  disambiguate anything).
- The per-profile fields merge into the #96 global override block per
  provider; unset fields are never emitted (no shaping + factory
  defaults = byte-identical config, pinned by a test).

### Changed: mihomo core v1.19.35 → v1.19.36 (PR #216)

- Naive inbound/outbound support (+ UDP-over-TCP), sudoku v2 (tsudoku),
  `mihomo yq` subcommand in the official binary; share-link fixes
  (padded base64 in legacy ss links, trojan ws host conversion); UID/
  PROCESS-NAME rules no longer miss IPv4 traffic from dual-stack sockets
  on Linux; group delay tests preserve fixed selections via the REST API.
- The three release checksum pins were recomputed from the published
  archives, and the mirror-fallback tag follows the bundled tag.

## v3.4.0 — the rules, live

### Added: live rules view with hit counters (#204, PR #205)

- A **Rules** view joins the desktop nav (and the compact Traffic tab gains a
  third Rules segment): the ordered list of routing rules the core actually
  loaded, straight from `GET /rules` — the last standard diagnostic surface
  the competitors (Clash Verge Rev / FlClash / v2rayN) had and NeuroRift
  lacked.
- Every row shows `# / type / payload / target / hits / last hit`. Hit
  counters come from the core's RuleWrapper tracking (shape verified against
  the bundled core v1.19.35 source): rules the core does not track render as
  "—", never 0 — "absent" and "no hits" stay distinguishable.
- Search filters across type, payload and target; an optional sort-by-hits
  surfaces the hottest rules; the summary strip shows rule count, total hits
  and disabled count; rows dim when a rule reports disabled.
- Refreshes every 5 s, pausing while the window is hidden (same discipline
  as the sampling pause); when the core drops, the last snapshot stays on
  screen flagged "core unreachable" instead of flashing empty.
- English + Persian for every new string; the bindings model extends
  additively (`index` / `size` / `extra` on Rule) — nothing else changed
  shape, and a decode test pins the v1.19.35 payload (wrapped counters
  round-trip, unwrapped rules keep `extra` nil, legacy payloads decode).

### Changed: Wails v3.1.0 → v3.2.0 (PR #206)

- Standing toolchain refresh. Framework fixes that reach this app: systray
  menus refresh on `Menu.Update` (the v3.3.0 rebuild-from-live-state tray
  benefits), the single-instance lock releases at the start of shutdown,
  shutdown hooks run when the last window closes, context menus open below
  the cursor, window centering no longer steals focus, and two 32-bit
  Windows startup panics are fixed. Bindings regenerated with the v3.2.0
  CLI — byte-identical output, zero frontend churn.

## v3.3.0 — the tray does everything

### Added: full tray control (Clash Verge Rev / FlClash / v2rayN parity, #201, PR #202)

- The system tray now has the controls a proxy user reaches for every day,
  without opening the window:
  - **TUN mode checkbox** — flips TUN through the same path as the
    ctrl+alt+t hotkey; the checkmark always reflects the real state.
  - **Profiles submenu** — every profile as a radio entry, the active one
    checked; click to switch subscriptions on the fly.
  - **Groups submenu** — one submenu per visible proxy group from the live
    core, radio per node with the group's current node checked; click to
    switch nodes instantly. Hidden while the core is down — stale node
    lists never appear.
- The whole menu rebuilds from live state (debounced, off the UI thread)
  whenever anything changes — core status, proxy mode, settings, config
  reloads, profile updates — so the tray and the cockpit can never drift
  apart. The Proxy/Mode radios also sync from the core now (previously
  they only updated when the tray itself changed the mode).
- Tray labels follow the cockpit language (English/Persian); Persian wording
  matches the in-app translations.

## v3.2.0 — your own proxy groups

### Added: custom proxy-groups (#198, PR #199)

- Settings → Routing now has **Custom groups**: define your own select,
  url-test, fallback and load-balance groups with node include/exclude
  filters, a per-group health-check URL and interval, url-test tolerance
  and load-balance strategy (round-robin / consistent-hashing /
  sticky-sessions).
- Every custom group is a first-class group in the Proxies view and can be
  picked as a routing target everywhere — routing overrides, rule-set
  targets, rule scripts and country routing all list it automatically.
- Membership follows the built-in groups' scoping: with a subscription
  active, members come from that subscription (plus union subscriptions
  and chains); otherwise every node. A custom group never drags another
  subscription into your routing.
- A broken row cannot break the core: reserved or duplicate names, unknown
  types or strategies, regexes that don't compile and malformed
  exclude-type values are dropped at save. relay was removed from mihomo
  and smart groups are Alpha-only, so neither is offered.
- Schema verified against the bundled mihomo v1.19.35 sources.

## v3.1.3 — the pipeline verifies what it ships, startup stops fighting itself

### Fixed: the release pipeline now verifies what it ships (#191)

- The release workflow checks the bundled mihomo core against pinned SHA256
  sums before it is packaged, for Windows and Linux and both CPU variants.
- Windows installs and portable zips now also carry the `-compatible` core
  (`core/mihomo-compatible.exe`): on CPUs without AVX2 the default core dies
  with an illegal instruction, and the app silently uses the compatible one
  instead — still fully offline.
- `checksums-windows-x64.txt` is published again alongside
  `checksums-all-platforms.txt`, so updaters shipped before this fix can
  verify downloads too.
- Only the publish step of the release workflow has write access now; the
  build jobs run read-only.

### Fixed: single-instance recovery no longer stalls, double-dialogs or spams reports (#185)

- When the lock holder cannot be terminated at all (running as administrator,
  or in another Windows session), startup skips the pointless 8-second wait
  and shows the recovery dialog right away.
- Pressing Abort exits quietly — no second fatal dialog, and no fatal problem
  report is filed for a user decision (those used to land on the issue
  tracker as spurious bug reports).
## v3.1.2 — your profiles, settings and proxy stay yours

### Fixed: profiles and settings could be lost (#187)

- Restoring a backup onto the same install no longer deletes the profiles it
  just restored.
- A backup without a single readable profile is refused. It used to empty
  your profile list.
- A subscription that switches between share links and Clash YAML now updates
  correctly. It used to end up empty, or not update at all.
- Two settings changes at the same moment no longer undo each other, and a
  change that can't be saved is no longer half applied.
- Backup restore checks its input more strictly.

### Fixed: quitting could remove proxy settings that weren't ours (#189)

- Quitting or switching the proxy off only removes what NeuroRift set. A
  company proxy, another app's proxy or a PAC URL stays as it is.
- If you had your own PAC URL, it comes back when NeuroRift's proxy goes off.
- After a port change NeuroRift still recognises its own proxy, so it is no
  longer left behind.

### Fixed: app updates are now really checked (#191)

- The updater looked for a checksum file that releases don't publish, so the
  check never ran. It now uses the published one.
- If the checksum can't be reached, you can still install, and Settings says
  clearly that the update wasn't verified.

### Fixed: smaller bugs (#193)

- Failover keeps working after you switch to a profile with other groups.
- Speed tests and failover checks no longer disturb each other.
- Your custom subscription headers and the subscription address are no longer
  passed on when a panel redirects to another server.
- Problem reports are sent once, and share links and subscription addresses
  are removed from them.
- A rule script can no longer use up all memory with a huge array.
- Ctrl+U on the Profiles page updates once, however often you opened it.
- The log file is limited to 5 MB, plus one older file.

## v3.1.1 — the engine stays up through updates and crashes

### Fixed: the engine could stop, or claim to run when it didn't (#184)

- **Core updates work on Windows again.** Every download failed to unpack.
- **A failed core update no longer takes you offline.** The new core is
  downloaded and tested before the old one is stopped, and the old one comes
  back if the new one won't start.
- An update check never offers an older core when GitHub is unreachable.
- When the core keeps crashing, NeuroRift now gives up and says so. It used
  to show "running" while the system proxy pointed at a dead port.
- Stop works at once, even while the engine is still starting.
- Safe mode keeps its traffic and connection data, and the dashboard tells
  you that your profile was rejected.

## v3.1.0 — finds proxies on your network

### Added: LAN proxy discovery (#181)

Running v2rayNG, NekoBox, Hiddify or another proxy app on your phone? Join
its hotspot (or the same Wi-Fi) and NeuroRift finds the proxy and offers
**Add and connect**. No more typing IP addresses and ports.

- Turn on LAN sharing in the phone app first (v2rayNG: "Allow connections
  from the LAN"). It is off by default.
- Finds SOCKS5, HTTP and mixed proxies, including custom ports from 1024 to
  20000 on the hotspot device. Other devices are checked on common ports.
- Suggests a proxy only after a real request worked through it, or when it
  asks for a password.
- Found proxies share one "LAN proxies" profile (newest five).
- Profiles → **Scan network** scans on demand. Settings has a switch to turn
  automatic scanning off.
- HTTP-only proxies carry TCP only and are marked that way.

## v3.0.1 — hotfix: panels can no longer crash-loop the engine + full factory reset

### Fixed: "Parse config error: 'http-opts.headers[User-Agent]' is not a slice" (crash-loop, user report 2026-12-21)

Real-world subscription panels frequently emit transport options with the
wrong YAML shapes. mihomo strict-parses the config and refuses to start,
and the supervisor then restart-looped forever (4s → 8s → 16s …).

NeuroRift now repairs the known shape traps **at config generation time**
(so already-stored profiles heal without re-importing) and **at provider
file render time**:

- `http-opts.headers[...]` string → list of strings (the reported crash)
- `http-opts.path`, `h2-opts.host` string → list
- `ws-opts.headers[...]` list → string (inverse trap, mihomo wants strings there)
- `httpupgrade-opts.host`, `splithttp-opts.host` list → string
- `alpn` `"h2,http/1.1"` → `["h2", "http/1.1"]`

Schema-correct values pass through byte-identical (tested).

### Fixed: deterministic config errors no longer restart-loop

A config **parse** error is identical on every attempt — restarting cannot
heal it. The engine now detects `Parse config error` in the core console
output and stops immediately with an actionable message instead of
burning CPU in a restart loop. Transient crashes keep the existing backoff
supervision.

### Added: Factory Reset (full reset in Settings)

Settings → **Factory reset**: one confirmation click returns the app to a
clean-install data state — engine stopped, system-proxy lease released,
every profile, setting, speed history and runtime cache removed, factory
defaults restored, engine restarted on the clean generated config. The
mihomo binary, geodata and the TUN service install are deliberately kept.
Bilingual (English / فارسی).

### Added: safe mode — the engine comes up even when a config is rejected

Owner order 2026-12-21: "any possible problem … should not ever in any
situation break the work of this application." When the core rejects the
config despite all generation-time repairs (a shape we do not know yet, a
future core schema change, a hand-edited file), the engine no longer gives
up: it regenerates the **settings-only safe config** (factory-default
routing, no profile content), relaunches the core against it and announces
`SAFE MODE` in the engine status with the core's own error, so the user
keeps a working tunnel and a precise explanation. An explicit engine start
always retries the real config first (normalization may have healed it).

# Changelog

## v3.0.0 — the stability release: start in any situation, leave nothing behind

Two standing owner orders drove this release:

1. **"It should open and start whenever I want, in ANY situation — no
   antivirus, no other app, may ever block this proxy system."**
2. **"When I close it, it should completely shut off — nothing left open,
   nothing interfering with other applications."**

### The engine now survives transient core crashes (the "one time works,
one time doesn't" bug)

Before: if the mihomo core died ONCE during startup — a port rebind race, a
one-off crash — the health wait immediately declared "core exited during
startup" and tore the engine down, even though the supervisor was already
relaunching the core a second later. One bad moment became a dead engine
until the next manual start.

Now: the health wait distinguishes **"died, supervised restart in flight"**
(keep waiting — the engine self-heals when the relaunch comes up) from
**"gave up for good"** (the crash-loop guard tripped; fail fast). The
restart window is observable on both hosts — the local runner and the TUN
service — and a single transient crash recovers without any user action.

### Startup errors now quote the core's own words

"Core exited during startup" alone was a dead end. The engine now keeps the
last core console lines and appends them to every startup failure, so the
actual mihomo FATAL reason (config error, port bind, geodata) is on the
dashboard instead of buried in a log file. When the process dies **without
printing anything at all** — the classic signature of an antivirus or
SmartScreen kill, not a config error — the error says exactly that and tells
the user what to do (check the AV protection history, add an exclusion).

### Antivirus quarantine self-heal

If the core binary vanishes between install and launch (AV quarantine), or
the spawn is denied, or the core dies with zero output, NeuroRift re-downloads
the core once and retries the launch before declaring failure. Config errors
(the core prints its reason and dies) still fail fast with the reason quoted.

### Foreign port squatters no longer block the app

Another proxy, a dev server, anything squatting the mixed/controller/speed-test
port used to crash-loop the core on bind failure. NeuroRift now detects the
conflict after sweeping its own orphans, moves to a free port, **persists the
choice** and regenerates the config — the system proxy and PAC follow the new
port automatically, and the switch is logged.

### Shutdown leaves nothing behind

Graceful exits already restored the system proxy, cleared the PAC URL,
stopped the engine and released the single-instance lock. A final
**shutdown sweep** now also terminates any core process of ours that is
somehow still alive after the normal stop paths (failed stop, a service-mode
relaunch racing the shutdown, a half-dead orphan) — only NeuroRift's own
binaries are ever touched. Hard kills keep the kernel-level guarantees
(kill-on-close job object, PDEATHSIG) plus the boot-time proxy lease
recovery.

### Also in this release

- **Bundled core bumped to mihomo v1.19.35** (was v1.19.34); the offline
  fallback tag follows.
- **Close-all connections now asks first** (compact Traffic view): the
  destructive no-confirm close-all is gone, the button disables when there
  are no connections, and the dead success-toast key that never rendered is
  removed.

### Verification

43 engine tests (8 new: restart-window tolerance, fast-fail on a given-up
host, core-tail quoting + cap, port healing, self-heal triage, runner
backoff-window observability), full internal suite green, vue-tsc + vite
production build green, i18n audit clean (no dead keys), Windows GUI build
verified.

## v2.0.1 — XHTTP hotfix: Xray "splithttp" configs finally connect (#149)

The configs that were "healthy in v2rayNG but dead here" are fixed. The
root cause was a naming schism between two cores that implement the same
transport: Xray-core accepts `network: splithttp` (its original name,
kept as a permanent alias) while mihomo v1.19.34 implements the
transport as `network: xhttp` **only** — the string `splithttp` appears
nowhere in mihomo's entire source tree. mihomo's network switch falls
through to `default:` (raw TCP+TLS) for unknown names, so those nodes
loaded without any error and then could never talk to their XHTTP
server — silent death, on every node of the subscription.

NeuroRift itself had a second copy of the same bug: its own share-link
importer emitted the `splithttp` spelling for `type=xhttp` links.

### The fix — one translation, every entry point

`internal/profile/transport.go` translates Xray naming into mihomo
naming and flattens list-form `host`/`headers` into the scalars mihomo
expects. It runs at:

- share-link import (`type=xhttp` and `type=splithttp` links),
- Clash YAML import (subscriptions pasted or fetched),
- provider materialization — provider files written before this fix
  heal on the next subscription update,
- the clash-document splice in the engine — full Clash configs with
  groups/rules are rewritten at every config generation,
- a startup heal sweep — provider files from before this fix are
  re-rendered once when the app opens,
- share-link export, which now emits `type=xhttp` (Xray's current name;
  the alias stays accepted on import).

### Verified against the real core

The user's two XHTTP nodes (post-quantum `mlkem768x25519plus`
encryption — already supported by mihomo, only the transport naming was
fatal) and the full 78-node subscription were decoded through the
actual pipeline and fed to the real mihomo-linux-amd64 v1.19.34 binary:
**80/80 nodes loaded via proxy-providers with zero errors** in a live
run, confirmed through the controller API. Regression tests keep the
user's exact config shape (credentials redacted) as a permanent
fixture, plus unit tests for each normalization path and the startup
heal sweep.

## v2.0.0 — the cross-platform era: Linux + macOS parity (#19)

NeuroRift 2.0 leaves Windows-only behind. This release ships first-class
**Linux x64** and **macOS (arm64 + amd64)** builds alongside the Windows
installer — one app, three platforms, the same mihomo core, the same
profiles and subscriptions.

### System proxy with the full lease discipline

Linux gets a gsettings backend (GNOME, Ubuntu, Fedora, Cinnamon, MATE,
Budgie, Pop — every glib-based desktop): HTTP + HTTPS proxies point at
the mixed port, the bypass list maps to ignore-hosts, PAC mode maps to
autoconfig-url. macOS configures every network service through
networksetup (Wi-Fi, Ethernet, ...) with per-service snapshots. Both run
the same lease contract as the v1.18.1 Windows hotfix: enabling snapshots
whatever you had before us (once); disabling restores it verbatim; a
crashed session is recovered at the next boot; a foreign proxy that took
over meanwhile is never touched. KDE Plasma reports a clear
"unsupported backend" instead of half-writing kioslaverc (follow-up).

### No orphaned cores on Linux either

Every child spawn carries PDEATHSIG(SIGKILL): whatever happens to the
GUI — crash, kill -9 — the kernel takes the mihomo core with it, the
Linux counterpart of the Windows job-object guarantee. Before every start
the engine sweeps stale cores via /proc (Linux) or pgrep (macOS),
restricted to OUR directories only — foreign mihomo installs are never
touched.

### Autostart + tray

Autostart rides Wails v3's native manager — XDG desktop file on Linux,
LaunchAgent on macOS. The tray icon and close-to-tray work through
Wails v3 on all three platforms.

### Release pipeline

CI now runs the test matrix on Ubuntu AND macOS legs (with native
per-OS platform vetting). Every tagged release builds four distributions
— Windows installer + portable zip, Linux x64 tar.gz, macOS arm64 and
amd64 zips — published as one release with `checksums-all-platforms.txt`.
The mihomo core (v1.19.34) is bundled per platform. TUN mode on
Linux/macOS needs root and remains a documented follow-up; system-proxy
mode is the default there.

### Also in this release

v1.19.0's one-file backup & restore (.nrbackup) + brand identity, and
v1.20.0's country bypass presets (China / Iran / Russia) are all part of
the 2.0 package.

## v1.20.0 — country bypass presets: China / Iran / Russia (#131)

One click keeps domestic traffic DIRECT (Throne parity) — no more
hand-editing a Clash profile to add `GEOSITE,cn,DIRECT`.

Settings → Routing gains three checkboxes: **Bypass China / Bypass Iran /
Bypass Russia** (en + fa). Each selected country injects its bypass rules
into EVERY generated runtime config — both the nodes-kind (subscriptions)
and the clash-kind (full YAML) shapes:

- `cn` → `GEOSITE,cn,DIRECT` + `GEOIP,CN,DIRECT,no-resolve`
- `ir` → `GEOSITE,category-ir,DIRECT` + `GEOIP,IR,DIRECT,no-resolve`
- `ru` → `GEOSITE,category-ru,DIRECT` + `GEOIP,RU,DIRECT,no-resolve`

Category names are verified against v2fly's domain-list-community
(plain `ir`/`ru` categories do not exist — a wrong name aborts the whole
mihomo config load). The placement follows the issue contract: **immediately
before the terminal MATCH rule, never before user rules** — your own
routing overrides and rule scripts always win over the blanket bypass
(this also fixes the old #96 placement where the blanket CN bypass could
shadow an explicit user override). Clash documents without a MATCH rule
get the block appended at the end.

The settings gain a `routing.bypass` list (allowlist cn/ir/ru, order
preserved and rendered in order, deduped on save); legacy installs with
the flat `bypassCN` flag migrate to `["cn"]` on load. Toggling any of the
three hot-reloads the core config like every other routing change.

## v1.19.0 — one-file backup & restore, NeuroRift brand identity (#132)

Move between machines — or fully restore after a reinstall — with a single
file. NeuroRift also grows its own visual identity.

### One-file portable backup & restore (#132)

**Export** assembles settings, every profile and its materialized content
into one `*.nrbackup` JSON document and writes it atomically (temp file +
rename — a crash mid-export can never leave a half-written file). **Restore**
does a full replace: every current profile is removed, the backup's entries
are re-decoded through the normal import pipeline (so a backup of share
links still gets today's parsing), corrupt entries are skipped with a
count, and settings are hot-applied through the normal settings flow.

The native file dialogs filter for `.nrbackup` (open) and prefill the
export filename (save). The Settings page gains a Backup section — one
Export, one Restore button, with a confirm step (en + fa i18n). A full
round-trip (export → wipe → restore → compare) is covered by
`internal/profile/backup_test.go`.

### NeuroRift brand identity

A designed logo and icon set replace the placeholder art: app icon,
window/tray assets and the README identity section all now ship the
NeuroRift mark.

### Dependencies

go-winio v0.6.2 → v0.6.4 (#133) and vue 3.5.45 → 3.5.46 (#134), merged
from the dependabot branches.

## v1.18.1 — stability hotfix: orphaned cores, proxy lease, mobile-parity DNS (#135)

A single-pass hotfix for the five symptoms in the 2026-11 user report:
unstable app, leftovers after close, broken PC internet, mobile-healthy
configs failing here, subscriptions not updatable while running.

### The core can no longer outlive the app (#135)

The mihomo child ran as a plain process: any hard death of the GUI
(crash, Task-Manager kill, the single-instance zombie takeover)
orphaned it — still holding the mixed/controller ports and the TUN
device, and poisoning the next launch ("sometimes works, sometimes
doesn't"). Every core spawn now runs inside a Windows job object with
`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` (local runner and TUN service
supervisor alike): the kernel guarantees the core dies with us.

`Manager.Start` additionally sweeps orphaned mihomo.exe processes
launched from OUR directories (app data / core / install dirs only —
foreign mihomo installs are never touched) before spawning, so port
conflicts from a previous session's leftovers cannot crash-loop the
new core. The crash-loop guard now marks the engine **failed**
(previously the UI kept showing "running" over a dead core), and
readiness gates on the mixed port actually accepting connections.

### The system proxy is a lease, not a conquest (#135)

Enabling the proxy now snapshots the user's pre-NeuroRift
ProxyServer/ProxyOverride/AutoConfigURL into proxy-snapshot.json.
Disabling restores them verbatim; a session that dies dirty is
recovered at the next boot. proxyguard removes OUR stale
127.0.0.1 entry unconditionally when the engine fails — a foreign
proxy that took over in the meantime is never touched.

### DNS bootstrap with mobile parity (#135)

Proxy-server domains now resolve through the OS resolver first
(`proxy-server-nameserver: system`) — exactly what mobile clients on
the same network do — instead of the plain-UDP 1.1.1.1/8.8.8.8
bootstrap, which censored ISP links block or poison. The OS resolver
is also prepended to the nameserver list, Quad9 joins the bootstrap
resolvers, and DNS IPv6 now defaults off (v2rayNG "UseIPv4" parity;
broken-v6 home links stall AAAA-dependent connections).

### Subscriptions update while the engine runs (#135)

Fetches use a direct ↔ via-mixed-port fallback chain (whichever order
updateViaProxy picks, the other path is the retry), and all atomic
writes (runtime config, providers, clash profiles) go through the new
internal/fsutil package, which retries renames against Windows
sharing violations and falls back to an in-place write instead of
failing the update.

### Faster, honest stops

Windows `Runner.Stop()` no longer burns 3 seconds on a SIGTERM that Go
cannot deliver to a Windows process before terminating the core — app
quit, core restart and core updates are now immediate.

## v1.18.0 — true mobile compact design: the no-shrink law (#128)

Owner feedback on the v1.17.0 compact shell: it was a **scaled-down
desktop**, not a mobile design — fonts, buttons and rows shrank together
as the window narrowed. Two root causes were fixed.

### Window floors were never enforced (#128)

Wails v3.1.0 does not enforce `MinWidth`/`MinHeight` for **frameless**
windows on Windows, so the compact widget could be dragged into the
~260px cram zone (the owner's screenshots). `windowgeometry.go` now
installs `enforceMinSize` — a debounced, layout-aware clamp on every
resize: **compact 340×520, desktop 880×560**. Restored geometry is
clamped per layout (compact defaults to a 420×700 phone-like widget),
and switching to the desktop shell on a small window grows it to
960×640 so the 224px rail never strands in the cram zone.

### Compact mode reorganizes instead of shrinking (#128)

The owner's rule is now law in the stylesheet: **sizing never changes in
the compact shell — only the arrangement does.** All rules are scoped to
`[data-layout="compact"]`; the desktop cockpit is untouched.

- **Floors at any compact width**: 40px inputs, 42px buttons, 40px icon
  buttons, 38px segmented buttons, 22px switches, 62px bottom tab bar
  with an active accent pill.
- **Below 620px** the layout stacks: the hero connect card reorders to
  status → ↓/↑ rates row → full-width Rule/Global/Direct segmented
  control → full-width Test All; node chips become full-width **52px
  rows** (name ellipsized, type + latency pill right); tables (Test
  center, Connections, failover history) become **stacked
  label-above-value cards**; the search box takes the full row; panel
  headers wrap instead of clipping; the titlebar page label hides below
  470px (it duplicates the active tab).
- **621–880px**: 2-column chip grid; tables return to real tables.

Nothing was removed — every control survives, re-homed. Card labels
reuse the existing en/fa i18n keys. Verified with vue-tsc + production
build, the Windows cross-build, the full internal test suite, and a
headless render of the compact shell at 380px and 800px.

Also this cycle: research refinement on rule-providers (#115) with the
confirmed mihomo v1.19.x provider surface (behaviors domain/ipcidr/
classical; formats yaml/text/mrs; http/file/inline types); mihomo stays
at v1.19.34 and Wails stable stays at v3.1.0 (both verified current).


## v1.17.0 — Stitch Adaptive Cockpit redesign, country routing, live traffic fix

Three owner directives from the 2026-11-25 chat, shipped together.

### Traffic up/down widget works again (#121 — user-reported bug)

mihomo streams `/traffic` as `{"up":N,"down":M}`; the old decoder read
`{"in":…,"out":…}` and `json.Unmarshal` silently dropped the unknown
fields — every tick decoded to zero and the titlebar widget showed
**0 B/s forever while traffic flowed**. Reproduced live against the real
core (12 ticks, maxDown=0, with 6 MB pushed through the mixed port); after
the fix the same probe sees **6.29 MB/s**. New tests pin the real payload
schema (unit) and nonzero ticks end-to-end (integration). The titlebar
status pill was also stuck at "unknown" (plain const evaluated before the
status arrived) — now a computed.

### Country routing (#122 — owner-directed)

Settings → Routing gains a **Country routing** picker over the GeoIP
database: all **250 ISO 3166-1 alpha-2 countries** (249 official +
XK/Kosovo) + the LAN pseudo-entry, with CLDR English/Persian names and
flag emoji. Pick the route target (DIRECT / REJECT / any group or node),
then tap countries — e.g. **Iran → DIRECT** while everything else rides
the selected proxy. Assignments are geoip routing overrides, reusing the
proven #50/#104 pipeline (validation, ordering, hot-reload); proven
end-to-end on the real core (`GEOIP,IR,DIRECT` in `/rules`). New
`GeoService.Countries` binding; CONTRACT updated.

### Stitch Adaptive Cockpit redesign (#123 — owner-directed, the exported design)

The owner's exported Stitch design (`NEURORIFT_DESIGN_TEMPLATE_FULL.md`)
is now the app's design system — replacing the previous dark-only cockpit:

- **Two layouts**: **Compact** (default; widget window, 48px bar with
  theme toggle, bottom 5-tab bar — Home / Profiles / Tests / Traffic /
  Settings) and **Desktop** (cockpit: live traffic pill, system-proxy
  switch pill, 224px rail with active-profile card). Connections + Logs
  merge under a **Traffic** tab in compact mode; every view stays
  reachable in both layouts.
- **Two themes**: the design's exact light + dark token sets; "system"
  follows the OS. 39 hardcoded colors converted to token-derived
  `color-mix()` so both themes stay coherent everywhere.
- **Design typography**: Alatsi (display) + Instrument Sans (UI) +
  Spline Sans Mono (metrics) — bundled as local woff2, offline-safe.
- **Dashboard hero card** (both layouts): power button, active node with
  latency-tier chip, live ↓/↑ rates, routing-mode segment, Test all.
- **Settings → Appearance & layout**: Window layout (Compact (default) /
  Desktop) + Theme (Light/Dark/System), persisted as `settings.ui`
  (sanitized backend-side; CONTRACT updated).
- **No feature removed**: every view, control and setting survives; the
  redesign is additive (Traffic tab, proxy switch, hero card, theme).

## v1.16.0 — scriptable rules (قواعد اسکریپتی)

Issue #17 (owner-requested): tiny user JavaScript snippets compile into
mihomo rule lines — the expressiveness layer on top of static routing
overrides.

### Rule scripts (#17)

- **Settings → Rule scripts**: each script is a name + a JavaScript body
  that returns a rule string, an array of rule strings, or nothing. Rules
  render **below the routing overrides and above the catch-all MATCH** on
  every config generation, in both config shapes (app-generated "nodes"
  configs and user clash documents), joining speed testing, url-test
  switching and traffic display like any other rule.
- **Engine: goja** — the issue asked for one choice, justified: every
  competing client embeds JavaScript for this feature (Clash Verge Rev,
  Surge, Loon, Quantumult X), so the community script corpus is JS;
  expr-lang's ~3 MB size win is noise on a desktop binary.
- **Sandbox, acceptance-tested**: no I/O bindings exist (require/fetch/
  process/fs/timers/console are all undefined — probe + globalThis
  baseline-diff tests), 2 s run budget via goja's interrupt pattern
  (infinite loops and runaway recursion interrupted, tested), call-stack
  cap, output caps (≤256 rules/script, ≤1 KiB per rule), and **determinism
  enforced by a double run** — Math.random/Date-dependent output is
  rejected because config reloads must never silently reorder traffic.
- **Helper surface emits verified mihomo syntax** (rule types checked
  against the v1.19.34 wiki): `domainSuffix("x.com","PROXY")`, inner-form
  helpers nesting into `and()/or()/not()` →
  `AND,((NETWORK,udp),(DST-PORT,53)),DIRECT`, nested policy-less logic
  groups, `match(policy)`, `rule(inner, policy)`. `ipCidr()` auto-switches
  to IP-CIDR6 for IPv6 literals.
- **Validate before apply**: Save compiles first — a script that does not
  compile or emits invalid rules is rejected with a line-precise error and
  nothing is stored; the editor's Validate button shows the emitted rules
  or the error live (EN/FA). Generation time re-bounds each compile
  (1.5 s skip guard) and drops stale policy targets exactly like routing
  overrides — one broken script can never take the engine down.
- **Documented non-goals (verified)**: mihomo has NO time-based rule type
  (time-window routing is filed as research); SUB-RULE sections add
  organization only — inline logic rules carry the same power.

## v1.15.0 — proxy chains (前置/落地代理)

v2rayN's front/landing proxy parity (#107): any node can be dialed THROUGH
another node — the classic anti-censorship setup (domestic relay as front,
blocked endpoint as landing).

### Route via… (#107)

- **Right-click any node chip → "Route via…"** picks the front node from a
  searchable candidate list (share moved into the same context menu). The
  chain materializes at config generation as a static `proxies:` entry named
  `<landing> via <front>` carrying mihomo's `dialer-proxy`; the derived
  entry joins **Node Select** and **NR Auto** (url-test auto-switching
  included) and is tagged with a chain badge in the Proxies view.
- **Architecture note (verified against mihomo v1.19.34 source):**
  `dialer-proxy` resolves ONLY against static `proxies:` entries and groups
  (`config/utils.go validateDialerProxies` refuses the whole config
  otherwise; `component/proxydialer/byname.go` looks up `tunnel.Proxies()`,
  which never contains provider nodes). Subscription nodes used as fronts
  therefore get a static **`via: <front>`** backing copy, deduped across
  chains sharing the same front.
- Chains are **re-derived from live node maps on every generation** —
  subscription updates flow into chains automatically. Stale endpoints
  (node left the subscription, profile switched) are skipped the same way
  stale routing overrides are (#50); a chain whose derived name would
  collide with a real node is refused (mihomo rejects duplicate names).
- **Settings → Proxy chains** lists every chain (landing → front) with
  removal; backend `AddProxyChain`/`RemoveProxyChain` do read-modify-write
  under the settings lock and hot-reapply (CONTRACT updated). i18n EN/FA.
- **Proven end-to-end on the real core**: the integration suite now runs a
  two-hop chain (HTTP front → HTTP landing → upstream) — latency round trip
  passes AND the traversal is proven by shutting the front down (the chain
  must die with it; if the core ignored dialer-proxy it would keep
  succeeding). Clash-kind profiles gain the chain entries without their
  user groups being touched.

## v1.14.0 — awesome-tools client parity

Research: every Windows client listed on v2ray.com's awesome-tools page
(v2rayN wiki, Qv2ray, Mellow, V2RayW) was compared against NeuroRift; the
five features they have and we lacked are shipped in this release, all
implemented against the mihomo v1.19.34 schema and official docs.

### Share links + QR codes (#102)

- **Export (share out)**: `internal/profile/uriexport.go` is the exact
  inverse of `uriparse.go` — any stored node serializes back to its
  standard share-link format (vmess base64-JSON, vless incl. REALITY +
  post-quantum encryption, trojan, ss SIP002 incl. obfs/v2ray-plugin,
  ssr, hysteria2 incl. port hopping, tuic v4/v5, anytls, socks5, http).
  WireGuard nodes export as a standard wg-quick `.conf`. Right-click any
  node chip on the Dashboard → Share modal with the link, a QR PNG and a
  copy button; wireguard gets a `.conf` download instead.
- **Import (QR in)**: "Scan QR" captures the whole virtual screen on
  Windows (hand-rolled GDI syscall capture — no cgo) and imports the
  decoded payload; the import-file dialog also accepts PNG/JPEG QR
  images through the same pipeline. QR encode/decode are pure-Go
  (skip2/go-qrcode + makiuchi-d/gozxing).
- Round-trip unit tests per scheme (parse→export→parse idempotent)
  surfaced and fixed two real parser gaps: v2rayN vmess `net=tcp &
  type=http` (HTTP obfs) links now map to mihomo's `http` network, and
  the ss `v2ray-plugin` bare `;tls` token now enables TLS.

### Backup & restore (#103)

`internal/backup`: one-click export of the full app state (settings —
including the PAC script and routing overrides — plus the profile
registry and materialized provider/clash files) as a marker-guarded zip
via the native save dialog. Restore validates the marker, refuses
foreign zips and path-traversal entries, keeps a **safety zip of the
pre-restore state**, swaps the files with the engine stopped, then
relaunches the app (delayed starter respects the single-instance lock).
Settings → Maintenance.

### IP-CIDR + GEOIP routing overrides (#104)

The routing-override editor (v2rayN custom routing / Mellow IP-rule
parity) gains `ip-cidr` (validated CIDR; IPv6 emits `IP-CIDR6`) and
`geoip` (ISO country code / LAN / PRIVATE) match types. Domain-type
overrides emit before IP-type (no needless DNS resolution), both config
shapes (nodes + clash) included. Backend validation drops rows that
would break the core config.

### UWP loopback exemption (#105)

v2rayN's 解除Win10 UWP回环限制: Windows blocks UWP/AppContainer apps
(Microsoft Store, …) from reaching the 127.0.0.1 system proxy.
Settings → Maintenance → "Allow UWP apps to use the proxy" enumerates
every AppContainer SID from the `AppContainer\Mappings` registry key and
runs `CheckNetIsolation.exe LoopbackExempt -a -p=<SID>` for each, via a
one-shot elevated child (`neurorift.exe uwp-exempt`, the same pre-GUI
dispatch + one-UAC-prompt pattern as the TUN service install); the
result is persisted as `uwp-exempt-last.json` in the data root.

### Geo database manager (#106)

`settings.geo.mirror` presets (jsdelivr testingcf / fastly, gh-proxy,
direct raw — verified against the MetaCubeX/meta-rules-dat mirror list)
now drive the emitted `geox-url`; **clash-kind profiles get the mirrored
geox-url + geo-auto-update too** (they previously rode mihomo's
GitHub-only defaults, unreachable from censored networks). Settings →
Geo databases: mirror picker + "Update geo data now" (deletes the local
geodata files and restarts the core — mihomo re-downloads from the
selected mirror at boot).

## v1.13.0 — v2rayNG settings parity, subscription custom headers

### v2rayNG settings parity (#96 — owner directive 2026-11-24)

Every core/connection setting v2rayNG exposes and NeuroRift lacked is now
implemented against the mihomo core (all schemas verified against mihomo
v1.19.34 source, not just the wiki):

- **Connection defaults** (`nodes`): force **UDP**, **IP-version strategy**
  (dual/ipv4/ipv6/ipv4-prefer/ipv6-prefer), **skip-cert-verify** (allow
  insecure) and the **uTLS fingerprint** (chrome/firefox/safari/ios/android/
  edge/360/qq/random) onto every node of app-managed subscription providers.
- **Multiplexing (sing-mux)** with protocol (smux/yamux/h2mux), max
  connections and padding — guarded by a `select()` expression so UDP-only
  outbounds (WireGuard, Hysteria2, TUIC, ...) are never wrapped.
- **mKCP defaults** for vmess kcp-transport nodes (mtu/tti/capacities/
  congestion/seed), applied with a deep-merge expression so nodes shipping
  their own `mkcp-opts` keep them.
- **DNS mode** (`fake-ip` | `redir-host`) and the **AAAA toggle** join the
  existing DNS override section.
- **Traffic sniffing** (mihomo sniffer block: TLS/HTTP/QUIC + override-
  destination) — makes domain rules work under TUN when apps connect by IP.
- **Bypass mainland China** routing preset (GEOSITE,cn + GEOIP,CN direct,
  placed after the LAN block and before user overrides).

ARCHITECTURE: every per-node default rides the app-generated provider
`override` block — typed fields plus `override-expr` (the yq-subset
expression engine present in the bundled core). Config-side, settings-driven,
hot on regeneration: no provider rewrites, no re-materialization; clash-kind
documents keep user proxies verbatim. Toggles only force when ON — factory
settings produce byte-identical configs to previous versions. Integration
suite proves the real core accepts the override-expr config and traffic still
flows with fingerprints forced. Documented non-goals: TLS fragment (Xray-core
only) and per-app split tunneling (Android-only; Windows has TUN +
process-name rules).

### Subscription custom request headers (#75)

Every subscription can now carry **extra fetch headers** (`Authorization`,
`Cookie`, a specific `Accept`, ...), applied verbatim after the defaults —
so they win over the built-in User-Agent/Accept. Set them in the add-
subscription form (one `Name: value` per line) or edit/clear them later on
the profile card, next to the User-Agent field. Keys/values are trimmed,
invalid names are skipped at request time, and the map is capped (16
entries / 4 KiB) so one malformed line can never break a fetch.
`AddFromURL(url, name, userAgent, headers)` and `SetHeaders(id, headers)`
persist them; CONTRACT updated.
