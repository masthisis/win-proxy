package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/nrservice"
	"github.com/neurorift/neurorift/internal/platform"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/selfupdate"
	"github.com/neurorift/neurorift/internal/settings"
)

// Status is the engine state snapshot emitted to the UI.
type Status struct {
	State         nr.CoreState `json:"state"`
	CoreVersion   string       `json:"coreVersion"`
	ActiveProfile string       `json:"activeProfile"` // profile id
	ActiveName    string       `json:"activeName"`    // profile name
	UptimeSec     int64        `json:"uptimeSec"`
	Detail        string       `json:"detail,omitempty"`
	// Host tells where the core runs: "local" (GUI child) or "service"
	// (inside the NeuroRiftService, TUN without UAC — issue #14 stage 2).
	Host string `json:"host"`
}

// DownloadProgress is emitted while the core binary downloads.
type DownloadProgress struct {
	Percent float64 `json:"percent"`
	Detail  string  `json:"detail"`
}

// TrafficTick is the 1 Hz aggregate emitted on nr.EventTraffic.
type TrafficTick struct {
	DownBytes int64 `json:"down"` // bytes/s
	UpBytes   int64 `json:"up"`   // bytes/s
	Memory    int64 `json:"memory"`
}

// ConnItem is the UI projection of one live connection.
type ConnItem struct {
	ID      string `json:"id"`
	Host    string `json:"host"`
	Network string `json:"network"`
	Type    string `json:"type"`
	Process string `json:"process"`
	Chain   string `json:"chain"` // joined, e.g. "Node A -> target"
	Rule    string `json:"rule"`
	Down    int64  `json:"down"`
	Up      int64  `json:"up"`
	Start   string `json:"start"`
}

// ConnectionsSnapshot is emitted on nr.EventConnections (1 Hz).
type ConnectionsSnapshot struct {
	Items         []ConnItem `json:"items"`
	DownloadTotal int64      `json:"downloadTotal"`
	UploadTotal   int64      `json:"uploadTotal"`
}

// Manager is the facade that wires everything together.
type Manager struct {
	Settings *settings.Manager
	Profiles *profile.Manager
	Bus      *bus.Bus
	Log      *slog.Logger

	Core   *CoreManager
	Runner *Runner
	Gen    *ConfigGen
	// host is where the core process lives: the local Runner or, in TUN
	// service mode, the NeuroRiftService (issue #14 stage 2). Chosen per
	// engine start; see pickHost.
	host coreHost
	// API is rebuilt when the controller port/secret changes.
	api *API

	// lifeMu serializes every lifecycle operation (start, stop, restart,
	// config apply, core swap). Methods named *Locked require it. It guards
	// streams. Never take it from a bus handler: events are delivered
	// synchronously while it is held.
	lifeMu  sync.Mutex
	streams *Streams

	// mu guards the fields below plus host and api; hold it only briefly.
	mu sync.Mutex
	// starting is cancelled by Stop so a start in progress (download, health
	// wait) ends at once instead of making Stop wait for it.
	starting  context.Context
	abort     context.CancelFunc
	state     nr.CoreState
	version   string
	detail    string
	startedAt time.Time
	apiPort   int
	// coreTailMu guards coreTail, the last few core console lines kept so
	// start failures can quote the core's own error (owner order 2026-12-17:
	// "core exited during startup" alone is not actionable).
	coreTailMu sync.Mutex
	coreTail   []string
	// safeMode marks the engine running on the settings-only fallback config
	// after the core deterministically rejected the normal one (owner order
	// 2026-12-21). Cleared by every start so it retries the real config
	// (which generation-time normalization may now repair).
	safeMode bool
}

