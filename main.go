// NeuroRift — a fast, modern proxy cockpit for Windows powered by mihomo.
//
// main.go assembles the Wails v3 application: window, system tray,
// single-instance lock, close-to-tray behavior, service registration and
// the internal-event -> webview-event bridge.
//
// AI-DEVELOPER NOTES:
//   - All business logic lives in internal/*; this file (plus container.go
//     and service_*.go) is the only Wails-aware code.
//   - The frontend bindings are generated with `wails3 generate bindings`
//     (see docs/BUILDING.md) into frontend/bindings.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/neurorift/neurorift/internal/engine"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/nrservice"
	"github.com/neurorift/neurorift/internal/platform"
	"github.com/neurorift/neurorift/internal/reporting"
	"github.com/neurorift/neurorift/internal/singleinstance"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed assets/tray.png
var trayIcon []byte

//go:embed assets/tray-off.png
var trayIconOff []byte

// lifecycle implements the Wails service hooks for the whole container.
type lifecycle struct {
	c            *Container
	cl           *crashLog
	stopBG       func()
	app          *application.App
	showWindow   func()
	toggleWindow func()
	// schemeURL is a scheme URL this very process was launched with
	// (argv[1], #172) — imported once services are up.
	schemeURL string
}

// Compile-time proof that lifecycle implements the Wails service hooks.
//
// REGRESSION GUARD (issue #34): Wails discovers these hooks through a
// runtime type assertion — a method with the wrong signature simply makes
// the framework silently skip the hook (no compile error, no log). That
// is exactly how every release before v1.2.1 ran without any of the app
// wiring (event bridge, runtime bridges, background loops, auto-connect):
// ServiceStartup had one parameter too few. These assertions turn any
// future signature drift into a build failure instead of a silent outage.
var (
	_ application.ServiceStartup  = (*lifecycle)(nil)
	_ application.ServiceShutdown = (*lifecycle)(nil)
)

// ServiceStartup wires the whole application: background loops, the
// internal-bus → webview event bridge, runtime bridges and the
// single-instance listener. Wails calls it during App.Run() BEFORE the
// main message loop starts, so it must never block: everything slow is
// spawned onto goroutines.
func (l *lifecycle) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	l.c.ctx = ctx
	l.stopBG = l.c.StartBackground(ctx)
	forwardEvents(l.c, l.app)
	installBridges(l.app)
	// Single-instance event window (issue #32): a TOP-LEVEL hidden window
	// second instances can actually FindWindow + SendMessageTimeout, with a
	// zombie-killing takeover path. Wails' built-in option is disabled —
	// its notify never finds its own message-only window and its blocking
	// SendMessage hangs forever against a hung instance.
	//
	// Must stay on its own goroutine: internally it uses
	// application.InvokeSync, which blocks until the main loop pumps
	// messages — and the main loop only starts AFTER this hook returns.
	// Calling it inline would deadlock App.Run().
	go singleinstance.ListenOnMainThread(l.c.Log, func(schemeURL string) {
		if schemeURL != "" {
			go importSchemeURL(l.c, schemeURL)
		}
		l.showWindow()
	})

	// One-click import handlers (#172): neurorift:// always; clash:// is
	// OPT-IN (other apps may own it). Re-synced on every settings change.
	_ = platform.RegisterURLScheme("neurorift")
	if l.c.Settings.Get().URLScheme.ClashInstallOptIn {
		_ = platform.RegisterURLScheme("clash")
	} else {
		_ = platform.UnregisterURLScheme("clash")
	}
	_ = l.c.Bus.Subscribe(ctx, nr.EventSettingsChanged, func(_ string, _ any) {
		st := l.c.Settings.Get()
		if st.URLScheme.ClashInstallOptIn {
			_ = platform.RegisterURLScheme("clash")
		} else {
			_ = platform.UnregisterURLScheme("clash")
		}
		applyHotkeys(l)
	})

	// Global hotkeys (#153): registration on a dedicated pump thread.
	platform.StartHotkeyPump(func(id platform.HotkeyID) { dispatchHotkey(l, id) }, l.c.Log)
	applyHotkeys(l)

	// A scheme URL this process itself was launched with (#172).
	if l.schemeURL != "" {
		go importSchemeURL(l.c, l.schemeURL)
	}

	// Boot telemetry (#27): the webview is alive and executing JS —
	// this is the moment the app is "open". Record it once and emit
	// the summary to both log sinks.
	bootCompleted.Store(true)
	boot.finishWebviewReady()
	l.cl.Printf("%s", boot.summary())
	l.c.Log.Info(boot.summary())
	return nil
}

