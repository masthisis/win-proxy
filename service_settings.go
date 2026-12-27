package main

// service_settings.go + service_test.go + service_sys.go helpers.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/neurorift/neurorift/internal/appmeta"
	"github.com/neurorift/neurorift/internal/failover"
	"github.com/neurorift/neurorift/internal/nettest"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/nrservice"
	"github.com/neurorift/neurorift/internal/platform"
	"github.com/neurorift/neurorift/internal/proxyguard"
	"github.com/neurorift/neurorift/internal/rulescript"
	"github.com/neurorift/neurorift/internal/settings"
)

var (
	errEngineDown     = errors.New("engine is not running")
	errClipboardEmpty = errors.New("clipboard is empty")
)

// SettingsService exposes the settings document.
type SettingsService struct{ c *Container }

// Get returns the current settings.
func (s *SettingsService) Get() settings.Settings { return s.c.Settings.Get() }

// Save validates, persists and applies new settings.
func (s *SettingsService) Save(next settings.Settings) (settings.Settings, error) {
	prev, saved, err := s.c.Settings.Update(func(cur *settings.Settings) { *cur = next })
	if err != nil {
		return prev, err
	}
	s.c.Engine.ReapplyForSettings(context.Background(), prev, saved)
	// PAC mode (#15): the served script / listener port may have changed
	// with this save — re-apply so the running listener stays coherent.
	if saved.ProxyMode == "pac" {
		if err := s.c.applyProxyMode("pac"); err != nil {
			s.c.Log.Warn("pac re-apply after settings save failed", "err", err)
		}
	}
	// Bypass list edits (#218) must reach ProxyOverride immediately — the
	// registry write only happens on enable/re-apply, so a save while the
	// system proxy is on would otherwise leave the old list active until
	// the next guard tick. Re-applied only under a lease we own.
	if !slices.Equal(prev.BypassDomains, saved.BypassDomains) {
		s.reapplyBypass(saved)
	}
	return saved, nil
}

// reapplyBypass (#218) rewrites the OS bypass list with the saved entries
// when our system proxy is currently enabled. Ownership is checked via the
// server string: a foreign proxy the user pointed at themselves is never
// touched. Best effort — a failure is logged, the next guard re-apply will
// carry the new list anyway.
func (s *SettingsService) reapplyBypass(sv settings.Settings) {
	cur, err := platform.GetSystemProxy()
	if err != nil || !cur.Enabled || cur.Server != proxyServer(sv) {
		return
	}
	if err := platform.SetSystemProxy(true, proxyServer(sv), strings.Join(sv.BypassDomains, ";")); err != nil {
		s.c.Log.Warn("bypass re-apply after save failed", "err", err)
		return
	}
	s.c.ProxyGuard.SetExpected(true)
}

// DefaultBypassDomains (#218) returns the factory bypass list for the
// Settings restore-defaults action — one source of truth with Default().
func (s *SettingsService) DefaultBypassDomains() []string {
	return settings.DefaultBypassDomains()
}

// AddProxyChain creates or replaces the chain for a landing node (#107):
// the node dials through the front (mihomo dialer-proxy). Read-modify-write
// under the settings lock, then a settings-scoped engine reapply — the
// derived static proxies appear on the next config regeneration.
func (s *SettingsService) AddProxyChain(node, via string) ([]settings.ProxyChain, error) {
	node, via = strings.TrimSpace(node), strings.TrimSpace(via)
	if node == "" || via == "" {
		return nil, errors.New("chain needs both a landing and a front node")
	}
	if node == via {
		return nil, errors.New("a node cannot be chained through itself")
	}
	return s.editChains(func(cur []settings.ProxyChain) []settings.ProxyChain {
		chain := settings.ProxyChain{ID: settings.ChainID(node, via), Node: node, Via: via}
		next := slices.Clone(cur)
		if i := slices.IndexFunc(next, func(c settings.ProxyChain) bool { return c.Node == node }); i >= 0 {
			next[i] = chain
			return next
		}
		return append(next, chain)
	})
}

// RemoveProxyChain deletes the chain with the given id (#107).
func (s *SettingsService) RemoveProxyChain(id string) ([]settings.ProxyChain, error) {
	return s.editChains(func(cur []settings.ProxyChain) []settings.ProxyChain {
		return slices.DeleteFunc(slices.Clone(cur), func(c settings.ProxyChain) bool { return c.ID == id })
	})
}

