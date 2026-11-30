//go:build !windows && !linux && !darwin

// Stubs for platforms beyond Windows/Linux/macOS: they let `go build`/`go
// test` run on other unix-likes. Windows uses platform_windows.go, Linux
// platform_linux.go, macOS platform_darwin.go (issue #19).
package platform

import (
	"errors"
	"os"
	"os/exec"
)

func setSystemProxy(enabled bool, server, bypass string) error {
	if !enabled {
		return nil
	}
	return errors.New("system proxy is not supported on this platform")
}

func getSystemProxy() (SysProxyState, error) {
	return SysProxyState{}, nil
}

func setPACAutoconfig(url string) error {
	if url == "" {
		return nil
	}
	return errors.New("PAC mode is not supported on this platform")
}

func getPACAutoconfig() (string, error) {
	return "", nil
}

func isElevated() bool { return false }

func assignKillOnCloseJob(p *os.Process) (func(), error) {
	return func() {}, nil
}

func killStaleCores(roots ...string) int { return 0 }

func recoverSystemProxy() error { return nil }

func prepareSpawn(*exec.Cmd) {}
