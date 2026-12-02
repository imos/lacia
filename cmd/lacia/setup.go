package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/schedule"
)

// setupOptions are what lacia setup is told on the command line or asks.
type setupOptions struct {
	repo, dir, name, addr  string
	clientID, clientSecret string
	githubOrg              string
	windowsSource          string
	agents                 string
	agentsGiven            bool
	autostart, open        bool
	windowsUpdate          bool
	notifier               bool
	// welcome is set once the first content, with T1000, is in place.
	welcome bool
}

// runSetup brings this machine to the state the options describe, and may
// be run again: the first time it makes the records and the settings, and
// later it only puts the binary in place, keeps the server running and
// tells what it found (docs/design/install.md).
func runSetup(args []string) (result error) {
	o, err := parseSetup(args)
	if err != nil {
		return err
	}
	// Git asks for nothing on a terminal it does not own: a missing
	// login is an error to explain, not a prompt hidden behind ours.
	os.Setenv("GIT_TERMINAL_PROMPT", "0")
	ctx := context.Background()
	if err := requireDeveloperTools(ctx, program.Git(), "--version"); err != nil {
		return err
	}
	tools, err := disk.OpenTools(home.Dir(os.Getenv))
	if err != nil {
		return err
	}
	defer tools.Close()
	var replaced bool
	if runtime.GOOS == "windows" {
		lock, err := acquireWindowsInstallLock(tools)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	root, err := machineRoot()
	if err != nil {
		return err
	}
	if root != "" && (o.repo != "" || o.dir != "") {
		return fmt.Errorf("この端末は、すでに%sの記録を使っています。別の記録に切り替えるときは、端末の設定（%s）のrootを直してください", root, home.Settings(os.Getenv).Path())
	}
	if runtime.GOOS == "windows" && root != "" {
		update, err := prepareWindowsBinaryUpdate(ctx, tools, root)
		if err != nil {
			return err
		}
		defer func() {
			if result != nil {
				result = errors.Join(result, update.recover(ctx, tools, replaced))
			}
		}()
	}
	bin, replaced, err := installBinary(tools)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		oldPath := os.Getenv("PATH")
		os.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+oldPath)
		defer os.Setenv("PATH", oldPath)
	} else {
		if err := disk.LinkCommand(bin); err != nil {
			return err
		}
	}
	fresh := root == ""
	if fresh {
		fmt.Println("はじめまして、レイシアです。これから、わたしがこのパソコンで秘書として動けるように準備します。途中で、いくつかうかがいます。")
		a := newAsker()
		// The agent comes first: what the owner is asked next is read
		// from its login, and the first task names it.
		if o.agents, err = chooseAgents(a, o.agents); err != nil {
			return err
		}
		if root, err = setupRecords(ctx, &o, a); err != nil {
			return err
		}
		if err := writeMachineSettings(tools, root, o.addr, o.agents); err != nil {
			return err
		}
	}
	if o.clientID != "" {
		if err := writeGoogleClient(tools, o.clientID, o.clientSecret); err != nil {
			return err
		}
	}
	c, err := loadServeConfig([]string{"--root", root})
	if err != nil {
		return err
	}
	addr := c.value("addr")
	if err := keepServing(ctx, c, bin, o.autostart, !fresh && (replaced || o.windowsUpdate)); err != nil {
		return err
	}
	if o.windowsSource != "" {
		if err := tools.WriteFile("windows-source", []byte(o.windowsSource), 0o600); err != nil {
			return err
		}
	}
	if o.notifier || !fresh && replaced && notifierInstalled() {
		if err := installNotifier(ctx, tools, bin, addr); err != nil {
			return err
		}
	}
	var tty *os.File
	if fresh && o.open {
		tty = ownerTerminal(os.Stdin, os.Stdout)
	}
	talk := ""
	if tty != nil && o.welcome {
		talk = conversationKind(c)
	}
	if !fresh {
		for _, note := range schedule.Notes(root) {
			fmt.Println("お知らせ: " + note.Text)
		}
	}
	setupSummary(os.Stdout, c, o.notifier || notifierInstalled(), o.welcome, talk, o.name)
	if talk != "" {
		talkWelcome(ctx, bin, root, talk, tty)
	}
	if fresh && o.open {
		openHome(ctx, os.Stdout, addr, tty != nil && o.autostart)
	}
	return nil
}

