//go:build windows

// Windows OS integration:
//   - system proxy: per-user Internet Settings registry + WinINet refresh so
//     changes apply immediately without re-logging in;
//   - elevation:    process token check (TUN mode requires admin).
//
// Autostart is handled by Wails' native AutostartManager (HKCU Run key).
package platform

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	internetSettingsPath          = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37
)

const noProxyBackend = "the Windows proxy settings are unavailable"

func osProxy() proxyBackend { return winINetProxy{} }

// winINetProxy is the per-user Internet Settings backend of the proxy lease
// (lease.go). Every write is followed by a WinINet refresh, so running
// programs notice it immediately.
type winINetProxy struct{}

// edit opens the settings key, runs f and refreshes WinINet.
func (winINetProxy) edit(f func(k registry.Key) error) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open internet settings: %w", err)
	}
	defer k.Close()
	if err := f(k); err != nil {
		return err
	}
	return notifyWinINet()
}

func (winINetProxy) get() (SysProxyState, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return SysProxyState{}, err
	}
	defer k.Close()
	// Absent values read as "" and 0: disabled.
	enable, _, _ := k.GetIntegerValue("ProxyEnable")
	server, _, _ := k.GetStringValue("ProxyServer")
	bypass, _, _ := k.GetStringValue("ProxyOverride")
	return SysProxyState{Enabled: enable == 1, Server: server, Bypass: bypass}, nil
}

func (w winINetProxy) preState() (SysProxyState, []ServiceSnapshot) {
	st, _ := w.get()
	return st, nil
}

func (w winINetProxy) apply(server, bypass string) error {
	return w.edit(func(k registry.Key) error {
		if err := k.SetStringValue("ProxyServer", server); err != nil {
			return err
		}
		if bypass != "" {
			if err := k.SetStringValue("ProxyOverride", bypass); err != nil {
				return err
			}
		}
		return k.SetDWordValue("ProxyEnable", 1)
	})
}

func (w winINetProxy) clear() error {
	return w.edit(func(k registry.Key) error { return k.SetDWordValue("ProxyEnable", 0) })
}

func (w winINetProxy) restore(snap *ProxySnapshot) error {
	cur, err := w.get()
	if err != nil {
		return err
	}
	return w.edit(func(k registry.Key) error {
		// PAC mode only switches the static proxy off and leaves its values.
		if snap.PrevEnabled || (snap.OurServer != "" && cur.Server == snap.OurServer) {
			if err := k.SetStringValue("ProxyServer", snap.PrevServer); err != nil {
				return err
			}
			if err := k.SetStringValue("ProxyOverride", snap.PrevBypass); err != nil {
				return err
			}
		}
		return k.SetDWordValue("ProxyEnable", boolDword(snap.PrevEnabled))
	})
}

func boolDword(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// pacGet reads AutoConfigURL ("" when no PAC is configured).
func (winINetProxy) pacGet() (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	url, _, err := k.GetStringValue("AutoConfigURL")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return url, err
}

func (w winINetProxy) pacSet(url string) error {
	return w.edit(func(k registry.Key) error {
		if url != "" {
			return k.SetStringValue("AutoConfigURL", url)
		}
		if err := k.DeleteValue("AutoConfigURL"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	})
}

// notifyWinINet pokes WinINet so the proxy change takes effect immediately.
func notifyWinINet() error {
	wininet, err := syscall.LoadDLL("wininet.dll")
	if err != nil {
		return err
	}
	defer wininet.Release()
	proc, err := wininet.FindProc("InternetSetOptionW")
	if err != nil {
		return err
	}
	r, _, err := proc.Call(0, uintptr(internetOptionSettingsChanged), 0, 0)
	if r == 0 {
		return fmt.Errorf("InternetSetOption(SETTINGS_CHANGED): %w", err)
	}
	r, _, err = proc.Call(0, uintptr(internetOptionRefresh), 0, 0)
	if r == 0 {
		return fmt.Errorf("InternetSetOption(REFRESH): %w", err)
	}
	return nil
}

// isElevated reports whether the process token is elevated (administrator).
func isElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// prepareSpawn is a no-op on Windows: the kill guarantee is the job object
// attached AFTER Start (AttachKillOnCloseJob).
func prepareSpawn(*exec.Cmd) {}