// editChains runs a chain edit through the normal settings pipeline
// (validate → save → engine reapply) and returns the stored list.
func (s *SettingsService) editChains(edit func([]settings.ProxyChain) []settings.ProxyChain) ([]settings.ProxyChain, error) {
	prev, saved, err := s.c.Settings.Update(func(cur *settings.Settings) { cur.ProxyChains = edit(cur.ProxyChains) })
	if err == nil {
		s.c.Engine.ReapplyForSettings(context.Background(), prev, saved)
	}
	return saved.ProxyChains, err
}

// --- Rule scripts (#17) -----------------------------------------------------

// SaveRuleScript creates or updates one rule script (#17). The source is
// COMPILED before anything is stored: a script that does not compile (or
// emits invalid rules) is rejected with the precise error and nothing
// changes. On success the compile output is stored as the script's preview
// and the engine re-applies (scripts render below the routing overrides).
func (s *SettingsService) SaveRuleScript(sc settings.RuleScript) ([]settings.RuleScript, error) {
	sc.Name = strings.TrimSpace(sc.Name)
	if sc.Name == "" {
		return nil, errors.New("script name is required")
	}
	if len(sc.Name) > 64 {
		return nil, errors.New("script name too long (max 64)")
	}
	sc.Source = strings.TrimSpace(sc.Source)
	if sc.Source == "" {
		return nil, errors.New("script source is empty")
	}
	rules, err := rulescript.Compile(sc.Source)
	if err != nil {
		return nil, fmt.Errorf("script does not compile: %w", err)
	}
	sc.Preview = rules

	return s.editRuleScripts(func(cur []settings.RuleScript) []settings.RuleScript {
		scripts := make([]settings.RuleScript, 0, len(cur)+1)
		replaced := false
		for _, existing := range cur {
			if sc.ID != "" && existing.ID == sc.ID {
				scripts = append(scripts, sc) // update in place
				replaced = true
				continue
			}
			if existing.Name == sc.Name && !replaced {
				sc.ID = existing.ID // rename keeps the id slot
				scripts = append(scripts, sc)
				replaced = true
				continue
			}
			scripts = append(scripts, existing)
		}
		if !replaced {
			if sc.ID == "" {
				sc.ID = settings.RuleScriptID(sc.Name)
			}
			scripts = append(scripts, sc)
		}
		return scripts
	})
}

// DeleteRuleScript removes the script with the given id (#17).
func (s *SettingsService) DeleteRuleScript(id string) ([]settings.RuleScript, error) {
	return s.editRuleScripts(func(cur []settings.RuleScript) []settings.RuleScript {
		return slices.DeleteFunc(slices.Clone(cur), func(sc settings.RuleScript) bool { return sc.ID == id })
	})
}

// PreviewRuleScript compiles a source WITHOUT saving — the editor's
// "validate" button. Returns the emitted rule lines or the precise error.
func (s *SettingsService) PreviewRuleScript(source string) ([]string, error) {
	return rulescript.Compile(strings.TrimSpace(source))
}

// editRuleScripts runs a script edit through the normal settings pipeline
// (sanitize → save → engine reapply) and returns the stored list.
func (s *SettingsService) editRuleScripts(edit func([]settings.RuleScript) []settings.RuleScript) ([]settings.RuleScript, error) {
	prev, saved, err := s.c.Settings.Update(func(cur *settings.Settings) { cur.RuleScripts = edit(cur.RuleScripts) })
	if err == nil {
		s.c.Engine.ReapplyForSettings(context.Background(), prev, saved)
	}
	return saved.RuleScripts, err
}

// TestService runs latency and speed tests.
type TestService struct{ c *Container }

// SpeedTest measures one node (download + upload).
func (s *TestService) SpeedTest(node string) (*nettest.SpeedResult, error) {
	res, err := s.c.NetTest.SpeedTest(context.Background(), node)
	if err != nil {
		return nil, err
	}
	s.c.History.Append(*res)
	return res, nil
}

