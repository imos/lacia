package jaspacing

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Check the same authored documents even in a checkout without Git. The
// examples in testdata, local work and the records repo are separate scopes.
func TestRepositoryMarkdown(t *testing.T) {
	root := os.DirFS("../..")
	check := func(path string) {
		source, err := fs.ReadFile(root, path)
		if err != nil {
			t.Error(err)
			return
		}
		edits, err := MarkdownEdits(source)
		if err != nil {
			t.Errorf("%s: %v", path, err)
		} else if len(edits) > 0 {
			t.Errorf("%s:%d: 日本語と英数字などのあいだの空白を詰めてください", path, edits[0].Line)
		}
	}
	files, err := fs.Glob(root, "*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		check(path)
	}
	for _, dir := range []string{"docs", "internal"} {
		err := fs.WalkDir(root, dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".") {
					return fs.SkipDir
				}
			} else if filepath.Ext(path) == ".md" {
				check(path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
