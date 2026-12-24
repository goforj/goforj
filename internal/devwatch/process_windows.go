//go:build windows

package devwatch

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processTree owns a Windows Job Object that remains capable of terminating descendants after the leader exits.
type processTree struct {
	mu     sync.Mutex
	job    windows.Handle
	leader windows.Handle
}

// newProcessTree prepares an isolated process group and kill-on-close Job Object before launch.
func newProcessTree(cmd *exec.Cmd) (*processTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	return &processTree{job: job}, nil
}

// attach assigns the leader to the Job Object and retains its identity until tree cleanup.
func (t *processTree) attach(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return os.ErrProcessDone
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return os.ErrProcessDone
	}
	// Cmd.Wait can release its handle before output has drained. Retaining our
	// handle prevents the PID from being reused while shutdown still owns it.
	process, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err != nil {
		return err
	}
	if err := windows.AssignProcessToJobObject(t.job, process); err != nil {
		return errors.Join(err, windows.CloseHandle(process))
	}
	t.leader = process
	return nil
}

// terminate requests CTRL_BREAK only while the retained leader is still running.
func (t *processTree) terminate(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return os.ErrProcessDone
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 || t.leader == 0 {
		return os.ErrProcessDone
	}
	state, err := windows.WaitForSingleObject(t.leader, 0)
	if err != nil {
		return err
	}
	if state == windows.WAIT_OBJECT_0 {
		return os.ErrProcessDone
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid))
}

// kill forcibly terminates every process retained by the Job Object.
func (t *processTree) kill(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return os.ErrProcessDone
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		if err := windows.TerminateJobObject(t.job, 1); err == nil {
			return nil
		}
	}
	return cmd.Process.Kill()
}

// cleanupAfterExit closes the kill-on-close Job Object so descendants cannot outlive their leader.
func (t *processTree) cleanupAfterExit(_ *exec.Cmd) error {
	return t.close()
}

// release closes Job Object resources when process setup does not complete.
func (t *processTree) release() {
	_ = t.close()
}

// close releases the Job Object and retained leader handle exactly once.
func (t *processTree) close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return nil
	}
	err := windows.CloseHandle(t.job)
	t.job = 0
	if t.leader != 0 {
		err = errors.Join(err, windows.CloseHandle(t.leader))
		t.leader = 0
	}
	return err
}

// ignoreProcessDoneError treats a process that already exited as a successful stop.
func ignoreProcessDoneError(err error) error {
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil
	}
	return err
}

// shellArgs selects cmd.exe because it is present on every supported Windows host.
func shellArgs(command string) (string, []string) {
	return "cmd.exe", []string{"/d", "/s", "/c", command}
}

// snapshotOwnerGone leaves inaccessible processes alone because they may still own snapshots.
func snapshotOwnerGone(_ os.FileInfo, pid int) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(handle)
	// Other handles can keep the process object around after the watcher exits.
	state, err := windows.WaitForSingleObject(handle, 0)
	return err == nil && state == windows.WAIT_OBJECT_0
}
