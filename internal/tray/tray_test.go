package tray

// Unit coverage for the tray projections (issue #201). The Wails menu
// objects themselves are integration territory (Windows-specific); what
// must hold everywhere is the pure projection layer: which groups and
// profiles reach the tray, in which order, with which checked state.

import "testing"

func TestVisibleGroups(t *testing.T) {
	groups := []GroupView{
		{Name: "Node Select", Now: "Tokyo 01", Nodes: []string{"Tokyo 01", "Singapore 02"}},
		{Name: "Internal", Now: "x", Nodes: []string{"x"}, Hidden: true},
		{Name: "Auto Select", Now: "", Nodes: []string{"Tokyo 01"}},
		{Name: "Empty", Now: "", Nodes: nil},
	}

	rows := VisibleGroups(groups)

	if len(rows) != 2 {
		t.Fatalf("want 2 visible groups, got %d: %+v", len(rows), rows)
	}
	if rows[0].Name != "Node Select" || rows[0].Now != "Tokyo 01" || len(rows[0].Nodes) != 2 {
		t.Errorf("Node Select projection wrong: %+v", rows[0])
	}
	if rows[1].Name != "Auto Select" {
		t.Errorf("Auto Select must stay (Hidden=false, non-empty), got %+v", rows[1])
	}
}

func TestVisibleGroups_EmptyInput(t *testing.T) {
	// Core down / no groups: the projection is empty and the caller skips
	// the whole submenu — never a submenu with zero children.
	if rows := VisibleGroups(nil); len(rows) != 0 {
		t.Fatalf("want 0 rows for nil input, got %d", len(rows))
	}
}

func TestVisibleGroups_NodeNameOrder(t *testing.T) {
	groups := []GroupView{{Name: "G", Now: "b", Nodes: []string{"a", "b", "c"}}}
	rows := VisibleGroups(groups)
	if len(rows) != 1 || len(rows[0].Nodes) != 3 {
		t.Fatalf("projection lost members: %+v", rows)
	}
	// Node order is the core's order — the tray must not reorder.
	if rows[0].Nodes[0] != "a" || rows[0].Nodes[1] != "b" || rows[0].Nodes[2] != "c" {
		t.Errorf("node order changed: %v", rows[0].Nodes)
	}
	if rows[0].Now != "b" {
		t.Errorf("current node lost: %q", rows[0].Now)
	}
}

func TestProfileRows(t *testing.T) {
	ps := []ProfileView{
		{ID: "p1", Name: "Main sub"},
		{ID: "p2", Name: "Backup sub"},
		{ID: "p3", Name: "Static YAML"},
	}

	rows := ProfileRows(ps, "p2")

	if len(rows) != 3 {
		t.Fatalf("want 3 rows, got %d", len(rows))
	}
	if rows[0].Active || !rows[1].Active || rows[2].Active {
		t.Errorf("active flag wrong: %+v", rows)
	}
	// Manager order preserved — the tray must not reorder profiles.
	if rows[0].Name != "Main sub" || rows[1].Name != "Backup sub" || rows[2].Name != "Static YAML" {
		t.Errorf("profile order changed: %+v", rows)
	}
}

func TestProfileRows_NoActive(t *testing.T) {
	rows := ProfileRows([]ProfileView{{ID: "p1", Name: "Main"}}, "")
	if rows[0].Active {
		t.Errorf("no active id must mean no checked row: %+v", rows)
	}
}

func TestProfileRows_Empty(t *testing.T) {
	if rows := ProfileRows(nil, "x"); len(rows) != 0 {
		t.Fatalf("want 0 rows for nil profiles, got %d", len(rows))
	}
}

func TestLabelsFor(t *testing.T) {
	en := LabelsFor("en")
	if en.Show != "Show NeuroRift" || en.Tun != "TUN mode" || en.Groups != "Groups" || en.Profiles != "Profiles" {
		t.Errorf("en labels wrong: %+v", en)
	}
	fa := LabelsFor("fa")
	if fa.Show == "" || fa.Tun == "" || fa.Groups == "" || fa.Profiles == "" || fa.Quit == "" {
		t.Errorf("fa labels incomplete: %+v", fa)
	}
	// Unset/unknown languages must fall back to English, not empty strings.
	if LabelsFor("de").Show != en.Show {
		t.Errorf("unknown language must fall back to en")
	}
	if LabelsFor("").Show != en.Show {
		t.Errorf("empty language must fall back to en")
	}
}
