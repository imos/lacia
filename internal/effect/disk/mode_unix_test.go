//go:build unix

package disk

import (
	"fmt"
	"os"
)

// checkMode is permtest.Check, which this package cannot import: it
// imports this package.
func checkMode(path string, want os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() != want {
		return fmt.Errorf("%s: mode %v, want %v", path, info.Mode().Perm(), want)
	}
	return nil
}
