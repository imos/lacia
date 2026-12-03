package platform

import (
	"context"
	"testing"
)

// The script loads the notification API of Windows and hands it the toast.
// Whether the toast appears on a screen cannot be seen here.
func TestToasterShows(t *testing.T) {
	err := toaster{}.Show(context.Background(), Notification{Title: "レイシアの試験", Body: "Windowsの通知を出せるか確かめています。", Page: "http://127.0.0.1:10148/"})
	if err != nil {
		t.Fatal(err)
	}
}
