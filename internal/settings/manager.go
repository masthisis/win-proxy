package settings

import (
	"log/slog"
	"sync"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/xjson"
)

// Manager owns the settings document.
//
// DESIGN: thread-safe Facade over the xjson Store; consumers subscribe to
// nr.EventSettingsChanged on the bus instead of polling.
type Manager struct {
	store *xjson.Store[Settings]
	bus   *bus.Bus
	log   *slog.Logger

	writeMu sync.Mutex // held across read-modify-save, so writers queue up

	mu  sync.RWMutex // guards cur only; readers never wait for the disk
	cur Settings
}

// NewManager loads settings from path (or defaults when absent) and derives
// a controller secret when missing.
func NewManager(path string, b *bus.Bus, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	m := &Manager{store: xjson.NewStore[Settings](path), bus: b, log: log}
	cur := m.store.LoadOrDefault(Default())
	if cur.ControllerSecret == "" {
		cur.ControllerSecret = randomSecret()
	}
	// Migration (#13): settings files written before the self-updater have
	// no updates block -> zero value would silently disable update checks
	// for existing installs; apply the default instead. (A user who later
	// sets both toggles false re-opts out on the next save.)
	if cur.Updates == (Updates{}) {
		cur.Updates = Default().Updates
	}
	// Migration (#36): settings files written before problem reporting have
	// no reporting block -> zero value would silently disable auto-reports
	// for existing installs; apply the default instead (opt-out on save).
	if cur.Reporting == (Reporting{}) {
		cur.Reporting = Default().Reporting
	}
	// Migration (#131): the flat bypassCN bool (#96) becomes the
	// routing.bypass list — an existing China bypass keeps working
	// unchanged. Runs before validate(), which then clears the dead
	// flag so it is never re-read (an all-off list is final).
	if len(cur.Routing.Bypass) == 0 && cur.BypassCN {
		cur.Routing.Bypass = []string{"cn"}
	}
	cur.validate()
	m.cur = cur
	return m
}

// Get returns a copy of the current settings.
func (m *Manager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cur
}

// Replace validates and persists a whole settings document, then emits
// settings:changed. Returns the sanitized document actually stored.
//
// It overwrites every field, so code that changes only some of them must use
// Update: otherwise it undoes edits made since it read the document.
func (m *Manager) Replace(next Settings) (Settings, error) {
	_, saved, err := m.Update(func(s *Settings) { *s = next })
	return saved, err
}

// Update applies change to the current settings as one step, then validates,
// persists and emits settings:changed. It returns the documents before and
// after. When the save fails nothing changes and both are the old one.
//
// change gets a shallow copy: assign new slices and maps, never modify the
// existing ones. It must not call back into the manager.
func (m *Manager) Update(change func(*Settings)) (prev, saved Settings, err error) {
	prev, next, err := m.write(change)
	if err != nil {
		m.log.Error("settings save failed", "err", err)
		return prev, prev, err
	}
	m.log.Info("settings updated",
		"configReload", NeedsConfigReload(prev, next),
		"coreRestart", NeedsCoreRestart(prev, next))
	m.bus.Emit(nr.EventSettingsChanged, nil)
	return prev, next, nil
}

func (m *Manager) write(change func(*Settings)) (prev, next Settings, err error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	prev = m.Get()
	next = prev
	change(&next)
	next.validate()
	if err := m.store.Save(next); err != nil {
		return prev, prev, err
	}
	m.mu.Lock()
	m.cur = next
	m.mu.Unlock()
	return prev, next, nil
}

// ResetToDefaults restores the factory settings document (factory reset
// support). Validates, persists and emits settings:changed like Replace.
func (m *Manager) ResetToDefaults() (Settings, error) {
	return m.Replace(Default())
}
