//go:build unix

package program

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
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

// StartDetached starts a child in a session of its own, so that it outlives
// this process and StopConversation can end it with everything it started,
// and gives its pid. A conversation that lacia agents starts has a pid
// there, which only StopConversation may use.
func StartDetached(cmd *Cmd) (int, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if relayed(cmd) {
		return startDetachedVia(cmd)
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return cmd.Process.Pid, nil
}

// StopGroup asks the process group that pid leads to end, and kills the
// group if its leader is still there after grace. A group that has already
// ended is not an error.
func StopGroup(pid int, grace time.Duration) error {
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return nil
		}
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
