package platform

import "testing"

// The toast quotes what the owner's text would otherwise end, and hands
// only a web page to the browser.
func TestToastXML(t *testing.T) {
	got, err := toastXML(Notification{Title: "確認をお願いします", Body: `T1000 <"A&B">` + "\n2行目", Page: "http://127.0.0.1:10148/tasks/T1000?a=1&b=2"})
	if err != nil {
		t.Fatal(err)
	}
	want := `<toast activationType="protocol" launch="http://127.0.0.1:10148/tasks/T1000?a=1&amp;b=2"><visual><binding template="ToastGeneric">` +
		`<text>確認をお願いします</text><text>T1000 &lt;&#34;A&amp;B&#34;&gt;&#xA;2行目</text><text placement="attribution">レイシア</text></binding></visual></toast>`
	if got != want {
		t.Errorf("toastXML =\n%s\nwant\n%s", got, want)
	}
	got, err = toastXML(Notification{Title: "会議が1分後に始まります", Body: "10:00 定例"})
	if err != nil || got != `<toast><visual><binding template="ToastGeneric"><text>会議が1分後に始まります</text><text>10:00 定例</text><text placement="attribution">レイシア</text></binding></visual></toast>` {
		t.Errorf("without a page, toastXML = %s, %v", got, err)
	}
	if _, err := toastXML(Notification{Title: "x", Page: "file:///C:/Windows/notepad.exe"}); err == nil {
		t.Error("a file was accepted as the page of a toast")
	}
}
