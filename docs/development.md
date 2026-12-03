# レイシアの開発

作業を始める前に、[開発の決まり](../AGENTS.md)をお読みください。

## コードを直しながら使う

`lacia`のコードを自分で直しながら使うときは、コードのリポジトリーを、記録のリポジトリーの`.lacia/source/lacia/`にクローンします。記録の`.gitignore`に`/.lacia/source/`の行を書いておくと、このクローンは記録のGitに入らず、サーバーの自動保存にも取り込まれません。行がないときは、`lacia doctor`が知らせます。

```sh
cd "$HOME/records"
git clone <公式のリポジトリーの URL> .lacia/source/lacia
mkdir -p ~/.lacia && ln -s "$HOME/records/.lacia/source/lacia" ~/.lacia/src
make -C ~/.lacia/src install
```

- 公式の`main`をそのまま使うときは、上のように公式のリポジトリーをクローンします。フォークで運用するときは、フォークを`origin`、公式を`upstream`にします。自分の変更は`origin`へプッシュし、公式の変更は`upstream`から取り込みます。
- `make install`は、ビルドした実行ファイルを`lacia setup`に渡し、`~/.lacia/bin/lacia`に置かせます。`~/.lacia/src`がこのクローンを指していれば、`lacia update`も、このクローンを新しくしてビルドし直します。手元の変更があるときは、取得せずに、いまあるものをビルドします。
- 別の環境で動かすサーバーには、ソースを置きません。コミットしていない変更がない状態で、確定したコミットからビルドした実行ファイルだけを送ります。どのコミットで動いているかは、`lacia serve`が起動のときにログへ書く`version`と、Webの画面のいちばん下の「バージョン」で確かめられます。コミットしていない変更を含めて作った実行ファイルでは、バージョンに「（未コミットの変更あり）」と出ます。
- タスクのために作業ツリーを分けるときは、記録の`local/<タスクID>/lacia/`に作ります。たとえば、`git worktree add -b <ブランチ> "$HOME/records/local/T0000/lacia"`のように作ります。`local/`はGitに入りません。取り込みが済んだら、`git worktree remove`で片づけます。

## コードの場所

| 場所 | 中身 |
| --- | --- |
| `cmd/lacia/` | コマンドの受付、サーバーの起動と各機能の初期設定 |
| `internal/task/` | タスクの読み書き、IDの採番、文章の点検 |
| `internal/web/` | Webの画面とAPI |
| `internal/request/`、`internal/codex/`、`internal/claudecode/` | 依頼の順番待ちと、CodexやClaude Codeとのやり取り |
| `internal/schedule/` | 予約 |
| [`docs/builtin/`](builtin/README.md) | 実行ファイルに入れる文面と初期ファイルを置きます。`starter/files/`の中身はMIT No Attributionで使えます |
| `internal/builtin/`、`internal/starter/` | 付属の定期タスクの定義を読み、新しい記録に初期ファイルを書き出す処理を置きます |
| `internal/rules/` | 共通の決まりを読み、記録の側での上書きを反映する処理を置きます |
| `internal/self/` | 自分についての記録 |
| `internal/calendar/`、`internal/gcal/` | 予定の表示と、Google Calendarからの取得 |
| `internal/gitsync/`、`internal/todo/` | Gitへの保存と、`TODO.md`の作成 |
| `internal/discord/`、`internal/daylog/` | Discordとのやり取りと、日ごとのログ |
| `internal/wait/`、`internal/agent/`、`internal/notify/` | 終了を待つ仕事、端末で動く`lacia agent`と通知の処理 |
| `internal/unmerged/` | タスクの作業ツリーに残る、取り込まれていない変更の一覧 |
| `internal/caller/` | コマンドを呼んだ会話の見分け |
| `internal/login/`、`cmd/lacia/shims/` | ログインの違うCodexの呼び分けと、実行ファイルに埋め込んだコマンド |
| `macos/notifier/` | Macのメニューバーのアプリ |
| `scripts/update-holidays.py` | 祝日のデータを取り直すスクリプト |
| `tools/metrics/` | テストを除くGoの行数、長い関数、長いファイルを数えるコマンド |
| `.github/workflows/check.yml` | プッシュとプルリクエストのたびに動くCI |
| `.github/workflows/release.yml`、`Makefile`の`dist` | バージョンのタグごとに、検査を通してから実行ファイル、リリースの一覧、チェックサムの一覧を作り、成果物の証明を付けてリリースにします |
| [`docs/releases/`](releases/README.md)、`tools/releases/` | リリースごとの説明と、それをリリースの一覧（`lacia-releases.json`）にまとめるコマンドです。タグを付ける前に、そのバージョンの説明を書きます。セキュリティ上大きな変化の印も、ここで決めます |
| `internal/update/` | 新しいリリースがあるかの確認と、オーナーさんへ伝えることの組み立て（[更新のお知らせ](design/install.md#更新のお知らせ)） |
| `install.sh`、`install.ps1`、`Makefile`の`install` | 導入に使います。スクリプト（Mac、Linuxは`install.sh`、Windowsは`install.ps1`）は最新のリリースを取得し、`make install`は手元でビルドして、どれも`lacia setup`を呼びます。`install-windows.ps1`は、Windowsでソースから入れるためのものです |
| `docs/install-guide.md`、`docs/images/` | 導入の案内と、その画像です。画像は、合わせて1 MiBまでにします |

## 試し方

```sh
gofmt -l .
go vet ./...
go test ./...
go run golang.org/x/tools/cmd/deadcode@v0.53.0 -test ./...
go run ./tools/metrics -base origin/main
```

GitHub ActionsのCIも、プッシュとプルリクエストのたびに、同じ検査を動かします。`deadcode`は、本体からもテストからも呼ばれない関数を挙げます。何か挙がると、CIは失敗します。最後のコマンドは、`main`からの行数の増減と、100行以上の関数、1,000行以上のファイルを出します。サーバーの起動は、`lacia setup`が書く形の設定と記録の初期の中身と、複数のプロファイルを1つのファイルに書く設定の2通りで、テストが確かめます（`cmd/lacia/serve_start_test.go`）。導入のスクリプトは、テストの中に立てた偽のリリースを相手に動かして確かめます（`install_test.go`）。`LACIA_INSTALL_TEST=1`を付けると、このソースからビルドした`lacia`を手元のリリースとして配り、試験用のホームへ1行の導入と`lacia update`を通す試験（`TestInstallFromRelease`）も動きます。CIは、Linux、macOS、Windowsでこれを動かします。最初の3つのコマンドは、`make test`でまとめて動かせます。

`deadcode`の結果は、どのOS向けのファイルを読むかで変わります。CIはLinuxで動くので、macOSで動かすと、Linuxでだけ使われる関数が挙がることがあります。2026-11-28には、`-test`を付けるとmacOSとLinuxの結果は同じでした。`-test`を付けずに測ったときは、`internal/caller`の`parseStat`がmacOSでだけ挙がりました。CIと同じLinuxの結果は、`deadcode`を手元のOS向けに入れてから、`GOOS=linux`を付けて動かすと見られます。`go run`に`GOOS=linux`を付けると、`deadcode`そのものがLinux向けに作られて動かないためです。

```sh
go install golang.org/x/tools/cmd/deadcode@v0.53.0
GOOS=linux "$(go env GOPATH)/bin/deadcode" -test ./...
```
