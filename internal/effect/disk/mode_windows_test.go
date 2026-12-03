package disk

import "os"

// checkMode is permtest.Check, which this package cannot import: it
// imports this package.
func checkMode(path string, want os.FileMode) error {
	if want&0o077 != 0 {
		_, err := os.Lstat(path)
		return err
	}
	return Private(path)
}
