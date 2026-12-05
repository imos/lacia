package main

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/daylog"
	"github.com/imos/lacia-system/internal/self"
)

// setting is one option of lacia serve. The table below is the one place an
// option is defined: the flags, the files that may set it, lacia config, and
// the tables of docs/design/settings.md all come from it.
type setting struct {
	name, group string
	// def is the default: a string, a bool, an int or a time.Duration. A
	// string option without one has nil.
	def any
	// shown is the default as people are told it, where it is decided
	// later than the flags are made or depends on other settings.
	shown string
	where where
	// path marks a file outside the records' layout: a relative value in
	// the records' file counts from the records.
	path bool
	help string
}

// where says which files may set an option.
type where int

const (
	// machine is the command line and the file of the machine.
	machine where = iota
	// records adds the records' own file (.lacia/serve.conf). The
	// conversations write to the records, so nothing that would loosen
	// what holds them is set there: where the server listens, which
	// commands it starts, the sandbox, pushing, what it connects to.
	records
	// commandLine is the command line alone.
	commandLine
)

var placeNames = map[where]string{machine: "端末", records: "端末、記録", commandLine: "コマンドライン"}

// The groups, in the order of the document.
const (
	groupBasic    = "基本"
	groupRequests = "依頼と会話"
	groupCalendar = "予定"
	groupSelf     = "わたしのこと"
	groupPeers    = "複数のプロファイルとDiscord"
)

var settingGroups = []string{groupBasic, groupRequests, groupCalendar, groupSelf, groupPeers}

// The defaults the server decides after the flags are read.
const (
	nightAt      = "04:00"
	nightAtInbox = "03:30" // the side that answers its peer rewrites first
	off          = "off"
)

