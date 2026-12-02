package codex

import (
	machinehome "github.com/imos/lacia-system/internal/home"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NetworkSetting lets the commands Codex runs in its workspace sandbox
// connect to the network. The lacia command in a conversation talks to the
// server on this machine (127.0.0.1), which the sandbox otherwise stops, and
// Codex then asks in English whether to run the command outside it. Codex
// 0.172.0 can allow the local server alone only through a permission
// profile and the experimental network proxy, which would replace the
// user's own choice of sandbox; this setting changes nothing else.
const NetworkSetting = "sandbox_workspace_write.network_access"

// Home is the directory Codex reads its settings from: the login's own (a
// leading "~/" is the home directory, as logins.json is written), or
// CODEX_HOME, or ~/.codex.
func Home(home string, getenv func(string) string) string {
	if rest, ok := strings.CutPrefix(home, "~/"); ok && machinehome.User(getenv) != "" {
		return filepath.Join(machinehome.User(getenv), rest)
	}
	if home != "" {
		return home
	}
	if home := getenv("CODEX_HOME"); home != "" {
		return home
	}
	if dir := machinehome.User(getenv); dir != "" {
		return filepath.Join(dir, ".codex")
	}
	return ""
}

// OpensNetwork reports whether Lacia should open the sandbox's network for a
// Codex started with args, whose settings are in home. It does not when the
// owner has decided it: network_access in Codex's settings, or the arguments
// naming it or starting without a sandbox. An unreadable settings file is
// read as saying nothing.
func OpensNetwork(home string, args []string) bool {
	for _, arg := range args {
		if arg == "--yolo" || arg == "--dangerously-bypass-approvals-and-sandbox" ||
			strings.Contains(arg, "network_access") || strings.Contains(arg, "danger-full-access") {
			return false
		}
	}
	if home == "" {
		return true
	}
	data, err := os.ReadFile(filepath.Join(home, "config.toml"))
	return err != nil || !setsNetworkAccess(string(data))
}

// NetworkArgs is the option that opens the network, when OpensNetwork says
// so for args. It must go before the subcommand.
func NetworkArgs(home string, args []string) []string {
	if !OpensNetwork(home, args) {
		return nil
	}
	return []string{"-c", NetworkSetting + "=true"}
}

// setsNetworkAccess reports whether a config.toml says network_access
// anywhere outside a comment, in any table or profile. A broad reading on
// purpose: in doubt, the owner's file is left to decide.
func setsNetworkAccess(text string) bool {
	return slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool {
		line, _, _ = strings.Cut(line, "#")
		return strings.Contains(line, "network_access")
	})
}
