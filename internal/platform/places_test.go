package platform

import "testing"

func TestShellAdvice(t *testing.T) {
	const home = "/home/tanaka"
	for _, c := range []struct{ shell, dir, bashrc, want string }{
		{"/bin/zsh", "/home/tanaka/.local/bin", "~/.bashrc", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc`},
		{"", "/home/tanaka/.local/bin", "~/.bashrc", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile`},
		{"/bin/bash", "/home/tanaka/.local/bin", "~/.bashrc", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc`},
		{"/bin/bash", "/home/tanaka/.local/bin", "~/.bash_profile", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bash_profile`},
		{"/usr/bin/fish", "/home/tanaka/.local/bin", "~/.bashrc", `fish_add_path ~/.local/bin`},
		{"/bin/ksh", "/opt/lacia/bin", "~/.bashrc", `echo 'export PATH="/opt/lacia/bin:$PATH"' >> ~/.profile`},
	} {
		if got := shellAdvice(c.shell, c.dir, home, c.bashrc); got != c.want {
			t.Errorf("shellAdvice(%q, %q) = %q, want %q", c.shell, c.dir, got, c.want)
		}
	}
}

func TestZoneFromLink(t *testing.T) {
	for link, want := range map[string]string{
		"/var/db/timezone/zoneinfo/Asia/Tokyo": "Asia/Tokyo",
		"../usr/share/zoneinfo/Europe/Paris":   "Europe/Paris",
		"":                                     "",
	} {
		if got := zoneFromLink(link); got != want {
			t.Errorf("zoneFromLink(%q) = %q, want %q", link, got, want)
		}
	}
}