var serveSettings = []setting{
	{name: "config", group: groupBasic, shown: "`~/.lacia/config/lacia.conf`（あれば）", where: commandLine, help: "端末の設定のファイルです。サーバーの設定を「名前 = 値」の形で1行ずつ書きます。[名前]で始まる節は、そのプロファイルだけに当てはまります"},
	{name: "profile", group: groupBasic, where: commandLine, help: "設定のファイルの中の、このサーバーが動かすプロファイルの名前です。共通の設定と同じ項目があれば、プロファイルの値を使います"},
	{name: "addr", group: groupBasic, def: "127.0.0.1:10148", help: "待ち受けるアドレスです。ローカル環境で使うときはこのまま、別の端末から使うときは接続できるアドレスを指定します"},
	{name: "root", group: groupBasic, shown: "自動で探します", help: "記録のリポジトリーの場所です。~/で始めて書けます。端末の設定の共通の部分に書くと、記録の外で実行したコマンド（lacia codex、lacia claude、lacia openなど）も、この記録を使います。サーバーで省くと、環境変数LACIA_TASKSを使い、それもなければ、いまのディレクトリーから親を順にたどって探します"},
	{name: "state", group: groupBasic, shown: "`~/.lacia/state`", help: "依頼の記録や、会話との接続の情報を置くディレクトリーです。記録のリポジトリーの外に置きます"},
	{name: "rescan", group: groupBasic, def: 10 * time.Second, help: "ファイルの変更を取り込む間隔です。サーバーは同じ間隔で、タスクが待っている日時やほかのタスクの条件も確かめます"},
	{name: "site", group: groupBasic, help: "ブラウザーからこのサーバーに接続するための公開のアドレスです。予定の連携の戻り先と、外からの呼び出しの見分けに使います"},
	{name: "web-owner-auth", group: groupBasic, def: false, help: "siteでご本人だけに利用を許している既存のHTTPS認証を、Webの直接指示に使います。パスキーの追加は要りません。localhostだけで動くHTTPのサーバーには、この設定は要りません"},
	{name: "web-owner-alb", group: groupBasic, help: "AWSのALBで認証したWebの発言を、直接指示として受け付けます。signer、client、issuerと、emailかsubject_sha256をJSONで指定します。指定すると、siteのアドレス宛ての呼び出しは、ALBの署名が正しいときだけ通します"},
	{name: "browser-screen", group: groupBasic, help: "この端末の中で待ち受けているブラウザーの画面（XpraやnoVNCなど）のアドレスです（例：http://127.0.0.1:14500）。指定すると、Webの「ブラウザー」のページから画面を開けます。この端末の中のアドレスだけを指定できます。開くページのパスとクエリー文字列も書けます（例：http://127.0.0.1:14500/vnc.html?path=browser/screen/websockify）。画面は、Webの/browser/screen/の下に中継されます"},
	{name: "browser-cdp", group: groupBasic, help: "この端末の中で待ち受けている、オーナーさんがログインしたChrome（そばのブラウザー）の操作口のアドレスです（例：http://127.0.0.1:9222）。指定すると、lacia-browseが公開ページもログインの要るページもこのChromeで開き、会話を起動するときの指示と`lacia rules browser`に、その使い方を書き出します。この端末の中のアドレスだけを指定できます"},
	{name: "browser-sso", group: groupBasic, shown: "https://myapps.microsoft.com/", help: "Webの「ログイン」のページで、会社のアカウント（Microsoft）にログインするとき、そばのブラウザー（browser-cdp）で最初に開くページです。開いたページがMicrosoftのログインの画面（login.microsoftonline.com）へ移ると、わたしがWebで受けたメールアドレスとパスワードで進めます"},
	{name: "browser-sso-hint", group: groupBasic, help: "Webの「ログイン」のページで、会社のアカウントのメールアドレスの欄に、初めから入れておく値です"},
	{name: "pages", group: groupBasic, def: true, help: "falseにすると、通常の画面とAPIを使えるのは、サーバーの手元からと、siteのアドレスからです。プロファイル間のやり取りと稼働確認には、別のURLがあります"},
	{name: "install-tools", group: groupBasic, def: false, help: "起動するときに、gh、Claude Code、Codexのうち、この端末にないものを、それぞれの配布元から入れます。ghは道具の置き場所のbinに、Claude CodeとCodexは~/.local/binに入り、そのあとの更新は、それぞれの道具の仕組みに任せます"},
	{name: "git-sync", group: groupBasic, def: false, help: "変更をGitへコミットして、プッシュします"},
	{name: "user", group: groupBasic, shown: "オーナーさん", help: "わたしがオーナーさんを呼ぶ名前です（例：田中さん）。省くと、環境変数LACIA_USER、記録の.lacia/config.jsonのuserの順に探します"},
	{name: "label", group: groupBasic, def: self.DefaultLabel, where: records, help: "このプロファイルの呼び名です。画面、「わたしのこと」の文書、相手のプロファイルへの伝言に出ます"},
	{name: "people", group: groupBasic, shown: self.DefaultPeople, help: "オーナーさんのほかに話す方々を、まとめて呼ぶときの名前です（例：ご家族）。伝言、引き継ぎ、自分についての記録の依頼の文面に出ます"},

	{name: "agents", group: groupRequests, shown: "なし（codex、claude、self-agentの設定のとおり）", help: "会話と夜の処理に使う道具の選び方です。lacia setupが書きます。recommended（おすすめ）では、そのバージョンのおすすめの割り当てに従います。いまのバージョンでは、会話をCodex、夜の処理をClaude Codeで動かし、入っていないほうの分は、入っているほうで動かします。claudeかcodexにすると、会話も夜の処理も、そちらだけで動かします。codexかclaudeの行があれば会話はそちらに、self-agentの行があれば夜の処理はそちらに従います"},
	{name: "codex", group: groupRequests, help: "Codexを起動するコマンドです（例: codex-work）。指定すると、依頼を受け付けます"},
	{name: "codex-sandbox", group: groupRequests, help: "Codexのサンドボックスの設定です（例: danger-full-access）"},
	{name: "codex-model", group: groupRequests, shown: "Codexの設定のまま", help: "Codexのモデルです。親/子と書くと分けられます。別のログインで起動するCodex（lacia codex-login）には親のモデルを渡します"},
	{name: "codex-effort", group: groupRequests, shown: "Codexの設定のまま", help: "Codexの推論の強さです（例: medium、親/子ならlow/medium）"},
	{name: "claude", group: groupRequests, help: "Claude Codeを起動するコマンドです（例: claude）。指定すると、依頼を受け付けます。codexと一緒にも指定できます"},
	{name: "claude-model", group: groupRequests, shown: "Claude Codeのデフォルト", help: "Claude Codeのモデルです。親/子と書くと分けられます"},
	{name: "claude-effort", group: groupRequests, shown: "Claude Codeのデフォルト", help: "Claude Codeの推論の強さです（例: medium、親/子ならlow/medium）"},
	{name: "claude-permission", group: groupRequests, shown: "acceptEdits", help: "Claude Codeの権限のモードです。デフォルトのacceptEditsでは、追加の許可がなくてもファイルを編集でき、シェルではlaciaコマンドが使えます"},
	{name: "default-kind", group: groupRequests, shown: "Codexがあればcodex", help: "種類を省いた依頼や予約を渡す会話です。codexかclaudeを指定します"},
	{name: "places", group: groupRequests, help: "別の端末で動かす場所と、その端末の登録名、デフォルトの種類、秘密のファイルを、JSONで指定します"},
	{name: "instructions", group: groupRequests, help: "会話への指示の文書です。指定すると、実行ファイルに入っている指示の代わりに使います"},
	{name: "instructions-extra", group: groupRequests, where: records, path: true, help: "会話への指示の最後に足す文書です。その環境だけに当てはまる決まりを書きます"},
	{name: "now", group: groupRequests, def: "memory/now.md", where: records, help: "ふだんと違う状況を書いた文書の、記録のリポジトリーの中でのパスです。読めた内容を予約の依頼に添えます"},
	{name: "waits", group: groupRequests, def: true, help: "クラスタのJobなどの終了を、会話の外で待つ仕組みを使います"},
	{name: "routine-explicit-matters", group: groupRequests, def: false, help: "定期タスクでは、ご本人への用件が書かれた回だけ、受付を作ります"},
	{name: "routine-commands", group: groupRequests, help: "定期タスクのIDごとに、このサーバーで起動する実行ファイルの絶対パスをJSONで指定します。共有カレンダーの読み取り先と、結果を届けるDiscordの送り先も指定できます。`delivery_receipts`で投稿前の予定確認と送信結果の引き渡しを有効にできます"},

	{name: "calendars", group: groupCalendar, where: records, path: true, shown: "記録の`.lacia/calendars.json`", help: "表示して読むカレンダーの一覧です。JSONのファイルにaccount、calendar_id、labelを書きます"},
	{name: "calendar-direct", group: groupCalendar, def: true, help: "サーバーがGoogle Calendarから予定を読みます。falseにすると、これまでの予定のファイルを読みます"},
	{name: "google-client", group: groupCalendar, where: records, path: true, shown: "組み込みのクライアントがあれば使用。なければWebで入力", help: "Google Calendarを読むためのOAuthクライアントのJSONです。Google Cloudの「認証情報」でダウンロードしたファイルを指定します"},
	{name: "calendar-write", group: groupCalendar, def: false, where: records, help: "予定の連携で、読み取りに加えて、予定の作成や変更の許可も求めます。サーバーが自分から予定を書き換えることはありません"},
	{name: "calendar-holidays", group: groupCalendar, def: "jp", where: records, help: "日本の祝日を表示するときはjp、表示しないときはoffを指定します"},
	{name: "calendar", group: groupCalendar, where: records, path: true, shown: "記録の`calendar/snapshot.json`", help: "予定のスナップショットのファイルです。以前の予約が作ったデータを取り込むときに使います"},
	{name: "calendar-overrides", group: groupCalendar, def: calendarOverridesDefault, where: records, help: "予定の表示の上書きを書いたJSONの、記録のリポジトリーの中でのパスです。ファイルがなければ、上書きはしません"},

	{name: "self", group: groupSelf, def: "memory/self.md", where: records, help: "「わたしのこと」の文書の、記録のリポジトリーの中でのパスです。書き留めとページに使います。offにすると、夜の処理も、書き留めも、ページも止めます"},
	{name: "self-at", group: groupSelf, shown: nightAt + "。inboxのときは" + nightAtInbox, where: records, help: "夜の処理（夜の整理と、「わたしのこと」の書き直し）を毎日行う時刻です。記録のタイムゾーンでHH:MMと書きます。offにすると、夜の処理だけを止めます"},
	{name: "self-claude", group: groupSelf, shown: "claudeの設定の実行ファイル。なければclaudeを探します", help: "夜の処理に使うClaude Codeの実行ファイルです。引数は付けられません。Claude CodeもCodexも見つからない夜は、夜の処理を行わず、その理由を履歴に残します"},
	{name: "self-agent", group: groupSelf, def: nightAuto, where: records, help: "夜の処理を動かすものです。autoでは、夜ごとにClaude Codeを探し、見つからなければCodexで動かします。claudeかcodexにすると、そちらだけで動かします。Codexでは、codexの設定の実行ファイル（引数は使いません）と、codex-model、codex-effortを使います"},
	{name: "self-model", group: groupSelf, def: "fable", where: records, help: "夜の処理をClaude Codeで動かすときのモデルです"},
	{name: "self-exchanges", group: groupSelf, def: true, where: records, help: "夜の処理に、最近の依頼と返事（最長72時間分）を含め、記録のリポジトリーを読むことを許します。falseのときも、前の「わたしのこと」、書き留め、共有する節の変更は材料に残ります"},
	{name: "self-tidy", group: groupSelf, def: true, help: "夜の書き直しの前に、その日の話題と、memory/に覚えておく候補を整理し、候補を窓口へ知らせます。self-exchangesが必要です。discord-logがあれば、その日のログにも書きます"},
	{name: "self-improve", group: groupSelf, def: false, where: records, help: "夜の書き直しで、「わたしのこと」の項目のうち、仕組みで直せそうなものを候補に挙げ、窓口へ知らせます。タスクを持つプロファイルでだけ動きます"},
	{name: "self-tidy-prompt", group: groupSelf, help: "夜の整理の指示文です。指定すると、実行ファイルに入っている指示文の代わりに使います"},
	{name: "notice-log", group: groupSelf, where: records, help: "書き留めを日ごとに書き足すディレクトリーの、記録のリポジトリーの中でのパスです（例: log/notices）。discord-logと同じにすると、やり取りと同じファイルに入ります"},

	{name: "peer", group: groupPeers, help: "伝言と引き継ぎの相手にするプロファイルの名前です。相手の呼び名は、そのプロファイルのlabelから読みます。設定のファイルと一緒に使います"},
	{name: "url", group: groupPeers, help: "ほかのプロファイルが、このサーバーへの接続に使うアドレスです（例: http://lacia-chat）"},
	{name: "inbox", group: groupPeers, def: false, help: "相手からの伝言を受けて、返事を返す側になります。falseなら、伝言を送る側です"},
	{name: "discord", group: groupPeers, def: false, help: "Discordから依頼を受けます。接続先は、環境変数で指定します"},
	{name: "discord-members", group: groupPeers, help: "Discordで発言を受け付ける方の対応表（JSONのファイル）です。discordを使うときは、必ず指定します"},
	{name: "discord-log", group: groupPeers, help: "Discordのやり取りを日ごとに書き足すディレクトリーの、記録のリポジトリーの中でのパスです（例: log/discord）"},
	{name: "discord-log-entry", group: groupPeers, def: daylog.DefaultEntryLimit, help: "日ごとのログに残す、1件の本文の上限（字）です"},
	{name: "discord-log-day", group: groupPeers, def: daylog.DefaultDayLimit, help: "1日分のログに本文を残す上限（バイト）です。上限を超える発言は、見出しと、本文を省いたことだけを書きます"},
}

