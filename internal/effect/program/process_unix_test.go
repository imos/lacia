//go:build unix

package program

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// StopGroup ends the leader and what it started, which a signal to the
// leader alone would leave running.
func TestStopGroup(t *testing.T) {
	childPID := filepath.Join(t.TempDir(), "child")
	cmd := Sh().Command(context.Background(), "-c", `trap "" TERM; sleep 60 & echo $! > "$1"; wait`, "sh", childPID)
	if _, err := StartDetached(cmd); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait()
	var child int
	for deadline := time.Now().Add(5 * time.Second); child == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(childPID)
		child, _ = strconv.Atoi(strings.TrimSpace(string(data)))
	}
	if child == 0 {
		t.Fatal("the child did not start")
	}
	// The leader ignores SIGTERM, so it is killed after the grace.
	if err := StopGroup(cmd.Process.Pid, 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ProcessAlive(child) || ProcessAlive(cmd.Process.Pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the group is still running")
		}
	}
	if err := StopGroup(cmd.Process.Pid, 0); err != nil {
		t.Errorf("stopping an ended group: %v", err)
	}
}
