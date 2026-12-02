// Package docs holds the text of the rules, and reads a document as a task
// repository has it: replaced by rules/<name>.md, or added to in
// rules/<name>.local.md.
package docs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/docs/builtin"
)

// FS contains the embedded rules, named as they are under rules/.
var FS, _ = fs.Sub(builtin.Defaults, "defaults/rules")

// Dir is where a task repository keeps its own versions.
const Dir = "rules"

// Read returns a document, and whether it is the repository's own.
func Read(root, name string) (text string, own bool, err error) {
	if name == "" || strings.ContainsAny(name, `/\.`) {
		return "", false, fmt.Errorf("「%s」という決まりの文書はありません", name)
	}
	if root != "" {
		data, err := os.ReadFile(filepath.Join(root, Dir, name+".md"))
		if err == nil {
			return string(data), true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
	}
	data, err := fs.ReadFile(FS, name+".md")
	if err != nil {
		return "", false, fmt.Errorf("「%s」という決まりの文書はありません。lacia rules listで一覧を見られます", name)
	}
	return string(data), false, nil
}

// ReadAll is Read with the repository's additions at the end.
func ReadAll(root, name string) (string, error) {
	text, _, err := Read(root, name)
	if err != nil || root == "" {
		return text, err
	}
	extra, err := os.ReadFile(filepath.Join(root, Dir, name+".local.md"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return text, nil
	case err != nil:
		return "", err
	}
	return strings.TrimRight(text, "\n") + "\n\n" + strings.TrimSpace(string(extra)) + "\n", nil
}
