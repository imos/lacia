package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The repository offered for the records is lacia-records in the owner's
// account, and <user>-lacia-records in an organization, on a page filled
// in to be private.
func TestPlanRepo(t *testing.T) {
	for _, c := range []struct{ user, org, url, page string }{
		{"tanaka", "", "https://github.com/tanaka/lacia-records.git", "https://github.com/new?name=lacia-records&owner=tanaka&visibility=private"},
		{"tanaka", "acme", "https://github.com/acme/tanaka-lacia-records.git", "https://github.com/new?name=tanaka-lacia-records&owner=acme&visibility=private"},
		{"", "", "", "https://github.com/new?name=lacia-records&owner=%40me&visibility=private"},
	} {
		p := planRepo(c.user, c.org)
		if c.url != "" && p.url() != c.url {
			t.Errorf("planRepo(%q, %q).url() = %q, want %q", c.user, c.org, p.url(), c.url)
		}
		if got := newRepoPage(p); got != c.page {
			t.Errorf("newRepoPage(%q, %q) = %q, want %q", c.user, c.org, got, c.page)
		}
	}
}

// With gh logged in, an empty answer makes the private repository with gh.
func TestOfferRepoWithGh(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\necho \"$*\" >> " + calls + "\ncase \"$1 $2\" in\n\"api user\") echo tanaka ;;\n\"repo view\") exit 1 ;;\nesac\n"
	os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, c := range []struct{ org, url, create string }{
		{"", "https://github.com/tanaka/lacia-records.git", "repo create tanaka/lacia-records --private"},
		{"acme", "https://github.com/acme/tanaka-lacia-records.git", "repo create acme/tanaka-lacia-records --private"},
	} {
		os.Remove(calls)
		a := &asker{in: bufio.NewReader(strings.NewReader("\n")), out: io.Discard}
		got, err := offerRepo(context.Background(), &setupOptions{githubOrg: c.org}, a)
		if err != nil || got != c.url {
			t.Errorf("offerRepo(org %q) = %q, %v, want %q", c.org, got, err, c.url)
		}
		if log, _ := os.ReadFile(calls); !strings.Contains(string(log), c.create) {
			t.Errorf("gh was called with:\n%s\nwant %q", log, c.create)
		}
	}
}

// The records go to ~/lacia, unless something else is there, as a clone of
// lacia itself or a link that points nowhere.
func TestDefaultRecordsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := "https://github.com/tanaka/lacia-records.git"
	if dir, note := defaultRecordsDir(context.Background(), repo); dir != filepath.Join(home, "lacia") || note != "" {
		t.Errorf("with nothing there: %q, %q", dir, note)
	}
	os.Symlink(filepath.Join(home, "missing"), filepath.Join(home, "lacia"))
	if dir, note := defaultRecordsDir(context.Background(), repo); dir != filepath.Join(home, "lacia-records") || note == "" {
		t.Errorf("with a link there: %q, %q", dir, note)
	}
}
