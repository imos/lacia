package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
)

// lacia setup asks about each missing tool only, installs what the owner
// takes, and tells how to install the rest later. A failure does not stop
// the others.
func TestOfferTools(t *testing.T) {
	var done []string
	tool := func(name string, err error) setupTool {
		return setupTool{name: name, about: "about " + name, from: "from " + name, later: "later " + name,
			install: func(context.Context) error { done = append(done, name); return err }}
	}
	missing := []setupTool{tool("Git", nil), tool("gh", nil), tool("Codex", errors.New("offline")), tool("Claude Code", nil)}
	for _, c := range []struct {
		mode, answers string
		installed     []string
		said          []string
		any           bool
	}{
		// Enter takes the default, n declines.
		{mode: "", answers: "\nn\ny\nno\n", installed: []string{"Git", "Codex"}, any: true,
			said: []string{"from Git", "ghは入れずに進めます。あとで入れるときは、later gh", "Codexを入れられませんでした: offline", "later Claude Code"}},
		{mode: installToolsYes, installed: []string{"Git", "gh", "Codex", "Claude Code"}, any: true},
		{mode: installToolsNo, said: []string{"later Git", "later gh", "later Codex", "later Claude Code"}},
		// Nothing to read takes the default, as an empty line does.
		{mode: "", answers: "", installed: []string{"Git", "gh", "Codex", "Claude Code"}, any: true},
	} {
		done = nil
		var out bytes.Buffer
		a := &asker{in: bufio.NewReader(strings.NewReader(c.answers)), out: &out}
		any := offerTools(context.Background(), a, &out, missing, c.mode)
		if !slices.Equal(done, c.installed) || any != c.any {
			t.Errorf("mode %q, answers %q: installed %v (%v), want %v", c.mode, c.answers, done, any, c.installed)
		}
		for _, want := range append(c.said, "Git、gh、Codex、Claude Codeが見つかりませんでした") {
			if !strings.Contains(out.String(), want) {
				t.Errorf("mode %q: the output lacks %q:\n%s", c.mode, want, out.String())
			}
		}
	}
	if offerTools(context.Background(), nil, nil, nil, "") {
		t.Error("nothing missing installed something")
	}
}

// Both agents are offered only when neither is installed and none was
// chosen; a chosen one is offered when it is missing.
func TestAgentsToOffer(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if got := agentsToOffer(""); !slices.Equal(got, []string{caller.Codex, caller.Claude}) {
		t.Errorf("none installed: %v", got)
	}
	if got := agentsToOffer(caller.Claude); !slices.Equal(got, []string{caller.Claude}) {
		t.Errorf("claude chosen: %v", got)
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	writeFile(t, filepath.Join(bin, name), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := agentsToOffer(agentsRecommended); got != nil {
		t.Errorf("claude installed, recommended: %v", got)
	}
	if got := agentsToOffer(caller.Codex); !slices.Equal(got, []string{caller.Codex}) {
		t.Errorf("claude installed, codex chosen: %v", got)
	}
}

// gh is taken from the latest release, checked against its checksums, and
// put beside lacia; a wrong checksum leaves nothing.
func TestInstallGh(t *testing.T) {
	asset, err := ghAsset("9.9.9")
	if err != nil {
		t.Skip(err)
	}
	inner := "gh_9.9.9_x/bin/gh"
	if strings.HasSuffix(ghBinary, ".exe") {
		inner = "bin/gh.exe"
	}
	archive := ghTestArchive(t, asset, map[string]string{"gh_9.9.9_x/LICENSE": "MIT", inner: "the gh"})
	for _, c := range []struct {
		name, sums, fails string
	}{
		{name: "installed", sums: fmt.Sprintf("%x  %s\n%x  other.zip\n", sha256.Sum256(archive), asset, sha256.Sum256(nil))},
		{name: "wrong sum", sums: fmt.Sprintf("%x  %s\n", sha256.Sum256(nil), asset), fails: "チェックサムの一覧と合いません"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("USERPROFILE", os.Getenv("HOME"))
			mux := http.NewServeMux()
			mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/releases/tag/v9.9.9", http.StatusFound)
			})
			mux.HandleFunc("/releases/tag/v9.9.9", func(http.ResponseWriter, *http.Request) {})
			mux.HandleFunc("/releases/download/v9.9.9/gh_9.9.9_checksums.txt", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, c.sums) })
			mux.HandleFunc("/releases/download/v9.9.9/"+asset, func(w http.ResponseWriter, _ *http.Request) { w.Write(archive) })
			server := httptest.NewServer(mux)
			defer server.Close()
			tools, err := disk.OpenTools(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer tools.Close()
			err = installGh(context.Background(), tools, server.URL+"/releases")
			got, _ := tools.ReadFile(ghBinary)
			if c.fails != "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) || got != nil {
					t.Errorf("err = %v, gh = %q", err, got)
				}
				return
			}
			if err != nil || string(got) != "the gh" {
				t.Fatalf("err = %v, gh = %q", err, got)
			}
		})
	}
}

func ghTestArchive(t *testing.T, asset string, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	if strings.HasSuffix(asset, ".zip") {
		w := zip.NewWriter(&b)
		for name, content := range files {
			f, _ := w.Create(name)
			f.Write([]byte(content))
		}
		w.Close()
		return b.Bytes()
	}
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for name, content := range files {
		w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg})
		w.Write([]byte(content))
	}
	w.Close()
	gz.Close()
	return b.Bytes()
}
