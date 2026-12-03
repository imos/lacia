package disk

import (
	"errors"
	"path/filepath"
	"strings"
)

// errNotPrivate is what Private says of a file someone else may read.
var errNotPrivate = errors.New("所有者が別の利用者か、所有者のほかにも権限があります")

// Within reports whether dir is root or lies under it.
func Within(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