func (l *lifecycle) ServiceShutdown() error {
	if l.stopBG != nil {
		l.stopBG()
	}
	singleinstance.Release()
	// Restore OS proxy so the machine stays usable after we exit.
	l.c.releaseProxy()
	_ = l.c.Engine.Stop()
	l.c.Close()
	return nil
}

func main() {
	// Issue #14: the service subcommands NEVER start the GUI. "service run"
	// blocks inside the SCM context; "service install|uninstall" run as the
	// one-shot elevated child. This must precede the crash log and the
	// single-instance lock: the service and the GUI are separate processes
	// that legitimately run side by side.
	if nrservice.HandleSubcommand(os.Args) {
		return
	}

	// Issue #105: the uwp-exempt subcommand is the elevated one-shot child
	// that adds every AppContainer to the loopback exemption list (UWP apps
	// + system proxy). Never starts the GUI; same pre-GUI pattern as above.
	if len(os.Args) > 1 && os.Args[1] == "uwp-exempt" {
		os.Exit(runUWPExemptChild())
	}

	startMinimized := hasFlag("--minimized") || hasFlag("-m")

	// From the very first statement, make every failure visible: GUI-
	// subsystem builds have no console, so log.Fatalf/os.Exit(1) vanish
	// silently ("it does not open"). See crashlog.go + startup_windows.go.
	cl := initCrashLog()
	boot.mark("crashlog")
	defer cl.Close()
	defer func() {
		if r := recover(); r != nil {
			cl.writePanic(r)
			// Issue #36: file a problem report (pending on disk;
			// drained on the next launch if the process dies now).
			reporting.Enqueue(reporting.TypePanic,
				fmt.Sprintf("panic in the main goroutine: %v", r),
				string(debug.Stack()), nil)
			notifyError(cl, nil, fmt.Errorf("panic during startup: %v", r), true)
			os.Exit(1)
		}
	}()

	// Pre-flight the WebView2 runtime; offer a guided install when it is
	// missing instead of dying silently (older / LTSC Windows).
	if !ensureWebView2(cl) {
		return
	}
	boot.mark("webview2_check")

	// Issue #32: own single-instance guard with zombie recovery, BEFORE any
	// Wails machinery. When a healthy instance is already running it is
	// woken (it will show its window) and we exit; when the holder is
	// unresponsive it is terminated and we take over. Never silently, and
	// never forever.
	// Issue #89: when the holder cannot be terminated at all (an elevated
	// or cross-session instance), the user chooses — retry, continue
	// without the lock, or abort — instead of a fatal dialog that leaves
	// them with no app at all.
	// One-click import (#172): the OS hands the scheme URL as argv[1].
	// Either forward it to the running instance (its notification carries
	// it) or import it once our own services are up.
	schemeURL := extractSchemeURL(os.Args)
	if schemeURL != "" {
		singleinstance.SetForwardURL(schemeURL)
	}

	if err := singleinstance.Acquire(); err != nil {
		if errors.Is(err, singleinstance.ErrAlreadyRunning) {
			cl.Printf("NeuroRift is already running; asked it to show its window — exiting")
			return
		}
		if errors.Is(err, singleinstance.ErrLockHeld) {
			err = recoverSingleInstance(cl, err)
		}
		if err != nil {
			if errors.Is(err, singleinstance.ErrAlreadyRunning) {
				cl.Printf("NeuroRift is already running; asked it to show its window — exiting")
				return
			}
			if errors.Is(err, singleinstance.ErrUserAborted) {
				// Issue #185: the user pressed Abort on the recovery dialog —
				// a decision, not a defect. No fatal report (those auto-filed
				// spurious GitHub issues), no second dialog; the crash log
				// already holds the details.
				return
			}
			startupFatal(cl, nil, fmt.Errorf("single-instance: %w", err))
		}
	}
	boot.mark("single_instance")
	armBootWatchdog(cl)

	container, err := NewContainer()
	if err != nil {
		startupFatal(cl, nil, fmt.Errorf("startup failed: %w", err))
	}
	boot.mark("container")

	lc := &lifecycle{c: container, cl: cl, schemeURL: schemeURL}
	app := application.New(application.Options{
		Name:        nr.AppName,
		Description: "A fast, modern proxy cockpit powered by mihomo",
		Icon:        trayIcon,
		// Wails system messages (incl. platform info) go to our log.
		Logger: container.Log,
		// Surface Wails errors: fatal ones as a dialog (Wails exits
		// right after), non-fatal ones once per unique message.
		ErrorHandler: func(err error) {
			var fe *application.FatalError
			if errors.As(err, &fe) {
				// Issue #36: fatal runtime errors are exactly the
				// "it just died" class that must be reported.
				reporting.Enqueue(reporting.TypeFatal,
					fmt.Sprintf("fatal runtime error: %v", err),
					"", nil)
			}
			notifyError(cl, container.Log, err, errors.As(err, &fe))
		},
		Services: []application.Service{
			application.NewService(lc), // startup/shutdown hooks first
			application.NewService(&AppService{c: container}),
			application.NewService(&CoreService{c: container}),
			application.NewService(&ProxyService{c: container}),
			application.NewService(&ProfileService{c: container}),
			application.NewService(&SettingsService{c: container}),
			application.NewService(&TestService{c: container}),
			application.NewService(&SysService{c: container}),
			application.NewService(&UpdateService{c: container}),
			application.NewService(&ReportService{c: container}),
			application.NewService(&BackupService{c: container}),    // one-file backup (#132)
			application.NewService(&DiscoveryService{c: container}), // LAN proxies (#181)
			application.NewService(&GeoService{}),                   // static country dataset (#122)
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		// SingleInstance is INTENTIONALLY not set (issue #32): Wails' Windows
		// implementation cannot notify its own message-only window and blocks
		// forever against a hung instance. internal/singleinstance replaces it.
	})
	lc.app = app
	boot.mark("wails_init")

	geo := restoreWindowGeometry(container)
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  nr.AppName,
		Width:  geo.width,
		Height: geo.height,
		// #128: Wails v3.1.0 does not enforce MinWidth/MinHeight for frameless
		// windows on Windows — enforceMinSize (windowgeometry.go) is the live,
		// layout-aware guard (compact 340×520, desktop 880×560). These options
		// stay at the compact floor for platforms that do honour them.
		MinWidth:         minCompactWidth,
		MinHeight:        minCompactHeight,
		URL:              "/",
		BackgroundColour: application.NewRGB(10, 12, 18),
		Hidden:           startMinimized,
		// Issue #45: borderless Proton-style window — the custom TitleBar
		// (frontend/src/components/TitleBar.vue) owns the drag region and
		// window controls; Wails keeps native resize, snap and the Win 11
		// rounded corners + shadow (DisableFramelessWindowDecorations=false).
		Frameless: true,
		Windows: application.WindowsWindow{
			Theme: application.Dark,
		},
	})
	if geo.maximised {
		window.Maximise()
	} else if geo.position {
		window.SetPosition(geo.x, geo.y)
	}
	persistWindowGeometry(container, window)
	enforceMinSize(container, window)

	// Close-to-tray instead of quitting.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	// Used by the single-instance listener (issue #32): when a second
	// launch arrives while we are running (possibly hidden in tray),
	// restore and focus the main window.
	lc.showWindow = func() {
		window.Show()
		window.Focus()
	}
	lc.toggleWindow = func() {
		if window.IsVisible() {
			window.Hide()
		} else {
			window.Show()
			window.Focus()
		}
	}

	buildTray(app, container, window)

	if err := app.Run(); err != nil {
		startupFatal(cl, container.Log, fmt.Errorf("app error: %w", err))
	}
}

