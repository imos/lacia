package main

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
)

func TestWorkKubeLockSurvivesOrClearsAccordingToItsOwner(t *testing.T) {
	dir, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	unlock, err := acquireWorkKubeLock(dir, 1234)
	if err != nil {
		t.Fatal(err)
	}
	lock := func() []byte {
		t.Helper()
		data, err := dir.ReadFile(workKubeLockName)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	clearStaleWorkKubeLock(dir, func(int) bool { return false })
	if len(lock()) == 0 {
		t.Fatal("owner marker is missing")
	}
	if _, err := acquireWorkKubeLock(dir, 9999); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("ignored an active config.lock: %v", err)
	}
	clearStaleWorkKubeLock(dir, func(pid int) bool { return pid == 1234 })
	if _, err := dir.Lstat(workKubeLockName); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dead worker's lock remains: %v", err)
	}
	if err := dir.CreateNew(workKubeLockName, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unlock()
	clearStaleWorkKubeLock(dir, func(int) bool { return true })
	if lock() == nil {
		t.Fatal("removed another tool's empty lock")
	}
}
