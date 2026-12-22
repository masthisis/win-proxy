package profile

// dataloss_test.go — regressions for issue #187: no restore or update may
// lose a profile's content.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func mustRead(t *testing.T, m *Manager, id string) string {
	t.Helper()
	p, ok := m.Get(id)
	if !ok {
		t.Fatalf("profile %s is gone", id)
	}
	content, err := m.readMaterialized(&p)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestRestoreIntoSameStoreKeepsFiles(t *testing.T) {
	ctx := context.Background()
	m := newStoreForTest(t)
	kept, err := m.AddFromText(ctx, testClashYAML, "Kept")
	if err != nil {
		t.Fatal(err)
	}
	arch, err := m.ExportBackup(nil)
	if err != nil {
		t.Fatal(err)
	}
	later, err := m.AddFromText(ctx, testSSLink, "Later")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RestoreBackup(ctx, arch); err != nil {
		t.Fatal(err)
	}
	if mustRead(t, m, kept.ID) == "" {
		t.Fatal("restored profile lost its content")
	}
	if _, err := os.Stat(m.ProviderPathFor(later.ID)); !os.IsNotExist(err) {
		t.Fatalf("file of a replaced profile must be gone, stat err = %v", err)
	}
}

func TestRestoreRefusesUnusableBackup(t *testing.T) {
	ctx := context.Background()
	for name, entry := range map[string]BackupEntry{
		"unreadable content": {Profile: Profile{ID: "aabbccdd", Name: "x", Kind: KindClash}, Content: "garbage"},
		"id escapes the dir": {Profile: Profile{ID: "../../evil", Name: "x", Kind: KindClash}, Content: testClashYAML},
	} {
		t.Run(name, func(t *testing.T) {
			m := newStoreForTest(t)
			mine, err := m.AddFromText(ctx, testClashYAML, "Mine")
			if err != nil {
				t.Fatal(err)
			}
			arch, err := m.ExportBackup(nil)
			if err != nil {
				t.Fatal(err)
			}
			arch.Profiles = []BackupEntry{entry}
			if _, err := m.RestoreBackup(ctx, arch); err == nil {
				t.Fatal("restore must be refused")
			}
			if mustRead(t, m, mine.ID) == "" {
				t.Fatal("existing profile lost its content")
			}
		})
	}
}

// A registry from a restored zip may carry any ID; IDs become file paths.
func TestLoadDropsUnsafeIDs(t *testing.T) {
	m := newStoreForTest(t)
	m.reg.Profiles = []Profile{{ID: "../../evil", Name: "bad"}, {ID: "aabbccdd", Name: "good"}}
	if err := m.store.Save(m.reg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(m.store.Path())
	again := NewManager(m.store.Path(), filepath.Join(dir, "providers"), filepath.Join(dir, "clash"), m.bus, m.settings, m.log)
	if l := again.List(); len(l) != 1 || l[0].ID != "aabbccdd" {
		t.Fatalf("profiles = %+v", l)
	}
}

func TestUpdateFollowsFormatSwitch(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, before, after string
		want                Kind
	}{
		{"clash to links", testClashYAML, testSSLink, KindNodes},
		{"links to clash", testSSLink, testClashYAML, KindClash},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body atomic.Value
			body.Store(tc.before)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body.Load().(string)))
			}))
			defer srv.Close()
			m := newStoreForTest(t)
			p, err := m.AddFromURL(ctx, srv.URL, "Sub", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			body.Store(tc.after)
			got, err := m.Update(ctx, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Kind != tc.want || got.NodeCount != 1 {
				t.Fatalf("after switch: kind=%s nodes=%d, want %s with 1 node", got.Kind, got.NodeCount, tc.want)
			}
			if mustRead(t, m, p.ID) == "" {
				t.Fatal("profile content is empty")
			}
			if names, err := m.NodeNames(p.ID); err != nil || len(names) != 1 {
				t.Fatalf("nodes = %v, err = %v", names, err)
			}
			if err := m.Remove(ctx, p.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
