package profile

// reset.go — factory-reset support (owner order 2026-12-21: the user must
// always be able to return the app to a clean-install state, even when a
// broken profile is what breaks the engine).
//
// Reset wipes every profile, its materialized provider file and its raw
// clash document, clears the registry and reapplies the runtime config so
// the core falls back to the settings-only generated path immediately.

import (
	"context"
	"os"
)

// Reset removes all profiles and their on-disk artifacts.
func (m *Manager) Reset(ctx context.Context) error {
	m.mu.Lock()
	ids := make([]string, 0, len(m.reg.Profiles))
	for _, p := range m.reg.Profiles {
		ids = append(ids, p.ID)
	}
	m.reg = Registry{}
	err := m.store.Save(m.reg)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	for _, id := range ids {
		_ = os.Remove(m.paths.ProviderPath(id))
		_ = os.Remove(m.paths.ClashPath(id))
	}
	m.emitList()
	return m.reapply(ctx, "factory-reset")
}