// extractSchemeURL returns argv[1] when it is a supported scheme URL (#172).
func extractSchemeURL(args []string) string {
	if len(args) < 2 {
		return ""
	}
	a := strings.TrimSpace(args[1])
	for _, p := range []string{"neurorift://", "clash://"} {
		if strings.HasPrefix(strings.ToLower(a), p) {
			return a
		}
	}
	return ""
}

// importSchemeURL parses and imports a scheme URL subscription (#172):
// neurorift://install-profile?url=<encoded> and, opt-in,
// clash://install-config?url=<encoded>.
func importSchemeURL(c *Container, raw string) {
	u, err := url.Parse(raw)
	if err != nil {
		c.Log.Warn("scheme import: unparsable url", "err", err)
		return
	}
	if u.Scheme == "clash" && !c.Settings.Get().URLScheme.ClashInstallOptIn {
		c.Log.Info("scheme import: clash:// ignored (opt-in disabled)")
		return
	}
	inner := u.Query().Get("url")
	if inner == "" {
		c.Log.Warn("scheme import: missing url parameter")
		return
	}
	name := "Imported " + time.Now().Format("2006-01-02 15:04")
	sum, err := (&ProfileService{c: c}).AddFromURL(inner, name, "", nil)
	if err != nil {
		c.Log.Warn("scheme import failed", "url", inner, "err", err)
		return
	}
	c.Log.Info("scheme import ok", "profile", sum.ID)
}

