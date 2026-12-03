package lacia

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// install.sh is run against a release served from this machine, with a
// binary that only writes down how lacia setup was called.
func TestInstallScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		// install.sh installs on macOS and Linux; Windows has install.ps1,
		// which TestInstallFromRelease runs.
		t.Skip("install.sh is for macOS and Linux")
	}
	for _, tool := range []string{"sh", "curl", "awk", "mktemp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not here: %v", tool, err)
		}
	}
	binary := "#!/bin/sh\necho \"$@\" \"id=$LACIA_GOOGLE_CLIENT_ID\" > \"$HOME/called\"\n"
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(binary)))
	for _, c := range []struct {
		name, platform, asset, sums, fails string
	}{
		{name: "setup", platform: "Darwin arm64", sums: sum + "  lacia-darwin-arm64\n"},
		{name: "wrong sum", platform: "Darwin arm64", sums: strings.Repeat("0", 64) + "  lacia-darwin-arm64\n", fails: "チェックサムの一覧と合いません"},
		{name: "not listed", platform: "Darwin arm64", sums: sum + "  lacia-linux-amd64\n", fails: "チェックサムの一覧と合いません"},
		{name: "linux", platform: "Linux x86_64", asset: "lacia-linux-amd64", sums: sum + "  lacia-linux-amd64\n"},
		{name: "linux arm", platform: "Linux aarch64", asset: "lacia-linux-arm64", sums: sum + "  lacia-linux-arm64\n"},
		{name: "intel mac", platform: "Darwin x86_64", asset: "lacia-darwin-amd64", sums: sum + "  lacia-darwin-amd64\n"},
		{name: "no release", platform: "FreeBSD amd64", sums: sum + "  lacia-darwin-arm64\n", fails: "make install"},
	} {
		if c.asset == "" {
			c.asset = "lacia-darwin-arm64"
		}
		t.Run(c.name, func(t *testing.T) {
			release := http.NewServeMux()
			release.HandleFunc("/download/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, c.sums) })
			release.HandleFunc("/download/"+c.asset, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, binary) })
			server := httptest.NewServer(release)
			defer server.Close()

			home, bin := t.TempDir(), t.TempDir()
			// The platform comes from uname; this one tells what the case needs.
			system, machine, _ := strings.Cut(c.platform, " ")
			uname := fmt.Sprintf("#!/bin/sh\ncase $1 in -s) echo %s ;; -m) echo %s ;; esac\n", system, machine)
			if err := os.WriteFile(filepath.Join(bin, "uname"), []byte(uname), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "install.sh", "--repo", "https://github.com/example/records.git")
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"LACIA_DOWNLOAD_URL="+server.URL+"/download", "LACIA_GOOGLE_CLIENT_ID=id.apps.example")
			out, err := cmd.CombinedOutput()
			called, _ := os.ReadFile(filepath.Join(home, "called"))
			if c.fails != "" {
				if err == nil || !strings.Contains(string(out), c.fails) || len(called) > 0 {
					t.Errorf("err = %v, called = %q, output:\n%s", err, called, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			if want := "setup --repo https://github.com/example/records.git id=id.apps.example\n"; string(called) != want {
				t.Errorf("called = %q, want %q", called, want)
			}
		})
	}
}

