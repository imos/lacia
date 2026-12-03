package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// endServer asks the server to end once it is idle, as lacia setup and
// lacia update do on Windows, which has no signal to send it.
func endServer(_ *os.Process, state string) error {
	return os.WriteFile(filepath.Join(state, restartRequestFile), nil, 0o600)
}

// detach starts cmd without a console. A runner of the CI has one that
// nobody types into, and lacia setup would wait there for its answers;
// without it, lacia setup reads the standard input, as on Unix without a
// terminal.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
}
