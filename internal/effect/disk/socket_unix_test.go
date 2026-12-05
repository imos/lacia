//go:build unix

package disk

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// The socket of lacia agents goes in a directory only its owner may enter,
// where a socket left from before is removed.
func TestPrepareAgentsSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "agents")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "own", "s")
	if err := PrepareAgentsSocket(socket); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Dir(socket)); info.Mode().Perm() != 0o700 {
		t.Errorf("mode %v; want 0700", info.Mode().Perm())
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	if err := PrepareAgentsSocket(socket); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(socket); !os.IsNotExist(err) {
		t.Errorf("the old socket is still there: %v", err)
	}
	os.Chmod(dir, 0o755)
	if err := PrepareAgentsSocket(filepath.Join(dir, "s")); err == nil {
		t.Error("accepted a directory others may enter")
	}
}
