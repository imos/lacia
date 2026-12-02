//go:build unix

package notify

import (
	"io/fs"
	"os"
	"syscall"

	"github.com/imos/lacia-system/internal/effect/disk"
)

// privateDirectory refuses a directory that is a symlink, belongs to
// someone else, or is open to group or others.
func privateDirectory(dir *disk.Dir) error {
	link, err := os.Lstat(dir.Path())
	if err != nil {
		return err
	}
	info, err := os.Stat(dir.Path())
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if link.Mode()&fs.ModeSymlink != 0 || !ok || int(stat.Uid) != os.Getuid() || info.Mode().Perm()&0o077 != 0 {
		return ErrDirectoryPrivate
	}
	return nil
}
