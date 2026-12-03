//go:build unix

package localstorage

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Open each component from its parent so symbolic links are never traversed.
func openRoot(path string) (*os.File, error) {
	dir, err := os.Open(string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	for name := range strings.SplitSeq(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator)) {
		if name == "" {
			continue
		}
		next, err := openDir(dir, name)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func openDir(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, unix.O_DIRECTORY)
}

func openFile(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, unix.O_NONBLOCK)
}

func openAt(parent *os.File, name string, flags int) (*os.File, error) {
	path := filepath.Join(parent.Name(), name)
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|flags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func statAt(parent *os.File, name string) (node, error) {
	var stat unix.Stat_t
	err := unix.Fstatat(int(parent.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	return nodeOf(&stat), err
}

func statOf(f *os.File) (node, error) {
	var stat unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &stat)
	return nodeOf(&stat), err
}

func nodeOf(stat *unix.Stat_t) node {
	n := node{
		id:      inode{device: uint64(stat.Dev), number: uint64(stat.Ino)},
		bytes:   stat.Blocks * 512,
		updated: time.Unix(stat.Mtim.Unix()),
	}
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		n.kind = link
	case unix.S_IFDIR:
		n.kind = directory
	}
	return n
}
