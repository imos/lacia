package program

import (
	"context"
	"fmt"
	"net/url"
	"runtime"
)

// Browser opens a web URL in the default browser. The Windows shell also
// accepts file and application names, so restrict its input to web URLs.
func Browser(ctx context.Context, page string) error {
	address, err := url.Parse(page)
	if err != nil || address.Hostname() == "" || address.User != nil || address.Scheme != "http" && address.Scheme != "https" {
		return fmt.Errorf("ブラウザーで開くURLは、httpかhttpsで指定してください")
	}
	if runtime.GOOS == "windows" {
		return windowsBrowser(ctx, page)
	}
	_, err = Open().Output(ctx, "", page)
	return err
}
