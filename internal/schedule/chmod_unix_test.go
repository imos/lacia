//go:build unix

package schedule

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These open files to others, or close a directory to its owner, by the
// permission bits, which Windows does not have. disk.Private's tests refuse
// a file of another owner there.

func TestAPublicCredentialIsRefused(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	if !d.Routing.Authorized("desk", strings.Repeat("a", 40)) {
		t.Fatal("a private credential was refused")
	}
	os.Chmod(secret, 0644)
	if d.Routing.Authorized("desk", strings.Repeat("a", 40)) {
		t.Fatal("public credential accepted")
	}
}

// Losing the outcome of one conversation stops the worker, as a worker that
// cannot remember must not go on.
func TestWorkerStopsWhenAnOutcomeCannotBeSaved(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	drop := false
	server := workerServer(t, d, &drop)
	defer server.Close()
	d.EnqueueRequest("tell-1", "chat-1", "local", "", "prompt", OwnerInput{}, time.Now())
	dir := t.TempDir()
	state := stateFile(t, filepath.Join(dir, "worker.json"))
	w := &Worker{Config: WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}, State: state,
		RunConversation: func(context.Context, Execution, string) (string, error) {
			os.Chmod(dir, 0o500)
			return "done", nil
		}}
	defer os.Chmod(dir, 0o700)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.Run(ctx); !errors.Is(err, errWorkerState) {
		t.Errorf("Run = %v", err)
	}
}
