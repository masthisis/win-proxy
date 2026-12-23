package main

// tray.go — the system tray menu (issue #201: Clash Verge Rev / FlClash /
// v2rayN tray parity). Before this file the tray was a static menu with
// proxy-mode and core-mode radios only; the controls owners actually use
// dozens of times a day — TUN, "pick another node", "swap subscription" —
// required opening the cockpit window.
//
// What ships here:
//   - TUN checkbox: the exact hotkey path (flip Tun.Enable + Settings.Replace),
//     so config regeneration and core restart behave identically.
//   - Profiles submenu: radio per profile, checked = active; click switches.
//   - Groups submenu: one submenu per visible group from the live core API,
//     radio per node, checked = the group's current node; click selects it.
//     Omitted entirely while the core is down — stale node lists never show.
//
// Concurrency model (matters — read before editing):
//   - Every bus subscription funnels into scheduleRebuild, which debounces
//     (300 ms trailing) and runs the rebuild on its own goroutine.
//   - The rebuild gathers data OFF the main thread: ProxyService.GetGroups /
//     GetMode are HTTP calls into the core; running them under
//     application.InvokeSync would stall the UI thread for the API timeout
//     whenever the core is slow or wedged.
//   - Menu items are plain Go structs until tray.SetMenu swaps them in —
//     SystemTray.SetMenu internally marshals onto the main thread
//     (InvokeSync, wails v3.1.0 systemtray.go), so building the menu on a
//     worker goroutine and calling SetMenu is safe. This is the same
//     mechanism the pre-#201 code relied on for SetChecked from bus
//     goroutines.
//   - The radio checkmarks are always rebuilt from live state (settings +
//     core API), never mutated in place from event handlers — one source of
//     truth, no drift between tray and cockpit.
//
// The pure projection layer (labels en/fa, group/profile filtering and
// ordering) lives in internal/tray so `go test ./internal/...` covers it on
// every platform; this file is the Wails-aware consumer.

import (
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/tray"
)

// trayDebounce collapses event bursts (a subscription update emits
// profiles:changed + settings:changed + several core:status transitions
// within milliseconds) into a single rebuild.
const trayDebounce = 300 * time.Millisecond

// trayMenu owns the tray menu lifecycle: data snapshots, debounced rebuilds
// and the SetMenu swap. One instance lives for the whole process (built in
// main.go's buildTray).
type trayMenu struct {
	app    *application.App
	tray   *application.SystemTray
	window *application.WebviewWindow
	c      *Container

	mu    sync.Mutex
	timer *time.Timer
}

func (t *trayMenu) scheduleRebuild() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(trayDebounce, t.rebuild)
}

// rebuild snapshots state and swaps the whole menu. Safe from any
// goroutine; see the concurrency notes in the file header.
func (t *trayMenu) rebuild() {
	s := t.c.Settings.Get()
	labels := tray.LabelsFor(s.Language)

	// Data gathering off the main thread: GetGroups/GetMode are HTTP calls
	// to the core. Any failure simply drops the affected section — the tray
	// must stay usable even with the core wedged (never block, never panic).
	mode := s.Mode
	if m, err := (&ProxyService{c: t.c}).GetMode(); err == nil && m != "" {
		mode = m
	}
	var groups []tray.GroupRow
	if g, err := (&ProxyService{c: t.c}).GetGroups(); err == nil {
		views := make([]tray.GroupView, 0, len(g))
		for _, gu := range g {
			nodes := make([]string, 0, len(gu.All))
			for _, n := range gu.All {
				nodes = append(nodes, n.Name)
			}
			views = append(views, tray.GroupView{Name: gu.Name, Now: gu.Now, Nodes: nodes, Hidden: gu.Hidden})
		}
		groups = tray.VisibleGroups(views)
	}
	profiles := t.c.Profiles.List()
	views := make([]tray.ProfileView, 0, len(profiles))
	for _, p := range profiles {
		views = append(views, tray.ProfileView{ID: p.ID, Name: p.Name})
	}
	activeID := t.c.Profiles.ActiveID()
	pmode := (&SysService{c: t.c}).GetProxyMode()

	t.tray.SetMenu(t.buildMenu(trayState{
		labels:    labels,
		tunOn:     s.Tun.Enable,
		coreMode:  mode,
		proxyMode: pmode.Mode,
		groups:    groups,
		profiles:  tray.ProfileRows(views, activeID),
	}))
}

