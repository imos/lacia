package self

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// On Windows the night does not start Codex, and says why.
func TestCodexNightIsUnsupportedOnWindows(t *testing.T) {
	think, closeSession, err := CodexNight{Executable: "codex-that-must-not-start"}.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession()
	_, err = think(context.Background(), "整理")
	if !errors.Is(err, errUnguarded) || !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "self-agent = claude") {
		t.Errorf("think returned %v", err)
	}
}
