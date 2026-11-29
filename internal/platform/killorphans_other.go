//go:build !windows

package platform

// KillOrphanCores is a no-op on non-Windows platforms (the orphan-core
// problem is a Windows child-process lifecycle issue).
func KillOrphanCores(string) int { return 0 }