// NewManager builds the engine manager.
func NewManager(s *settings.Manager, p *profile.Manager, b *bus.Bus, coreDir string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	m := &Manager{Settings: s, Profiles: p, Bus: b, Log: log}
	m.Core = &CoreManager{
		CoreDir:       coreDir,
		GhProxyPrefix: func() string { return s.Get().Core.GhProxyPrefix },
		Progress: func(pct float64, detail string) {
			b.Emit(nr.EventCoreDownload, DownloadProgress{Percent: pct, Detail: detail})
		},
	}
	m.Runner = NewRunner(func(line string) {
		m.coreLog(line)
	})
	// Issue #36: surface the crash-loop guard to the problem-reporting
	// pipeline through the bus (keeps the engine decoupled from reporting).
	m.Runner.OnCrashLoop(func(detail string) {
		b.Emit(nr.EventCoreCrashLoop, detail)
	})
	// Owner order 2026-12-21: a deterministic config parse error must never
	// leave the user without a tunnel — fall back to the settings-only
	// safe-mode config and come up running.
	m.Runner.OnConfigFatal(m.recoverRejectedConfig)
	m.host = m.Runner // local until Start() picks (service mode for TUN)
	m.Gen = &ConfigGen{Settings: s, Profiles: p}
	m.state = nr.CoreStopped
	p.SetApply(m.ApplyFromProfiles)

	// User report 2026-11 ("it sometimes work and sometimes dosent"): when the
	// crash-loop guard gives up, the state stayed "running" while the process
	// was dead — the UI kept showing a healthy engine over a corpse. Mark the
	// engine failed the moment the guard trips (local runner and service host
	// both emit this event).
	b.Subscribe(context.Background(), nr.EventCoreCrashLoop, func(_ string, payload any) {
		// A late report about a core that was replaced meanwhile is stale.
		if detail, ok := payload.(string); ok && !m.currentHost().Running() {
			m.setState(nr.CoreFailed, "core crash-loop: "+detail)
		}
	})
	return m
}

// API returns the current API client (nil when never started).
func (m *Manager) API() *API {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.api
}

// currentHost returns where the core lives right now.
func (m *Manager) currentHost() coreHost {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.host
}

// startContext derives a context that Stop cancels.
func (m *Manager) startContext(parent context.Context) (context.Context, context.CancelFunc) {
	m.mu.Lock()
	if m.starting == nil {
		m.starting, m.abort = context.WithCancel(context.Background())
	}
	starting := m.starting
	m.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	unlink := context.AfterFunc(starting, cancel)
	return ctx, func() { unlink(); cancel() }
}

// abortStarts cancels every start in progress; later starts are unaffected.
func (m *Manager) abortStarts() {
	m.mu.Lock()
	abort := m.abort
	m.starting, m.abort = nil, nil
	m.mu.Unlock()
	if abort != nil {
		abort()
	}
}

// Status returns the current engine status.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	activeID := m.Profiles.ActiveID()
	name := ""
	if p, ok := m.Profiles.Active(); ok {
		name = p.Name
	}
	uptime := int64(0)
	if m.state == nr.CoreRunning && !m.startedAt.IsZero() {
		uptime = int64(time.Since(m.startedAt).Seconds())
	}
	hostKind := "local"
	if _, ok := m.host.(*serviceHost); ok {
		hostKind = "service"
	}
	return Status{
		State: m.state, CoreVersion: m.version, ActiveProfile: activeID,
		ActiveName: name, UptimeSec: uptime, Detail: m.detail, Host: hostKind,
	}
}

// pickHost chooses where the core runs: inside the NeuroRiftService
// (LocalSystem → TUN without any UAC prompt) when TUN is enabled and the
// service is installed AND running, or as a local child otherwise — the
// exact fallback issue #14 requires. The choice happens per engine start;
// settings changes that need a core restart re-evaluate it (#14 stage 2).
func (m *Manager) pickHost(s settings.Settings) coreHost {
	if s.Tun.Enable {
		st, err := nrservice.Query()
		if err == nil && st.Supported && st.Installed && st.Running {
			m.Log.Info("core will run inside the NeuroRiftService (TUN service mode)")
			return newServiceHost(
				func(line string) {
					m.coreLog(line)
				},
				func(detail string) { m.Bus.Emit(nr.EventCoreCrashLoop, detail) },
			)
		}
		m.Log.Warn("tun enabled but the service is unavailable; falling back to the local core (elevation required)",
			"serviceErr", err)
	}
	return m.Runner
}