// applyHotkeys re-registers the global hotkeys from settings (#153).
func applyHotkeys(l *lifecycle) {
	s := l.c.Settings.Get()
	combos := map[platform.HotkeyID]string{
		platform.HotkeyToggleProxy: s.Hotkeys.ToggleProxy,
		platform.HotkeyToggleTUN:   s.Hotkeys.ToggleTun,
		platform.HotkeyShowHide:    s.Hotkeys.ShowHide,
		platform.HotkeyCycleMode:   s.Hotkeys.CycleMode,
	}
	_ = platform.ApplyHotkeys(s.Hotkeys.Enable, combos, func(id platform.HotkeyID) {
		dispatchHotkey(l, id)
	})
}

// dispatchHotkey runs one hotkey action. It fires on a goroutine off the
// pump thread; a panic here must never take the process down.
func dispatchHotkey(l *lifecycle, id platform.HotkeyID) {
	defer func() {
		if r := recover(); r != nil {
			l.c.Log.Error("hotkey action panicked", "id", id, "panic", r)
		}
	}()
	switch id {
	case platform.HotkeyToggleProxy:
		mode := l.c.Settings.Get().ProxyMode
		next := "system"
		if mode == "system" {
			next = "off"
		}
		_ = (&SysService{c: l.c}).SetProxyMode(next)
	case platform.HotkeyToggleTUN:
		s := l.c.Settings.Get()
		s.Tun.Enable = !s.Tun.Enable
		_, _ = l.c.Settings.Replace(s)
	case platform.HotkeyShowHide:
		l.toggleWindow()
	case platform.HotkeyCycleMode:
		next := map[string]string{
			"rule": "global", "global": "direct", "direct": "rule",
		}[l.c.Settings.Get().Mode]
		if next != "" {
			_ = (&ProxyService{c: l.c}).SetMode(next)
		}
	}
}

// hasFlag reports whether a CLI flag is present.
func hasFlag(f string) bool {
	for _, a := range os.Args[1:] {
		if a == f || strings.HasPrefix(a, f+"=") {
			return true
		}
	}
	return false
}

// forwardEvents pipes internal bus events into the webview.
func forwardEvents(c *Container, app *application.App) {
	ctx := c.ctx
	fwd := func(topic string) {
		c.Bus.Subscribe(ctx, topic, func(_ string, payload any) {
			app.Event.Emit(topic, payload)
		})
	}
	for _, topic := range []string{
		nr.EventCoreStatus, nr.EventCoreDownload, nr.EventCoreConsole,
		nr.EventProfilesList, nr.EventSubProgress, nr.EventLatencyResults,
		nr.EventSpeedProgress, nr.EventSpeedDone, nr.EventFailover,
		nr.EventTraffic, nr.EventConnections, nr.EventLogsCore,
		nr.EventSettingsChanged, nr.EventGroupsRefresh,
		// Issue #41: these three were missing from the forwarding list —
		// self-update progress, crash-loop alerts and report state changes
		// never reached the webview.
		nr.EventAppUpdate, nr.EventCoreCrashLoop, nr.EventReportsChanged,
		// Issue #184: tell the user the engine fell back to safe mode.
		nr.EventEngineSafeMode,
		// Issue #47: system-proxy guard actions (re-apply / kill-switch).
		nr.EventProxyGuard,
		// Issue #15: proxy mode switches keep tray + Settings in sync.
		nr.EventProxyMode,
		// Issue #181: proxies found on the local network.
		nr.EventDiscovery,
	} {
		fwd(topic)
	}
}

// installBridges wires the runtime-dependent helpers.
func installBridges(app *application.App) {
	clipboardTextFn = func() (string, bool) {
		return app.Clipboard.Text()
	}
	openPathFn = func(p string) error { return app.Browser.OpenFile(p) }
	openURLFn = func(u string) error { return app.Browser.OpenURL(u) }
	pickFileFn = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Import profile").
			CanChooseFiles(true).
			CanChooseDirectories(false).
			// Clash/mihomo YAML, sing-box JSON and wg-quick WireGuard
			// confs are all accepted by the same import pipeline; QR
			// images (PNG/JPEG) are decoded and imported too (#102).
			AddFilter("Profile configs", "*.yaml;*.yml;*.json;*.conf").
			AddFilter("QR images", "*.png;*.jpg;*.jpeg").
			AddFilter("All files", "*").
			PromptForSingleSelection()
	}
	pickSaveFn = func() (string, error) {
		return app.Dialog.SaveFile().
			SetFilename("neurorift-backup.zip").
			AddFilter("Backup archives", "*.zip").
			CanCreateDirectories(true).
			PromptForSingleSelection()
	}
	pickZipFn = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Restore NeuroRift backup").
			CanChooseFiles(true).
			CanChooseDirectories(false).
			AddFilter("Backup archives", "*.zip").
			PromptForSingleSelection()
	}
	pickBackupFn = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Import NeuroRift one-file backup").
			CanChooseFiles(true).
			CanChooseDirectories(false).
			AddFilter("NeuroRift backups", "*.nrbackup;*.json").
			PromptForSingleSelection()
	}
	autostartOnFn = func(args []string) error {
		return app.Autostart.EnableWithOptions(application.AutostartOptions{
			Arguments: args,
		})
	}
	autostartOffFn = func() error { return app.Autostart.Disable() }
	autostartIsOnFn = func() (bool, error) { return app.Autostart.IsEnabled() }
	quitFn = func() { app.Quit() }
}

