package program

import (
	"context"
	"errors"
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func replace(_ Program, path string, args, env []string) error {
	cmd := Program{name: path}.Command(context.Background(), args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if code, ok := ExitCode(err); ok {
		os.Exit(code)
	}
	return err
}

// ProcessAlive conservatively includes processes we cannot inspect.
func ProcessAlive(pid int) bool {
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(proc)
	result, err := windows.WaitForSingleObject(proc, 0)
	return err != nil || result != windows.WAIT_OBJECT_0
}

// StartManaged places a Codex app-server in a job before we ask it to run
// a turn. Closing the job also ends descendants that inherited its pipes.
func StartManaged(cmd *Cmd) (func() error, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	stop := sync.OnceValue(func() error { return windows.CloseHandle(job) })
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		stop()
		return nil, err
	}
	cmd.Cancel = stop
	if err := cmd.Start(); err != nil {
		stop()
		return nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err != nil {
		stop()
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	return stop, nil
}
