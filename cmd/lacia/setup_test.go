package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/orgpack"
	"github.com/imos/lacia-system/internal/permtest"
	"github.com/imos/lacia-system/internal/platform"
)

func TestSetupPackGoogleClientPreservesLocalSettings(t *testing.T) {
	for _, test := range []struct {
		name, site, explicit, existing string
		fetchFails                     bool
	}{
		{name: "new client"},
		{name: "existing client", existing: "existing settings"},
		{name: "explicit client", explicit: "chosen-client.json"},
		{name: "web server", site: "https://example.com"},
		{name: "read failure", fetchFails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("LACIA_HOME", dir)
			tools, err := disk.OpenTools(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer tools.Close()
			if test.explicit != "" || test.site != "" {
				prepared := "google-client = " + test.explicit + "\nsite = " + test.site + "\n[other]\nroot = /other\n"
				if err := tools.WriteFile("config/lacia.conf", []byte(prepared), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeMachineSettings(tools, dir, "", "codex"); err != nil {
				t.Fatal(err)
			}
			const path = "config/google-client.json"
			if test.existing != "" {
				if err := tools.WriteFile(path, []byte(test.existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			config := &serveConfig{options: serveOptions()}
			configPath := filepath.Join(dir, "config", "lacia.conf")
			if _, err := (configSource{path: configPath}).apply(config.fs); err != nil {
				t.Fatal(err)
			}
			if config.value("root") != dir || config.value("site") != test.site || config.value("google-client") != test.explicit {
				t.Fatal("setup did not preserve the common settings")
			}
			var fetched bool
			applied, err := setupPackGoogleClient(t.Context(), tools, config, &orgpack.Snapshot{}, func(context.Context, *orgpack.Snapshot) (string, string, error) {
				fetched = true
				if test.fetchFails {
					return "", "", errors.New("read failure")
				}
				return "test-client.apps.example", "test-value", nil
			})
			wantFetch := test.site == "" && test.explicit == "" && test.existing == ""
			if fetched != wantFetch || applied != (wantFetch && !test.fetchFails) || (err != nil) != test.fetchFails {
				t.Fatalf("fetched=%v, applied=%v, error=%v", fetched, applied, err)
			}
			written, err := tools.ReadFile(path)
			switch {
			case applied:
				if err != nil || !bytes.Contains(written, []byte(`"client_id":"test-client.apps.example"`)) {
					t.Error("client was not installed", err)
				}
				if err := permtest.Check(filepath.Join(dir, filepath.FromSlash(path)), 0o600); err != nil {
					t.Error("installed client permissions", err)
				}
			case test.existing != "":
				if string(written) != test.existing {
					t.Error("existing client was overwritten")
				}
			default:
				if !errors.Is(err, os.ErrNotExist) {
					t.Error("unexpected client file", err)
				}
			}
		})
	}
}

// runChild runs `lacia <args>` in a process of its own, with env, and
// returns what it printed and whether it failed.
func runChild(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	encoded, _ := json.Marshal(args)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(append([]string(nil), env...), serveChild+"="+string(encoded))
	cmd.Stdin = strings.NewReader("")
	detach(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// git runs git and returns what it printed.
func gitOut(t *testing.T, env []string, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// setupEnv is serveEnv with its own home, whose path it also returns.
func setupEnv(t *testing.T) ([]string, string) {
	env := serveEnv(t)
	dir := t.TempDir()
	return append(env, childHome(dir)...), dir
}

// lacia setup makes the records in an empty repository, puts the binary and
// the settings in place, and later runs again without asking anything. A
// second machine takes the records as they are.
func TestSetupMakesRecords(t *testing.T) {
	env, home := setupEnv(t)
	remote := filepath.Join(t.TempDir(), "tanaka-lacia.git")
	gitOut(t, env, "", "init", "--quiet", "--bare", "-b", "main", remote)
	env = append(env, "LACIA_GOOGLE_CLIENT_ID=id.apps.example", "LACIA_GOOGLE_CLIENT_SECRET=not-a-secret")

	out, err := runChild(t, env, "setup", "--repo", remote, "--name", "田中さん", "--agents", "claude", "--no-autostart", "--no-open")
	if err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	records := filepath.Join(home, "lacia")
	if got := gitOut(t, env, "", "--git-dir", remote, "show", "main:.lacia/config.json"); !strings.Contains(got, `"user": "田中さん"`) {
		t.Errorf("the pushed config.json:\n%s", got)
	}
	bin := filepath.Join(home, ".lacia", filepath.FromSlash(installedBinary))
	// The trial on Windows puts no link in PATH (install_windows.go).
	if link, err := os.Readlink(filepath.Join(home, ".local", "bin", "lacia")); commandLink != "" && (err != nil || link != bin) {
		t.Errorf("~/.local/bin/lacia -> %q, %v", link, err)
	}
	settings, _ := os.ReadFile(filepath.Join(home, ".lacia", "config", "lacia.conf"))
	if !strings.Contains(string(settings), "root = "+records+"\n") || !strings.Contains(string(settings), "git-sync = true") || !strings.Contains(string(settings), "agents = claude\n") || !strings.Contains(string(settings), "google-client = ") {
		t.Errorf("lacia.conf:\n%s", settings)
	}
	if err := permtest.Check(filepath.Join(home, ".lacia", "config", "google-client.json"), 0o600); err != nil {
		t.Errorf("google-client.json: %v", err)
	}
	if !strings.Contains(out, "夜の処理") || !strings.Contains(out, "T1000") || !strings.Contains(out, "lacia claude") {
		t.Errorf("setup did not tell of the night and the first task:\n%s", out)
	}
	if out, err := runChild(t, env, "task", "log", "--root", records, "T1000"); err != nil || !strings.Contains(out, "まだ履歴はありません") {
		t.Errorf("the history of T1000 before anything is written: %v\n%s", err, out)
	}

	// Again: nothing is asked, the binary is replaced and the old kept.
	if out, err := runChild(t, env, "setup", "--no-autostart", "--no-open"); err != nil {
		t.Fatalf("setup again: %v\n%s", err, out)
	}
	if again, _ := os.ReadFile(filepath.Join(home, ".lacia", "config", "lacia.conf")); string(again) != string(settings) {
		t.Errorf("setup again changed lacia.conf:\n%s", again)
	}
	if _, err := os.Stat(filepath.Join(home, ".lacia", filepath.FromSlash(previousBinary))); err != nil {
		t.Errorf("the previous binary was not kept: %v", err)
	}
	if out, err := runChild(t, env, "setup", "--repo", remote, "--no-autostart", "--no-open"); err == nil || !strings.Contains(out, "すでに") {
		t.Errorf("setup for other records on a set up machine: %v\n%s", err, out)
	}

	// A second machine clones the records and writes nothing.
	other, otherHome := setupEnv(t)
	if out, err := runChild(t, other, "setup", "--repo", remote, "--agents", "recommended", "--no-autostart", "--no-open"); err != nil || strings.Contains(out, "T1000") {
		t.Fatalf("setup on a second machine: %v\n%s", err, out)
	}
	if n := gitOut(t, env, "", "--git-dir", remote, "rev-list", "--count", "main"); n != "1" {
		t.Errorf("the repository has %s commits, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(otherHome, "lacia", "memory", "profile.md")); err != nil {
		t.Errorf("the second machine has no records: %v", err)
	}
}

// The first task tells to go on with it in the conversation lacia setup
// chose, the one the end of lacia setup names: each choice where both
// agents are installed, and a machine with one. Where the shell's PATH
// has no ~/.local/bin, the end also tells how to put it there.
func TestSetupNamesAgent(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		installed, agents, want string
		onPath                  bool
	}{
		{"claude codex", "recommended", "codex", true},
		{"claude codex", "claude", "claude", false},
		{"claude codex", "codex", "codex", false},
		{"claude", "", "claude", true},
		{"codex", "", "codex", false},
	} {
		env, home := setupEnv(t)
		bin := t.TempDir()
		for _, kind := range strings.Fields(c.installed) {
			fakeProgram(t, filepath.Join(bin, kind))
		}
		path := []string{bin}
		if runtime.GOOS == "windows" {
			// Git for Windows finds its programs and libraries through
			// PATH, so a link to git.exe alone does not run. The PATH of
			// the test stays behind bin, where no agent may be found.
			for _, agent := range []string{"claude", "codex"} {
				if found, err := exec.LookPath(agent); err == nil {
					t.Skipf("%s is installed here: %s", agent, found)
				}
			}
			path = append(path, os.Getenv("PATH"))
		} else {
			// Git alone of what is beside it, which may be the agents.
			os.Symlink(git, filepath.Join(bin, "git"))
			path = append(path, "/usr/bin", "/bin")
		}
		if c.onPath {
			// Where the commands are found: the link in ~/.local/bin, or
			// on Windows, which has no link, the tools directory.
			commands := filepath.Join(home, ".local", "bin")
			if commandLink == "" {
				commands = filepath.Join(home, ".lacia", "bin")
			}
			path = append([]string{commands}, path...)
		}
		env = append(env, "PATH="+strings.Join(path, string(os.PathListSeparator)))
		remote := filepath.Join(t.TempDir(), "tanaka-lacia.git")
		gitOut(t, env, "", "init", "--quiet", "--bare", "-b", "main", remote)
		args := []string{"setup", "--repo", remote, "--name", "田中さん", "--no-autostart", "--no-open"}
		if c.agents != "" {
			args = append(args, "--agents", c.agents)
		}
		out, err := runChild(t, env, args...)
		if err != nil {
			t.Fatalf("%+v: %v\n%s", c, err, out)
		}
		paths, _ := filepath.Glob(filepath.Join(home, "lacia", "areas", "personal", "tasks", "*", "T1000-welcome", "task.md"))
		if len(paths) != 1 {
			t.Fatalf("%+v: T1000 is at %q", c, paths)
		}
		body, _ := os.ReadFile(paths[0])
		if !strings.Contains(string(body), "ターミナルで`lacia "+c.want+"`を実行して") || !strings.Contains(out, "ターミナルでlacia "+c.want+"を実行してください") {
			t.Errorf("%+v: T1000 and the end of setup do not both name lacia %s:\n%s\n%s", c, c.want, body, out)
		}
		if told := strings.Contains(out, "まだlaciaのコマンドを名前で呼べません"); told == c.onPath {
			t.Errorf("%+v: the end of setup tells how to put ~/.local/bin on PATH: %v\n%s", c, told, out)
		}
	}
}

// lacia setup refuses a repository with something else in it, and the
// places the OS guards or syncs.
func TestSetupRefuses(t *testing.T) {
	env, home := setupEnv(t)
	work := filepath.Join(t.TempDir(), "work")
	gitOut(t, env, "", "init", "--quiet", "-b", "main", work)
	os.WriteFile(filepath.Join(work, "README.md"), []byte("hello\n"), 0o644)
	gitOut(t, env, work, "add", ".")
	gitOut(t, env, work, "commit", "--quiet", "-m", "init")
	remote := filepath.Join(t.TempDir(), "other.git")
	gitOut(t, env, "", "clone", "--quiet", "--bare", work, remote)

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--repo", remote}, "レイシアの記録ではない"},
		{[]string{"--repo", filepath.Join(t.TempDir(), "missing.git")}, "読めませんでした"},
		{[]string{"--repo", remote, "--dir", work}, "別のもの"},
	}
	for _, guarded := range platform.GuardedFolders(home) {
		cases = append(cases, struct {
			args []string
			want string
		}{[]string{"--repo", remote, "--dir", filepath.Join(guarded.Dir, "lacia")}, guarded.Why})
	}
	for _, c := range cases {
		out, err := runChild(t, env, append([]string{"setup", "--name", "田中さん", "--no-autostart", "--no-open"}, c.args...)...)
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("setup %v: %v, want %q\n%s", c.args, err, c.want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "other")); err == nil {
		t.Error("the repository was cloned")
	}
}

// The records take the time zone of the machine, and Tokyo when it tells
// none that Go knows.
func TestLocalZone(t *testing.T) {
	for name, want := range map[string]string{
		"America/New_York": "America/New_York",
		"":                 "Asia/Tokyo",
		"Local":            "Asia/Tokyo",
		"JST-9":            "Asia/Tokyo",
	} {
		if got := localZone(name).String(); got != want {
			t.Errorf("localZone(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestRepoName(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/tanaka/tanaka-lacia.git": "tanaka-lacia",
		"git@github.com:tanaka/tanaka-lacia.git":     "tanaka-lacia",
		"/tmp/records.git/":                          "records",
	} {
		if got := repoName(url); got != want {
			t.Errorf("repoName(%q) = %q, want %q", url, got, want)
		}
	}
}

// The checks the server makes of its machine find an agent it cannot start.
func TestMachineIssues(t *testing.T) {
	setHome(t, t.TempDir())
	env := serveEnv(t)
	root := templateRecords(t, env)
	c, err := loadServeConfig([]string{"--root", root, "--codex", "/nowhere/codex", "--claude", fakeAgent(t)})
	if err != nil {
		t.Fatal(err)
	}
	issues := machineIssues(t.Context(), c, false)
	if len(issues) != 1 || !strings.Contains(issues[0].Problem, "/nowhere/codex") {
		t.Errorf("issues = %+v", issues)
	}
}

// Each part of the install guide an issue points to is a heading of the
// guide, by the anchor GitHub makes of it: lower case, with spaces made
// hyphens. Those headings carry no punctuation, which GitHub would drop.
func TestGuideSections(t *testing.T) {
	guide, err := os.ReadFile("../../docs/install-guide.md")
	if err != nil {
		t.Fatal(err)
	}
	anchors := map[string]bool{}
	for _, line := range strings.Split(string(guide), "\n") {
		if heading, ok := strings.CutPrefix(strings.TrimLeft(line, "#"), " "); ok && strings.HasPrefix(line, "#") {
			anchors[strings.ReplaceAll(strings.ToLower(strings.Trim(heading, " ")), " ", "-")] = true
		}
	}
	for name, section := range guideSections {
		if !anchors[section] {
			t.Errorf("%s: the guide has no heading for #%s", name, section)
		}
	}
}

// The conversation lacia setup starts for T1000 is lacia claude of the
// installed binary, in the records, with the first message.
func TestTalkWelcome(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lacia")
	// The shell of Git for Windows sees paths in a form of its own, which
	// cygpath turns back.
	bin := fakeScript(t, path, `#!/bin/sh
dir=$(pwd -P)
command -v cygpath >/dev/null && dir=$(cygpath -w "$dir")
printf '%s\n' "$dir" "$@" > "${0%.sh}.out"
`)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	talkWelcome(context.Background(), bin, root, "claude", os.Stdin)
	got, _ := os.ReadFile(path + ".out")
	if want := root + "\nclaude\n" + welcomeMessage + "\n"; string(got) != want {
		t.Errorf("the conversation was started as\n%s\nwant\n%s", got, want)
	}
}

// lacia setup opens the home page only for an owner at a terminal: run by
// another program, with the output kept in a file, it tells the address
// and lacia open instead.
func TestOpenHome(t *testing.T) {
	opener := fakeOpener(t)
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if tty := ownerTerminal(file, file); tty != nil {
		t.Fatalf("a file is taken for the terminal of the owner: %v", tty.Name())
	}
	var out bytes.Buffer
	openHome(context.Background(), &out, "127.0.0.1:10148", ownerTerminal(file, file) != nil)
	if len(opener.opened) != 0 {
		t.Errorf("the browser was opened at %q without a terminal", opener.opened)
	}
	if !strings.Contains(out.String(), "http://127.0.0.1:10148/") || !strings.Contains(out.String(), "lacia open") {
		t.Errorf("setup did not tell how to open the home page:\n%s", out.String())
	}
	openHome(context.Background(), &out, "127.0.0.1:10148", true)
	if want := []string{"http://127.0.0.1:10148/"}; !slices.Equal(opener.opened, want) {
		t.Errorf("the browser was opened at %q, want %q", opener.opened, want)
	}
}

// openerFake records the pages it is asked to open, and answers err.
type openerFake struct {
	opened []string
	err    error
}

func (o *openerFake) Open(_ context.Context, page string) error {
	o.opened = append(o.opened, page)
	return o.err
}

// fakeOpener puts a fake in place of the browser for the test.
func fakeOpener(t *testing.T) *openerFake {
	t.Helper()
	fake := &openerFake{}
	saved := osPlatform
	t.Cleanup(func() { osPlatform = saved })
	osPlatform.Opener = fake
	return fake
}

// lacia open opens the page of the server the commands use. Where the OS
// cannot open a browser, it says so with the page to open instead; any
// other failure tells the page to open by hand.
func TestRunOpen(t *testing.T) {
	t.Setenv("LACIA_API", "http://127.0.0.1:10148")
	t.Setenv("LACIA_TASKS", t.TempDir())
	opener := fakeOpener(t)
	if err := runOpen([]string{"T0001"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"http://127.0.0.1:10148/tasks/T0001"}; !slices.Equal(opener.opened, want) {
		t.Errorf("lacia open opened %q, want %q", opener.opened, want)
	}
	unsupported := &platform.Unsupported{OS: "Linux", Feature: "画面がないので、ブラウザー", Instead: "ほかの端末で開いてください。"}
	opener.err = unsupported
	if err := runOpen(nil); err != unsupported {
		t.Errorf("lacia open returned %v, want the message of the OS", err)
	}
	opener.err = errors.New("exit status 1")
	if err := runOpen(nil); err == nil || !strings.Contains(err.Error(), "http://127.0.0.1:10148/を手で開いてください") {
		t.Errorf("lacia open returned %v, want the page to open by hand", err)
	}
}

// An update replaces the binary of a machine set up before, and runs lacia
// setup of the new one. Where the server is not registered to start at
// login, it stays so: the owner declined it, or the machine only uses the
// commands.
func TestSetupOfAnUpdateAddsNoAutostart(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the registration is for macOS")
	}
	env, home := setupEnv(t)
	label := "jp.imoz.lacia.test-" + strconv.Itoa(os.Getpid())
	env = append(env, "LACIA_LABEL="+label)
	// Should the registration come back, it must not outlive the test.
	t.Cleanup(func() {
		exec.Command("/bin/launchctl", "bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+label).Run()
	})
	remote := filepath.Join(t.TempDir(), "tanaka-lacia.git")
	gitOut(t, env, "", "init", "--quiet", "--bare", "-b", "main", remote)
	if out, err := runChild(t, env, "setup", "--repo", remote, "--name", "田中さん", "--agents", "claude", "--no-autostart", "--no-open"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	out, err := runChild(t, env, "setup", "--no-open")
	if err != nil || !strings.Contains(out, "更新では登録を足さないので、そのままにしました") {
		t.Fatalf("setup of the update: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "LaunchAgents", label+".plist")); err == nil {
		t.Errorf("the update registered the server to start at login:\n%s", out)
	}
}
