package profile

// reset_test.go: Factory Reset clears the registry, the materialized
// provider files and the raw clash documents, then reapplies (owner order
// 2026-12-21: the user must always be able to reach a clean-install state).

import (
	"context"
	"os"
	"testing"
)

func TestManagerReset_WipesEverything(t *testing.T) {
	ctx := context.Background()
	m := newStoreForTest(t)
	pClash, err := m.AddFromText(ctx, testClashYAML, "Clashy")
	if err != nil {
		t.Fatal(err)
	}
	pNodes, err := m.AddFromText(ctx, testSSLink, "Noder")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetActive(ctx, pClash.ID); err != nil {
		t.Fatal(err)
	}
	providerFile := m.ProviderPathFor(pNodes.ID)
	clashFile := m.ClashPathFor(pClash.ID)
	if _, err := os.Stat(providerFile); err != nil {
		t.Fatal("provider file missing before reset:", err)
	}
	if _, err := os.Stat(clashFile); err != nil {
		t.Fatal("clash file missing before reset:", err)
	}

	if err := m.Reset(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}

	if got := m.List(); len(got) != 0 {
		t.Errorf("registry not empty after reset: %d profiles", len(got))
	}
	if m.ActiveID() != "" {
		t.Errorf("active id not cleared: %q", m.ActiveID())
	}
	if _, err := os.Stat(providerFile); !os.IsNotExist(err) {
		t.Errorf("provider file survived reset: %s", providerFile)
	}
	if _, err := os.Stat(clashFile); !os.IsNotExist(err) {
		t.Errorf("clash file survived reset: %s", clashFile)
	}
}
