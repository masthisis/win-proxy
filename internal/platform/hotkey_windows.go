//go:build windows

// hotkey_windows.go — global OS hotkeys (#153) via user32
// RegisterHotKey/UnregisterHotKey. Registrations and the message pump run
// on ONE dedicated thread (Windows ties hotkeys to the thread that pumps
// their messages); fire callbacks are dispatched onto goroutines so UI work
// never blocks the pump.
package platform

import (
	"log/slog"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// HotkeyID identifies the four global hotkey actions.
type HotkeyID int

const (
	HotkeyToggleProxy HotkeyID = 1 // toggle the OS proxy lease
	HotkeyToggleTUN   HotkeyID = 2 // toggle TUN mode
	HotkeyShowHide    HotkeyID = 3 // show/hide the main window
	HotkeyCycleMode   HotkeyID = 4 // rule → global → direct
)

var (
	hkUser32 = windows.NewLazySystemDLL("user32.dll")

	procRegisterHotKey = hkUser32.NewProc("RegisterHotKey")
	procUnregisterHotK = hkUser32.NewProc("UnregisterHotKey")
	procGetMessageW    = hkUser32.NewProc("GetMessageW")
	procPostThreadMsgW = hkUser32.NewProc("PostThreadMessageW")
)

const (
	wmHotkey = 0x0312
	wmAppHk  = 0x8000 // WM_APP-range command message for the pump

	modAlt     = 0x0001
	modControl = 0x0002
	modShift   = 0x0004
	modWin     = 0x0008
	modNoRep   = 0x4000 // MOD_NOREPEAT (Vista+)
)

// hkCmd is one pump-thread command: (re)register or drop a hotkey.
type hkCmd struct {
	register bool
	id       HotkeyID
	mods     uint32
	vk       uint32
}

var (
	hkMu     sync.Mutex
	hkCmdCh  chan hkCmd
	hkFire   func(HotkeyID)
	hkThread uint32
)

// msg mirrors MSG (winuser.h) — only the fields we read are named.
type hkMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	ptX     int32
	ptY     int32
}

// ParseHotkeyCombo validates one combo string ("ctrl+alt+p") and returns
// the modifier mask + virtual-key code. "" = no combo.
func ParseHotkeyCombo(combo string) (mods, vk uint32, err error) {
	combo = strings.ToLower(strings.TrimSpace(combo))
	if combo == "" {
		return 0, 0, nil
	}
	parts := strings.Split(combo, "+")
	for _, m := range parts[:len(parts)-1] {
		switch m {
		case "ctrl":
			mods |= modControl
		case "alt":
			mods |= modAlt
		case "shift":
			mods |= modShift
		case "win":
			mods |= modWin
		default:
			return 0, 0, syscall.EINVAL
		}
	}
	if mods == 0 {
		return 0, 0, syscall.EINVAL // a bare letter would steal typing everywhere
	}
	key := parts[len(parts)-1]
	if len(key) != 1 {
		return 0, 0, syscall.EINVAL
	}
	c := key[0]
	switch {
	case c >= 'a' && c <= 'z':
		vk = 0x41 + uint32(c-'a') // 'A'..'Z'
	case c >= '0' && c <= '9':
		vk = 0x30 + uint32(c-'0') // '0'..'9'
	default:
		return 0, 0, syscall.EINVAL
	}
	return mods | modNoRep, vk, nil
}

// ApplyHotkeys (re)applies the global hotkey set (#153). Idempotent: the
// pump drops everything not in the new set. Safe to call repeatedly on
// settings changes. enable=false unregisters everything.
func ApplyHotkeys(enable bool, combos map[HotkeyID]string, onFire func(HotkeyID)) error {
	hkMu.Lock()
	defer hkMu.Unlock()

	if hkCmdCh == nil {
		return nil // pump never started; nothing registered either
	}
	if !enable {
		for id := HotkeyID(1); id <= 4; id++ {
			hkCmdCh <- hkCmd{register: false, id: id}
		}
		return nil
	}
	for id := HotkeyID(1); id <= 4; id++ {
		hkCmdCh <- hkCmd{register: false, id: id}
	}
	for id, combo := range combos {
		mods, vk, err := ParseHotkeyCombo(combo)
		if err != nil || vk == 0 {
			continue // invalid combos are dropped by settings validation already
		}
		hkCmdCh <- hkCmd{register: true, id: id, mods: mods, vk: vk}
	}
	hkFire = onFire
	return nil
}

// StartHotkeyPump launches the hotkey thread. Call once at startup (before
// ApplyHotkeys). onFire runs on its own goroutine per event.
func StartHotkeyPump(onFire func(HotkeyID), log *slog.Logger) {
	hkMu.Lock()
	if hkCmdCh != nil {
		hkMu.Unlock()
		return // already running
	}
	hkCmdCh = make(chan hkCmd, 16)
	hkFire = onFire
	hkMu.Unlock()

	ready := make(chan struct{})
	go func() {
		// The pump must own its thread: GetMessage-style loops only deliver
		// thread messages to the thread that calls GetMessage.
		hkMu.Lock()
		hkThread = windows.GetCurrentThreadId()
		ch := hkCmdCh
		hkMu.Unlock()
		close(ready)

		registered := map[HotkeyID]bool{}
		fire := func(id HotkeyID) {
			hkMu.Lock()
			f := hkFire
			hkMu.Unlock()
			if f != nil {
				go f(id)
			}
		}
		go func() {
			for cmd := range ch {
				if cmd.register {
					if registered[cmd.id] {
						procUnregisterHotK.Call(0, uintptr(cmd.id))
					}
					ret, _, _ := procRegisterHotKey.Call(0, uintptr(cmd.id), uintptr(cmd.mods), uintptr(cmd.vk))
					registered[cmd.id] = ret != 0
					if log != nil && ret == 0 {
						log.Warn("hotkey: registration failed", "id", cmd.id, "errno", syscall.GetLastError())
					}
				} else if registered[cmd.id] {
					procUnregisterHotK.Call(0, uintptr(cmd.id))
					delete(registered, cmd.id)
				}
			}
		}()
		for {
			var m hkMsg
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return // error or WM_QUIT: hotkeys die with the thread
			}
			if m.message == wmHotkey {
				fire(HotkeyID(m.wParam))
			}
		}
	}()
	<-ready
}
