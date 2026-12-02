package program

import (
	"context"
	"testing"
)

func TestBrowserRejectsNonWebActions(t *testing.T) {
	for _, input := range []string{"file:///C:/Windows/notepad.exe", "ms-settings:", "https:///no-host", "https://user@example.test", "http://[invalid"} {
		if err := Browser(context.Background(), input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
