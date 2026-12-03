package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/permtest"
)

func TestApplyConfig(t *testing.T) {
	write := func(text string) string {
		path := filepath.Join(t.TempDir(), "serve.conf")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	flags := func(args ...string) (*flag.FlagSet, *string, *bool, *int) {
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.String("config", "", "")
		addr, sync, limit := fs.String("addr", "127.0.0.1:8080", ""), fs.Bool("git-sync", false, ""), fs.Int("limit", 3, "")
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return fs, addr, sync, limit
	}

	// The file sets what the command line left alone; a name from a newer
	// version is skipped, so an older binary still starts.
	fs, addr, sync, limit := flags("--limit", "9")
	path := write("# 共通\n\naddr = 0.0.0.0:8080\ngit-sync=true\nlimit = 5\nfrom-the-future = yes\n")
	if _, err := applyConfig(fs, path, ""); err != nil {
		t.Fatal(err)
	}
	if *addr != "0.0.0.0:8080" || !*sync || *limit != 9 {
		t.Fatalf("addr=%q git-sync=%v limit=%d", *addr, *sync, *limit)
	}

	// A profile takes the common lines and its own on top; the others are
	// not applied, but can be looked up.
	shared := write("git-sync = true\nlimit = 5\n\n[work]\naddr = 0.0.0.0:8080\nurl = http://lacia-a\n\n[home]\naddr = 0.0.0.0:8081\nlimit = 7\nurl = http://lacia-b\n")
	fs, addr, sync, limit = flags()
	profiles, err := applyConfig(fs, shared, "home")
	if err != nil {
		t.Fatal(err)
	}
	if *addr != "0.0.0.0:8081" || !*sync || *limit != 7 || profiles["work"]["url"] != "http://lacia-a" || len(profiles) != 2 {
		t.Fatalf("addr=%q git-sync=%v limit=%d profiles=%v", *addr, *sync, *limit, profiles)
	}
	// Without a profile only the common lines hold.
	fs, addr, _, limit = flags()
	if _, err := applyConfig(fs, shared, ""); err != nil || *addr != "127.0.0.1:8080" || *limit != 5 {
		t.Fatalf("addr=%q limit=%d: %v", *addr, *limit, err)
	}

	for text, want := range map[string]string{
		"addr 0.0.0.0:8080\n":        "1行目",
		"git-sync = perhaps\n":       "git-sync",
		"\nconfig = other.conf":      "2行目",
		"[work]\nprofile = home\n":   "2行目",
		"[work]\n[work]\n":           "2行目",
		"[home]\naddr = 1.2.3.4:5\n": "プロファイル「work」",
	} {
		fs, _, _, _ := flags()
		profile := ""
		if strings.Contains(text, "[") {
			profile = "work"
		}
		if _, err := applyConfig(fs, write(text), profile); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
	fs, _, _, _ = flags()
	if _, err := applyConfig(fs, filepath.Join(t.TempDir(), "missing.conf"), ""); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestServeAgentSettings(t *testing.T) {
	dir, root := homeEnv(t)
	path := writeFile(t, filepath.Join(dir, "serve.conf"), ""+
		"codex-model = gpt-6-luna/gpt-6.2-sol\n"+
		"codex-effort = low/medium\n"+
		"claude-model = haiku/sonnet\n"+
		"claude-effort = low/high\n"+
		"[work]\nclaude-effort = medium\n")
	base := []string{"--root", root, "--config", path, "--profile", "work"}
	c, err := loadServeConfig(append(base,
		"--codex-model", "literal:provider/main", "--codex-effort", "high", "--claude-model", "sonnet/opus"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"codex-model": {"provider/main", "gpt-6.2-sol"}, "codex-effort": {"high", "medium"},
		"claude-model": {"sonnet", "opus"}, "claude-effort": {"medium", ""},
	}
	for name, expected := range want {
		s := c.agentSetting(name)
		if got := [2]string{s.Parent, s.Child}; got != expected {
			t.Errorf("%s = %q, want %q", name, got, expected)
		}
	}
	night := nightAgentOf(c)
	if night.codexModel != "provider/main" || night.codexEffort != "high" {
		t.Errorf("night must use just the parent settings: %+v", night)
	}
	c, err = loadServeConfig(append(base, "--codex-effort="))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.agentSetting("codex-effort"); got.Parent != "" || got.Child != "" {
		t.Errorf("an explicit empty flag left an effort: %+v", got)
	}
	if _, err := loadServeConfig(append(base, "--claude-effort", "low/ultra")); err == nil || !strings.Contains(err.Error(), "claude-effort") {
		t.Errorf("invalid Claude subagent effort: %v", err)
	}
}

func TestServeResolvesPairedCodexSeries(t *testing.T) {
	dir, root := homeEnv(t)
	codex := fakeScript(t, filepath.Join(dir, "codex"), `#!/bin/sh
printf '%s' '{"models":[{"slug":"gpt-6-luna","visibility":"list"},{"slug":"gpt-6.2-sol","visibility":"list"}]}'
`)
	path := writeFile(t, filepath.Join(dir, "serve.conf"), "codex = "+codex+"\ncodex-model = luna/sol\n")
	cfg, err := loadServeConfig([]string{"--root", root, "--config", path})
	if err != nil {
		t.Fatal(err)
	}
	s := &serveRun{c: cfg, dir: root}
	if err := s.resolveCodexAgentModels(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.agentSetting("codex-model"); got.Parent != "gpt-6-luna" || got.Child != "gpt-6.2-sol" {
		t.Errorf("resolved models: %+v", got)
	}
	if night := nightAgentOf(cfg); night.codexModel != "gpt-6-luna" {
		t.Errorf("night did not get the resolved parent: %+v", night)
	}
	cfg, err = loadServeConfig([]string{"--root", root, "--config", path,
		"--codex", codex + " -c agents.default_subagent_model=literal -c agents.default_subagent_reasoning_effort=high",
		"--codex-effort", "low/medium"})
	if err != nil {
		t.Fatal(err)
	}
	s.c = cfg
	if err := s.resolveCodexAgentModels(); err != nil {
		t.Fatal(err)
	}
	if model, effort := cfg.agentSetting("codex-model"), cfg.agentSetting("codex-effort"); model.Parent != "gpt-6-luna" ||
		model.Child != "" || effort.Parent != "low" || effort.Child != "" {
		t.Errorf("native child arguments were not kept: model=%+v effort=%+v", model, effort)
	}
}

func TestWriteShims(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bin")
	if err := writeShims(testDir(t, dir), "/opt/a place/lacia"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"pre-push":     "worker_push_denied",
		"lacia-browse": "playwright-cli",
	} {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), want) || strings.Contains(string(data), "@LACIA@") {
			t.Errorf("%s lacks %q", name, want)
		}
		if err := permtest.Check(path, 0o755); err != nil {
			t.Errorf("%s is not executable: %v", name, err)
		}
	}
	// A second start with another binary points the commands at it, and
	// leaves nothing else behind.
	if err := writeShims(testDir(t, dir), "/new/lacia"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "pre-push"))
	entries, _ := os.ReadDir(dir)
	if len(data) == 0 || len(entries) != 2 {
		t.Fatalf("after rewriting: %d files, %s", len(entries), data)
	}
}
