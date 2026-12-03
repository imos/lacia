//go:build unix

package permtest

import (
	"fmt"
	"os"
)

func check(path string, want os.FileMode) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() != want {
		return fmt.Errorf("%s: mode %v, want %v", path, info.Mode().Perm(), want)
	}
	return nil
}