func settingNamed(name string) (setting, bool) {
	for _, s := range serveSettings {
		if s.name == name {
			return s, true
		}
	}
	return setting{}, false
}

// options are the values of the settings, once made into flags.
type options struct {
	fs     *flag.FlagSet
	values map[string]any
}

func serveOptions() options {
	o := options{fs: commandFlags("serve"), values: map[string]any{}}
	for _, s := range serveSettings {
		help := s.help
		if s.shown != "" {
			help += "（デフォルト: " + strings.ReplaceAll(s.shown, "`", "") + "）"
		}
		switch def := s.def.(type) {
		case bool:
			o.values[s.name] = o.fs.Bool(s.name, def, help)
		case int:
			o.values[s.name] = o.fs.Int(s.name, def, help)
		case time.Duration:
			o.values[s.name] = o.fs.Duration(s.name, def, help)
		case string:
			o.values[s.name] = o.fs.String(s.name, def, help)
		default:
			o.values[s.name] = o.fs.String(s.name, "", help)
		}
	}
	return o
}

func (o options) str(name string) *string         { return o.values[name].(*string) }
func (o options) on(name string) *bool            { return o.values[name].(*bool) }
func (o options) num(name string) *int            { return o.values[name].(*int) }
func (o options) span(name string) *time.Duration { return o.values[name].(*time.Duration) }
func (o options) value(name string) string        { return o.fs.Lookup(name).Value.String() }

// settingsTable is the table of a group, as docs/design/settings.md has it.
func settingsTable(group string) string {
	var b strings.Builder
	b.WriteString("| 名前 | デフォルト | 書ける場所 | 意味 |\n| --- | --- | --- | --- |\n")
	for _, s := range serveSettings {
		if s.group != group {
			continue
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", s.name, s.defaultText(), placeNames[s.where], s.help)
	}
	return b.String()
}

// defaultText is the default as the document says it.
func (s setting) defaultText() string {
	switch {
	case s.shown != "":
		return s.shown
	case s.def == nil || s.def == "":
		return "なし"
	}
	return fmt.Sprintf("`%v`", s.def)
}