// The images of the install guide stay within 1 MiB in all, so that a clone
// of lacia does not grow much with them (docs/install-guide.md).
func TestGuideImagesFit(t *testing.T) {
	total := int64(0)
	err := filepath.WalkDir("docs/images", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		total += info.Size()
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if total > 1<<20 {
		t.Errorf("the images under docs/images are %d bytes, over 1 MiB", total)
	}
}

// The line of the install guide sets up a machine with nothing of lacia
// on it, from a release served from this machine, with the binary built
// from this source: install.sh on macOS and Linux, install.ps1 on Windows.
// lacia update then takes a newer release through the same script, the
// line run again on a machine set up asks nothing, and a binary that does
// not match its checksum is refused. It builds lacia twice and runs lacia
// setup for real in a home of its own, so it runs only when
// LACIA_INSTALL_TEST is set, as the CI does on each OS.
func TestInstallFromRelease(t *testing.T) {
	if os.Getenv("LACIA_INSTALL_TEST") == "" {
		t.Skip("set LACIA_INSTALL_TEST=1 to install from a release served here")
	}
	asset, script := "lacia-"+runtime.GOOS+"-"+runtime.GOARCH, "install.sh"
	if runtime.GOOS == "windows" {
		asset, script = asset+".exe", "install.ps1"
	}
	builds := map[string][]byte{}
	for _, version := range []string{"v0.0.1-test", "v0.0.2-test"} {
		out := filepath.Join(t.TempDir(), asset)
		if b, err := exec.Command("go", "build", "-ldflags", "-X main.release="+version, "-o", out, "./cmd/lacia").CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, b)
		}
		builds[version], _ = os.ReadFile(out)
	}
	current, broken := "v0.0.1-test", false
	release := http.NewServeMux()
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	release.HandleFunc("/"+script, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(body)
	})
	release.HandleFunc("/download/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) {
		sum := sha256.Sum256(builds[current])
		if broken {
			sum = sha256.Sum256(nil)
		}
		fmt.Fprintf(w, "%x  %s\n", sum, asset)
	})
	release.HandleFunc("/download/"+asset, func(w http.ResponseWriter, _ *http.Request) { w.Write(builds[current]) })
	server := httptest.NewServer(release)
	defer server.Close()

	home := t.TempDir()
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, "LACIA_") && !strings.HasPrefix(name, "GIT_") && name != "HOME" && name != "USERPROFILE" && name != "XDG_CONFIG_HOME" {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+home, "USERPROFILE="+home, "LACIA_LABEL=jp.imoz.lacia.install-test",
		"LACIA_DOWNLOAD_URL="+server.URL+"/download", "LACIA_INSTALL_URL="+server.URL+"/"+script, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Env, cmd.Stdin = env, strings.NewReader("")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// line is the line of the install guide, with the arguments of lacia
	// setup when there are any.
	line := func(args ...string) (string, error) {
		if runtime.GOOS == "windows" {
			command := "irm -UseBasicParsing '" + server.URL + "/install.ps1' | iex"
			if len(args) > 0 {
				command = "& ([scriptblock]::Create((irm -UseBasicParsing '" + server.URL + "/install.ps1'))) '" + strings.Join(args, "' '") + "'"
			}
			return run("powershell", "-NoLogo", "-NoProfile", "-Command", command)
		}
		return run("sh", append([]string{"-c", `curl -fsSL "$0/install.sh" | sh -s -- "$@"`, server.URL}, args...)...)
	}
	remote, records := filepath.Join(t.TempDir(), "records.git"), filepath.Join(home, "records")
	if out, err := run("git", "init", "--quiet", "--bare", "-b", "main", remote); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if out, err := line("--repo", remote, "--dir", records, "--name", "Lacia CI", "--agents", "codex", "--no-autostart", "--no-open", "--install-tools=no"); err != nil {
		t.Fatalf("the first install: %v\n%s", err, out)
	} else {
		t.Logf("the first install:\n%s", out)
	}
	installed := filepath.Join(home, ".lacia", "bin", "lacia")
	if runtime.GOOS == "windows" {
		installed += ".exe"
	}
	if out, err := run(installed, "task", "show", "--root", records, "T1000"); err != nil {
		t.Fatalf("the first task: %v\n%s", err, out)
	}

	current = "v0.0.2-test"
	if out, err := run(installed, "update"); err != nil {
		t.Fatalf("lacia update: %v\n%s", err, out)
	}
	if out, _ := run(installed, "version"); !strings.Contains(out, "v0.0.2-test") {
		t.Errorf("lacia version after the update:\n%s", out)
	}
	if out, err := line(); err != nil {
		t.Errorf("the line again on a machine set up: %v\n%s", err, out)
	}

	broken = true
	before, _ := os.ReadFile(installed)
	out, err := line()
	if after, _ := os.ReadFile(installed); err == nil || !strings.Contains(out, "チェックサムの一覧と合いません") || !bytes.Equal(before, after) {
		t.Errorf("a binary that does not match: err = %v, replaced = %v\n%s", err, !bytes.Equal(before, after), out)
	}
}
