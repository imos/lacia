package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestConsultAndFallback runs lacia consult and a start whose profile is
// not logged in, with mock agents that say which directory they use.
func TestConsultAndFallback(t *testing.T) {
	const child = "LACIA_TEST_CONSULT_CHILD"
	if os.Getenv(child) == "1" {
		if err := run(os.Args[3:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(3)
		}
		return
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	records := makeRecords(t, filepath.Join(base, "records"))
	agent := filepath.Join(base, "agent")
	// Logged in where a mark is; "broken" fails every question.
	script := `#!/bin/sh
dir="${CLAUDE_CONFIG_DIR:-${CODEX_HOME:-none}}"
case "$*" in
  "auth status"|"login status") test -f "$dir/logged-in"; exit ;;
  "debug models") echo '` + fakeCatalog + `'; exit ;;
esac
case "$dir" in *broken) echo "You've hit your limit" >&2; exit 1 ;; esac
case "$*" in
  *" -p "*|*" exec "*) printf 'answer from %s (%s) API=%s: ' "${dir##*[\\/]}" "$(pwd -P | grep -c lacia-consult-)" "${LACIA_API-none}"; cat; echo ;;
  *) echo "start $(basename "$dir")" ;;
esac
`
	agent = fakeScript(t, agent, script)
	for _, dir := range []string{"team", "broken", "enterprise", "personal", "flat-fallback"} {
		os.MkdirAll(filepath.Join(base, dir), 0o700)
		os.WriteFile(filepath.Join(base, dir, "logged-in"), nil, 0o600)
	}
	profile := func(dir, rest string) string {
		return `{"command":[` + strconv.Quote(agent) + `],"config_dir":` + strconv.Quote(filepath.Join(base, dir)) + rest + `}`
	}
	logins := `{"profiles":{
		"codex-team":` + profile("team", `,"can":["slack"],"fallback":["codex-broken"]`) + `,
		"codex-broken":` + profile("broken", `,"can":["slack","drive"]`) + `,
		"claude-enterprise":` + profile("enterprise", `,"billing":"metered","can":["slack","drive","wiki"],"auto":["slack","drive"]`) + `,
		"codex-personal":` + profile("personal", `,"account":"personal","can":["personal-mail"]`) + `,
		"claude-flat":` + profile("missing", `,"fallback":["claude-enterprise","claude-other"]`) + `,
		"claude-other":` + profile("flat-fallback", ``) + `,
		"claude-alone":` + profile("missing", `,"fallback":["claude-enterprise"]`) + `}}`
	if err := os.WriteFile(filepath.Join(base, "logins.json"), []byte(logins), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		ok   bool
		want string
	}{
		{[]string{"consult", "--need", "slack", "質問"}, true, "answer from team (1) API=none: あなたはレイシアです。"},
		// A failing question is asked once more, of the next profile.
		{[]string{"consult", "--need", "drive", "質問"}, true, "「codex-broken」への問い合わせが失敗しました"},
		{[]string{"consult", "--need", "drive", "質問"}, true, "answer from enterprise (1) API=none: 質問"},
		{[]string{"consult", "--need", "wiki", "質問"}, false, "従量課金のプロファイル（claude-enterprise）だけで"},
		{[]string{"consult", "--need", "calendar", "質問"}, false, "読めるプロファイルが"},
		{[]string{"consult", "--profile", "claude-enterprise", "質問"}, true, "answer from enterprise"},
		{[]string{"consult", "--need", "personal-mail", "質問"}, true, "このプロファイルは個人用です"},
		// Not logged in: a flat fallback is started, a metered one is not without asking.
		{[]string{"claude-flat"}, true, "代わりに「claude-other」で起動します"},
		{[]string{"claude-alone"}, false, "lacia claude-alone loginでログインしてから"},
	} {
		cmd := exec.Command(self, append([]string{"-test.run=^TestConsultAndFallback$", "--"}, c.args...)...)
		cmd.Dir = records
		cmd.Env = append(cmd.Environ(), child+"=1", "LACIA_TASKS="+records, "LACIA_CONFIG_DIR="+base, "LACIA_API=http://127.0.0.1:1")
		out, err := cmd.CombinedOutput()
		if (err == nil) != c.ok || !strings.Contains(string(out), c.want) {
			t.Errorf("lacia %v: %q %v", c.args, out, err)
		}
	}
}