// openBrowser opens the page in the browser. Tests put a fake in its place.
var openBrowser = func(ctx context.Context, page string) {
	if err := program.Browser(ctx, page); err != nil {
		fmt.Fprintf(os.Stderr, "ブラウザーを開けませんでした。%sを手で開いてください: %v\n", page, err)
	}
}

// openHome opens the home page at the end of a first lacia setup, for an
// owner at the terminal of a machine whose server it has started. Run by a
// script or another program, the browser may open on someone else's
// screen, and without the server the page does not answer; then it only
// tells how to open the page later.
func openHome(ctx context.Context, out io.Writer, addr string, owner bool) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return
	}
	page := "http://" + addr + "/"
	if !owner {
		fmt.Fprintf(out, "ホームの画面（%s）は、サーバーが動いているときにlacia openを実行すると、ブラウザーで開けます。\n", page)
		return
	}
	fmt.Fprintf(out, "ブラウザーで、ホームの画面（%s）を開きます。\n", page)
	openBrowser(ctx, page)
}

func parseSetup(args []string) (setupOptions, error) {
	fs := commandFlags("setup")
	o := setupOptions{}
	fs.StringVar(&o.repo, "repo", "", "記録のリポジトリーのURLです。GitHubで作った、空の非公開のリポジトリーを指定します")
	fs.StringVar(&o.dir, "dir", "", "記録を置く場所です。省くと、ホームの下のlaciaに置きます。そこに別のものがあれば、リポジトリーと同じ名前のフォルダーをすすめます")
	fs.StringVar(&o.name, "name", "", "わたしに呼んでほしい名前です（例：たなか）。「さん」などがなければ、「さん」を付けてお呼びします。新しい記録のときだけ使います")
	fs.StringVar(&o.agents, "agents", "", "使う会話の道具です。recommended（おすすめ）、claude、codexのどれかを指定します。省くと、両方が入っているときだけ尋ねます。新しく書く端末の設定に入れます")
	fs.StringVar(&o.addr, "addr", "", "サーバーが待ち受けるアドレスです。新しく書く端末の設定に入れます。省くと127.0.0.1:10148になります")
	fs.StringVar(&o.clientID, "google-client-id", os.Getenv("LACIA_GOOGLE_CLIENT_ID"), "予定の連携に使うOAuthクライアントのIDです。環境変数LACIA_GOOGLE_CLIENT_IDでも渡せます")
	fs.StringVar(&o.clientSecret, "google-client-secret", os.Getenv("LACIA_GOOGLE_CLIENT_SECRET"), "OAuthクライアントのシークレットです。環境変数LACIA_GOOGLE_CLIENT_SECRETでも渡せます")
	fs.StringVar(&o.githubOrg, "github-org", os.Getenv("LACIA_GITHUB_ORG"), "記録のリポジトリーを作るGitHubの組織です。指定すると、<組織>/<ユーザー名>-lacia-recordsをすすめます。環境変数LACIA_GITHUB_ORGでも渡せます")
	noAutostart := fs.Bool("no-autostart", false, "ログインのときにサーバーを起動する登録をしません。登録があれば外します")
	noOpen := fs.Bool("no-open", false, "終わったあとに、わたしとの会話を始めず、ブラウザーも開きません")
	fs.BoolVar(&o.notifier, "notifier", false, "Macの通知アプリも入れます")
	if runtime.GOOS == "windows" {
		fs.StringVar(&o.windowsSource, "windows-source", "", "Windowsの試験版をビルドしたソースの絶対パスです")
		fs.BoolVar(&o.windowsUpdate, "windows-update", false, "Windowsの試験版を更新します。自動起動の登録を引き継ぎます")
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, usageError("setup")
	}
	if runtime.GOOS == "windows" && o.notifier {
		return o, errors.New("Windowsの試験版では --notifier を指定せずに導入してください")
	}
	if err := checkAgents(o.agents); err != nil {
		return o, err
	}
	if (o.clientID == "") != (o.clientSecret == "") {
		return o, errors.New("OAuthクライアントのIDとシークレットは、2つそろえて渡してください")
	}
	if o.githubOrg != "" && !githubName.MatchString(o.githubOrg) {
		return o, fmt.Errorf("%sは、GitHubの組織の名前として使えません。英数字とハイフンで書いてください", o.githubOrg)
	}
	if o.windowsSource != "" && !filepath.IsAbs(o.windowsSource) {
		return o, errors.New("Windowsのソースの場所は、絶対パスで指定してください")
	}
	o.agentsGiven = o.agents != ""
	o.autostart, o.open = !*noAutostart, !*noOpen
	return o, nil
}

