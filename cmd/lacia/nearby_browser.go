package main

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// checkNearbyBrowser accepts the address of the nearby browser
// (browser-cdp): the DevTools port of a Chrome on this machine. Whoever
// reaches the port drives the signed-in Chrome, so only a loopback address
// is taken.
func checkNearbyBrowser(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" || u.User != nil || (u.Path != "" && u.Path != "/") || u.Port() == "" {
		return errors.New("browser-cdpには、http://127.0.0.1:9222 のように、そばのブラウザーの操作口のアドレスを書いてください")
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		return errors.New("browser-cdpには、この端末の中のアドレス（127.0.0.1など）だけを指定できます")
	}
	return nil
}

// nearbyBrowserNote tells a conversation which browser this environment
// has. The rules say "the nearby browser" and never name the environment:
// where it is comes from the settings alone, so a conversation started
// elsewhere is told what is there. Nothing is told without one.
func nearbyBrowserNote(c *serveConfig, owner string) string {
	if c == nil {
		return ""
	}
	cdp := *c.str("browser-cdp")
	if cdp == "" || checkNearbyBrowser(cdp) != nil {
		return ""
	}
	text := `## この環境で使えるブラウザー

この環境には、そばのブラウザーがあります。同じ端末の中で動いているChromeで、` + owner + `が画面からログインしたサイトを、ログインした状態のまま使えます。` + screenLine(c) + `ブラウザーでの操作が要るときは、` + "`lacia rules browser`" + `を読んでから、` + "`lacia-browse`" + `で使います。

- ログインの要らないページは、` + "`lacia-browse read <URL>`" + `か` + "`lacia-browse open <URL>`" + `で開きます。そばのブラウザーの中の、ログインの状態を持たない別のコンテキストで開きます。
- ログインの要るページは、` + "`--signed-in`" + `を付けて、ログインした状態のコンテキストの新しいタブで開きます（例：` + "`lacia-browse --signed-in open <URL>`" + `）。そのあとのコマンドにも、毎回` + "`--signed-in`" + `を付けます。使い終えたら、開いたタブを` + "`lacia-browse --signed-in tab-close`" + `で閉じてから、` + "`lacia-browse --signed-in close`" + `で外します。
- ログインした状態のコンテキストを使えるのは、一度に1つの会話だけです。` + "`lacia-browse`" + `が順番を守り、ほかの会話が使っているあいだは待ちます。
- ログイン、認証情報の入力、送信、予約、購入は、そのご依頼でお許しをいただいたときだけにします。Chromeを閉じる操作、ログアウト、クッキーやストレージの消去は、` + "`lacia-browse`" + `が断ります。
`
	return text
}

// screenLine says where the owner sees the screen, when the pages show it.
func screenLine(c *serveConfig) string {
	if *c.str("browser-screen") == "" {
		return ""
	}
	return "Webの「ブラウザー」のページに、その画面が出ます。"
}

// withNearbyBrowser puts the note after a text, when there is one.
func withNearbyBrowser(text string, c *serveConfig, owner string) string {
	note := nearbyBrowserNote(c, owner)
	if note == "" {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n" + note
}