// coreLog forwards one core console line to the UI and the app log and
// keeps a short tail so start failures can quote the core's own error.
func (m *Manager) coreLog(line string) {
	m.Bus.Emit(nr.EventCoreConsole, line)
	m.Log.Info("core", "line", line)
	m.coreTailMu.Lock()
	m.coreTail = append(m.coreTail, line)
	if len(m.coreTail) > 8 {
		m.coreTail = m.coreTail[len(m.coreTail)-8:]
	}
	m.coreTailMu.Unlock()
}

// coreTailText returns the last core console lines joined for error details.
func (m *Manager) coreTailText() string {
	m.coreTailMu.Lock()
	defer m.coreTailMu.Unlock()
	return strings.Join(m.coreTail, " | ")
}

// exitedDetail renders the "core exited during startup" error WITH the
// core's own last words — or, when the process died without printing
// anything at all, the antivirus hint (a silent instant exit is the classic
// signature of an AV/SmartScreen block, not a config error).
func (m *Manager) exitedDetail() string {
	if tail := m.coreTailText(); tail != "" {
		return "core exited during startup — last core output: " + tail
	}
	return "core exited during startup without any output — the core binary was most likely blocked by antivirus or SmartScreen; check the antivirus protection history and add an exclusion for the NeuroRift folder, then start again"
}

func (m *Manager) setState(state nr.CoreState, detail string) {
	m.mu.Lock()
	m.state = state
	m.detail = detail
	if state == nr.CoreRunning && m.startedAt.IsZero() {
		m.startedAt = time.Now()
	}
	if state == nr.CoreStopped || state == nr.CoreFailed {
		m.startedAt = time.Time{}
	}
	m.mu.Unlock()
	m.Bus.Emit(nr.EventCoreStatus, m.Status())
}

// --- lifecycle -----------------------------------------------------------

// Start ensures the core binary, generates the config, launches the core,
// waits for the API to become healthy and starts the stream consumers.
//
// OWNER ORDER 2026-12-17 ("open and start in ANY SITUATION"): when the first
// supervised launch fails in a way that points at a blocked or quarantined
// binary (file vanished, spawn denied, exit without any console output), the
// core is re-downloaded once and the launch retried before the engine is
// declared failed. Ordinary config errors (the core prints its FATAL reason
// and dies) fail fast with that reason quoted.
//
// Stop cancels a start in progress; Start then returns the context error and
// the engine is "stopped", not "failed".
func (m *Manager) Start(ctx context.Context) error {
	if m.currentHost().Running() {
		return nil
	}
	ctx, done := m.startContext(ctx)
	defer done()

	// First run downloads the core. Do that before taking the lifecycle lock
	// so settings and profile changes do not hang behind a slow download.
	m.setState(nr.CoreStarting, "ensuring core binary")
	if _, err := m.Core.EnsureInstalled(ctx, m.Settings.Get().Core.Channel); err != nil {
		return m.startFailed(ctx, err)
	}
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	return m.startLocked(ctx)
}

// startFailed records why a start ended. A cancelled start is not a failure.
func (m *Manager) startFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		m.setState(nr.CoreStopped, "")
		return ctx.Err()
	}
	m.setState(nr.CoreFailed, err.Error())
	return err
}

func (m *Manager) startLocked(ctx context.Context) error {
	if m.currentHost().Running() {
		return nil
	}
	if ctx.Err() != nil {
		return m.startFailed(ctx, ctx.Err())
	}
	// Clear leftovers of a core that died: its pending relaunch and streams.
	m.haltLocked()
	m.mu.Lock()
	m.safeMode = false
	m.mu.Unlock()
	m.setState(nr.CoreStarting, "ensuring core binary")

	binary, err := m.Core.EnsureInstalled(ctx, m.Settings.Get().Core.Channel)
	if err != nil {
		return m.startFailed(ctx, err)
	}

	err = m.launch(ctx, binary, m.Gen.Generate)
	if err != nil && ctx.Err() == nil && m.healWorthTrying(err, binary) {
		m.Log.Warn("core did not come up; re-downloading the core and retrying once", "err", err)
		fresh, rerr := m.Core.EnsureInstalled(ctx, m.Settings.Get().Core.Channel)
		if rerr != nil {
			err = fmt.Errorf("%v — self-heal re-download failed: %v", err, rerr)
		} else {
			binary = fresh
			err = m.launch(ctx, binary, m.Gen.Generate)
		}
	}
	if err != nil && ctx.Err() == nil && m.configRejected() {
		return m.startSafeLocked(ctx, binary, m.coreTailText())
	}
	if err != nil {
		m.haltLocked()
		return m.startFailed(ctx, err)
	}
	m.goLiveLocked("")
	return nil
}

