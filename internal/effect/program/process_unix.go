//go:build unix

package program

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

func replace(p Program, path string, args, env []string) error {
	return syscall.Exec(path, append([]string{p.name}, args...), env)
}

// ProcessAlive conservatively includes processes we cannot signal.
func ProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// StartManaged starts a child whose entire group belongs to the caller.
func StartManaged(cmd *Cmd) (func() error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stop := sync.OnceValue(func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	})
	cmd.Cancel = stop
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return stop, nil
}
