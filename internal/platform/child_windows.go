//go:build windows

package platform

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job object lifecycle guard for child processes.
//
// OWNER REPORT 2026-11-29: "it left things running even after it closed".
// When the GUI process died without a graceful shutdown (crash, Task
// Manager, power loss, the boot watchdog), the supervised mihomo child was
// orphaned and kept running with nobody able to stop it. A Job Object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE makes the kernel do the cleanup: the
// job handle lives exactly as long as this process, so whatever way the
// process dies, the kernel closes the last handle and terminates every
// process still assigned to the job.
var (
	jobOnce sync.Once
	jobH    windows.Handle
)

// appJobObject lazily creates the process-wide job object. A nil handle
// means creation failed — children then run unassigned (previous behavior).
func appJobObject() windows.Handle {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(h,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info))); err != nil {
			_ = windows.CloseHandle(h)
			return
		}
		jobH = h
	})
	return jobH
}

// AssignChildProcess puts a just-started child process into the app job
// object so it can never outlive this process (see above). The child is
// opened by PID — Go ≥1.27 no longer exposes os.Process handles. Failure
// to assign (nested-job restrictions on exotic setups) is non-fatal:
// callers must ignore the error and keep running — the old supervisor path
// still stops the child on graceful shutdown.
func AssignChildProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	h := appJobObject()
	if h == 0 {
		return
	}
	child, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(child)
	_ = windows.AssignProcessToJobObject(h, child)
}