// configRejected reports whether the core's last words were a parse error.
func (m *Manager) configRejected() bool {
	m.coreTailMu.Lock()
	defer m.coreTailMu.Unlock()
	return parseConfigFatal(m.coreTail)
}

// launch performs one supervised launch attempt: sweep orphans, heal foreign
// port conflicts, write the generated config, pick the host, start the core and wait
// for it to become healthy.
func (m *Manager) launch(ctx context.Context, binary string, generate func() (string, error)) error {
	m.coreTailMu.Lock()
	m.coreTail = nil
	m.coreTailMu.Unlock()

	s := m.Settings.Get()

	// Sweep orphaned cores from a previous session (crash, hard kill): they
	// still hold the mixed/controller ports and would make the new core
	// crash-loop on bind failure. Only OUR binaries (app data root, core dir,
	// install dir) are ever touched. Runs BEFORE the port healing so our own
	// leftovers do not look like foreign squatters.
	if n := platform.KillStaleCores(m.Core.CoreDir, exeDir(), filepath.Dir(m.Core.CoreDir)); n > 0 {
		m.Log.Info("killed orphaned core processes from a previous session", "count", n)
		time.Sleep(300 * time.Millisecond) // let the OS release the ports
	}

	// Foreign port squatters (another proxy, a dev server, anything bound to
	// our ports) used to crash-loop the core on bind failure; heal instead.
	s = m.healPorts(s)

	cfgPath := configPathFor(m.Core.CoreDir)
	text, err := generate()
	if err != nil {
		return err
	}
	if err := writeConfigFile(cfgPath, text); err != nil {
		return err
	}

	// SAFE_PATHS whitelists our provider/clash directories which live
	// outside the core home dir (mihomo otherwise rejects provider paths).
	safePaths := "SAFE_PATHS=" + filepath.Dir(m.Core.CoreDir)
	// Issue #14 stage 2: pick where the core runs (local child vs the
	// NeuroRiftService). Safe swap point: nothing is running here.
	host := m.pickHost(s)
	api := NewAPI(s.Ports.Controller, s.ControllerSecret)
	m.mu.Lock()
	m.host = host
	m.api = api
	m.apiPort = s.Ports.Controller
	m.mu.Unlock()
	if err := host.Start(binary, m.Core.CoreDir, cfgPath, safePaths); err != nil {
		return err
	}

	m.setState(nr.CoreStarting, "waiting for core")
	if err := m.waitHealthy(ctx, s.Ports.Mixed); err != nil {
		return err
	}
	ver, _ := api.Version(ctx)
	m.mu.Lock()
	m.version = ver
	m.mu.Unlock()
	return nil
}

// goLiveLocked starts the stream consumers and flips to running. The streams
// live until haltLocked: tying them to the caller's context would cut the
// live data as soon as that request ended.
func (m *Manager) goLiveLocked(detail string) {
	m.streams = NewStreams(m, m.API(), m.Bus)
	m.streams.Start(context.Background())
	m.setState(nr.CoreRunning, detail)
	m.Log.Info("engine started", "core", m.Status().CoreVersion)
}

