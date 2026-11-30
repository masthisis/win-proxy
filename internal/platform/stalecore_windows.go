//go:build windows

package platform

// stalecore_windows.go — startup sweep for orphaned mihomo cores (user
// report 2026-11: "it sometimes work and sometimes dosent").
//
// An orphaned core from a previous session still holds the mixed/controller
// ports: the freshly launched core fails to bind, crash-loops, and the app
// looks randomly broken (or worse, "healthy" while talking to the stale
// core's controller). Before the engine spawns a new core we sweep the
// process list and terminate every mihomo.exe whose executable image lives
// under one of OUR directories — the app data root, the core dir, or the
// install dir. Foreign mihomo installations (other GUIs install their own
// copies elsewhere) are never touched.

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// killStaleCores terminates mihomo.exe processes launched from any of the
// given roots and returns how many were killed. Safe to call when nothing
// is running (it then kills nothing).
func killStaleCores(roots ...string) int {
	var normalized []string
	for _, r := range roots {
		if r == "" {
			continue
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			abs = r
		}
		normalized = append(normalized, strings.ToLower(filepath.Clean(abs))+string(filepath.Separator))
	}
	if len(normalized) == 0 {
		return 0
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	selfPID := uint32(os.Getpid())
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	killed := 0

	err = windows.Process32First(snap, &entry)
	for err == nil {
		pid := entry.ProcessID
		exe := windows.UTF16ToString(entry.ExeFile[:])
		if pid != 0 && pid != selfPID && strings.EqualFold(exe, "mihomo.exe") {
			if path := processImagePath(pid); path != "" && underAnyRoot(path, normalized) {
				if ph, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid); err == nil {
					if err := windows.TerminateProcess(ph, 1); err == nil {
						killed++
					}
					windows.CloseHandle(ph)
				}
			}
		}
		err = windows.Process32Next(snap, &entry)
	}
	return killed
}

// processImagePath returns the full executable path of pid ("" on failure).
func processImagePath(pid uint32) string {
	ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(ph)

	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(ph, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

// underAnyRoot reports whether path is one of the roots or located under
// one of them (roots are lowercase, separator-terminated).
func underAnyRoot(path string, roots []string) bool {
	p := strings.ToLower(filepath.Clean(path))
	for _, r := range roots {
		base := strings.TrimSuffix(r, string(filepath.Separator))
		if p == base || strings.HasPrefix(p, r) {
			return true
		}
	}
	return false
}
