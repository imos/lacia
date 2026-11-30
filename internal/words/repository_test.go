package words

import (
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
)

// What Lacia's own text says is what she learns to write from, so the words
// to replace must not come back in the documents, the rules, the pages and
// the messages of the commands. A name another product shows can stay in 「」.
func TestRepositoryWords(t *testing.T) {
	all, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	terms := Of(all, true)
	root := os.DirFS("../..")
	check := func(name string) {
		source, err := fs.ReadFile(root, name)
		if err != nil {
			t.Error(err)
			return
		}
		if path.Ext(name) == ".go" {
			checkStrings(t, terms, name, source)
			return
		}
		for _, hit := range Find(terms, string(source)) {
			t.Errorf("%s:%s", name, hit)
		}
	}
	top, err := fs.ReadDir(root, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range top {
		if name := entry.Name(); !entry.IsDir() && (path.Ext(name) == ".md" || path.Ext(name) == ".sh" || name == "Makefile") {
			check(name)
		}
	}
	for _, dir := range []string{"cmd", "docs", "internal", "macos", "scripts", "tools"} {
		err := fs.WalkDir(root, dir, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".") {
					return fs.SkipDir
				}
				return nil
			}
			switch path.Ext(name) {
			case ".go", ".md", ".html", ".js", ".swift", ".sh", ".py", ".conf":
				if !strings.HasSuffix(name, "_test.go") {
					check(name)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// checkStrings looks at the text a program shows. Comments are English.
func checkStrings(t *testing.T, terms []Term, name string, source []byte) {
	t.Helper()
	files := token.NewFileSet()
	file := files.AddFile(name, -1, len(source))
	var s scanner.Scanner
	s.Init(file, source, nil, 0)
	for {
		pos, kind, literal := s.Scan()
		if kind == token.EOF {
			return
		}
		if kind != token.STRING {
			continue
		}
		text, err := strconv.Unquote(literal)
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range Find(terms, text) {
			t.Errorf("%s: %s", files.Position(pos), hit)
		}
	}
}
