//go:build !windows

package platform

import "os/exec"

// AssignChildProcess is a no-op on non-Windows platforms: on unix-like
// systems children already belong to the parent's process group and die
// with it through the normal supervisor path.
func AssignChildProcess(*exec.Cmd) {}
