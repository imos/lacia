//go:build unix

package login

import (
	"os"
	"syscall"
)

func separateIdentitySupported() error { return nil }

var (
	setProcessGroups = syscall.Setgroups
	setProcessGID    = syscall.Setgid
	setProcessUID    = syscall.Setuid
)

func readOnlyFS(path string) bool {
	var stat syscall.Statfs_t
	// ST_RDONLY on Linux and MNT_RDONLY on macOS are both 1.
	return syscall.Statfs(path, &stat) == nil && uint64(stat.Flags)&1 != 0
}

func owner(info os.FileInfo) (uid, gid int, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(stat.Uid), int(stat.Gid), true
}