// healWorthTrying reports whether a failed launch should trigger the
// self-heal retry (re-download + relaunch once). True only for failures that
// a fresh binary could fix: the file vanished (antivirus quarantine), the
// spawn was denied, or the process died without printing a single line
// (classic AV/SmartScreen kill). A core that printed a FATAL reason and died
// is a config problem — re-downloading would only burn time.
func (m *Manager) healWorthTrying(launchErr error, binary string) bool {
	if launchErr == nil {
		return false
	}
	if _, statErr := os.Stat(binary); statErr != nil {
		return true // binary gone since EnsureInstalled — quarantined
	}
	msg := launchErr.Error()
	if strings.Contains(msg, "Access is denied") || strings.Contains(msg, "cannot be accessed by the system") {
		return true
	}
	return strings.Contains(msg, "without any output")
}

// healPorts implements the owner order 2026-12-17 ("no other application may
// ever block this proxy system"): when a FOREIGN process squats one of our
// ports (our own orphans were swept just before), NeuroRift does not fail —
// it moves to a free port, persists the choice and regenerates the config,
// so the system proxy and PAC follow the new port automatically.
func (m *Manager) healPorts(s settings.Settings) settings.Settings {
	changed := false
	if p := healPort("mixed", s.Ports.Mixed, m.Log); p != s.Ports.Mixed {
		s.Ports.Mixed = p
		changed = true
	}
	if p := healPort("controller", s.Ports.Controller, m.Log); p != s.Ports.Controller {
		s.Ports.Controller = p
		changed = true
	}
	if p := healPort("speed-test", s.Ports.SpeedTest, m.Log); p != s.Ports.SpeedTest {
		s.Ports.SpeedTest = p
		changed = true
	}
	if !changed {
		return s
	}
	_, saved, err := m.Settings.Update(func(cur *settings.Settings) { cur.Ports = s.Ports })
	if err != nil {
		// The config generator, system proxy and PAC all read the stored
		// ports, so unsaved ones must not be used here either.
		m.Log.Warn("port healing: could not persist the new ports", "err", err)
	}
	return saved
}

// healPort returns the port unchanged when it is free on 127.0.0.1, else a
// fresh free port (unchanged when none could be determined — the core will
// surface the bind error, which waitHealthy then quotes).
func healPort(name string, port int, log *slog.Logger) int {
	if port <= 0 || portBindable(port) {
		return port
	}
	np := freePort()
	log.Warn("port conflict: another application is using port "+strconv.Itoa(port)+
		"; switching "+name+" to a free port", "newPort", np)
	if np <= 0 || np == port || np < 1024 {
		return port
	}
	return np
}