// installBinary puts the running binary at ~/.lacia/bin/lacia, keeping the
// one it replaces as lacia.previous. The new file is moved into place by a
// rename, so a server that starts at that moment finds one or the other
// whole, and a signed file is never changed where it lies.
func installBinary(tools *disk.Dir) (string, bool, error) {
	target := filepath.Join(tools.Path(), "bin", "lacia")
	if runtime.GOOS == "windows" {
		target = filepath.Join(tools.Path(), windowsBinary)
	}
	self, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return "", false, err
	}
	if sameBinary(target, self) {
		return target, false, nil
	}
	if runtime.GOOS == "windows" {
		if err := installWindowsBinary(tools, self); err != nil {
			return "", false, err
		}
		return target, true, nil
	}
	if err := copyInto(tools, self, "bin/lacia.next"); err != nil {
		return "", false, err
	}
	if fileExists(target) {
		if err := copyInto(tools, target, "bin/lacia.previous"); err != nil {
			return "", false, err
		}
	}
	return target, true, tools.Rename("bin/lacia.next", "bin/lacia")
}

func copyInto(tools *disk.Dir, from, name string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return tools.WriteFrom(name, f, 0o755)
}

// writeMachineSettings writes the settings of this machine. The choice of
// agents is kept as it was made, so that "recommended" follows the version
// (agents.go).
func writeMachineSettings(tools *disk.Dir, root, addr, agents string) error {
	var b strings.Builder
	b.WriteString("# lacia setupが書いた、この端末の設定です。設定の一覧はlacia configで読めます。\n")
	fmt.Fprintf(&b, "root = %s\nagents = %s\ngit-sync = true\n", root, agents)
	if addr != "" {
		fmt.Fprintf(&b, "addr = %s\n", addr)
	}
	return tools.WriteFile("config/lacia.conf", []byte(b.String()), 0o600)
}

// writeGoogleClient keeps the OAuth client of an organization outside the
// records, and points the settings of the machine at it. The client is of
// the desktop kind, whose secret Google does not treat as one
// (internal/gcal), so it may come from the environment.
func writeGoogleClient(tools *disk.Dir, id, secret string) error {
	// Checked before anything is written: a config/ made here would keep
	// the old settings from being moved in whole (home.Moves).
	settings := home.Settings(os.Getenv)
	if settings.Stale() {
		return fmt.Errorf("端末の設定が、以前のバージョンの置き場所（%s）にあります。lacia doctorに出る手順で移してから、もう1度実行してください", settings.Old)
	}
	data := fmt.Sprintf(`{"installed":{"client_id":%q,"client_secret":%q,"auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`+"\n", id, secret)
	if err := tools.WriteFile("config/google-client.json", []byte(data), 0o600); err != nil {
		return err
	}
	current, err := os.ReadFile(settings.New)
	if err != nil {
		return err
	}
	line := "google-client = " + filepath.Join(tools.Path(), "config", "google-client.json")
	if strings.Contains(string(current), line) {
		return nil
	}
	fmt.Println("予定の連携に使うOAuthクライアントを、" + filepath.Join(tools.Path(), "config", "google-client.json") + "に置きました。")
	return tools.WriteFile("config/lacia.conf", []byte(strings.TrimRight(string(current), "\n")+"\n"+line+"\n"), 0o600)
}

