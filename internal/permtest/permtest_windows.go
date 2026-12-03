package permtest

import (
	"os"

	"github.com/imos/lacia-system/internal/effect/disk"
)

func check(path string, want os.FileMode) error {
	if want&0o077 != 0 {
		_, err := os.Stat(path)
		return err
	}
	return disk.Private(path)
}