func portBindable(port int) bool {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func freePort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// Stop halts streams and the core process (wherever it runs). It cancels a
// start in progress instead of waiting for it.
func (m *Manager) Stop() error {
	m.abortStarts()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	m.stopLocked()
	return nil
}

func (m *Manager) stopLocked() {
	m.haltLocked()
	m.setState(nr.CoreStopped, "")
}

// haltLocked stops everything without announcing a state.
func (m *Manager) haltLocked() {
	if m.streams != nil {
		m.streams.Stop()
		m.streams = nil
	}
	m.currentHost().Stop()
}

// Restart = Stop + Start.
func (m *Manager) Restart(ctx context.Context) error {
	ctx, done := m.startContext(ctx)
	defer done()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	return m.restartLocked(ctx)
}

func (m *Manager) restartLocked(ctx context.Context) error {
	m.stopLocked()
	return m.startLocked(ctx)
}

// geoDataFiles are the geodata files mihomo stores in its config dir
// (CoreDir), in both spellings seen across mihomo versions (#106).
var geoDataFiles = []string{
	"country.mmdb", "Country.mmdb",
	"geoip.dat", "GeoIP.dat",
	"geosite.dat", "GeoSite.dat",
	"GeoLite2-ASN.mmdb", "ASN.mmdb",
}

// RefreshGeoData forces a geodata refresh (issue #106): the geo files in
// the core dir are deleted and the core restarted — mihomo re-downloads
// them at boot from the configured geox-url mirror. When the engine is not
// running the files are just deleted; the next Start fetches them.
func (m *Manager) RefreshGeoData(ctx context.Context) error {
	ctx, done := m.startContext(ctx)
	defer done()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	wasRunning := m.currentHost().Running()
	if wasRunning {
		m.stopLocked()
	}
	removed := 0
	for _, name := range geoDataFiles {
		if err := os.Remove(filepath.Join(m.Core.CoreDir, name)); err == nil {
			removed++
		}
	}
	if removed == 0 {
		m.Log.Info("geo refresh: no local geodata files found")
	} else {
		m.Log.Info("geo refresh: removed stale geodata", "files", removed)
	}
	if !wasRunning {
		return nil
	}
	return m.startLocked(ctx)
}

// waitHealthy polls GET /version until it responds, then confirms the mixed
// port is actually accepting connections. A controller that answers while
// the proxy port is dead leaves every browser request timing out — the
// engine must not be declared healthy until both listen.
//
// OWNER ORDER 2026-12-17 ("start in ANY SITUATION"): a core that crashed
// once and is waiting out its supervised backoff (Restarting) is NOT a
// failure — the wait keeps polling through the restart window; only a host
// that is neither running nor restarting (crash-loop guard engaged or
// stopped) fails immediately.
func (m *Manager) waitHealthy(ctx context.Context, mixedPort int) error {
	host, api := m.currentHost(), m.API()
	deadline := time.Now().Add(15 * time.Second)
	restartWarned := false
	for {
		if _, err := api.Version(ctx); err == nil {
			return m.waitMixedPort(ctx, mixedPort)
		}
		if !host.Running() {
			if !host.Restarting() {
				return errors.New(m.exitedDetail())
			}
			if !restartWarned {
				m.Log.Warn("core exited during startup; supervised restart pending — waiting for it")
				restartWarned = true
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("core API unreachable after 15s — last core output: %s", m.coreTailText())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// waitMixedPort gates readiness on the proxy port accepting TCP — the one
// the system proxy points browsers at. Same restart-window tolerance as
// waitHealthy: a supervised relaunch in flight is waited out, not failed.
func (m *Manager) waitMixedPort(ctx context.Context, mixedPort int) error {
	if mixedPort <= 0 {
		return nil
	}
	host := m.currentHost()
	addr := fmt.Sprintf("127.0.0.1:%d", mixedPort)
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if !host.Running() && !host.Restarting() {
			return errors.New(m.exitedDetail())
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("mixed port %d not listening after 5s — last core output: %s", mixedPort, m.coreTailText())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// exeDir returns the directory of the running executable (best effort).
func exeDir() string {
	ex, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(ex)
}

// --- config application ----------------------------------------------------

// ApplyFromProfiles is the hook invoked by the profile manager whenever the
// active profile changes or a subscription updates.
func (m *Manager) ApplyFromProfiles(ctx context.Context, reason string) error {
	ctx, done := m.startContext(ctx)
	defer done()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	return m.applyLocked(ctx, reason)
}

func (m *Manager) applyLocked(ctx context.Context, reason string) error {
	host := m.currentHost()
	if host.Restarting() {
		// The core crashed and would come back with the old config.
		return m.restartLocked(ctx)
	}
	if !host.Running() {
		return nil // config regenerates on next Start
	}
	s := m.Settings.Get()
	m.mu.Lock()
	api, apiPort := m.api, m.apiPort
	m.mu.Unlock()

	// Controller endpoint changed -> only a full restart helps.
	if apiPort != s.Ports.Controller {
		return m.restartLocked(ctx)
	}

	// Generate once: persist for restarts + hot-reload through the API.
	text, err := m.Gen.Generate()
	if err != nil {
		return err
	}
	if err := writeConfigFile(configPathFor(m.Core.CoreDir), text); err != nil {
		return err
	}
	if err := api.ReloadConfigs(ctx, text); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.Log.Warn("hot reload failed, restarting core", "err", err)
		return m.restartLocked(ctx)
	}
	// Refresh file providers (instant node-list swap without a reload).
	if active, ok := m.Profiles.Active(); ok && active.Kind == profile.KindNodes {
		if err := api.UpdateProvider(ctx, ProviderNameFor(active.ID)); err != nil {
			m.Log.Debug("provider refresh skipped", "err", err)
		}
	}
	m.Log.Info("config applied", "reason", reason)

	// The core accepted the real config, so safe mode (if any) is over.
	m.mu.Lock()
	m.safeMode = false
	state := m.state
	m.mu.Unlock()

	// Issue #40: a hot reload changes the group tree WITHOUT a lifecycle
	// transition — the UI would keep rendering the previous profile's nodes
	// until a manual restart. Announce the new config so views re-fetch
	// groups + mode, and re-broadcast status (ActiveProfile may have changed).
	m.Bus.Emit(nr.EventGroupsRefresh, reason)
	m.setState(state, "")
	return nil
}

// recoverRejectedConfig is the runner's callback for a core that died on a
// config parse error. A start in progress handles that case itself (see
// startLocked); this covers a supervised relaunch of a running engine.
func (m *Manager) recoverRejectedConfig(lastOutput string) {
	ctx, done := m.startContext(context.Background())
	defer done()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()

	m.mu.Lock()
	state, already := m.state, m.safeMode
	m.mu.Unlock()
	host := m.currentHost()
	if ctx.Err() != nil || state != nr.CoreRunning || host.Running() || host.Restarting() {
		return // stopped, replaced or already handled
	}
	if already {
		m.haltLocked()
		m.safeModeFailed(lastOutput)
		return
	}
	binary, err := m.Core.EnsureInstalled(ctx, m.Settings.Get().Core.Channel)
	if err != nil {
		m.haltLocked()
		_ = m.startFailed(ctx, fmt.Errorf("safe mode: core binary unavailable: %w", err))
		return
	}
	_ = m.startSafeLocked(ctx, binary, lastOutput)
}

// startSafeLocked is the deterministic-failure escape hatch (owner order
// 2026-12-21: "the engine must come up in any situation"): the core rejected
// the real config, so launch the settings-only one. The user keeps a working
// tunnel plus a clear explanation instead of a crash-loop. If even the safe
// config is rejected (regeneration bug — should be impossible), escalate to
// the crash-loop pipeline instead of looping.
func (m *Manager) startSafeLocked(ctx context.Context, binary, lastOutput string) error {
	m.Log.Warn("core rejected the config — entering safe mode", "output", lastOutput)
	m.haltLocked()
	m.mu.Lock()
	m.safeMode = true
	m.mu.Unlock()
	m.setState(nr.CoreStarting, "safe mode: starting with factory-default routing")

	if err := m.launch(ctx, binary, m.Gen.GenerateSafe); err != nil {
		rejected := ctx.Err() == nil && m.configRejected()
		m.haltLocked()
		if rejected {
			return m.safeModeFailed(m.coreTailText())
		}
		return m.startFailed(ctx, fmt.Errorf("safe mode: %w", err))
	}
	m.goLiveLocked("SAFE MODE: the active profile was rejected by the core (parse error) — " +
		"running with factory-default routing. Fix or remove the profile, then restart the engine. Core error: " + lastOutput)
	m.Bus.Emit(nr.EventEngineSafeMode, lastOutput)
	m.Log.Warn("engine running in safe mode", "output", lastOutput)
	return nil
}

func (m *Manager) safeModeFailed(output string) error {
	detail := "safe-mode config was also rejected by the core — giving up. " +
		"Use Settings → Full reset, then report this. Last core output: " + output
	m.Log.Error("safe mode failed", "output", output)
	m.setState(nr.CoreFailed, detail)
	m.Bus.Emit(nr.EventCoreCrashLoop, detail)
	return errors.New(detail)
}

// ReapplyForSettings is called when settings changed.
func (m *Manager) ReapplyForSettings(ctx context.Context, prev, next settings.Settings) {
	ctx, done := m.startContext(ctx)
	defer done()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	if !m.currentHost().Running() {
		return
	}
	var err error
	switch {
	case settings.NeedsCoreRestart(prev, next):
		err = m.restartLocked(ctx)
	case settings.NeedsConfigReload(prev, next):
		err = m.applyLocked(ctx, "settings-changed")
	case prev.Mode != next.Mode: // cheap live patch
		err = m.API().SetMode(ctx, next.Mode)
	}
	if err != nil {
		m.Log.Warn("settings saved but not applied to the running core", "err", err)
	}
}

// --- core updates ------------------------------------------------------------

// CheckCoreUpdate returns the newest available release for the channel and
// whether it is an update over the installed one. It fails when the release
// cannot be looked up.
func (m *Manager) CheckCoreUpdate(ctx context.Context) (*Release, bool, error) {
	rel, err := m.Core.latestRelease(ctx, m.Settings.Get().Core.Channel)
	if err != nil {
		return nil, false, err
	}
	return rel, isCoreUpdate(m.Core.LoadMeta().Version, rel), nil
}

// isCoreUpdate compares versions; alpha tags are not versions, so any
// different one counts.
func isCoreUpdate(installed string, rel *Release) bool {
	if installed == "" {
		return false
	}
	if rel.Pre {
		return rel.Tag != installed
	}
	return selfupdate.IsNewer(installed, rel.Tag)
}

// UpdateCore installs the newest release for the channel. The running core
// keeps carrying traffic until the new one is downloaded and passed its
// self-check. If the new core does not come up, the previous one is restored.
// A stopped engine stays stopped.
func (m *Manager) UpdateCore(ctx context.Context) error {
	rel, err := m.Core.latestRelease(ctx, m.Settings.Get().Core.Channel)
	if err != nil {
		return fmt.Errorf("look up core release: %w", err)
	}
	staged, err := m.Core.stage(ctx, rel, m.Core.LoadMeta().Compatible)
	if err != nil {
		return err
	}
	return m.swapCore(ctx, staged)
}

// swapCore activates a staged core and rolls back unless it comes up with the
// user's own config. Once the old core is down only Stop may interrupt the
// swap, not the caller's context: giving up halfway would leave the user
// offline.
func (m *Manager) swapCore(ctx context.Context, staged *stagedCore) error {
	ctx, done := m.startContext(context.WithoutCancel(ctx))
	defer done()
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()

	host := m.currentHost()
	wasUp := host.Running() || host.Restarting()
	wasSafe := m.inSafeMode()
	if wasUp {
		m.haltLocked()
		m.setState(nr.CoreUpdating, "installing core update")
	}
	undo, err := m.Core.activate(staged)
	if err != nil {
		if wasUp {
			err = errors.Join(err, m.startLocked(ctx))
		}
		return err
	}
	if !wasUp {
		return nil
	}
	err = m.startLocked(ctx)
	if err == nil && m.inSafeMode() && !wasSafe {
		// It runs, but only without the profile the old core accepted.
		err = errors.New("it rejects the active profile: " + m.Status().Detail)
		m.haltLocked()
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil { // stopped before the new core proved itself
		return errors.Join(err, undo())
	}
	m.Log.Error("new core did not start; restoring the previous one", "err", err)
	err = fmt.Errorf("new core did not start: %w", err)
	if uerr := undo(); uerr != nil {
		return errors.Join(err, uerr)
	}
	return errors.Join(err, m.startLocked(ctx))
}

func (m *Manager) inSafeMode() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.safeMode
}

// AutoUpdateLoop periodically checks for core updates (settings.Core).
func (m *Manager) AutoUpdateLoop(ctx context.Context) {
	for {
		s := m.Settings.Get()
		interval := time.Duration(s.Core.UpdateIntervalH) * time.Hour
		if interval <= 0 {
			interval = 24 * time.Hour
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		if !s.Core.AutoUpdate {
			continue
		}
		_, hasUpdate, err := m.CheckCoreUpdate(ctx)
		if err != nil {
			m.Log.Debug("core update check failed", "err", err)
			continue
		}
		if hasUpdate {
			m.Log.Info("applying core update")
			if err := m.UpdateCore(ctx); err != nil {
				m.Log.Error("core update failed", "err", err)
			}
		}
	}
}
