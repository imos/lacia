// Package platform holds what lacia asks of the operating system and that
// differs between macOS, Linux and Windows. Current picks the
// implementations by build constraints, so the callers do not look at
// runtime.GOOS.
package platform

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

// Platform is what this OS offers. Tests put fakes in its place.
type Platform struct {
	OS       string // "macOS", "Linux", "Windows": shown in messages
	Service  Service
	Opener   Opener
	Notifier Notifier
	Awake    Awake
}

// Unsupported says that this OS lacks a feature, and what to do instead.
// errors.Is(err, errors.ErrUnsupported) holds.
type Unsupported struct{ OS, Feature, Instead string }

func (u *Unsupported) Error() string {
	return fmt.Sprintf("%sでは、%sを使えません。%s", u.OS, u.Feature, u.Instead)
}

func (u *Unsupported) Unwrap() error { return errors.ErrUnsupported }

// Opener shows a web page to the owner.
type Opener interface {
	Open(ctx context.Context, page string) error
}

// Awake holds off idle sleep while lacia works, until release is called
// or ctx is done. The work goes on when sleep cannot be held off, so the
// caller only logs the error.
type Awake interface {
	Hold(ctx context.Context, reason string) (release func(), err error)
}

// webPage refuses anything but a web page. The programs that open pages
// also open files and start applications by name.
func webPage(page string) error {
	address, err := url.Parse(page)
	if err != nil || address.Hostname() == "" || address.User != nil || address.Scheme != "http" && address.Scheme != "https" {
		return fmt.Errorf("ブラウザーで開くURLは、httpかhttpsで指定してください: %q", page)
	}
	return nil
}

// openInstead is what the owner does when the browser cannot be opened.
func openInstead(page string) string {
	return page + "を、画面のある端末のブラウザーで開いてください。"
}
