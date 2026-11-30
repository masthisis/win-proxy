//go:build windows

package platform

// job_windows.go — Windows Job Objects for child-process hygiene (user
// report 2026-11: "it left things running even after it closed").
//
// The mihomo core is a plain child process. If the GUI dies in a way that
// skips ServiceShutdown (crash, Task-Manager kill, the single-instance
// zombie takeover), the core survives as an orphan: it keeps holding the
// mixed/controller ports and the TUN device, and the next launch either
// crash-loops against the occupied ports or "looks connected" while talking
// to a stale core. Assigning the child to a job object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE makes the kernel guarantee: the child
// dies whenever the last job handle closes — including when our own process
// is terminated without any chance to run cleanup code.

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// assignKillOnCloseJob puts p into a kill-on-close job object and returns
// the release func that drops the job handle. While the handle is open the
// child runs normally; when the handle closes — deliberately or because
// our process died — the kernel terminates the child.
func assignKillOnCloseJob(p *os.Process) (func(), error) {
	if p == nil || p.Pid == 0 {
		return func() {}, nil
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create job object: %w", err)
	}

	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	ret, _ := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if ret == 0 { // BOOL return: 0 means the call failed
		windows.CloseHandle(job)
		return nil, fmt.Errorf("configure job object: SetInformationJobObject returned false")
	}

	// PROCESS_SET_QUOTA is required to assign; PROCESS_TERMINATE keeps the
	// job's own kill authority meaningful.
	ph, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return nil, fmt.Errorf("open core process: %w", err)
	}
	defer windows.CloseHandle(ph)

	if err := windows.AssignProcessToJobObject(job, ph); err != nil {
		windows.CloseHandle(job)
		// A child that already exited cannot be assigned — nothing to
		// guarantee then; the caller treats this as benign.
		return nil, fmt.Errorf("assign job object: %w", err)
	}

	return func() { windows.CloseHandle(job) }, nil
}
