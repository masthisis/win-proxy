# Android app design

- Date: 2026-12-22
- Status: draft, waiting for the owner's approval. No app code exists.
- Size: a project (new repository, several milestones)

Labels used below: **[Owner]** the owner decided it. **[Proposal]** our call, open to
correction. **[API]** a choice made by the API session.

## 1. Intent

The owner sells VPN subscriptions. Customers buy through `vpn_sale_bot`, and staff deliver
v2ray configs by hand. Customers need an Android app where they sign in with an account the
owner provides, see what they bought, and connect. [Owner]

It must be as simple and stable as possible for the end user, leave out desktop features
Android does not need, and install with as little friction as possible without depending on
Google Play. [Owner]

### Goals

1. A new customer gets from sign-in to connected without seeing a config, link or setting.
2. Purchased services appear by themselves. Renewals and replaced configs arrive by themselves.
3. The app still connects when the account API is blocked or down. [Owner]
4. It installs as a normal signed APK from the owner's site.

### Non-goals for version 1

- Google Play release, iOS, Android TV
- In-app payment (matches the existing rule in `vpn_sale_bot`)
- Adding configs by hand, editing servers, custom routing, logs, speed tests
- Live usage reported by the API. It has no source for this data.

### Anti-goals

- A settings-heavy app like v2rayNG with a login screen in front of it
- Losing a working config because a refresh failed
- Claims the app cannot keep, such as "expiry cannot be bypassed"

## 2. Approaches considered

| | Approach | Trade-off |
|---|---|---|
| A | New native app on mihomo, the Windows engine | Reuses desktop import code; we would build the VPN layer ourselves. Recommended at first. |
| B | New native app on the Xray library | Ready-made engine; all app code is new |
| **C** | **Modified v2rayNG** | **Chosen by the owner.** Proven VPN layer and the closest match for v2ray configs. GPL-3.0: source must be offered to everyone who receives the app. |

Consequence of C: the Android and Windows apps accept different formats (section 6).

## 3. Repository and licence

- A separate GPL-3.0 repository, never inside this MIT one. [Proposal]
- Based on v2rayNG tag `2.4.7` (commit `c149b06`) with its submodules, keeping upstream
  history so later upstream fixes can be merged.
- Every released APK has a matching public source tag. Copyright and licence notices stay, and
  the About screen says the app is based on v2rayNG and links to the source.
- No secrets in the source or the APK. The signing key never enters the repository.
- Creating the GitHub repository needs the owner's go-ahead at that point.

## 4. What changes in v2rayNG

**Rule:** new code goes in its own package. `core/`, `service/`, `handler/` and `fmt/` change
only at listed hooks, so upstream engine updates stay easy to merge. [Proposal]

**Identity**
- New `applicationId`, app name and icon. The app ID and signing key are permanent after the
  first public release.
- The code namespace stays `com.v2ray.ang`. The native tunnel library is compiled against
  `com/v2ray/ang/service`, so renaming it would break the tunnel.
- One build flavor. The F-Droid flavor is dropped.

**Removed**
- Old phone and TV screens, server editors, routing, logs, asset and per-app screens
- Promotion page link and the update checker pointing at 2dust's GitHub
- Config sharing and export, WebDAV backup, QR scanner
- Import links from other apps (`v2rayng://`, share target), Tasker entry points, launcher
  shortcuts. The only link the app opens is its own sign-in link.
- Root mode, proxy-only mode, LAN sharing
- Permissions: camera, `QUERY_ALL_PACKAGES`, local network access

**Kept**
- VPN service, Xray engine, network-change handling, always-on VPN support
- Quick Settings tile. The widget and start-on-boot are removed in version 1. [Proposal]
- Persian and English only, with right-to-left layout. Persian is the default. [Proposal]

**Hooks into upstream code**
1. `CoreServiceManager.launchCore`: access gate (section 8)
2. `AngConfigManager`: one new function that parses several texts and replaces a group's
   servers in one save
3. `SettingsManager`: our default DNS and routing (section 7)
4. `AndroidManifest.xml` and `build.gradle.kts`

## 5. Screens

```
 SIGN IN                 HOME                      SERVERS
+------------------+   +--------------------+   +--------------------+
|      [logo]      |   | Service: 3-month v |   | < Servers          |
|                  |   |                    |   |                    |
| Customer number  |   |      ( ( O ) )     |   | (*) Automatic      |
| Password         |   |      Connected     |   |     best server    |
| Paste link       |   |      00:12:41      |   | ( ) Germany 1  82  |
| [    Sign in   ] |   |                    |   | ( ) Finland 2 110  |
|                  |   | Server: Automatic >|   | ( ) Turkey 1   --  |
| Need help?       |   | 24 days left       |   |                    |
+------------------+   | Support   Account  |   | [ Test servers ]   |
                       +--------------------+   +--------------------+
```

