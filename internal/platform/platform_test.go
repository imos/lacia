package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The programs that open pages also open files and start applications, so
// only web pages reach them, on every OS.
func TestOpenerRefusesWhatIsNotAWebPage(t *testing.T) {
	for _, input := range []string{"file:///C:/Windows/notepad.exe", "ms-settings:", "https:///no-host", "https://user@example.test", "http://[invalid", "/Applications/Calculator.app"} {
		err := Current().Opener.Open(context.Background(), input)
		if err == nil || errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%q was not refused as a page: %v", input, err)
		}
	}
}

// An unsupported feature is told with what to do instead, and callers can
// tell it from a failure.
func TestUnsupported(t *testing.T) {
	var err error = &Unsupported{OS: "Linux", Feature: "通知", Instead: "Webの画面で確かめてください。"}
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Error("errors.Is(err, errors.ErrUnsupported) does not hold")
	}
	if want := "Linuxでは、通知を使えません。Webの画面で確かめてください。"; err.Error() != want {
		t.Errorf("the message is %q, want %q", err.Error(), want)
	}
}

func TestOpenInsteadNamesThePage(t *testing.T) {
	if got := openInstead("http://127.0.0.1:10148/"); !strings.HasPrefix(got, "http://127.0.0.1:10148/を") {
		t.Errorf("the advice does not start with the page: %q", got)
	}
}

// Where lacia does not register the server, every step says so, except
// the restart: a supervisor lacia does not know of may start it again.
func TestNoService(t *testing.T) {
	ctx, service := context.Background(), noService{"FreeBSD"}
	if _, err := service.Status(ctx, "jp.example.test"); !errors.Is(err, errors.ErrUnsupported) || !strings.HasPrefix(err.Error(), "FreeBSDでは") {
		t.Errorf("Status returned %v", err)
	}
	if _, err := service.Register(ctx, ServiceDef{}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Register returned %v", err)
	}
	if err := service.Start(ctx, "", nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Start returned %v", err)
	}
	if err := service.Stop(ctx, "", nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Stop returned %v", err)
	}
	if err := service.Unregister(ctx, ""); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Unregister returned %v", err)
	}
	if err := service.RestartAfterExit(ctx, ""); err != nil {
		t.Errorf("RestartAfterExit returned %v", err)
	}
}