// trayState is everything buildMenu needs, fully resolved before any Wails
// object is created (the tested pure projections in internal/tray feed
// this).
type trayState struct {
	labels    tray.Labels
	tunOn     bool
	coreMode  string
	proxyMode string
	groups    []tray.GroupRow
	profiles  []tray.ProfileRow
}

func (t *trayMenu) buildMenu(st trayState) *application.Menu {
	menu := t.app.NewMenu()

	menu.Add(st.labels.Show).OnClick(func(*application.Context) {
		t.window.Show()
		t.window.Focus()
	})

	// TUN (issue #201): same toggle semantics as the ctrl+alt+t hotkey —
	// no elevation pre-check here either; the engine surfaces the failure
	// and Settings.vue keeps its form-level guard.
	tun := menu.AddCheckbox(st.labels.Tun, st.tunOn)
	tun.OnClick(func(*application.Context) {
		s := t.c.Settings.Get()
		s.Tun.Enable = !s.Tun.Enable
		_, _ = t.c.Settings.Replace(s) // settings:changed → rebuild syncs the checkmark
	})

	menu.AddSeparator()

	proxyMenu := menu.AddSubmenu(st.labels.Proxy)
	proxyItems := map[string]*application.MenuItem{}
	proxyItems["off"] = proxyMenu.AddRadio(st.labels.Off, st.proxyMode == "off" || st.proxyMode == "")
	proxyItems["system"] = proxyMenu.AddRadio(st.labels.System, st.proxyMode == "system")
	proxyItems["pac"] = proxyMenu.AddRadio(st.labels.PAC, st.proxyMode == "pac")
	for _, mode := range []string{"off", "system", "pac"} {
		m := mode
		proxyItems[m].OnClick(func(*application.Context) {
			_ = (&SysService{c: t.c}).SetProxyMode(m) // proxy:mode → rebuild
		})
	}

	modeMenu := menu.AddSubmenu(st.labels.Mode)
	modeItems := map[string]*application.MenuItem{}
	modeItems["rule"] = modeMenu.AddRadio(st.labels.Rule, st.coreMode == "rule")
	modeItems["global"] = modeMenu.AddRadio(st.labels.Global, st.coreMode == "global")
	modeItems["direct"] = modeMenu.AddRadio(st.labels.Direct, st.coreMode == "direct")
	for _, mode := range []string{"rule", "global", "direct"} {
		m := mode
		modeItems[m].OnClick(func(*application.Context) {
			// Same emit as the pre-#201 menu: the cockpit listens on
			// tray:mode and syncs its own state.
			if err := (&ProxyService{c: t.c}).SetMode(m); err == nil {
				t.app.Event.Emit(nr.EventTrayMode, m)
			}
		})
	}

	if len(st.profiles) > 0 {
		profileMenu := menu.AddSubmenu(st.labels.Profiles)
		for _, p := range st.profiles {
			row := p
			item := profileMenu.AddRadio(row.Name, row.Active)
			item.OnClick(func(*application.Context) {
				_ = (&ProfileService{c: t.c}).SetActive(row.ID) // profiles:changed → rebuild
			})
		}
	}

	if len(st.groups) > 0 {
		groupsMenu := menu.AddSubmenu(st.labels.Groups)
		for _, g := range st.groups {
			row := g
			sub := groupsMenu.AddSubmenu(row.Name)
			for _, name := range row.Nodes {
				node := name
				sub.AddRadio(node, node == row.Now).OnClick(func(*application.Context) {
					// SelectProxy is a live core API call (no config reload,
					// no groups:refresh) — rebuild directly to move the
					// checkmark.
					if err := (&ProxyService{c: t.c}).SelectProxy(row.Name, node); err == nil {
						t.scheduleRebuild()
					}
				})
			}
		}
	}

	menu.AddSeparator()
	menu.Add(st.labels.Quit).OnClick(func(*application.Context) {
		t.app.Quit()
	})

	return menu
}
