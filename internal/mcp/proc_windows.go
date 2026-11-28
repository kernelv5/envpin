//go:build windows

package mcp

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// prepare hides the console window of the child.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// afterStart puts the child in a job object so a timeout kills its whole process
// tree. The job is created with KILL_ON_JOB_CLOSE, so descendants that outlive the
// child are killed too when cleanup closes the handle. If the job cannot be set up,
// kill falls back to killing the child alone.
func afterStart(cmd *exec.Cmd) (kill func(), cleanup func()) {
	fallback := func() { _ = cmd.Process.Kill() }
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fallback, func() {}
	}
	closeJob := func() { _ = windows.CloseHandle(job) }
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		closeJob()
		return fallback, func() {}
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		closeJob()
		return fallback, func() {}
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		closeJob()
		return fallback, func() {}
	}
	return func() { _ = windows.TerminateJobObject(job, 1) }, closeJob
}
