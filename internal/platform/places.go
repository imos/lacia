package platform

import (
	"path/filepath"
	"strings"
)

// Guarded is a folder the records must not be under, and why.
type Guarded struct{ Dir, Why string }

// shellAdvice is the line that puts dir on the PATH of the shell, for the
// shells of macOS and Linux. bashrc is the file bash reads at a new
// terminal: ~/.bash_profile on macOS, ~/.bashrc on Linux.
func shellAdvice(shell, dir, home, bashrc string) string {
	if rel, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(rel, "..") {
		dir = "$HOME/" + filepath.ToSlash(rel)
	}
	switch filepath.Base(shell) {
	case "fish":
		return "fish_add_path " + strings.Replace(dir, "$HOME", "~", 1)
	case "bash":
		return `echo 'export PATH="` + dir + `:$PATH"' >> ` + bashrc
	case "zsh":
		return `echo 'export PATH="` + dir + `:$PATH"' >> ~/.zshrc`
	}
	return `echo 'export PATH="` + dir + `:$PATH"' >> ~/.profile`
}

// zoneFromLink is the time zone named by where the link at /etc/localtime
// points under zoneinfo, as on macOS and most Linux.
func zoneFromLink(link string) string {
	_, name, _ := strings.Cut(link, "zoneinfo/")
	return name
}