- **Sign in:** username and password, plus a one-time sign-in link sent by the Telegram bot.
  [Owner] The username is the customer number and the server generates the password. [API]
  A link can be tapped or pasted. Tapping needs the final app ID and signing certificate set
  up in the API, so the paste field is required in version 1. If someone is already signed in, the app asks before
  switching accounts, and it shows the account name after sign-in.
- **Home:** service picker only when the customer has more than one active service. States:
  disconnected, connecting, connected, no internet, expired, no service. Each has one plain
  message and one action.
- **Servers:** Automatic, then the list with ping. No addresses or protocol names.
- **Account:** name, services with expiry and purchased GB, this device and others with
  "remove", language, support, privacy text, About, sign out.
- **Usage:** shown only when the subscription server sends a `Subscription-Userinfo` header.
  Otherwise the app shows the purchased GB and never a made-up meter.
- **First connect:** a short in-app explanation before Android's VPN permission dialog.

## 6. Account API and configs

The API belongs to the "Subscription APIs for VPN apps" session. This work never edits
`vpn_sale_bot`. The contract is that project's `docs/api.md`, merged into its local `main`
(`a1492aa`) but not pushed or deployed. Re-read it before milestone 3.

Every request sends `X-App-Version` (display text) and `X-App-Version-Code` (integer).
Credentials and link tokens go in the request body only, never in a URL.

The app branches on error codes, never on message text. It ignores unknown fields.

| Response | App behaviour |
|---|---|
| Network failure or 5xx | Keep everything, use the saved config |
| `unauthenticated` | Stop the VPN, delete configs, show sign-in |
| `customer_blocked` | Stop the VPN, delete configs, show support |
| `service_expired`, `service_cancelled` | Stop that service, delete its config |
| `device_limit_reached` | Show devices, offer to remove one |
| `upgrade_required` | Offer the update |

Version 1 uses sign-in, sign-out, devices, services, activation, config and app info. Service
requests, trials, orders and wallet also exist in the API but stay in the bot for now. [Proposal]

**Reaching the API**
- v2rayNG excludes itself from its own VPN, so its API calls go out directly even while
  connected. The client therefore tries the running tunnel's local proxy first, then direct,
  and does this for each known host.
- Hosts come from `GET /app` (`api_hosts`), plus at least one fallback built into the APK.
  The host names are not known yet.
- HTTPS only for the API, trusting system certificates only.

**Sync:** on app open, after sign-in, on pull-to-refresh, and about every 12 hours in the
background. [Proposal]

1. Fetch services. Activate the chosen service when it is first used. The call is idempotent.
2. If `revision` changed, fetch the config.
3. Fetch each `subscription` item from the phone. Keep the last good text for every item.
4. Parse all last good texts for the service and replace its server group in one save.
5. If a fetch fails, or nothing usable is parsed, keep the existing servers.

Each service is one local server group with no URL, so v2rayNG's own subscription updater
skips it.

| Imports | Does not import |
|---|---|
| vmess, vless, ss, trojan, socks/4/5, hysteria2/hy2, wireguard, masque links | tuic, anytls, ssr, http proxy links |
| Raw Xray JSON (needs `inbounds`, `outbounds` and `routing`; or a single outbound) | Clash YAML, sing-box JSON |
| WireGuard `.conf`, base64 link lists | OpenVPN `.ovpn` |
| `https://` subscriptions | plain `http://` subscriptions |

An item that cannot be read shows "This service needs support" with a contact button. It never
fails silently.

**Device limit reached:** the customer is still signed in, sees their devices, and can remove one.

## 7. Connection defaults

- VPN mode only.
- **Automatic** is an Xray policy group using lowest ping. It is offered when a service has at
  least two ordinary servers. Raw JSON configs cannot join a group, so they are listed
  individually. A service with one server simply uses it.
- v2rayNG ships Chinese defaults: its "WHITE" routing preset and direct DNS `223.5.5.5`. Both
  are replaced. [Proposal]
- Routing uses the built-in Iran preset: Iranian sites and local network go direct, everything
  else goes through the VPN. **This assumes customers are mainly in Iran.** The needed
  `category-ir` site list is present in the pinned engine library. The `ir` IP list is checked
  in milestone 0. Direct DNS is chosen by testing in milestone 0.

## 8. Access, storage and security

