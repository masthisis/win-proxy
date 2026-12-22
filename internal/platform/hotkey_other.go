//go:build !windows

// hotkey_other.go — global hotkeys are Windows-first (#153); non-Windows
// builds compile with a no-op surface until their native registration
// (X11 global shortcuts / Carbon) lands.
package platform

import "log/slog"

// HotkeyID mirrors the Windows identifiers.
type HotkeyID int

const (
	HotkeyToggleProxy HotkeyID = 1
	HotkeyToggleTUN   HotkeyID = 2
	HotkeyShowHide    HotkeyID = 3
	HotkeyCycleMode   HotkeyID = 4
)

// ApplyHotkeys is a no-op outside Windows.
func ApplyHotkeys(enable bool, combos map[HotkeyID]string, onFire func(HotkeyID)) error {
	return nil
}

// StartHotkeyPump is a no-op outside Windows.
func StartHotkeyPump(onFire func(HotkeyID), log *slog.Logger) {}
