package platform

import (
	"context"
	"testing"
)

// Windows tells it is in use from the thread that holds, until release.
func TestExecutionState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release, err := Current().Awake.Hold(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
	if _, err := Current().Awake.Hold(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	cancel()
}
