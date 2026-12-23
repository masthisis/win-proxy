// Package tray holds the system-tray menu model (issue #201: Clash Verge
// Rev / FlClash / v2rayN tray parity — TUN toggle, per-group node switching
// and profile switching directly from the tray).
//
// This package is deliberately Wails-free: the pure projection layer —
// which groups/profiles reach the tray, in which order, with which checked
// state, and the en/fa label table — lives here so `go test ./internal/...`
// covers it on every platform. The Wails-aware menu construction that
// consumes these projections stays in the root package (tray.go there).
package tray

// Labels is the tray string table. English defaults; fa mirrors the
// cockpit translations (frontend/src/lib/i18n.ts) so the two surfaces
// agree.
type Labels struct {
	Show     string
	Tun      string
	Proxy    string
	Off      string
	System   string
	PAC      string
	Mode     string
	Rule     string
	Global   string
	Direct   string
	Profiles string
	Groups   string
	Quit     string
}

// LabelsFor resolves the tray strings for the configured UI language
// (settings.Language: "en" | "fa"). Unknown/empty values fall back to
// English — the tray must never render empty menu labels.
func LabelsFor(lang string) Labels {
	if lang == "fa" {
		return Labels{
			Show:     "نمایش NeuroRift",
			Tun:      "حالت TUN",
			Proxy:    "پروکسی",
			Off:      "خاموش",
			System:   "پروکسی سیستم",
			PAC:      "PAC",
			Mode:     "حالت",
			Rule:     "قاعده‌مند",
			Global:   "سراسری",
			Direct:   "مستقیم",
			Profiles: "پروفایل‌ها",
			Groups:   "گروه‌ها",
			Quit:     "خروج",
		}
	}
	return Labels{
		Show:     "Show NeuroRift",
		Tun:      "TUN mode",
		Proxy:    "Proxy",
		Off:      "Off",
		System:   "System proxy",
		PAC:      "PAC",
		Mode:     "Mode",
		Rule:     "Rule",
		Global:   "Global",
		Direct:   "Direct",
		Profiles: "Profiles",
		Groups:   "Groups",
		Quit:     "Quit",
	}
}

// GroupView is the subset of a proxy group the tray needs (converted from
// the engine snapshot by the caller).
type GroupView struct {
	Name   string
	Now    string
	Nodes  []string
	Hidden bool
}

// GroupRow is one group entry projected for the tray: groups the cockpit
// collapses (Hidden — internal/generated groups) never reach the tray, and
// a group with no members is skipped — a submenu with nothing to pick is
// noise. Node order is preserved exactly as the core reports it.
type GroupRow struct {
	Name  string
	Now   string
	Nodes []string
}

// VisibleGroups projects the engine's group snapshot for the tray. Core
// down / no groups → empty result; the caller skips the whole Groups
// submenu instead of rendering stale or empty state.
func VisibleGroups(groups []GroupView) []GroupRow {
	rows := make([]GroupRow, 0, len(groups))
	for _, g := range groups {
		if g.Hidden || len(g.Nodes) == 0 {
			continue
		}
		rows = append(rows, GroupRow{Name: g.Name, Now: g.Now, Nodes: g.Nodes})
	}
	return rows
}

// ProfileView is the subset of a profile the tray needs.
type ProfileView struct {
	ID   string
	Name string
}

// ProfileRow is one profile entry projected for the tray, in manager list
// order, with the active flag resolved once at build time.
type ProfileRow struct {
	ID     string
	Name   string
	Active bool
}

// ProfileRows projects the profile list for the tray. Order is preserved —
// the tray must not reorder what the cockpit shows. An empty activeID
// simply leaves every row unchecked (fresh installs before first
// activation).
func ProfileRows(ps []ProfileView, activeID string) []ProfileRow {
	rows := make([]ProfileRow, 0, len(ps))
	for _, p := range ps {
		rows = append(rows, ProfileRow{ID: p.ID, Name: p.Name, Active: p.ID == activeID})
	}
	return rows
}
