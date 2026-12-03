//go:build unix

package platform

import (
	"os"
	"runtime"
	"time"
)

// ExeSuffix ends the file name of a program. Unix runs a file of any name.
const ExeSuffix = ""

// Terminal opens the terminal of this process, for answers when the
// standard input is a script, as when run as curl ... | sh.
func Terminal() (*os.File, error) { return os.Open("/dev/tty") }

// CommandAdvice is the line that puts dir on the PATH of the owner's shell.
func CommandAdvice(dir string) string {
	bashrc := "~/.bashrc"
	if runtime.GOOS == "darwin" {
		bashrc = "~/.bash_profile"
	}
	home, _ := os.UserHomeDir()
	return shellAdvice(os.Getenv("SHELL"), dir, home, bashrc)
}

// TimeZone is the name of the time zone of this machine: TZ when it names
// a zone, or the link at /etc/localtime. It is "" when neither names one.
func TimeZone() string {
	if tz := os.Getenv("TZ"); tz != "" && tz != "Local" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	link, _ := os.Readlink("/etc/localtime")
	return zoneFromLink(link)
}