// SpeedTestQueue tests several nodes sequentially.
func (s *TestService) SpeedTestQueue(nodes []string) error {
	for _, n := range nodes {
		res, err := s.c.NetTest.SpeedTest(context.Background(), n)
		if err != nil {
			return err
		}
		s.c.History.Append(*res)
	}
	return nil
}

// SpeedHistory returns the latest speed result per node.
func (s *TestService) SpeedHistory() map[string]nettest.SpeedResult {
	return s.c.History.Recent()
}

// LatencyHistory returns recent per-node latency samples for sparklines (#12).
func (s *TestService) LatencyHistory() map[string][]int {
	return s.c.NetTest.LatencyHistory()
}

// FailoverStatus returns the watchdog state.
func (s *TestService) FailoverStatus() failover.Status { return s.c.Watchdog.Status() }

// FailoverTestNow forces an immediate failover probe.
func (s *TestService) FailoverTestNow() { s.c.Watchdog.TestNow(context.Background()) }

// CancelSpeedTest aborts a running throughput test (no-op when idle).
func (s *TestService) CancelSpeedTest() { s.c.NetTest.CancelSpeedTest() }

// TestProfileLatency batch-tests every node of ONE profile — any imported
// subscription, not just the active one (issue #42).
func (s *TestService) TestProfileLatency(profileID string) (*nettest.LatencyBatch, error) {
	return s.c.NetTest.TestProfileLatency(context.Background(), profileID)
}

// TestAllProfilesLatency latency-tests every imported profile in one pass
// (issue #42). Returns one batch per profile.
func (s *TestService) TestAllProfilesLatency() ([]nettest.LatencyBatch, error) {
	return s.c.NetTest.TestAllProfilesLatency(context.Background())
}

// SpeedTestProfile runs throughput tests over a profile's nodes sequentially;
// progress/results arrive via the speed:progress / speed:done events.
func (s *TestService) SpeedTestProfile(profileID string) error {
	names, err := s.c.Profiles.NodeNames(profileID)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return fmt.Errorf("profile has no nodes")
	}
	go func() {
		for _, n := range names {
			res, err := s.c.NetTest.SpeedTest(context.Background(), n)
			if err != nil {
				return
			}
			s.c.History.Append(*res)
		}
	}()
	return nil
}

// SysService exposes OS-level integration.
type SysService struct{ c *Container }

// SysProxyState mirrors platform state.
type SysProxyState struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server"`
	Bypass  string `json:"bypass"`
}

// GetSystemProxy reads the OS proxy state.
func (s *SysService) GetSystemProxy() SysProxyState {
	st, _ := platform.GetSystemProxy()
	return SysProxyState{Enabled: st.Enabled, Server: st.Server, Bypass: st.Bypass}
}

// SetSystemProxy enables/disables the OS HTTP proxy pointing at our mixed
// port. The previous state is restored on disable. The proxy guard's
// expectation is kept in sync (#47) so it only re-applies a proxy the user
// actually wanted on.
func (s *SysService) SetSystemProxy(enabled bool) error {
	sv := s.c.Settings.Get()
	server := proxyServer(sv)
	bypass := strings.Join(sv.BypassDomains, ";")
	if err := platform.SetSystemProxy(enabled, server, bypass); err != nil {
		return err
	}
	s.c.ProxyGuard.SetExpected(enabled)
	return nil
}

// GetProxyGuardStatus reports the system-proxy guard state (#47): armed,
// re-applies today and the last action.
func (s *SysService) GetProxyGuardStatus() proxyguard.Status {
	return s.c.ProxyGuard.Status()
}

// IsElevated reports admin rights (needed for TUN).
func (s *SysService) IsElevated() bool { return platform.IsElevated() }

// --- TUN service mode (#14) --------------------------------------------------

// TunServiceStatus reports the optional Windows service state for the
// Settings card: Supported=false hides the card; Installed/Running/Version
// come from the SCM + one pipe ping.
func (s *SysService) TunServiceStatus() nrservice.Status {
	st, err := nrservice.Query()
	if err != nil {
		s.c.Log.Warn("tun service query failed", "err", err)
		return nrservice.Status{Supported: !errors.Is(err, nrservice.ErrUnsupported)}
	}
	return st
}

