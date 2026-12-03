# OSごとの違い

`lacia`は、macOS、Linux、Windowsで動きます。OSによって違う処理は、`internal/platform`と、外へ作用する処理を集めた`internal/effect`に集めています。ほかのコードは、OSの名前を見ずに、そこにある型と関数を呼びます。この文書では、OSごとに何が違い、どこに書いてあり、何を確かめているのかを説明します。

## 決めていること

- Linuxでは、画面のある端末も、画面のないサーバーも、同じsystemdのユーザー単位の登録で常駐させます。
- WSLは、Linuxとして扱います。WSLだけのコードは書きません。
- 通知は、LinuxとWindowsにも用意します。Touch IDでの承認と、仕事用のクラスタの認証の復旧は、macOSだけに残します（[macOSだけに残したもの](#macosだけに残したもの)）。

## `internal/platform`の型と関数

`platform.Current()`は、いまのOSの`Platform`を返します。どのOSの実装を返すかは、ビルド制約で分けたファイル（`platform_darwin.go`、`platform_linux.go`、`platform_windows.go`、`platform_other.go`）が決めます。テストでは、`Platform`の中身を偽物に替えます。

| 名前 | 受け持つこと |
| --- | --- |
| `Platform.OS` | 画面に出すOSの名前です。`macOS`、`Linux`、`Windows`のどれかで、そのほかのOSでは`runtime.GOOS`の値です |
| `Service` | ログインのあいだ`lacia serve`と`lacia agent`を動かし続ける登録です。状態を読み、定義を書き、起動し、止め、外します。`RestartAfterExit`は、終わったサーバーをOSが起動し直すかどうかを答えます |
| `Opener` | Webのページを、ブラウザーで開きます。httpとhttps以外のURLは断ります |
| `Notifier` | 通知を1つ出します。どの通知をいつ出すかは、どのOSでも`internal/notify`が決めます |
| `Awake` | 作業のあいだ、何もしないことによるスリープを止めます。止められなくても作業は続けるので、呼ぶ側はログに残すだけです |
| `Terminal()` | 標準入力がスクリプトのときに、答えを受け取る端末を開きます |
| `CommandAdvice(dir)` | `dir`をPATHに足すための1行を、シェルに合わせて返します |
| `GuardedFolders(home)` | 記録を置くと壊れることが分かっている、同期されるフォルダーです |
| `TimeZone()` | 端末のタイムゾーンの名前（`Asia/Tokyo`）です |
| `ExeSuffix` | 実行ファイルの名前の終わりです。Windowsでは`.exe`、ほかでは空です |

プロセスと権限の違いは、`internal/effect`の関数が受け持ちます。プロセスのまとまりを止める`program.StopGroup`、プロセスが生きているかを確かめる`program.ProcessAlive`、親から切り離して起動する`program.StartDetached`、本人だけが読めるかを確かめる`disk.Private`、ファイルのロックです。

定義の文面を作る関数（launchdのplist、systemdのユニット、タスクスケジューラのXML、Windowsの通知のXML）は、OSを限らないファイルに置いています。どのOSのCIでも、期待する文面と比べられるようにするためです。登録のコマンドを動かす部分だけを、OSごとのファイルに置きます。

## OSごとの実装

| 機能 | macOS | Linux | Windows | そのほかのOS |
| --- | --- | --- | --- | --- |
| 常駐の登録 | `~/Library/LaunchAgents`のlaunchdの定義 | `~/.config/systemd/user/`のユニットを、`systemctl --user`で登録します。`Restart=always`です | ログオンのときに起動するタスクスケジューラのタスク | 登録せずに、`lacia serve`で起動する案内を出します |
| 処理のあとの再起動 | launchdが起動し直します | systemdが起動し直します | 処理が終わったら終了するようサーバーに頼み、終わるのを待ってからタスクを起動し直します | サーバーに頼みます。Kubernetesのような別の仕組みが起動し直すことがあるためです |
| ブラウザーで開く | `/usr/bin/open` | `PATH`の`xdg-open` | `ShellExecute` | 開くURLを表示します |
| 通知 | メニューバーの通知アプリが出します。`lacia agent`は`manifest.json`を書きます | `lacia agent --notify`が、`notify-send`で出します | `lacia agent --notify`が、Windows PowerShellからトースト通知で出します | 出しません |
| スリープを止める | `caffeinate -i` | `systemd-inhibit --what=idle` | `SetThreadExecutionState` | 止めません |
| 端末からの答え | `/dev/tty` | `/dev/tty` | `CONIN$` | `/dev/tty` |
| PATHの案内 | シェルに合わせた1行。bashは`~/.bash_profile`に書きます | シェルに合わせた1行。bashは`~/.bashrc`に書きます | 利用者の`Path`に足すPowerShellの1行 | macOSやLinuxと同じです |
| 記録を置けない場所 | `Documents`、`Desktop`、`Downloads`と、iCloudが同期する場所 | ありません | OneDriveが同期する場所 | ありません |
| タイムゾーン | `TZ`か`/etc/localtime`のリンク先 | `TZ`か`/etc/localtime`のリンク先 | レジストリーの名前を、WindowsのICUで変えます | `TZ`か`/etc/localtime`のリンク先 |

導入と更新も、OSで違います。macOSとLinuxでは、リリースを導入のスクリプト（`install.sh`）で入れ、`~/.local/bin/lacia`にリンクを置きます。Windowsでは、リリースを`install.ps1`で入れ、リンクの代わりに、サーバーが`~/.lacia/bin`をオーナーさんの`PATH`に足します。動いている実行ファイルは`lacia.previous.exe`へ移してから入れ替えます。ソースから入れた端末（[Windowsにソースから入れる](install.md#windowsにソースから入れる)）は、更新もソースから行います。この違いは、`cmd/lacia`の`install_windows.go`と`install_other.go`にあります。足りないソフトを入れる方法の違いは、`setup_tools_windows.go`と`setup_tools_unix.go`にあります。

## そのOSにない機能

そのOSにない機能を呼ぶと、`platform.Unsupported`のエラーが返ります。エラーの文面は「（OS）では、（機能）を使えません。（代わりにすること）」の形で、`errors.Is(err, errors.ErrUnsupported)`が成り立ちます。呼ぶ側は、このエラーを見て、代わりの案内を出すか、処理を続けます。

- 画面のないLinuxと、`xdg-open`のないLinuxでは、ブラウザーを開かずに、開くURLを表示します。
- systemdのない環境（多くのコンテナや、systemdを有効にしていないWSL）では、常駐を登録せずに、理由と起動のしかたを表示します。
- macOSでは、`lacia agent`が自分で通知を出すことはありません。通知アプリを入れる案内を返します。
- `platform_other.go`のOS（FreeBSDなど）では、常駐、ブラウザー、通知、スリープの止め方のすべてが未対応です。`lacia serve`は手で起動できます。

## macOSだけに残したもの

次の機能は、macOSにしかない仕組みを使うので、ほかのOSには用意しません。ほかのOSでは、何もしない関数に置き換わります。どちらも、ビルド制約で分けたファイルにあります。

| 機能 | macOSでの中身 | ほかのOS |
| --- | --- | --- |
| Touch IDでの承認 | 通知アプリの確認画面で、CodexがChromeのサイトに触る依頼や、端末の確認を承認します（`notifierApprovalPath`） | 確認画面がないので、承認を待つ依頼は止まったままです |
| 仕事用のクラスタの認証の復旧 | クラスタへの接続が認証で失敗したら、Touch IDで承認を受けてから`kubelogin`で認証し直し、Macの`~/.kube/config`を置き換えます（`cmd/lacia/agent_work_auth_darwin.go`） | 復旧しません |
| 朝の認証確認 | 予約の朝の認証確認を、Macの`kubectl`で行います（`cmd/lacia/agent_cluster_check_darwin.go`） | 行いません |
| メニューバーの通知アプリ | 通知の許可を持つアプリが、通知を出します（`cmd/lacia/notifier_darwin.go`） | `lacia agent --notify`が出します |
| Xcodeのコマンドラインツール | `git`がないときに、入れる画面を開きます | 入れるよう案内するだけです |

ほかのOSで何もしない関数は、`cmd/lacia/mac_other.go`にまとめています。復旧の状態の扱いや、朝の確認の結果の保存のように、OSに関わらない部分は、どのOSでもビルドし、どのOSのCIでもテストします。

## OSで分けるときの書き方

新しくOSで違う処理を書くときは、次のどちらかにします。

- 何度も使うものや、OSの名前を画面に出すものは、`internal/platform`の型か関数にします。
- 1つのパッケージの中だけで違うものは、ビルド制約で分けたファイル（`xxx_windows.go`と、`//go:build !windows`の`xxx_other.go`など）に置きます。ファイルの名前にOSの名前を入れるのは、そのOSでだけビルドするファイルだけです。

`internal/platform`と`internal/effect`の外で`runtime.GOOS`を使うと、`internal/platform`の`TestGOOSOnlyHere`が失敗します。境界のテスト（[安全のための仕組み](safety.md#境界のテスト)）と同じく、例外の一覧はありません。テストのファイルは対象にしません。そのOSでは試せないテストを`t.Skip`で飛ばすのに、`runtime.GOOS`を使うためです。

## CIで確かめていること

CI（`.github/workflows/check.yml`）は、3つのOSで動きます。

- Linuxでは、`gofmt`と`go vet ./...`を動かし、`GOOS`をdarwinとwindowsにした`go vet ./...`も動かします。どこからも呼ばれない関数がないことを、`GOOS`をlinux、darwin、windowsにした`deadcode`で確かめます。そのあと`go test ./...`を動かし、systemdのユーザー単位の登録を、実際に登録してから外します。
- Windowsでは、`go test ./...`を動かします。シェルのスクリプトを偽物にするテストは、テストの実行ファイルをコマンドの名前で置き、Git for Windowsの`sh`でスクリプトを動かします。そのほかに、CodexとのやりとりやファイルのロックをWindowsで試し、タスクスケジューラへの登録と削除を試し、ソースからの導入、更新、サーバーの起動、取り除きまでを通して動かします。Arm64向けのビルドも確かめます。
- macOSでは、OSで違うコードのあるパッケージだけをテストします。非公開のリポジトリーでは、macOSで使える時間が早く減るためです。対象のパッケージは、ビルド制約やOSの名前のファイルから見つけるので、新しいパッケージも自動で入ります。

## 実機で確かめていないこと

- LinuxとWindowsの実機で、通知が出て、押すとページが開くこと（[通知](notifications.md#まだ整っていないこと)）。
- Windowsのタスクスケジューラで起動したサーバーと`lacia agent`が、コンソールの窓を持つかどうか。
- systemdのないLinuxと、WSLで、常駐の登録が未対応と出ること。CIでは、systemdのあるUbuntuだけを試しています。
- 画面のあるLinuxの実機で、`xdg-open`でブラウザーが開くことと、`systemd-inhibit`でスリープが止まること。
- FreeBSDなど、`platform_other.go`のOSで動くこと。ビルドと`go vet`は、手元で確かめています。
