package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/fakecmd"
)

// fakeScript stands in for a command with a shell script, as on Unix.
// Windows runs only programs, so the test binary is put at path, as
// path.exe, and runs the script beside it, path.sh (runScriptBeside). The
// first line of the script names the sh of Git for Windows, so that the
// script runs where lacia gives the command no PATH. It returns the path
// to start the command by.
func fakeScript(t *testing.T, path, script string) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("the fixtures are shell scripts, and sh is not here: %v", err)
	}
	script = "#!" + sh + "\n" + strings.TrimPrefix(script, "#!/bin/sh\n")
	if err := os.WriteFile(path+".sh", []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	return fakecmd.Install(t, filepath.Dir(path), filepath.Base(path))
}

// runScriptBeside runs the script of a command fakeScript made, when this
// binary is one, and returns its exit code.
func runScriptBeside() (int, bool) {
	self, err := os.Executable()
	if err != nil {
		return 0, false
	}
	script := strings.TrimSuffix(self, ".exe") + ".sh"
	file, err := os.Open(script)
	if err != nil {
		return 0, false
	}
	first, _ := bufio.NewReader(file).ReadString('\n')
	file.Close()
	// The shell of Git for Windows splits its command line by rules of its
	// own, which break an argument with a double quote in it. The
	// arguments go in a variable instead, quoted for the shell, and the
	// script is read with them as its own.
	quoted := make([]string, len(os.Args)-1)
	for i, arg := range os.Args[1:] {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	cmd := exec.Command(strings.TrimSpace(strings.TrimPrefix(first, "#!")), "-c", "set -f; IFS=; eval set -- $FAKE_SCRIPT_ARGS; unset IFS; set +f; . $0", script)
	cmd.Env = append(os.Environ(), "FAKE_SCRIPT_ARGS="+strings.Join(quoted, " "))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		return exit.ExitCode(), true
	} else if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 127, true
	}
	return 0, true
}