// buildTray creates the system tray icon with its menu.
func buildTray(app *application.App, c *Container, window *application.WebviewWindow) {
	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip(nr.AppName)

	menu := app.NewMenu()
	menu.Add("Show NeuroRift").OnClick(func(*application.Context) {
		window.Show()
		window.Focus()
	})

	menu.AddSeparator()
	// OS proxy mode (#15): three mutually exclusive states; the radios
	// re-sync whenever the backend emits proxy:mode (UI and tray stay
	// consistent no matter who flipped the switch).
	proxyMenu := menu.AddSubmenu("Proxy")
	proxyOff := proxyMenu.AddRadio("Off", true)
	proxySys := proxyMenu.AddRadio("System Proxy", false)
	proxyPAC := proxyMenu.AddRadio("PAC", false)
	setProxyMode := func(mode string) func(*application.Context) {
		return func(*application.Context) {
			// EventProxyMode is emitted on the bus and forwarded to the
			// webview; the tray radios re-sync via the subscription below.
			_ = (&SysService{c: c}).SetProxyMode(mode)
		}
	}
	proxyOff.OnClick(setProxyMode("off"))
	proxySys.OnClick(setProxyMode("system"))
	proxyPAC.OnClick(setProxyMode("pac"))
	c.Bus.Subscribe(context.Background(), nr.EventProxyMode, func(_ string, payload any) {
		ps, ok := payload.(ProxyModeState)
		if !ok {
			return
		}
		proxyOff.SetChecked(ps.Mode == "off" || ps.Mode == "")
		proxySys.SetChecked(ps.Mode == "system")
		proxyPAC.SetChecked(ps.Mode == "pac")
	})
	// The startup PAC restore (#15) emits proxy:mode before the tray
	// exists — sync the radios from settings once here.
	switch c.Settings.Get().ProxyMode {
	case "pac":
		proxyPAC.SetChecked(true)
		proxyOff.SetChecked(false)
	case "system":
		proxySys.SetChecked(true)
		proxyOff.SetChecked(false)
	}

	modeMenu := menu.AddSubmenu("Mode")
	ruleItem := modeMenu.AddRadio("Rule", true)
	globalItem := modeMenu.AddRadio("Global", false)
	directItem := modeMenu.AddRadio("Direct", false)
	setMode := func(mode string) func(*application.Context) {
		return func(*application.Context) {
			if err := (&ProxyService{c: c}).SetMode(mode); err == nil {
				app.Event.Emit("tray:mode", mode)
			}
		}
	}
	ruleItem.OnClick(setMode("rule"))
	globalItem.OnClick(setMode("global"))
	directItem.OnClick(setMode("direct"))

	menu.AddSeparator()
	quitItem := menu.Add("Quit")
	quitItem.OnClick(func(*application.Context) {
		app.Quit()
	})

	tray.SetMenu(menu)
	tray.OnClick(func() {
		if window.IsVisible() {
			window.Hide()
		} else {
			window.Show()
			window.Focus()
		}
	})

	// Reflect engine state on the tray icon.
	//
	// ISSUE #32: this subscription MUST NOT use c.ctx — buildTray runs
	// before app.Run(), while c.ctx is only assigned inside
	// lifecycle.ServiceStartup. The nil ctx used to spawn a goroutine
	// calling Done() on a nil interface, killing the whole process
	// silently right after Wails logged "Platform Info" (invisible in
	// -H windowsgui builds — no window, no dialog, no crash log).
	// The tray lives for the whole process lifetime, so an
	// app-lifetime context is the correct scope here anyway.
	c.Bus.Subscribe(context.Background(), nr.EventCoreStatus, func(_ string, payload any) {
		if st, ok := payload.(engine.Status); ok {
			if st.State == nr.CoreRunning {
				tray.SetIcon(trayIcon)
			} else {
				tray.SetIcon(trayIconOff)
			}
		}
	})
}
