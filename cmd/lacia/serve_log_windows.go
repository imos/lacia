package main

import (
	"os"

	"github.com/imos/lacia-system/internal/effect/disk"
)

const maxServeLog = 10 << 20

// This rotation redirects file descriptors inherited from launchd.
func rotateServeLog(*disk.Dir, int64, ...*os.File) error { return nil }
