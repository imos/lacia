//go:build unix

package discord

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadPDFRefusesPipe(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "local")
	if err := os.Mkdir(local, 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(local, "pipe.pdf"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadPDF(root, "pipe.pdf"); err == nil {
		t.Fatal("accepted a named pipe")
	}
}