// TunServiceInstall registers the service. One UAC prompt (self-relaunch
// with the runas verb); returns immediately, the caller polls
// TunServiceStatus for the outcome.
func (s *SysService) TunServiceInstall() error {
	if err := nrservice.Install(); err != nil {
		s.c.Log.Warn("tun service install rejected", "err", err)
		return err
	}
	s.c.Log.Info("tun service install requested (elevated child spawning)")
	return nil
}

// TunServiceUninstall stops and removes the service (one UAC prompt).
func (s *SysService) TunServiceUninstall() error {
	if err := nrservice.Uninstall(); err != nil {
		s.c.Log.Warn("tun service uninstall rejected", "err", err)
		return err
	}
	s.c.Log.Info("tun service uninstall requested (elevated child spawning)")
	return nil
}

// SetAutostart registers/unregisters launching NeuroRift at login
// (Wails AutostartManager; HKCU Run key on Windows). Autostarted
// instances always launch minimized to the tray.
func (s *SysService) SetAutostart(enabled bool) error {
	return setAutostart(enabled, []string{"--minimized"})
}

// GetAutostart reports the autostart registration state.
func (s *SysService) GetAutostart() (bool, error) { return autostartEnabled() }

// OpenFolder opens a folder in the OS file manager.
func (s *SysService) OpenFolder(which string) error {
	switch which {
	case "config":
		return openPath(s.c.Paths.Root)
	case "core":
		return openPath(s.c.Paths.CoreDir)
	case "logs":
		return openPath(s.c.Paths.LogsDir)
	}
	return fmt.Errorf("unknown folder %q", which)
}

// OpenURL opens an external URL in the default browser.
func (s *SysService) OpenURL(url string) error { return openURL(url) }

// ExemptUWP adds every installed UWP/AppContainer app to the Windows
// loopback exemption list so UWP apps can use the 127.0.0.1 system proxy
// (issue #105, v2rayN 解除Win10 UWP回环限制 parity). When not elevated a
// single UAC prompt launches the elevated child that performs the change.
func (s *SysService) ExemptUWP() (platform.UWPExemptResult, error) {
	return platform.ExemptUWP()
}

// UWPExemptCount reports how many AppContainers are currently exempted
// from the loopback isolation (issue #105).
func (s *SysService) UWPExemptCount() (int, error) {
	return platform.UWPExemptCount()
}

// BackupExport opens a save dialog and writes the full app state (settings,
// profile registry, provider/clash files) into a zip (issue #103). Returns
// nil, nil when the dialog is cancelled.
func (s *SysService) BackupExport() (*BackupSummary, error) {
	dest, err := pickSaveFile()
	if err != nil {
		return nil, err
	}
	if dest == "" {
		return nil, nil
	}
	return exportBackup(s.c.Paths, dest)
}

// BackupRestore opens a zip dialog, validates the backup marker, keeps a
// safety backup of the current state, swaps the files in (engine stopped)
// and returns the summary (issue #103). The UI then calls RestartApp.
// Returns nil, nil when the dialog is cancelled.
func (s *SysService) BackupRestore() (*RestoreSummary, error) {
	src, err := pickZipFile()
	if err != nil {
		return nil, err
	}
	if src == "" {
		return nil, nil
	}
	if err := s.c.Engine.Stop(); err != nil {
		return nil, fmt.Errorf("stop engine before restore: %w", err)
	}
	return restoreBackup(s.c.Paths, src)
}

// RestartApp relaunches the app cleanly (used after a backup restore,
// issue #103) — every in-memory manager reloads from the restored files.
func (s *SysService) RestartApp() error {
	return relaunchAppThenQuit()
}

// AppService exposes app metadata and small utilities.
type AppService struct {
	c *Container
	// portableImported latches "the explicit legacy import already ran"
	// for the Settings UI within this session (#18).
	portableImported bool
}

// Info returns build/runtime metadata.
func (s *AppService) Info() AppInfo { return s.c.Info() }

// LogTail returns recent app log lines.
func (s *AppService) LogTail(n int) []string {
	if n <= 0 || n > 500 {
		n = 200
	}
	return s.c.AppLogTail(n)
}

// Version returns the app version.
func (s *AppService) Version() string { return nr.Version }

// BootPhase is one measured startup segment (#27).
type BootPhase struct {
	Name string `json:"name"`
	MS   int64  `json:"ms"`
}

