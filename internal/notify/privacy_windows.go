package notify

import "github.com/imos/lacia-system/internal/effect/disk"

// The manifest is for the macOS notification app. Unix permission bits do
// not establish whether its directory is private on Windows.
func privateDirectory(*disk.Dir) error { return ErrDirectoryPrivate }
