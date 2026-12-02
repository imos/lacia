package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

const workKubeLockName = "config.lock"
const workKubeLockOwner = "lacia-work-auth-v1"

func acquireWorkKubeLock(dir *disk.Dir, pid int) (func(), error) {
	marker := []byte(fmt.Sprintf("%s %d %s\n", workKubeLockOwner, pid, rand.Text()))
	if err := dir.CreateNewAtomic(workKubeLockName, marker, 0o600); err != nil {
		return nil, err
	}
	return func() { removeOwnedWorkLock(dir, marker) }, nil
}

func removeOwnedWorkLock(dir *disk.Dir, marker []byte) {
	before, err := dir.Lstat(workKubeLockName)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0o600 || before.Size() > 128 {
		return
	}
	current, err := dir.ReadFile(workKubeLockName)
	if err != nil || !bytes.Equal(current, marker) {
		return
	}
	after, err := dir.Lstat(workKubeLockName)
	if err == nil && os.SameFile(before, after) {
		dir.Remove(workKubeLockName)
	}
}

func clearStaleWorkKubeLock(dir *disk.Dir, gone func(int) bool) {
	info, err := dir.Lstat(workKubeLockName)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 128 {
		return
	}
	data, err := dir.ReadFile(workKubeLockName)
	if err != nil {
		return
	}
	fields := strings.Fields(string(data))
	if len(fields) != 3 || fields[0] != workKubeLockOwner || len(fields[2]) < 26 || len(fields[2]) > 64 {
		return
	}
	pid, err := strconv.Atoi(fields[1])
	if err == nil && pid > 1 && gone(pid) {
		removeOwnedWorkLock(dir, data)
	}
}

func recoverWorkKubeLock() {
	if runtime.GOOS != "darwin" {
		return
	}
	dir, err := disk.OpenWorkKubeConfig()
	if err != nil {
		return
	}
	defer dir.Close()
	clearStaleWorkKubeLock(dir, func(pid int) bool { return !program.ProcessAlive(pid) })
}