// BootReport is the startup-phase breakdown of the current launch (#27).
type BootReport struct {
	Phases  []BootPhase `json:"phases"`
	TotalMS int64       `json:"totalMs"`
}

// BootPhases returns startup timing diagnostics for the About panel (#27).
func (s *AppService) BootPhases() BootReport { return boot.snapshot() }

// PickClashFile opens the native file dialog and returns the chosen path.
func (s *AppService) PickClashFile() (string, error) { return pickFile() }

// PortableInfo describes the portable-mode state for the Settings UI (#18).
type PortableInfo struct {
	// Portable mirrors AppInfo.portable: portable.flag was found next to
	// the exe and all state resolves under <exe-dir>\data.
	Portable bool   `json:"portable"`
	DataDir  string `json:"dataDir"`
	// LegacyDir is the per-user %APPDATA%\NeuroRift root ("" when the OS
	// has none). Shown in the import banner so the user knows what would
	// be copied.
	LegacyDir string `json:"legacyDir"`
	// LegacyPresent is true when the legacy root holds an initialized
	// settings.json — the banner's condition.
	LegacyPresent bool `json:"legacyPresent"`
	// Imported is true once the explicit import succeeded (this session).
	Imported bool `json:"imported"`
}

// PortableInfo reports the portable-mode state (#18). The mode itself is
// decided once at startup in appmeta.Resolve — this only surfaces it.
func (s *AppService) PortableInfo() PortableInfo {
	p := s.c.Paths
	legacy := appmeta.LegacyRoot()
	return PortableInfo{
		Portable:      p.Portable,
		DataDir:       p.Root,
		LegacyDir:     legacy,
		LegacyPresent: appmeta.LegacyStatePresent(legacy),
		Imported:      s.portableImported,
	}
}

// PortableImportLegacy copies the user-authored subset of the per-user
// %APPDATA% root into the portable data dir — the EXPLICIT migration action
// required by issue #18 (no silent import ever happens at startup). It
// refuses on an already-initialized portable dir. A restart is required
// afterwards; the UI must tell the user.
func (s *AppService) PortableImportLegacy() (PortableInfo, error) {
	info := s.PortableInfo()
	if !info.Portable {
		return info, fmt.Errorf("portable mode is not active")
	}
	if err := appmeta.ImportLegacyInto(s.c.Paths, info.LegacyDir); err != nil {
		return info, err
	}
	s.portableImported = true
	s.c.Log.Info("portable import completed — restart required to load imported state",
		"dataDir", s.c.Paths.Root, "from", info.LegacyDir)
	return s.PortableInfo(), nil
}

// FactoryReset returns the app to a clean-install data state (owner order
// 2026-12-21): engine stopped, OS proxy lease released, every profile +
// setting + speed history + runtime cache removed, factory settings
// restored. The mihomo binary and geodata are deliberately kept so the
// next start does not re-download them, and the TUN service install is
// left untouched (system-level, needs elevation).
func (s *SysService) FactoryReset() error {
	// 1) stop supervision so nothing rewrites files mid-reset.
	if err := s.c.Engine.Stop(); err != nil {
		s.c.Log.Warn("factory reset: engine stop failed", "err", err)
	}
	// 2) release the OS proxy lease (restores the pre-lease state).
	s.c.releaseProxy()
	// 3) delete user data + runtime state.
	p := s.c.Paths
	for _, path := range []string{p.Settings, p.Profiles, p.SpeedHistory} {
		_ = os.Remove(path)
	}
	for _, dir := range []string{p.ProvidersDir, p.ClashDir} {
		_ = os.RemoveAll(dir)
		_ = os.MkdirAll(dir, 0o755)
	}
	_ = os.Remove(p.CoreConfigPath())
	_ = os.Remove(filepath.Join(p.CoreDir, "cache.db"))
	// 4) factory settings (persisted + settings:changed emitted).
	if _, err := s.c.Settings.ResetToDefaults(); err != nil {
		return fmt.Errorf("reset settings: %w", err)
	}
	// 5) clear the profile registry and reapply: with no active profile
	//    the engine generates the settings-only config.
	if err := s.c.Profiles.Reset(context.Background()); err != nil {
		return fmt.Errorf("reset profiles: %w", err)
	}
	s.c.Log.Info("factory reset complete")
	return nil
}
