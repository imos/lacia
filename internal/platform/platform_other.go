//go:build !darwin && !linux && !windows

package platform

import (
	"context"
	"runtime"
)

func Current() Platform {
	return Platform{OS: runtime.GOOS, Service: noService{runtime.GOOS}, Opener: noOpener{}, Notifier: noNotifier{}, Awake: noAwake{}}
}

type noAwake struct{}

func (noAwake) Hold(context.Context, string) (func(), error) {
	return nil, &Unsupported{OS: runtime.GOOS, Feature: "作業のあいだスリープを止める処理", Instead: "作業は続けます。"}
}

type noNotifier struct{}

func (noNotifier) Show(context.Context, Notification) error {
	return &Unsupported{OS: runtime.GOOS, Feature: "通知", Instead: notifyInstead}
}

type noOpener struct{}

func (noOpener) Open(_ context.Context, page string) error {
	if err := webPage(page); err != nil {
		return err
	}
	return &Unsupported{OS: runtime.GOOS, Feature: "ブラウザーで開く処理", Instead: openInstead(page)}
}

// GuardedFolders is empty: no folder here is known to break a repository.
func GuardedFolders(string) []Guarded { return nil }
