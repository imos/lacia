package notify

import (
	"io/fs"
	"os"

	"github.com/imos/lacia-system/internal/effect/disk"
)

// privateDirectory refuses a directory that is a symlink, or that someone
// else may read.
func privateDirectory(dir *disk.Dir) error {
	link, err := os.Lstat(dir.Path())
	if err != nil {
		return err
	}
	if link.Mode()&fs.ModeSymlink != 0 || disk.Private(dir.Path()) != nil {
		return ErrDirectoryPrivate
	}
	return nil
}
