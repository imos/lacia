package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/web"
)

// The list is backed up beside itself before it is written, and a profile
// added shows in the accounts read afresh.
func TestLoginProfilesEditTheListWithABackup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LACIA_CONFIG_DIR", dir)
	before := `{"profiles":{"codex-work":{"command":["codex"],"config_dir":"~/.codex-work"}}}`
	if err := os.WriteFile(filepath.Join(dir, "logins.json"), []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if billing, err := addLoginProfile(t.Context(), web.NewLoginProfile{Kind: "codex", Name: "codex-team"}); err != nil || billing != "flat" {
		t.Fatal(billing, err)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, "logins.json.*.bak"))
	if len(backups) != 1 {
		t.Fatalf("backups: %v", backups)
	}
	if data, _ := os.ReadFile(backups[0]); string(data) != before {
		t.Errorf("backup holds %s", data)
	}
	found := false
	for _, a := range loginAccounts() {
		found = found || a.ID == "codex-team" && a.Removable
	}
	if !found {
		t.Fatal("the added profile is not among the accounts")
	}
	if err := removeLoginProfile(t.Context(), "codex-team", false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "logins.json")); strings.Contains(string(data), "codex-team") {
		t.Errorf("still there:\n%s", data)
	}
}
