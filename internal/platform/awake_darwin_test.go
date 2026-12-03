package platform

import (
	"context"
	"testing"
)

func TestCaffeinate(t *testing.T) {
	release, err := Current().Awake.Hold(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
}
