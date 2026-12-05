package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCheckNearbyBrowser(t *testing.T) {
	for value, ok := range map[string]bool{
		"http://127.0.0.1:9222":      true,
		"http://[::1]:9222/":         true,
		"http://10.0.0.5:9222":       false,
		"https://127.0.0.1:9222":     false,
		"http://127.0.0.1":           false,
		"http://127.0.0.1:9222/json": false,
	} {
		if err := checkNearbyBrowser(value); (err == nil) != ok {
			t.Errorf("%s: %v", value, err)
		}
	}
}

// A conversation started by the server reads the server's file and profile
// from the environment, and so learns of the nearby browser; the rules
// name no environment.
func TestNearbyBrowserFromEnvironment(t *testing.T) {
	_, root := homeEnv(t)
	path := filepath.Join(t.TempDir(), "lacia.conf")
	if err := os.WriteFile(path, []byte("[work]\nbrowser-cdp = http://127.0.0.1:9222\n[home]\nlabel = 家\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LACIA_CONFIG", path)
	t.Setenv("LACIA_PROFILE", "work")
	c, err := loadServeConfig([]string{"--root", root})
	if err != nil {
		t.Fatal(err)
	}
	if *c.str("browser-cdp") != "http://127.0.0.1:9222" || c.origin["config"] != "環境変数LACIA_CONFIG" || *c.str("profile") != "work" {
		t.Fatalf("not read from the environment: %q %v", *c.str("browser-cdp"), c.origin)
	}
	note := nearbyBrowserNote(c, "オーナーさん")
	for _, want := range []string{"そばのブラウザー", "--signed-in", "lacia rules browser"} {
		if !strings.Contains(note, want) {
			t.Errorf("the note lacks %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "9222") {
		t.Errorf("the note gives the address:\n%s", note)
	}
	// A place that is no profile of the file, as "local" is, is not one.
	t.Setenv("LACIA_PROFILE", "local")
	if c, err = loadServeConfig([]string{"--root", root}); err != nil || *c.str("browser-cdp") != "" || nearbyBrowserNote(c, "x") != "" {
		t.Fatalf("local: %v %q", err, *c.str("browser-cdp"))
	}
}

// lacia-browse keeps the nearby browser open and signed in, and lets one
// conversation at a time use the signed-in context.
func TestBrowseNearbyBrowser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("lacia-browse is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := writeShims(testDir(t, bin), "/nonexistent/lacia"); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls")
	fakeScript(t, filepath.Join(bin, "playwright-cli"), `#!/bin/sh
[ "$1" = --version ] && { echo 0.1.25; exit 0; }
echo "$*" >> `+log+`
case "$*" in *tab-list*) exit 1 ;; esac
echo "### Result"
`)
	home := filepath.Join(dir, "browse")
	run := func(env []string, args ...string) (string, int) {
		cmd := exec.Command(filepath.Join(bin, "lacia-browse"), args...)
		cmd.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "LACIA_BROWSE_HOME=" + home, "CLAUDE_CODE_SESSION_ID=conv1", "LACIA_BROWSE_WAIT_SECONDS=0"}, env...)
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	nearby := []string{"LACIA_BROWSER_CDP=http://127.0.0.1:9222"}
	if out, code := run(nil, "--signed-in", "snapshot"); code != 2 || !strings.Contains(out, "browser-cdp") {
		t.Errorf("signed in without a nearby browser: %d %s", code, out)
	}
	for _, args := range [][]string{{"close-all"}, {"--signed-in", "cookie-list"}, {"run-code", "async page => page.context().browser().close()"}} {
		if out, code := run(nearby, args...); code != 2 {
			t.Errorf("%v was not refused: %d %s", args, code, out)
		}
	}
	if out, code := run(nearby, "--signed-in", "open", "https://example.com/"); code != 0 {
		t.Fatalf("open: %d %s", code, out)
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "-s=c-conv1 attach --cdp=http://127.0.0.1:9222") || !strings.Contains(string(calls), "tab-new https://example.com/") || strings.Contains(string(calls), " open ") {
		t.Errorf("the signed-in page did not open in a new tab:\n%s", calls)
	}
	config, _ := os.ReadFile(filepath.Join(home, "signed-in", ".playwright", "cli.config.json"))
	if !strings.Contains(string(config), `"isolated":false`) {
		t.Errorf("signed-in config: %s", config)
	}
	if out, code := run(append(nearby, "CLAUDE_CODE_SESSION_ID=conv2"), "--signed-in", "snapshot"); code != 2 {
		t.Errorf("a command before open would act on the tab in front: %d %s", code, out)
	}
	if out, code := run(append(nearby, "CLAUDE_CODE_SESSION_ID=conv2"), "--signed-in", "open", "https://example.com/"); code != 3 || !strings.Contains(out, "c-conv1") {
		t.Errorf("a second conversation was not kept waiting: %d %s", code, out)
	}
	if out, code := run(nearby, "--signed-in", "close"); code != 0 {
		t.Fatalf("close: %d %s", code, out)
	}
	if out, code := run(append(nearby, "CLAUDE_CODE_SESSION_ID=conv2"), "--signed-in", "open", "https://example.com/"); code != 0 {
		t.Errorf("the context was not released: %d %s", code, out)
	}
	if out, code := run(append(nearby, "CLAUDE_CODE_SESSION_ID=conv2"), "--signed-in", "snapshot"); code != 0 {
		t.Errorf("a command after open: %d %s", code, out)
	}
	// A session named before the command still opens a new tab, and its
	// close lets the context go.
	if out, code := run(append(nearby, "CLAUDE_CODE_SESSION_ID=conv2"), "--signed-in", "close"); code != 0 {
		t.Fatalf("close: %d %s", code, out)
	}
	os.Remove(log)
	if out, code := run(nearby, "--signed-in", "-s=named", "open", "https://example.com/"); code != 0 {
		t.Fatalf("open with a session: %d %s", code, out)
	}
	calls, _ = os.ReadFile(log)
	if !strings.Contains(string(calls), "-s=named attach") || strings.Contains(string(calls), " open ") {
		t.Errorf("a named session opened in the tab in front:\n%s", calls)
	}
	if out, code := run(nearby, "--signed-in", "-s=named", "close"); code != 0 {
		t.Fatalf("close with a session: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(home, "signed-in.lock")); !os.IsNotExist(err) {
		t.Errorf("the named session kept the context: %v", err)
	}
	// Pages that need no login open in a context of their own.
	if out, code := run(nearby, "open", "https://example.com/"); code != 0 {
		t.Fatalf("open: %d %s", code, out)
	}
	config, _ = os.ReadFile(filepath.Join(home, "nearby", ".playwright", "cli.config.json"))
	if !strings.Contains(string(config), `"isolated":true`) || !strings.Contains(string(config), "127.0.0.1:9222") {
		t.Errorf("nearby config: %s", config)
	}
}

// Without settings, lacia-browse uses the local Chrome with its sandbox on,
// inside a cluster as well; LACIA_BROWSER_ENDPOINT alone sends it elsewhere.
func TestBrowseWithoutSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("lacia-browse is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := writeShims(testDir(t, bin), "/nonexistent/lacia"); err != nil {
		t.Fatal(err)
	}
	fakeScript(t, filepath.Join(bin, "playwright-cli"), "#!/bin/sh\n[ \"$1\" = --version ] && { echo 0.1.25; exit 0; }\necho '### Result'\n")
	home := filepath.Join(dir, "browse")
	for env, want := range map[string]string{
		"KUBERNETES_SERVICE_HOST=10.0.0.1":          `"chromiumSandbox":true`,
		"LACIA_BROWSER_ENDPOINT=ws://browser:3000/": `"remoteEndpoint":"ws://browser:3000/"`,
	} {
		cmd := exec.Command(filepath.Join(bin, "lacia-browse"), "open", "https://example.com/")
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LACIA_BROWSE_HOME=" + home, "LACIA_BROWSER_CDP=", env}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", env, err, out)
		}
		config, _ := os.ReadFile(filepath.Join(home, "work", ".playwright", "cli.config.json"))
		if !strings.Contains(string(config), want) {
			t.Errorf("%s: %s", env, config)
		}
	}
}
