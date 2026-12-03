//go:build unix

package disk

import (
	"os"
	"syscall"
)

// Private reports, as nil, that what path names belongs to the user lacia
// runs as, and that neither the group nor others have any permission on it.
// A symbolic link is followed.
func Private(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || info.Mode().Perm()&0o077 != 0 {
		return &os.PathError{Op: "private", Path: path, Err: errNotPrivate}
	}
	return nil
}