- The access gate sits in the VPN process, in `launchCore`. The app button, tile and always-on
  VPN all pass through it, so none can skip it.
- The gate refuses to start when signed out, or when the selected service is expired or
  cancelled as last known. If expiry passes while connected, the VPN stops and a notification
  says why.
- **Offline use:** connect from the saved config until its known expiry, so a cancellation
  takes effect at the next successful sync. [Owner]
- Sign-out stops the VPN, removes configs and token from the phone, and asks the API to free
  the slot. If the API is unreachable, local sign-out still completes.
- The token is encrypted with the Android Keystore. Configs stay in app-private storage, which
  is not separately encrypted. Android backup is off, so token and device ID are not copied to
  another phone.
- Tokens, sign-in links, configs and subscription URLs are never logged. Upstream logs the
  subscription URL and generated config, so release builds disable those lines.
- **Limit to be honest about:** a technical customer can extract their config or build a copy
  without the gate. Real cut-off and device limits must be enforced on the VPN servers.

## 9. Installing and updating

Main route: a signed APK on the owner's HTTPS site. [Proposal, shown to the owner]

- One APK for 64-bit and 32-bit ARM phones, so customers never choose a file. Emulator builds
  are separate. Upstream's build has to be adjusted for this combination.
- `minSdk` 24 (Android 7) and `targetSdk` 37, as upstream.
- One permanent signing key, backed up in two places by the owner. If it is lost, existing
  installs can never be updated.
- Updates: the app compares the integer `latest.version_code` from `GET /app` and opens the download
  page in the browser. It does not request permission to install packages. The page shows the
  SHA-256.
- The app requests none of the four permission types Google lists for automatic blocking of
  sideloaded apps (SMS receive, SMS read, notification listener, accessibility).

**Google developer verification**
- Google plans to extend verification to all apps on certified devices worldwide in 2027.
- A full account costs $25 once and needs identity verification. The free account allows 50
  devices and no commercial use, so it does not fit.
- Unregistered apps will need a one-time phone setup with a 24-hour wait.
- Developers in sanctioned countries cannot verify. Checks do not run on phones physically in
  comprehensively sanctioned countries. Google's page does not name the countries.
- Owner action: check eligibility, then register the app ID and signing key before launch.

**Google Play:** not in version 1. VPN apps need an organization account with a D-U-N-S number.

No route guarantees zero prompts. Customers must allow installs from their browser once, and
Play Protect may offer to scan an app it has not seen before.

## 10. Milestones

0. **Proof on a real phone.** Build unmodified v2rayNG 2.4.7 and connect using several real
   delivered configs, on mobile data and Wi-Fi. Check Iran routing, DNS and Automatic. If the
   real configs do not work reliably, stop and return to the approach choice.
1. **Rebrand and cut.** New identity, removals, defaults. Existing upstream tests for kept code
   still pass.
2. **New screens** with a fake API, in Persian and English.
3. **Account and sync** against the real API, once it is deployed.
4. **Release:** signing, source publication, download page text, installation on several phones.

Needed from the owner for milestone 0: an Android phone with USB debugging, and a few real
configs of each kind sold. This machine has Java 21, but `adb` was not found and no Android SDK
or NDK was found in the usual locations.

## 11. Testing

- Unit tests: sync (failed, empty and partial refresh keep servers), access gate, host and proxy
  fallback, error-code mapping, version comparison.
- Fake-API tests for every error code in the contract.
- On a phone: start from button, tile and always-on; switch Wi-Fi and mobile data; reboot; low
  memory; expiry while connected; sign-out while connected; API blocked; an 8-hour connection.
- Install and update over a previous version on at least one older and one current Android
  version, and on a Samsung and a Xiaomi phone if available.

## 12. Left to the builder

Screen styling within the sketches, class structure, retry timing, exact message wording, and
background sync scheduling.

## 13. Open items

| Item | Who answers | Blocks |
|---|---|---|
| Public app name, then app ID (permanent) | Owner | Milestone 1 |
| Sign-in link scheme (API default is `neurorift`; follows the app name) | Follows the name | Milestone 3 |
| API deployment and host names, including a fallback | Owner | Milestone 3 |
| Developer verification eligibility | Owner | Milestone 4 |

## Sources

- https://developer.android.com/developer-verification
- https://developer.android.com/developer-verification/guides/faq
- https://developer.android.com/developer-verification/guides/limited-distribution
- https://support.google.com/googleplay/android-developer/answer/13634885
- https://developers.google.com/android/play-protect/warning-dev-guidance
- v2rayNG 2.4.7 and AndroidLibXrayLite v26.12.11 source and release files
