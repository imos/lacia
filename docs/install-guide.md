# レイシアの導入の案内

Mac、Windows、Linuxにレイシアを入れて、使いはじめるまでの手順です。終わると、パソコンにログインしているあいだ、わたしのサーバーが動きつづけます。ブラウザーで開くホームの画面から、わたしに依頼できます。タスクと記録は、ご自分のGitHubの非公開のリポジトリーに保存されます。

## 1行で入れる

ターミナルに、次の1行を貼り付けて実行します。Goは要りません。Git、GitHubのコマンド（`gh`）、Claude Code、Codexが入っていなければ、`lacia setup`が1つずつ尋ねてから入れます。

Mac、Linuxでは、ターミナルで次の1行を実行します。

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/imos/lacia-system/main/install.sh | sh
```

Windowsでは、PowerShellで次の1行を実行します。管理者として開く必要はありません。

```powershell
irm https://raw.githubusercontent.com/imos/lacia-system/main/install.ps1 | iex
```

このあとは、画面の質問に答えることと、ブラウザーでのログイン（GitHub、Claude Code、Codex）だけで導入が終わります。ただし、次の2つのときは、手で操作していただくところがあります。

- Gitが入っていないMacでは、Xcodeのコマンドラインツールを入れる画面が開きます。「インストール」を押し、終わったら、同じ1行をもう1度実行します。
- Gitが入っていないLinuxでは、`sudo apt install git`（Debian、Ubuntu）のように、パッケージマネージャーで入れるコマンドを表示して止まります。管理者の権限が要るためです。入れたら、同じ1行をもう1度実行します。

質問の中身と、ほかの入れ方は、このあとの節にあります。以前のバージョンで入れた方のうち、記録のフォルダーに`Makefile`、`tools/`、`LACIA_SOURCE`がある方は、[ひな形から入れたMacを移す](#ひな形から入れた-mac-を移す)を読んでください。仕組みの詳しい説明は、設計の文書の[導入と更新](design/install.md)にあります。

## 始める前に

要るものは、次の3つです。

- パソコン。導入のスクリプトが使えるのは、Mac（AppleシリコンとIntel）、x86_64かArm64のLinux、x64かArm64のWindows 11です。Linuxでは、systemdのユーザー単位の登録で、ログインのときにサーバーを起動します。systemdのない環境では、登録せずに、起動のしかたを表示します。WSLは、Linuxとして扱います。Windowsでは、WSLではなく、Windowsにそのまま入れます。WindowsのClaude Codeから、Chromeを使えるようにするためです。
- GitHubのアカウント
- ターミナル。Macでは「ターミナル」、Windowsでは「PowerShell」（「Windows PowerShell」でもかまいません）を使います。コマンドは、ターミナルに貼り付けて実行します。

導入で置くファイルは、ホームの下だけです。実行ファイルや設定は`~/.lacia`（Windowsでは`%USERPROFILE%\.lacia`）にまとまります。ほかに、MacとLinuxでは`~/.local/bin/lacia`のリンク、ログインのときにサーバーを起動する登録（Macは`~/Library/LaunchAgents/jp.imoz.lacia.serve.plist`、Linuxは`~/.config/systemd/user/jp.imoz.lacia.serve.service`、Windowsはタスクスケジューラのタスク）、記録のフォルダーを置きます。通知アプリを入れたときは、`~/Applications`にアプリが加わります。

レイシアは、管理者の権限を使いません。WindowsでGit for Windowsを入れるときだけ、wingetが管理者の確認の画面を出すことがあります。

## 足りないソフトを入れる

`lacia setup`は、はじめての導入のときに、わたしが使うソフトがそろっているかを確かめます。足りないものがあれば、何を、どこから、どう入れるのかを表示して、1つずつ尋ねます。Enterを押すと入れ、`n`を入力すると入れずに進みます。入れなかったソフトは、あとで入れる方法を表示します。

| ソフト | 何に使うか | 入れ方 |
| --- | --- | --- |
| Git | 記録をしまいます | Windowsでは、wingetでGit for Windowsを入れます。Macでは、Xcodeのコマンドラインツールの画面を開きます。Linuxでは、入れるコマンドを表示して止まります |
| GitHubのコマンド（`gh`） | 記録のリポジトリーを作り、記録を保存するときのログインに使います | GitHubが配布しているものを取得し、チェックサムを確かめてから、`~/.lacia/bin`に置きます。MacとLinuxでは、`~/.local/bin/gh`のリンクも置きます |
| Claude Code | わたしが考えたり、作業したりするのに使います（AnthropicのAI） | 公式の導入のコマンドを実行します。Mac、Linuxは`curl -fsSL https://claude.ai/install.sh \| bash`、Windowsは`irm https://claude.ai/install.ps1 \| iex`です |
| Codex | 同じく、わたしが使います（OpenAIのAI） | 公式の導入のコマンドを実行します。Mac、Linuxは`curl -fsSL https://chatgpt.com/codex/install.sh \| sh`、Windowsは`irm https://chatgpt.com/codex/install.ps1 \| iex`です |