// asker reads answers from the terminal, even when lacia was started by a
// script piped into sh, as rustup does.
type asker struct {
	in  *bufio.Reader
	out io.Writer
}

func newAsker() *asker {
	in := io.Reader(os.Stdin)
	if !isTerminal(os.Stdin) {
		if tty, err := os.Open("/dev/tty"); err == nil {
			in = tty
		}
	}
	return &asker{in: bufio.NewReader(in), out: os.Stderr}
}

// ask returns the answer, or the default for an empty one. With nothing to
// read, it says which option to give instead.
func (a *asker) ask(question, def, option string) (string, error) {
	if def != "" {
		question += "（Enterで " + def + "）"
	}
	fmt.Fprintf(a.out, "%s\n> ", question)
	line, err := a.in.ReadString('\n')
	if answer := strings.TrimSpace(line); answer != "" {
		return answer, nil
	}
	if err != nil && def == "" {
		return "", fmt.Errorf("答えを読み取れませんでした。%sで指定してください", option)
	}
	return def, nil
}

// setupSummary is the end of lacia setup: where things are, what the
// conversations and the night run on, what the night is for, and what
// comes next, in words for an owner who has not used a terminal much. What
// the night sends and how to stop it are left to the install guide and
// lacia config.
func setupSummary(out io.Writer, c *serveConfig, notifier, welcome bool, talk, name string) {
	addr := c.value("addr")
	fmt.Fprintf(out, "\n導入が済みました。\n\n  ホームの画面: http://%s/\n    ブラウザーで開くと、タスクの一覧と、わたしへ依頼する欄があります。", addr)
	if host, _, _ := strings.Cut(addr, ":"); host == "127.0.0.1" || host == "localhost" {
		fmt.Fprint(out, "このパソコンの中だけで開ける画面です。")
	}
	fmt.Fprintf(out, "\n  記録のフォルダー: %s\n    タスクや、わたしが覚えたことを置きます。変わったところは、GitHubのリポジトリーにも自動で保存します。\n", c.root)
	fmt.Fprintf(out, "\n使う道具\n  %s\n\n夜の処理\n  %s\n", setupAgentsText(c), setupNightText(c))
	fmt.Fprintln(out, "\n覚えておくと役に立つこと")
	if advice := pathAdvice(); advice != "" {
		fmt.Fprintf(out, "  %s\n", advice)
	}
	kind := conversationKind(c)
	if kind != "" {
		fmt.Fprintf(out, "  あとでわたしと話すときは、ターミナルでlacia %sを実行してください。\n", kind)
	}
	fmt.Fprintln(out, "  うまく動かないときは、lacia doctorを実行してください。このパソコンで直すことと、直し方を表示します。")
	if !notifier && runtime.GOOS == "darwin" {
		fmt.Fprintln(out, "  Macの通知で知らせを受け取りたいときは、lacia setup --notifierを実行してください。")
	}
	fmt.Fprintf(out, "  設定のファイルは%sに、サーバーの動きの記録（ログ）は%sにあります。\n", *c.str("config"), serveLog())
	if c.stale {
		fmt.Fprintln(out, "  設定のファイルは、以前のバージョンの置き場所にあります。いまのままでも動きます。新しい置き場所（~/.lacia/config）へ移すコマンドは、lacia doctorが表示します。")
	}
	switch {
	case talk != "":
		fmt.Fprintf(out, "\nこのあと、このターミナルで%[1]sを起動して、わたしから%[2]sのことを少しうかがいます。わたしの最初の仕事として、そのためのタスク（T1000）を置きました。会話の最初の1行（「%[3]s」）は、%[2]sの発言として、わたしが代わりに入れておきます。\n%[4]s\n\n", agentTitle[talk], name, welcomeMessage, trustAdvice[talk])
	case welcome:
		talkCommand := "lacia " + kind + "を"
		if kind == "" {
			talkCommand = "lacia codex（またはlacia claude）を"
		}
		fmt.Fprintf(out, "\nわたしの最初の仕事として、%sのことをうかがうタスク（T1000）を、ホームの画面の「要対応」に置きました。3つの質問に、そのページか、ターミナルで%s実行して始める会話で答えてください。\n", name, talkCommand)
	}
}

