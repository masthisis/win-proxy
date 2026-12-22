// Package platform abstracts OS integration that Wails does not provide:
// the OS-level HTTP proxy and privilege detection. Windows implementations
// use the registry + WinINet; stubs keep `go test ./internal/...` green on
// every platform.
//
// NOTE: autostart is handled by Wails' native AutostartManager
// (HKCU Run key on Windows); opening folders/URLs uses the Browser manager.
package platform

import (
	"os"
	"os/exec"
	"strings"
)

// SysProxyState reports whether the OS-level HTTP proxy points at us.
type SysProxyState struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server"`
	Bypass  string `json:"bypass"`
}

// SetSystemProxy points the OS proxy at server ("127.0.0.1:7897") with the
// given bypass list and switches any PAC URL off. enabled=false releases
// whatever we hold, static proxy or PAC, and puts the user's own settings
// back; settings that are not ours stay untouched (#189).
func SetSystemProxy(enabled bool, server, bypass string) error {
	return setSystemProxy(enabled, server, bypass)
}

// GetSystemProxy reads the current OS proxy settings.
func GetSystemProxy() (SysProxyState, error) { return getSystemProxy() }

// SetPACAutoconfig points the OS at our PAC file and switches the static
// proxy off — the PAC counterpart of SetSystemProxy (issue #15). Release it
// with SetSystemProxy(false, …). Per-user, no elevation required.
func SetPACAutoconfig(url string) error { return setPACAutoconfig(url) }

// KillStaleCores terminates mihomo.exe processes launched from any of the
// given directories (app data root, core dir, install dir) — orphaned
// cores from a crashed session hold the ports and poison the next start.
// Returns the number of processes killed. No-op off Windows.
func KillStaleCores(roots ...string) int { return killStaleCores(roots...) }

// isCoreExeName reports whether a Windows image name is one of our core
// binaries: the plain build or the "-compatible" one, which is also the name
// the bundled core is installed under.
func isCoreExeName(name string) bool {
	return strings.EqualFold(name, "mihomo.exe") || strings.EqualFold(name, "mihomo-compatible.exe")
}

// RecoverSystemProxy restores the user's original proxy settings when the
// previous session died while OUR proxy was enabled (crash, force-kill):
// the lease file survives the crash, this runs at every boot and no-ops
// when no lease exists.
func RecoverSystemProxy() error { return recoverSystemProxy() }

// AttachKillOnCloseJob places the child process into a Windows job object
// with KILL_ON_JOB_CLOSE: the kernel guarantees the child dies when our
// process goes away, however it goes away (crash, Task-Manager kill).
// The returned release func drops the job handle after an orderly stop.
// Off Windows it is a no-op returning a no-op release (Linux uses
// PDEATHSIG via PrepareSpawn instead).
func AttachKillOnCloseJob(p *os.Process) (func(), error) {
	return assignKillOnCloseJob(p)
}

// PrepareSpawn applies OS-specific process-creation guarantees to a child
// command BEFORE Start (#19): on Linux the child gets PDEATHSIG(SIGKILL) —
// the kernel kills it when the parent dies whatever kills the parent,
// mirroring the Windows kill-on-close job object. On other platforms it
// is a no-op.
func PrepareSpawn(cmd *exec.Cmd) { prepareSpawn(cmd) }

// IsElevated reports whether the process runs with administrator rights
// (Windows UAC). TUN mode requires elevation.
func IsElevated() bool { return isElevated() }

// UWPExemptResult reports what a loopback-exemption run did (issue #105).
type UWPExemptResult struct {
	// Elevated is true when the exemptions were applied by this process;
	// false means a UAC prompt was shown and an elevated child applies them.
	Elevated bool `json:"elevated"`
	// Families is the number of AppContainer exemptions applied (0 when a
	// child was launched).
	Families int `json:"families"`
}

// ExemptUWP adds every installed UWP/AppContainer app to the Windows
// loopback exemption list so UWP apps can use the 127.0.0.1 system proxy
// (issue #105, v2rayN parity). Requires admin: when not elevated, the app
// self-relaunches once with the "runas" verb and the child performs the
// change (fire-and-forget, exactly like v2rayN's button).
func ExemptUWP() (UWPExemptResult, error) {
	if !isElevated() {
		return UWPExemptResult{Elevated: false}, relaunchSelfElevated("uwp-exempt")
	}
	n, err := exemptUWPLoopback()
	return UWPExemptResult{Elevated: true, Families: n}, err
}

// UWPExemptCount lists how many AppContainers are currently exempted.
func UWPExemptCount() (int, error) { return uwpLoopbackExemptCount() }
