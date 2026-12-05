# コマンドの案内

## コマンド

`lacia help`で、すべてのコマンドと引数が出ます。コマンドは、`cmd/lacia/commands.go`の表で定義しています。この表にコマンドを足したら、下の表にも足します。足していないと、テストが知らせます。

| コマンド | すること |
| --- | --- |
| `lacia task list`、`show`、`log` | タスクを読みます |
| `lacia task check` | 本文のチェックリストの項目に印を付けます |
| `lacia task new`、`set`、`field`、`note`、`attach`、`claim` | タスクを作り、状態を変え、履歴や成果物を足します |
| `lacia task keep`、`unkeep` | この会話がタスクを受け持つことを記録し、終えるときに外します |
| `lacia task matters` | 定期タスクの現在の用件と、未確認の受付を読みます。印を指定すると、用件の解決を記録し、受付を確認済みにします |
| `lacia task lint` | タスクの文章を点検します |
| `lacia ask` | レイシアへ依頼を送ります |
| `lacia chat` | Webのチャットのやり取りを読みます |
| `lacia consult` | Slackや個人メールのように、ほかのログインでしか読めないものについて、読めるプロファイルの会話に1回だけ問い合わせます（[用件に応じた問い合わせ](design/logins.md#用件に応じた問い合わせ)） |
| `lacia rules` | 会話が従う決まりを出します |
| `lacia words check` | 聞きなじみのない言葉とたとえの言葉がある箇所を、言い換えの候補と一緒に表示します |
| `lacia setup` | この端末を、レイシアを使える状態にそろえます。はじめは、足りないソフト（WindowsのGit、`gh`、Claude Code、Codex）を尋ねてから入れ、記録を作り、実行ファイルを置き、ログインのときにサーバーが起動するよう登録します。何度実行してもかまいません |
| `lacia pack add`、`lacia pack status`、`lacia pack read` | 組織のパックと使う領域を登録し、取り込んだ内容と設定を確かめ、知識や手順を読みます（[組織のパック](design/organization-packs.md)） |
| `lacia pack update`、`lacia pack mode`、`lacia pack rollback` | 候補を確かめて取り込むか、文書の日次更新の設定を変更するか、直前に使った内容へ戻します |
| `lacia update`、`lacia uninstall` | `update`で、導入のときと同じ方法で入れ直して、更新します。`update --check`は、更新せずに、新しいリリースの有無、セキュリティに関わる変更、更新が記録に及ぼす変化を表示します（[更新のお知らせ](design/install.md#更新のお知らせ)）。`--since <バージョン>`を足すと、そのバージョンからあとに入れたリリースの説明と、記録の直しを読み直せます。`uninstall`で、`lacia setup`が置いたものを消します。記録は残します |
| `lacia backup`、`lacia restore` | KubernetesのPodで動くサーバーの状態（ボリューム`lacia-state`）を、`kubectl`でこの端末の`~/.lacia/backups/<context>-<名前空間>/`へ写し、戻します。`backup`は、依頼や会話が動いているときは取らず、`--keep`の数（省くと7）だけ残します。`restore`は、`--yes`を付けたときだけ、サーバーを止めて一時的なPodで展開し、起動し直します（[Kubernetesで動かす](kubernetes.md#vmの中のデータのバックアップ)） |
| `lacia tools` | gh、Claude Code、Codexが、どこに入っていて、どのバージョンかを表示します。`tools install`で、入っていないものを、それぞれの配布元から入れます。`--again`と名前を付けると、入っていても入れ直します（[道具を入れ直す](design/install.md#道具を入れ直す)） |
| `lacia init` | 記録のリポジトリーに、呼び名と、予定を読むアカウントを書きます |
| `lacia codex`、`lacia claude` | 決まりと、きょうの状況を渡して、会話を起動します。記録の外で実行すると、記録の場所へ移って始めます。`lacia claude-enterprise`のように、ログインのプロファイルの名前でも起動でき、モデルとエフォートを毎回渡します。`lacia claude-enterprise login`で、そのプロファイルにログインします（[ログインのプロファイル](design/logins.md#ログインのプロファイル)） |
| `lacia codex-login` | 1つのサーバーの中で、ログインを分けてCodexを起動します |
| `lacia open`、`lacia root`、`lacia shell` | `open`でブラウザーにWebの画面を開き、`root`で記録の場所を出し、`shell`で記録の場所のシェルを開きます。記録の外からも使えます |
| `lacia calendar list` | サーバーが保存した予定を読みます |
| `lacia docs` | 実行ファイルに入っている設計文書を読みます |
| `lacia serve` | サーバーを動かします |
| `lacia agents` | サーバーの代わりに、会話（Codex、Claude Code、夜の処理）を起動します。サーバーとは別のコンテナーで会話を動かすときに使います（[Kubernetesで動かす](kubernetes.md#会話を別のコンテナーで動かす)） |
| `lacia restart`、`lacia busy` | `restart --when-idle`で、処理が終わってからのサーバーの再起動を予約します。`busy`で、処理中の依頼や動いている会話がないかを調べます |
| `lacia config`、`lacia version` | `config`で、サーバーの設定ごとに、いまの値と、その値を決めた場所を読みます。`lacia config <名前>`は、その設定の値だけを出します。サーバーが起動した会話では、サーバーと同じ設定のファイルとプロファイルを読みます（環境変数`LACIA_CONFIG`と`LACIA_PROFILE`）。`version`で、バージョンともとになったコミットを読みます |
| `lacia schedules`、`lacia todo` | 予約の定義を確かめ、`TODO.md`を作り直します。`lacia schedules <定期タスクのID>`のようにIDを付けると、その定期タスクの、いまの定義と出どころを表示します（[付属の定期タスク](design/schedules.md#付属の定期タスク)） |
| `lacia project note` | プロジェクトの履歴に書きます |
| `lacia doctor` | 記録の形と、この端末の導入の状態を点検します。直さずに、誤りと、直すことを出します |
| `lacia notice`、`lacia self` | `notice`で思っていたことと違ったこと、相手について見えたこと、気づいた手間、心が動いたことを書き留め、`self`でいまの記録と、次の書き直しに使う書き留めを読みます。`self improve`で、仕組みで直せそうなことの候補を読み、行き先を残します |
| `lacia who` | この会話の名前と、いま動いている会話の一覧を表示します |
| `lacia hook claude` | `lacia claude`で起動したClaude Codeが、フックとして実行します。ほかの会話からの連絡の受け取りを記録し、`/clear`のあとも受け持ちと担当を同じ会話に残し、メインの会話がサブエージェントの終わりを待つ起動を断ります |
| `lacia notify-main` | Codexのサブエージェントが作業を終えたときに実行し、メインの会話へ要点を入れます。待っていたメインが新しいターンを始めます |
| `lacia agent` | サーバーから通知用の情報を読み、登録済みの端末に届く予約と申し送りも受け取ります。macOSの通知アプリも、このコマンドを起動します |
| `lacia peer`、`lacia handoff` | `peer`で相手のプロファイルに伝言を送り、`handoff`でタスクの側へ用件を引き継ぎます。`handoff --task`で、もとのタスクの履歴へ入れられます。`peer tell`の`--channel`と`--file`で、相手のレイシアが投稿するDiscordのチャンネルを指定し、PDFを添えられます |
| `lacia discord` | Discordで依頼を受け付ける人を確かめたり、受け付けをしばらく止めたり、返事にPDFを添えたりできます |
| `lacia wait`、`lacia job run`、`lacia tell` | `wait`で計算の終了を待ちます。`job run`はジョブの投入と待ちの登録をまとめて行い、`tell`は別の会話へ依頼を届けます。`tell --request`は、Webのチャットの発言から、登録した端末の会話に頼みます。`--after-child`で調査後の引き継ぎを予約し、`--run-reserved`で届け、`--cancel-reserved`で取り消せます |
| `lacia run report` | 定期タスクの実行の結果を保存します。定期タスクを受け持つ会話が使います |
| `lacia shims` | 実行ファイルに埋め込んであるコマンドを書き出します |
