package platform

import (
	"context"
	"encoding/xml"
	"strings"
)

// Notifier shows one notification to the owner, at once. Which notices to
// show, and when, is the same on every OS and stays with internal/notify;
// only the showing differs. On macOS the menu-bar app shows them: the
// permission to notify belongs to an app, which a command cannot hold.
type Notifier interface {
	Show(ctx context.Context, n Notification) error
}

// Notification is what the owner sees.
type Notification struct {
	Title, Body string
	// Page is opened in the browser when the owner clicks the notification;
	// "" opens nothing. The caller has checked that it may be opened.
	Page string
}

// notifyInstead is what the owner does where no notification can be shown.
const notifyInstead = "確認待ちのタスクと予定は、ホームの画面で確かめてください。"

// toastApp is the AppUserModelID Windows shows the notification under:
// that of Windows PowerShell, whose shortcut Windows itself puts in the
// Start menu. Windows shows a notification only for an app it knows, and
// lacia.exe, unsigned and without a shortcut of its own, is not one.
const toastApp = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`

// toastXML is the notification Windows shows. It is built on every OS, so
// that any CI can compare it. With a page, a click hands the page to the
// default browser by protocol activation, so nothing of lacia needs to run
// at that moment.
func toastXML(n Notification) (string, error) {
	escape := func(value string) string {
		var escaped strings.Builder
		xml.EscapeText(&escaped, []byte(value))
		return escaped.String()
	}
	var b strings.Builder
	b.WriteString("<toast")
	if n.Page != "" {
		if err := webPage(n.Page); err != nil {
			return "", err
		}
		b.WriteString(` activationType="protocol" launch="` + escape(n.Page) + `"`)
	}
	b.WriteString(`><visual><binding template="ToastGeneric"><text>` + escape(n.Title) + "</text><text>" + escape(n.Body) +
		`</text><text placement="attribution">レイシア</text></binding></visual></toast>`)
	return b.String(), nil
}
