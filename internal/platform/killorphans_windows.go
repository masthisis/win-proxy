//go:build windows

package platform

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// KillOrphanCores terminates mihomo processes that were orphaned by a
// previous NeuroRift run.
//
// OWNER REPORT 2026-11-29: after an abrupt GUI death the mihomo child kept
// running forever; the next launch then failed to bind its ports and the
// engine start raced ("sometimes works, sometimes doesn't"). A process is
// an orphan candidate when its executable image lives inside coreDir — the
// only place NeuroRift ever installs the core binary. Self is never a
// candidate (the GUI exe is not under coreDir). Callers must skip the sweep
// when the TUN service is running its own core (the service owns that
// process legitimately). Returns the number of processes terminated.
func KillOrphanCores(coreDir string) int {
	if coreDir == "" {
		return 0
	}
	root := strings.ToLower(filepath.Clean(coreDir))
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	killed := 0
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for ok := true; ok; ok = windows.Process32Next(snap, &entry) == nil {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if !strings.HasPrefix(strings.ToLower(name), "mihomo") {
			continue
		}
		h, err := windows.OpenProcess(
			windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE,
			false, entry.ProcessID)
		if err != nil {
			continue // protected or gone — not ours to judge
		}
		buf := make([]uint16, windows.MAX_PATH)
		size := uint32(len(buf))
		if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
			windows.CloseHandle(h)
			continue
		}
		exe := strings.ToLower(filepath.Clean(windows.UTF16ToString(buf[:size])))
		if !strings.HasPrefix(exe, root+string(filepath.Separator)) &&
			exe != root+string(filepath.Separator)+"mihomo.exe" {
			windows.CloseHandle(h)
			continue
		}
		if err := windows.TerminateProcess(h, 1); err == nil {
			// Give the kernel a beat to release the ports before the new
			// core binds them.
			windows.WaitForSingleObject(h, 2000)
			killed++
		}
		windows.CloseHandle(h)
	}
	return killed
}
