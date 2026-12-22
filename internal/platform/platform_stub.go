//go:build !windows && !linux && !darwin

// Stubs for platforms beyond Windows/Linux/macOS: they let `go build`/`go
// test` run on other unix-likes. Windows uses platform_windows.go, Linux
// platform_linux.go, macOS platform_darwin.go (issue #19).
package platform

import (
	"os"
	"os/exec"
)

const noProxyBackend = "system proxy is not supported on this platform"

func osProxy() proxyBackend { return nil }

func isElevated() bool { return false }

func assignKillOnCloseJob(p *os.Process) (func(), error) {
	return func() {}, nil
}

func killStaleCores(roots ...string) int { return 0 }

func prepareSpawn(*exec.Cmd) {}
