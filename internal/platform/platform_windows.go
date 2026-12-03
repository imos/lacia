package platform

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/imos/lacia-system/internal/effect/program"
)

func Current() Platform {
	return Platform{OS: "Windows", Service: taskScheduler{}, Opener: shellOpener{}, Notifier: toaster{}, Awake: executionState{}}
}

// executionState tells Windows that the system is in use, which holds off
// idle sleep but not the sleep the owner asks for. Windows keeps the state
// per thread, so one thread holds it until release.
type executionState struct{}

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

const (
	esSystemRequired = 0x00000001
	esContinuous     = 0x80000000
)

func (executionState) Hold(ctx context.Context, _ string) (func(), error) {
	held, done := make(chan error), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if previous, _, err := setThreadExecutionState.Call(esContinuous | esSystemRequired); previous == 0 {
			held <- fmt.Errorf("SetThreadExecutionState: %w", err)
			return
		}
		held <- nil
		select {
		case <-done:
		case <-ctx.Done():
		}
		setThreadExecutionState.Call(esContinuous)
	}()
	if err := <-held; err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() { close(done) }), nil
}

type shellOpener struct{}

func (shellOpener) Open(ctx context.Context, page string) error {
	if err := webPage(page); err != nil {
		return err
	}
	return program.ShellOpen(ctx, page)
}