- Claude CodeもCodexも入っていないときは、両方をすすめます。片方だけを入れることもできます。どちらかがすでに入っていれば、もう一方はすすめません。
- 続けて、`gh`がGitHubにログインしていなければ、ブラウザーでログインするかを尋ねます。ログインすると、`gh auth setup-git`も実行し、わたしのサーバーが記録を保存できるようにします（[GitHubへつなぐ](#github-へつなぐ)）。
- Claude CodeとCodexのログインは、導入の最後に始まる、わたしとの最初の会話の中で、それぞれの画面の案内に沿って済ませます。
- 尋ねずに決めたいときは、`lacia setup`に`--install-tools=yes`（足りないものをすべて入れる）か`--install-tools=no`（何も入れない）を渡します。ターミナルから入力できないとき（ほかのプログラムから実行したときなど）は、何も入れずに、足りないものを表示して進みます。
- 会社の端末で、wingetやスクリプトの実行が止められているときは、端末の管理者に、それぞれの公式の方法で入れてよいかを確かめてください。

### 使う道具を選ぶ

わたしは、依頼をCodexかClaude Codeの会話に渡して動きます。両方を入れておくのがおすすめです。

- Codex: <https://github.com/openai/codex>（OpenAIのAI）
- Claude Code: <https://claude.com/claude-code>（AnthropicのAI）

両方が入っているときは、`lacia setup`が、どちらを使うかを尋ねます。

| 選ぶもの | ふだんの会話やタスク | [夜の処理](#夜の処理) | 送り先 |
| --- | --- | --- | --- |
| 両方を使う（おすすめ） | Codex | Claude Code | OpenAIとAnthropic |
| Claude Codeだけを使う | Claude Code | Claude Code | Anthropic |
| Codexだけを使う | Codex | Codex | OpenAI |

「おすすめ」を選ぶと、どの作業をどちらで動かすかを、わたしに任せていただくことになります。わたしの新しいバージョンで、おすすめの割り当てが変わったときは、`lacia update`のあとから、それに合わせて動きます。「だけを使う」を選ぶと、バージョンが変わっても、その道具だけを使います。

片方しか入っていないときは尋ねずに、入っているほうだけを使うように決めます。「だけを使う」を選んだのと同じなので、あとでもう一方を入れても、送り先は増えません。あとで両方を使う形（おすすめ）に切り替えたいときや、選び直したいときは、端末の設定（`~/.lacia/config/lacia.conf`）の`agents`の行を、`agents = recommended`、`agents = claude`、`agents = codex`のどれかに書き換えて、`lacia restart --when-idle`を実行します。どちらも入っていないときは「おすすめ」として記録し、あとで入れた道具で動きはじめます。

Codexの会話は、会話の中のコマンドがわたしのサーバーへつながるように、Codexのサンドボックスのネットワークを開けて起動します。そのため、会話の中のコマンドは、GitHubなどの外へもつながります。ファイルへの書き込みは、サンドボックスのまま、記録のフォルダーに限られます。Codexの設定に`network_access`をご自分で書いているときは、そちらに従います。[夜の処理](#夜の処理)は、ネットワークを止めたまま動きます。詳しくは、[Codexの会話のネットワーク](design/logins.md#codexの会話のネットワーク)にあります。

選んだものと、いま会話と夜の処理をどちらで動かしているかは、`lacia config`か`lacia doctor`の「会話の道具」で確かめられます。

## 記録のリポジトリーを作る

記録は、ご自分のGitHubの非公開（Private）のリポジトリーに保存します。リポジトリーは、`lacia setup`が作るお手伝いをします。

- 次の節の[GitHubへつなぐ](#github-へつなぐ)を済ませておくと、`lacia setup`が、非公開のリポジトリー`lacia-records`を作ります。名前を示してうかがうので、Enterを押すだけです。
- `gh`を使わないときは、`lacia setup`が、名前と非公開を入れたGitHubの作成の画面を開きます。「Create repository」を押して作り、画面に出るHTTPSのURL（`https://github.com/<名前>/lacia-records.git`）を、`lacia setup`に貼り付けます。

ご自分で先に作るときは、<https://github.com/new>で、次のように作ります。

- 名前は、たとえば`lacia-records`にします。記録のフォルダーは、リポジトリーの名前に関係なく、指定しなければ`~/lacia`になります。
- 公開の範囲は、**Private**を選びます。記録には、予定や仕事の内容が入ります。公開のリポジトリーを指定すると、`lacia setup`は止まります。
- README、`.gitignore`、ライセンスは、どれも足しません。中身が空のリポジトリーにすると、`lacia setup`が記録の初期の中身を置きます。

<!-- ja-spacing: keep-next-line -->
## GitHub へつなぐ

わたしのサーバーは、記録の変更を自分でコミットして、GitHubへプッシュします。ログインのときに起動したサーバーもプッシュできるように、GitHubのコマンド（`gh`）でログインします。

はじめての導入では、`lacia setup`が`gh`を入れ、ログインするかを尋ねます（[足りないソフトを入れる](#足りないソフトを入れる)）。そこでログインすれば、この節の手順は要りません。あとからご自分で済ませるときは、次のようにします。

1. `gh`を入れます。`lacia setup --install-tools=yes`を実行すると、`~/.lacia/bin`に入ります。Homebrewを使っているMacでは`brew install gh`でも入ります。ほかの方法は、<https://cli.github.com/>にあります。
2. ターミナルで、次の2つを実行します。

   ```sh
   gh auth login
   gh auth setup-git
   ```

   `gh auth login`では、`GitHub.com`、`HTTPS`の順に選び、Gitの認証にも使うかを尋ねられたら`Yes`を選びます。そのあと、ブラウザーでログインします。`gh auth setup-git`は、GitがGitHubへプッシュするときに、このログインを使うように設定します。

記録のリポジトリーは、HTTPSのURLで指定します。SSHのURLでクローンした記録は、`git -C <記録のフォルダー> remote set-url origin https://github.com/<名前>/<リポジトリー>.git`でHTTPSに変えられます。

## スクリプトで入れる

[1行で入れる](#1行で入れる)のコマンドは、導入のスクリプトを取得して実行します。Mac、Linuxは`install.sh`、Windowsは`install.ps1`です。中身を読んでから実行したいときは、次のように分けます。

```sh
curl --proto '=https' --tlsv1.2 -fsSLO https://raw.githubusercontent.com/imos/lacia-system/main/install.sh
less install.sh
sh install.sh
```

Windowsでは、PowerShellで次のようにします。

```powershell
irm https://raw.githubusercontent.com/imos/lacia-system/main/install.ps1 -OutFile install.ps1
notepad install.ps1
powershell -ExecutionPolicy Bypass -File install.ps1
```

スクリプトは、最新のリリースから、この端末向けの実行ファイルと、チェックサムの一覧（`SHA256SUMS`）を取得します。実行ファイルが一覧と合えば、その実行ファイルの`lacia setup`を呼びます。合わなければ、何も入れずに止まります。管理者の権限は使いません。

Windowsの実行ファイルには、まだ署名がありません。1行のコマンドで取得したファイルには、インターネットから取得したことを示す印が付かないので、SmartScreenの確認はふつう出ません。ただ、会社の端末でアプリの実行を制限している設定（AppLockerやWDAC）や、WindowsのSmart App Control、Defenderの誤検知で止められることがあります。止められたときは、表示された文面を控えて、端末の管理者に確かめてください。

`lacia setup`は、[足りないソフトを入れる](#足りないソフトを入れる)の質問のあとで、次のことを尋ねます。

1. 使う道具。CodexとClaude Codeの両方が入っているときだけ尋ねます（[使う道具を選ぶ](#使う道具を選ぶ)）。何も入力せずにEnterを押すと、「両方を使う（おすすめ）」になります。
2. 記録のリポジトリー。`gh`でログインしていれば、Enterを押すと作ります。そうでなければ、作成の画面を開いて、作ったリポジトリーのURLを尋ねます（[記録のリポジトリーを作る](#記録のリポジトリーを作る)）。
3. 記録を置くフォルダー。何も入力せずにEnterを押すと、`~/lacia`になります。`~/lacia`に別のもの（本体のクローンなど）があるときは、リポジトリーと同じ名前のフォルダーをすすめます。`~/Documents`、`~/Desktop`、`~/Downloads`、iCloud Driveの下は選べません。macOSが、これらの場所に触るプログラムに許可を求めるためです。Windowsでは、OneDriveが同期するフォルダーの下を選べません。
4. 主な使い道。「仕事用」「個人用」「あとで決める」から選びます。選んだ道具でメールアドレスのドメインを公開ウェブから検索します。公式サイトで会社を確認できたときは、その会社の仕事用として使うかを尋ねます。一般向けのメールサービスなら「個人用」をすすめます。候補はEnterで選べ、番号で変更できます。仕事用を選び、道具を両方使うときは、勤め先が両方の会社へ送ることを認めているかを確かめてから、もう1度選んでいただきます。
5. わたしがお呼びする名前。ひらがなで入力してください（たとえば「たなか」）。わたしは、「たなかさん」のように「さん」を付けてお呼びします。

続けて、リポジトリーが非公開で空であることを確かめてから、記録のフォルダーに最初のファイルを置いて、GitHubのリポジトリーへ送ります（プッシュ）。わたしのサーバーを起動し、パソコンにログインするたびに自動で起動するよう登録します。ホームの画面のアドレス、記録のフォルダー、使う道具、[夜の処理](#夜の処理)、このあとすることを表示したら、同じターミナルで、わたしとの会話が始まります。会話は、ふだんの会話と同じ道具で動きます。「両方を使う（おすすめ）」ならCodexです。会話を終えると、ブラウザーでホームの画面（`http://127.0.0.1:10148/`）を開きます。ほかのプログラムから実行したときのように、ターミナルから入力できないときは、会話を始めず、ブラウザーも開きません。ホームの画面は、あとで `lacia open`を実行すると開けます。

質問に答える代わりに、引数で渡すこともできます。`sh -s --`のあとに書いた引数は、`lacia setup`に渡ります。

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/imos/lacia-system/main/install.sh | sh -s -- --repo https://github.com/<名前>/<リポジトリー>.git --name たなか
```

Windowsでは、スクリプトをスクリプトブロックとして実行すると、引数を渡せます。

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/imos/lacia-system/main/install.ps1))) --repo https://github.com/<名前>/<リポジトリー>.git --name たなか
```

使える引数は、`lacia setup --help`か、設計の文書の[導入と更新](design/install.md#全体の流れ)にあります。

## クローンして入れる

本体のソースを手元に置き、手元のGoでビルドして入れる方法です。本体を直しながら使う方や、リリースのない端末で使います。Windowsでソースから入れるときは、[Windowsでソースから入れる](windows-trial.md)を使います。

要るものは、Goと`git`です。Goは<https://go.dev/dl/>から入れます。`git`がないMacでは、`xcode-select --install`でXcodeのコマンドラインツールを入れると、`git`と`make`が入ります。

```sh
git clone https://github.com/imos/lacia-system.git ~/.lacia/src
make -C ~/.lacia/src install
```

`make install`は、ビルドした実行ファイルの`lacia setup`を呼びます。そこから先は、[スクリプトで入れる](#スクリプトで入れる)と同じです。`lacia setup`へ引数を渡すときは、`SETUP`に書きます。

```sh
make -C ~/.lacia/src install SETUP="--repo https://github.com/<名前>/<リポジトリー>.git"
```

Goは、本体の`go.mod`の`go`の行にあるバージョン以降が要ります。`toolchain`の行には、リリースを作るGoのバージョンが書いてあります。手元のGoのほうが古ければ、Goのデフォルトの設定では、ビルドの前にそのバージョンを自動で取得します。

## 組織の設定を使う

予定の連携（Google Calendar）に、組織が用意したOAuthクライアントを使うときは、導入のコマンドの前に、2つの環境変数を設定します。記録のリポジトリーを組織のGitHubに置くときは、`LACIA_GITHUB_ORG`も設定します。値は、組織の案内に書かれています。

```sh
export LACIA_GOOGLE_CLIENT_ID='（組織の案内にある ID）'
export LACIA_GOOGLE_CLIENT_SECRET='（組織の案内にあるシークレット）'
export LACIA_GITHUB_ORG='（組織の案内にある組織の名前）'
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/imos/lacia-system/main/install.sh | sh
```

Windowsでは、PowerShellで次のように設定してから、同じ1行を実行します。

```powershell
$env:LACIA_GOOGLE_CLIENT_ID = '（組織の案内にある ID）'
$env:LACIA_GOOGLE_CLIENT_SECRET = '（組織の案内にあるシークレット）'
$env:LACIA_GITHUB_ORG = '（組織の案内にある組織の名前）'
irm https://raw.githubusercontent.com/imos/lacia-system/main/install.ps1 | iex
```

クローンして入れるときも、同じ`export`の行のあとに`make -C ~/.lacia/src install`を実行します。

`LACIA_GITHUB_ORG`を設定すると、`lacia setup`は、組織の中に`<ユーザー名>-lacia-records`という名前の非公開のリポジトリーをすすめます。組織では、メンバーのリポジトリーが同じ場所に並ぶためです。

`lacia setup`は、受け取った値を`~/.lacia/config/google-client.json`に、持ち主だけが読める権限で書きます。記録のリポジトリーには入りません。予定を読むアカウントは、導入のあとで設定します（[予定の連携](#予定の連携)）。

## 導入のあと

- `lacia setup`の最後に始まる会話で、わたしから、最初のタスクT1000として質問を3つうかがいます。答えていただくと、いま抱えている用件からタスクを作り、続けて、ふだんのことや好みを少しずつうかがいます。途中でやめたときは、ふだんの会話と同じ道具で始めた会話で「T1000の続きを」と伝えるか、ホームの画面の「要対応」にあるT1000のページから続けられます。会話を始めるコマンドは、「両方を使う（おすすめ）」と「Codexだけを使う」なら`lacia codex`、「Claude Codeだけを使う」なら`lacia claude`です。導入の終わりの表示と、T1000のページにも書いてあります。Claude CodeとCodexは、はじめて開くフォルダーで、そのフォルダーを信頼してよいかを英語で尋ねます。記録のフォルダーはご自分のものなので、Claude Codeでは「Yes, I trust this folder」を、Codexでは「Trust and continue」を選んでください。Claude Codeでははじめに「No, exit」が選ばれているので、下向きの矢印キー（↓）で合わせてからEnterを押します。
- ホームの画面は`http://127.0.0.1:10148/` です。ブラウザーのブックマークに入れておくと、ターミナルを使わずに開けます。ターミナルからは`lacia open`で開けます。
- 会話を始めるときは、`lacia setup`で選んだ道具に合わせて、`lacia codex`か`lacia claude`を実行します。記録の外で実行しても、記録のフォルダーへ移って始まります。
- `lacia`のコマンドは、`~/.local/bin/lacia`にあります。見つからないときは、[laciaが見つからない](#lacia-が見つからない)を読んでください。
- T1000の最後に、わたしから「おすすめのセットアップのためのタスクを追加しますか？」とうかがいます。追加すると、Macの通知アプリ、ブラウザーとの連携、メールやSlackとのつなぎ込み、`gh`、PDFを作る道具などから、オーナーさんの環境とお仕事に合うものだけを並べたタスクを、1つ作ります。外部のサービスへつなぐ操作は、そのタスクの中で、1つずつうかがってから進めます。あとから追加したいときは、会話で「おすすめのセットアップを」と伝えてください。
- 通知だけを先に使いたいときは、`lacia setup --notifier`を実行します。確認待ちになったタスクと、会議の開始を、この端末の通知で知らせます。Macでは通知アプリを入れます。ビルドに、Xcodeのコマンドラインツールが要ります。LinuxとWindowsでは、通知を出す`lacia agent`を常駐として登録します。Linuxでは、画面のある端末で、`notify-send`（多くのディストリビューションでは`libnotify-bin`か`libnotify`）が要ります。
- Googleカレンダーをお使いなら、[予定の連携](#予定の連携)で、わたしが予定を読めるようにできます。

## 予定の連携

Googleカレンダーをお使いなら、わたしが予定を読めるようにできます。つなぐと、次のことができるようになります。

- ホームの画面に、きょうからの7日間の予定が出ます。
- 通知アプリを入れたMacでは、会議が始まる1分前に通知が届きます。通知を押すと、Googleカレンダーでその予定が開きます。
- 会話のなかで、わたしが予定を読んで答えたり、予定の空いている時間に作業を提案したりできます。

わたしは、予定を読むだけです。予定を作ったり、変えたりはしません。予定は、10分ごとにGoogleから読み直します。

### 要るもの

予定を読む許可をGoogleに求めるには、OAuthクライアントが要ります。OAuthクライアントは、わたしがGoogleに「この方の予定を読ませてください」と頼むときに名乗る名前です。

どなたでも使えるクライアントは、Googleの審査の準備をしているところで、公開しているlaciaには、まだ入っていません。審査が済むまでは、次のどちらかを用意します。

- **組織が用意したクライアント**　勤め先などから案内があれば、それを使います。導入の前に渡す方法は、[組織の設定を使う](#組織の設定を使う)にあります。導入のあとで渡すときは、下の[クライアントを渡す](#クライアントを渡す)と同じ手順です。
- **ご自分で作るクライアント**　Google Cloudで作ります。作り方は、すぐ下にあります。

どちらもないときは、予定の連携は使えません。そのほかのことは、予定の連携がなくても使えます。

### ご自分でクライアントを作る

予定を読むGoogleアカウントで、Google Cloudのコンソール（<https://console.cloud.google.com/>）を開いて進めます。勤め先のGoogle Workspaceのアカウントでは、管理者がプロジェクトを作ることや外部のアプリへの許可を止めていることがあります。そのときは、管理者に尋ねてください。

1. 新しいプロジェクトを作ります。
2. 「API とサービス」のライブラリーで、Google Calendar APIを有効にします。
3. コンソールの上の検索欄に「Google Auth Platform」と入れて開き、アプリを使える人の範囲（Audience）を決めます。アプリの名前と連絡先のメールアドレスを尋ねられたら、「レイシア」とご自分のアドレスを入れます。
   - 予定を読むアカウントが1つだけなら、「Personal」がおすすめです。作ったアカウントだけが許可を出せる形で、「確認されていないアプリ」の警告が出ず、許可が7日で切れることもありません。Personalは、<https://console.cloud.google.com/auth/overview/personal>から選びます。あとから別の範囲には変えられません。
   - 複数のアカウントの予定を読むときや、画面にPersonalが出ないときは、「External」を選び、予定を読むアカウントをテストユーザーに足します。この形では、許可が7日で切れます。切れたら、「予定の連携」のページで許可をやり直します。許可のときに、Googleが確認していないアプリだという画面が出ます。ご自分で作ったアプリなので、「続行」（Continue）で進んでかまいません。
   - Google Workspaceのアカウントで、組織の中の方だけが使うなら、「Internal」も選べます。
4. OAuthクライアントIDを作ります。アプリケーションの種類は、「デスクトップ アプリ」を選びます。
5. 表示されたクライアントIDとクライアント シークレットを控えて、[クライアントを渡す](#クライアントを渡す)に進みます。シークレットは、あとから見られないことがあります。控え損ねたときは、そのクライアントの画面で、シークレットを新しく足します。

Google Cloudの画面の名前と、Personal、External、Internalの違いは、Googleの案内（<https://support.google.com/cloud/answer/15549945>）で、2026-11-29に確かめました。画面の名前は、変わることがあります。

### クライアントを渡す

導入のあとでクライアントを渡すときは、ターミナルで次の3行を、同じターミナルで続けて実行します。

```sh
export LACIA_GOOGLE_CLIENT_ID='（クライアント ID）'
export LACIA_GOOGLE_CLIENT_SECRET='（クライアント シークレット）'
lacia setup
```

`lacia setup`は、2度目からは何も尋ねず、会話も始めません。「予定の連携に使うOAuthクライアントを、…に置きました。」と出れば、渡せています。続けて[つなぐ](#つなぐ)に進みます。すでにつないであるときは、`lacia restart --when-idle`を実行します。

### つなぐ

1. 記録のフォルダーで、`lacia init --calendar <予定を読む Google アカウントのアドレス>`を実行します。`lacia init`は、呼び名と、予定を読むアカウントを設定するコマンドで、記録を消すことはありません。呼び名を尋ねられたら、何も入力せずにEnterを押すと、いまの呼び名のままになります。記録の`.lacia/calendars.json`に、そのアカウントの予定を読む設定が書かれます。
2. `lacia restart --when-idle`を実行して、サーバーを起動し直します。
3. ホームの画面のいちばん上の「予定の連携」を開き、アカウントの欄の「Googleで許可する」を押します。Googleの画面で、予定を読むアカウントを選んで、許可します。わたしが求めるのは、予定を読む許可だけです。

クライアントを導入のときに渡していれば、T1000の会話で予定の管理のしかたをうかがったときに、1と2はわたしが行います。共有のカレンダーやご家族のカレンダーも読みたいときは、会話でわたしに伝えてください。`.lacia/calendars.json`に足します。

### 確かめる

- 「予定の連携」のページに「設定したすべてのカレンダーを読み取る準備ができました。」と出て、アカウントの欄が「連携済み」になります。
- 少し待つと、ホームの画面に予定が出ます。
- ターミナルで`lacia calendar list`を実行すると、きょうの予定が出ます。会話のなかで、わたしもこのコマンドで予定を読みます。
- 通知アプリを入れたMacでは、次の会議が始まる1分前に、通知が届きます。

## 夜の処理

わたしは、毎日午前4時に、その日のやり取りを振り返って整理し、「わたしのこと」（`memory/self.md`。わたしが自分について書いている文書）を書き直します。こうして少しずつ、オーナーさんのお役に立てるように育っていきます。夜の処理は、導入のときに尋ねずに、いつも動かします。その時刻にMacが眠っていたり、電源が切れていたりしたときは、その日のうちに、次にサーバーが動いたときに行います。時刻は、記録の`timezone`の設定に従います。省くと日本時間です。

- 動かす道具は、`lacia setup`で選んだものに従います（[使う道具を選ぶ](#使う道具を選ぶ)）。「両方を使う（おすすめ）」ならClaude Codeです。
- 夜の処理は、その日のやり取り（最長72時間分）と、記録から読んだファイルを、その道具を通して読みます。読んだ内容は、ふだんの会話と同じように、道具の会社（Claude CodeならAnthropic、CodexならOpenAI）へ送られます。
- 夜の処理の道具だけを会話と同じCodexにそろえるときは`self-agent = codex`、やり取りを読ませないときは`self-exchanges = false`、夜の処理を止めるときは`self-at = off`を、記録の`.lacia/serve.conf`に書きます。書いたら、`lacia restart --when-idle`でサーバーを起動し直します。

夜の処理を止めるだけなら、ターミナルで次の1行を実行します。`<記録のフォルダー>`は、`lacia setup`が表示した記録のフォルダーです。`lacia config`は、この1行を、記録のフォルダーを埋めた形で表示します。

```sh
echo 'self-at = off' >> '<記録のフォルダー>/.lacia/serve.conf' && lacia restart --when-idle
```

いまの設定で、夜の処理がどちらで動き、何をどこへ送るかは、`lacia config`で確かめられます。

## 更新する

```sh
lacia update
```

導入したときと同じ方法で、新しいバージョンを入れます。スクリプトで入れた端末では、同じスクリプト（Windowsは`install.ps1`）で最新のリリースを取得し、クローンして入れた端末では`~/.lacia/src`を新しくしてビルドします。Windowsで、ソースから入れた端末（[Windowsでソースから入れる](windows-trial.md)）では、ソースで取り出したコミットをビルドします。Windowsでは、`lacia update`をPowerShellから実行します。サーバーは、処理中の依頼を終えてから、新しいバージョンで起動し直します。導入のときに`--no-autostart`を付けて、ログインのときにサーバーを起動する登録をしなかったMacでは、更新しても、登録は足されません。

スクリプトで入れた端末では、わたしが毎日17時に、新しいリリースが出ていないかを確かめます。更新を勝手に入れることは、ありません。次のどちらかのときだけ、ホームの「要対応」でお知らせします。

- 新しいリリースに、セキュリティ上大きな変化があるとき
- 新しいリリースがあり、前回の更新から13日以上たっているとき

お知らせが出たら、わたしに「更新の中身を教えて」とお伝えください。何が変わるのか、記録のリポジトリーにどんな影響があるのか、更新のあとにしていただくことがあるのかを、整理してお話しします。更新に合わせて記録のファイルに直しが要るときは、更新のあとに、わたしが直します。直しが多いときは、タスクにして進めます。入れるときは「更新して」、今回は入れないときは「今回は見送る」とお伝えください。見送ったときは、お知らせが出はじめた日から2週間ごとに、もう1度お知らせします。次がいつになるのかは、見送るときにお伝えします。その前でも、セキュリティ上大きな変化のあるリリースが新しく出たら、お知らせします。

確かめる時刻を変えるときと、確かめるのをやめるときは、記録の`areas/system/routines/S0004/routine.local.md`の冒頭に、`daily: "09:00"`や`enabled: false`の行を足します。

<!-- ja-spacing: keep-next-line -->
## ひな形から入れた Mac を移す

以前は、ひな形のリポジトリーを複製して記録のリポジトリーを作り、その中で`make install`を実行して入れていました。ひな形のリポジトリーは、もうありません。この方法で入れたMacは、次の手順で、いまの形に移せます。記録の中身は、そのまま使います。記録のフォルダーに`Makefile`、`tools/`、`LACIA_SOURCE`があれば、ひな形から入れた記録です。

移すと、置き場所と使うコマンドが、次のように変わります。

| もの | ひな形から入れたとき | 移したあと |
| --- | --- | --- |
| `lacia`の実行ファイル | `~/.local/bin/lacia` | `~/.lacia/bin/lacia`。`~/.local/bin/lacia`は、そこへのリンクになります |
| 端末の設定 | `~/.config/lacia/serve.conf` | `~/.lacia/config/lacia.conf` |
| サーバーの状態 | `~/.local/state/lacia` | 同じ場所です。端末の設定の`state`の行が、この場所を指しています |
| サーバーのログ | `~/.local/state/lacia/serve.log` | `~/.lacia/logs/serve.log` |
| ログインのときにサーバーを起動する登録 | `make autostart` | `lacia setup`。同じ名前（`jp.imoz.lacia.serve`）の登録を書き直します。`make autostart`を使っていなかったMacでは、最後の手順の`lacia setup`で登録します |
| 更新するコマンド | `make update` | `lacia update` |
| 通知アプリ | `make notifier` | `lacia setup --notifier`。入れてあれば、`lacia setup`が同じバージョンに作り直します |
| 取り除くコマンド | `make uninstall` | `lacia uninstall` |

### 1.新しいlaciaを入れる

[スクリプトで入れる](#スクリプトで入れる)か、[クローンして入れる](#クローンして入れる)のコマンドを、そのまま実行します。記録のリポジトリーを作る手順は要りません。`make autostart`を使わずに、`make serve`でサーバーを動かしていた方は、先にそのターミナルでCtrl-Cを押して、サーバーを止めておきます。最後の手順で登録するサーバーと、同じアドレスを使うためです。

`lacia setup`は、以前の置き場所にある端末の設定を読んで、その記録を使いつづけます。何も尋ねずに、実行ファイルを置き、ログインのときにサーバーを起動する登録があれば書き直して、動いているサーバーに、処理が終わったら新しいバージョンで起動し直すよう頼みます。通知アプリが入っていれば、同じバージョンに作り直します。通知アプリの設定は、そのまま残ります。

組織のOAuthクライアントが入ったひな形から入れた方は、[組織の設定を使う](#組織の設定を使う)の環境変数を設定せずに実行します。記録の`.lacia/google-client.json`と、それを指す`.lacia/serve.conf`の`google-client`の行が、そのまま使われます。

### 2.端末の設定を移す

記録のフォルダーで`lacia doctor`を実行すると、「端末の設定を、以前のバージョンの置き場所から読んでいます。」と出て、移すためのコマンドが表示されます。ふだんは、次の4行です。

```sh
mkdir -p ~/.lacia
mv ~/.config/lacia ~/.lacia/config
ln -s ~/.lacia/config ~/.config/lacia
mv ~/.lacia/config/serve.conf ~/.lacia/config/lacia.conf && ln -s lacia.conf ~/.lacia/config/serve.conf
```

以前の置き場所には、新しい置き場所へのリンクが残ります。いま動いているサーバーは、以前の置き場所の名前で設定を読むためです。リンクは、消さずに置いておきます。

続けて、端末の設定（`~/.lacia/config/lacia.conf`）を開きます。`window-rollover`の行があれば、消します。いまのバージョンでは使わない項目で、残っているとログに注意が出ます。`root`、`state`、`codex`か`claude`、`git-sync`の行は、そのまま使います。

最後に、もう1度`lacia setup`を実行します。ログインのときにサーバーを起動する登録が、新しい置き場所の設定を指すように書き直されます。登録がなかったMacでは、ここで登録されます。登録したくないときは、`lacia setup --no-autostart`を実行します。

### 3.記録から、ひな形の道具を消す

ひな形が記録に置いたファイルのうち、次のものは、いまは使いません。

- `Makefile`、`tools/`、`LACIA_SOURCE`（古いひな形では`LACIA_VERSION`）は、消します。移したあとに`make autostart-off`、`make uninstall`、`make update`を実行すると、`lacia setup`が書いた登録やリンクを外したり、以前の形に戻したりします。
- `LICENSE`は、ひな形のMITのライセンスです。消してかまいません。記録の初期の中身は、いまはMIT No Attributionで使えるので、記録に条文を置く必要はありません。
- `README.md`は、ひな形の導入の案内のままなら、消してかまいません。ご自分で書き足していれば、残します。
- `.gitignore`、`AGENTS.md`、`CLAUDE.md`、`.lacia/`、`memory/`、`rules/`、`areas/`は、記録の中身です。残します。

消す前に、記録の手順が`tools/`のスクリプトを使っていないかを確かめます。2026-11-25から11-27ごろのひな形では、`areas/personal/procedures/local-storage.md`が`python3 tools/local-storage.py .`を使っていました。その行は、`lacia doctor local --root . --json`に書き換えます。

```sh
cd <記録のフォルダー>
git grep -n 'tools/' -- areas memory rules
git rm -r --ignore-unmatch Makefile tools LACIA_SOURCE LACIA_VERSION LICENSE
git commit -m "以前のひな形の道具を外す"
git push
```

`README.md`も消すときは、`git rm`の行に足します。ひな形の道具が残っているあいだは、`lacia doctor`が「以前のひな形の道具が残っています」と知らせます。

### 4.確かめる

記録のフォルダーで`lacia doctor`を実行して、「直すこと」が出ないことを確かめます。

次にログインするまでは、サーバーは以前の登録のまま動き、ログを`~/.local/state/lacia/serve.log`に書きます。ログインし直すと、新しい登録で起動し、`~/.lacia/logs/serve.log`に書くようになります。以前のログは、要らなければ消せます。

これからは、`lacia update`で更新します。

## やめるとき

```sh
lacia uninstall
```

消すものの一覧を表示して、`yes`の入力を待ちます。消すのは、ログインのときにサーバーを起動する登録、通知アプリ、`~/.local/bin/lacia`と、`lacia setup`が置いた`~/.local/bin/gh`のリンク、`~/.lacia`です。記録のフォルダーと、GitHubのリポジトリーは残ります。`lacia setup`が入れたGit、Claude Code、Codexは残ります。

Windowsでは、使っている実行ファイルを消せないので、`lacia.exe`を別のフォルダーへコピーし、そのコピーで`uninstall`を実行します。

```powershell
Copy-Item "$env:USERPROFILE\.lacia\bin\lacia.exe" "$env:TEMP\lacia-uninstall.exe"
& "$env:TEMP\lacia-uninstall.exe" uninstall
```

- 記録も要らなければ、記録のフォルダーを消し、GitHubのリポジトリーを、リポジトリーのSettingsの「Delete this repository」で消します。
- `~/.zshrc`に`~/.local/bin`の行を足していたら、その行も消します。
- `gh`のログインも外すときは、`gh auth logout`を実行します。

## 困ったとき

まず、ターミナルで`lacia doctor`を実行します。この端末で直すことと、直すためのコマンドを表示します。サーバーが見つけたことは、ホームの画面のいちばん上にも「この端末で直すこと」として出ます。

<!-- ja-spacing: keep-next-line -->
### lacia が見つからない

`lacia`は`~/.local/bin`にあります。この場所がシェルの`PATH`に入っていないと、コマンドが見つかりません。zshでは、次の行を`~/.zshrc`に足して、ターミナルを開き直します。`lacia setup`も、この場所が`PATH`にないときは、終わりの表示で、使っているシェル（zsh、bash、fish）に合わせた1行を案内します。

```sh
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
```

Windowsでは、`lacia.exe`は`%USERPROFILE%\.lacia\bin`にあります。わたしのサーバーが起動すると、この場所をご自分の`PATH`に足すので、新しく開いたPowerShellから`lacia`で呼べます。

### サーバーが動いていない

ログ（`~/.lacia/logs/serve.log`）に、止まった理由が書かれています。直したら、`lacia setup`を実行します。ログインのときにサーバーを起動する登録がなければ、登録し直します。

### 依頼を受け付けられない

`lacia doctor`が「CodexもClaude Codeも、見つかりません」と表示したときは、どちらかを入れて、ターミナルで1度起動してログインを済ませてから、`lacia setup`と`lacia restart --when-idle`を実行します。

ログインのときに起動したサーバーは、シェルの設定を読みません。そのため、ターミナルでは動く`codex`や`claude`が、サーバーからは見つからないことがあります。`codex`か`claude`を実行できるターミナルで`lacia setup`を実行すると、そのターミナルの`PATH`をサーバーの登録に書き直します。

### この端末向けのリリースがない

導入のスクリプトが「この端末（…）向けのリリースはありません」と表示したときは、[クローンして入れる](#クローンして入れる)を使います。

### Windowsで実行が止められた

Windowsで「WindowsによってPCが保護されました」の画面や、アプリをブロックしたという知らせが出たときは、表示された文面を控えて、端末の管理者に確かめてください。レイシアのWindowsの実行ファイルには、まだ署名がないため、会社のアプリの制限、Smart App Control、Defenderに止められることがあります。PowerShellが「スクリプトの実行が無効」と表示したときは、1行のコマンド（`irm ... | iex`）をそのまま使ってください。ファイルに保存したスクリプトとは違い、実行ポリシーの制限を受けません。

## ライセンス

レイシア本体の利用、販売、共有の条件は、[ライセンス](../LICENSE)をご覧ください。