// trustAdvice names the choice each agent offers, in its own English, when
// it first opens a folder. The records are the owner's own.
var trustAdvice = map[string]string{
	caller.Claude: "はじめにClaude Codeが、このフォルダーを信頼するかを英語で尋ねます。記録のフォルダーはご自分のものなので、下向きの矢印キー（↓）で「Yes, I trust this folder」に合わせてから、Enterを押してください。はじめは「No, exit」が選ばれていて、そのままEnterを押すと、会話が始まらずに終わります。",
	caller.Codex:  "はじめにCodexが、このフォルダーを信頼するか（Trust this folder?）を英語で尋ねます。記録のフォルダーはご自分のものなので、「Trust and continue」を選んでEnterを押してください。",
}

// welcomeMessage is the first message of the conversation lacia setup
// starts. The owner sees it as their own; how to ask is in the notes of
// T1000.
const welcomeMessage = "lacia setupが終わりました。最初のタスクT1000を、この会話で進めてください。"

// ownerTerminal is where the owner answers on the terminal that ran lacia
// setup: the standard input, or /dev/tty when that is the script, as when
// run as curl ... | sh. It is nil when no one is at a terminal, as when the
// output is kept in a file or another program runs lacia setup.
func ownerTerminal(stdin, stdout *os.File) *os.File {
	if !isTerminal(stdout) {
		return nil
	}
	if isTerminal(stdin) {
		return stdin
	}
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return nil
	}
	return tty
}

// talkWelcome runs lacia claude or lacia codex of the installed binary in
// the records, on this terminal, and returns when the owner leaves the
// conversation. The agent tells of its own failures there.
func talkWelcome(ctx context.Context, bin, root, kind string, in *os.File) {
	cmd := program.Lacia(bin).Command(ctx, kind, welcomeMessage)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = root, in, os.Stdout, os.Stderr
	// An interrupt is the agent's to handle: ending lacia setup here would
	// hand the terminal back to the shell with the agent still on it.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	cmd.Run()
	fmt.Printf("\n会話を終えました。質問の途中で終えたときは、ホームの画面の「要対応」に出ているT1000のページか、ターミナルでlacia %sを実行して始める会話で、続きから答えられます。\n", kind)
	if advice := pathAdvice(); advice != "" {
		fmt.Println(advice)
	}
}

// pathLine is the line that puts ~/.local/bin, where lacia setup links the
// lacia command, on the PATH of the shell.
const pathLine = `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc`

// pathAdvice tells how to call lacia by its name, when the shell that ran
// lacia setup cannot find it. The end of lacia setup names commands such
// as lacia codex and lacia doctor, and the PATH of a Mac on which nothing
// has added ~/.local/bin does not have it. It is "" when lacia is found.
func pathAdvice() string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Windowsのターミナルでは、%sを実行してレイシアのコマンドを使えます。", filepath.Join(home.Dir(os.Getenv), windowsBinary))
	}
	if _, err := program.Lacia("lacia").Find(); err == nil {
		return ""
	}
	return "このターミナルでは、まだlaciaのコマンドを名前で呼べません。laciaを置いた ~/.local/binが、シェルのPATHに入っていないためです。次の1行を実行して、ターミナルを開き直すと、使えるようになります。\n    " + pathLine
}

// serveLog is where the server started at login writes.
func serveLog() string { return filepath.Join(home.Dir(os.Getenv), "logs", "serve.log") }
