package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/imos/lacia-system/internal/login"
)

// command is one command of lacia. The table below is the one place a
// command is defined: run dispatches through it, and lacia help and the
// usage a command gives back come from it.
type command struct {
	name, group string
	run         func(args []string) error
	// uses are the lines of lacia help, one per form of the command. A
	// command without them is for lacia's own use and is not listed.
	uses []use
}

// use is a form of a command: its arguments, and what it does. A help of
// more than one line is shown below the arguments.
type use struct{ args, help string }

// The groups, in the order of lacia help.
const (
	groupTasks    = "タスクと記録"
	groupAsk      = "依頼と引き継ぎ"
	groupSelfCmds = "自分についての記録とDiscord"
	groupStart    = "起動と設定"
)

var commandGroups = []string{groupTasks, groupAsk, groupSelfCmds, groupStart}

// commandTable is a function, not a variable, because the commands it
// holds lead back to run, which reads the table.
func commandTable() []command {
	return []command{
		{name: "task", group: groupTasks, run: runTask, uses: []use{
			{"list [--status 状態,...] [--area 領域] [--all] [--json]", "タスクの一覧を表示します。"},
			{"show <ID> [--json]", "タスクの本文、成果物、子のタスクを表示します。"},
			{"matters <定期タスクID> [解決した用件の印...]", "現在の用件と、未確認の受付を、印と一緒に表示します。印を指定すると、その用件の解決を記録し、受付を確認済みにします。"},
			{"log <ID> [--tail N | --rounds | --round 番号]", "タスクの履歴を表示します。\n--roundsで回ごとの経緯を、--roundでその番号の回が終わったときの本文を表示します。"},
			{"new --area 領域 --title 題名 [--parent ID]", "タスクを作ります。"},
			{"set <ID> <状態> [--note 補足]", "タスクの状態を変えます。\nwaiting（外部待ち）にするには、先に、戻る条件（resume_on、review_at、after、after_run、lacia wait addのどれか）を登録します。\n外部の変化を繰り返し確かめながら待つときは、task recheckを使います。"},
			{"field <ID> <項目> [値]", "期限、親のタスク、プロジェクトなどを設定します。\nresume_onとreview_atには日時を指定します。afterにほかのタスクのIDを指定すると、そのすべてが完了か取りやめになるまで待ちます。\n条件がすべてそろうと、通常はこのタスクが「要対応」に出ます。on_readyにstartを指定しておくと、そのときわたしが着手します。\nstartのあとに、着手する会話の宛先も指定できます。\nprojectにはプロジェクトのディレクトリー名を指定します。"},
			{"recheck <ID> --every 間隔 --until 期限 [--next 最初の日時]", "タスクを外部待ちにして、外部の変化を繰り返し確かめます。間隔は1d（毎日）や3hのように書きます。\nサーバーが次の確認日時を決め、別の会話に外部の状況を読み取るよう頼みます。期限が来ると「要対応」に出ます。"},
			{"rechecked <ID> <same|changed|unknown> <文章>", "変化がなければsame、変化があればchanged、確かめられなければunknownを指定します。changedのときはタスクを「確認待ち」にします。"},
			{"claim <ID> [--note 補足]", "この会話がタスクを引き継ぎ、状態を「進行中」にします。"},
			{"keep <ID>", "この会話がタスクを受け持つことを記録します。状態が変わっても残り、ほかの会話は、進行中にすることも、本文と補足の保存もできなくなります。"},
			{"unkeep <ID>", "受け持ちを外します。外せるのは、受け持っている会話か、Webのタスクのページです。"},
			{"note <ID> <文章>", "タスクの履歴に書き足します。"},
			{"check <ID> <項目の先頭の文字>", "本文のチェックリストの項目に、印を付けます。項目の文は変わりません。"},
			{"write <ID> <task.md|notes.md> [ファイル]", "ファイルか標準入力から新しい文章を読み込み、タスクの本文か補足を書き換えます。\ntask.mdの冒頭の項目（状態など）はそのままです。読み取り専用のコピーからも使えます。"},
			{"attach <ID> <ファイル>... [--to artifacts]", "タスクに成果物を置きます。--toを省くと、Gitの管理外のfiles/に置きます。"},
			{"lint [--state DIR] [ID...]", "タスクの文章と状態を点検します。"},
			{"path <ID>", "タスクのディレクトリーを表示します。"},
		}},
		{name: "project", group: groupTasks, run: runProject, uses: []use{{`note <名前> "文章"`, "プロジェクトの履歴に書きます。名前にはディレクトリー名か <領域>/<名前> を指定します。"}}},
		{name: "todo", group: groupTasks, run: runTodo, uses: []use{{"[--root DIR]", "タスクの一覧からTODO.mdを作り直します。"}}},

		{name: "ask", group: groupAsk, run: runAsk, uses: []use{
			{"[--task ID] [--keep-status] [--wait [--timeout 長さ]] <文章>", "わたしの窓口に依頼を送ります。会話から、タスクを管理する窓口へ頼むときは--taskを付けます。--waitは返事を待って表示し、--timeoutの長さを過ぎると、依頼を残したまま待つのをやめます。"},
			{"--resume <依頼ID> [--wait]", "窓口が持ち主から直接受け付けたタスクの依頼は、状態が「結果不明」か「失敗」なら続きを頼めます。\n元の依頼に--keep-statusを付けた場合や、タスクが完了か取りやめになったあとは再開できません。"},
		}},
		{name: "consult", group: groupAsk, run: runConsult, uses: []use{
			{"--need 能力 [--task ID] <質問|->", "質問に要る能力（slackなど）を読めるログインのプロファイルを、定額、設定のautoで許した従量課金の順に選び、その会話に1回だけ問い合わせて、答えを表示します。\nログインしていないプロファイルと、問い合わせが失敗したプロファイルは、fallbackの順に替えます。--taskを付けると、使ったプロファイルを履歴に残します。"},
			{"--profile 名前 [--task ID] <質問|->", "プロファイルを名前で指定して問い合わせます。オーナーさんの指示があるときだけ使います。"},
		}},
		{name: "chat", group: groupAsk, run: runChat, uses: []use{{"[--before 日時] [--limit 件数]", "Webのチャットのやり取りを、古い順に読みます。"}}},
		{name: "tell", group: groupAsk, run: runTell, uses: []use{
			{"--task ID [--to 宛先] [--notice | --owner-action 操作] <文章>", "指定した会話に申し送りを届けます。同じ端末でも、別の端末でも受け取れます。\n相手が受け取ったかはlacia wait show <ID> で確かめられます。"},
			{"--request 依頼ID --to 宛先 [--profile 名前] <頼むこと>", "Webのチャットの発言から、登録した端末の会話に頼みます。結果は、その依頼の続きとして窓口に届きます。"},
			{"--request 依頼ID --after-child 会話ID --task タスクID --to 宛先 --profile 名前 <頼むこと>", "対応中のWebの発言から、調査のあとで端末へ引き継ぐ予定を登録します。"},
			{"--run-reserved --request 終了通知ID", "調査担当の終了通知から、予約した引き継ぎを届けます。"},
			{"--cancel-reserved --request 依頼ID --task タスクID --id 予約ID", "本人のWebの発言で、まだ始まっていない引き継ぎを取り消します。"},
		}},
		{name: "handoff", group: groupAsk, run: runHandoff, uses: []use{
			{"--title 題名 --from 依頼した人 [--task 相手のタスクID] <文章>", "チャットで受けた依頼を、タスクを管理する側に引き継ぎます。\n--taskに、相手から伝言が届いたタスクを指定すると、新しいタスクを作らずに、その履歴へ入れます。"},
			{"status <引き継ぎのID>", "引き継ぎ先のタスクの状態を確かめます。"},
		}},
		{name: "peer", group: groupAsk, run: runPeer, uses: []use{
			{"tell [--task ID] [--discord | --channel チャンネルID] [--file PDF] [--wait] <文章|->", "相手のプロファイル（設定のpeer）のレイシアへ伝言を送ります。\n--channelには、相手のレイシアが投稿すると決めたときの投稿先を指定します。--fileで、投稿に添えるPDFを渡します。"},
			{"status <伝言のID>", "伝言への返事を確かめます。"},
		}},
		{name: "wait", group: groupAsk, run: runWait, uses: []use{
			{"add --task ID --job <context>/<名前空間>/<Job名> --by <期限> [--next 宛先] <終わったらすること>", "クラスタのJobの終了待ちを登録します。この会話を閉じても、サーバーに登録が残ります。\n続きを届ける宛先があれば、処理が終わるとその会話へ申し送ります。詳しい使い方はlacia waitで読めます。"},
			{"list [--task ID] [--all]", "終了待ちと申し送りの一覧を表示します。"},
			{"show <ID>", "終了待ちか申し送りの中身と、いまの状態を表示します。"},
			{"ack <ID>", "続きや申し送りを受け取ったことを知らせます。"},
			{"cancel <ID>", "終了待ちか申し送りを取り消します。"},
		}},
		{name: "job", group: groupAsk, run: runJob, uses: []use{{"run --task ID --context <context> -f <YAML> --by <期限> <終わったらすること>", "クラスタにJobの実行を依頼し、その終了を待つよう登録します。"}}},
		{name: "run", group: groupAsk, run: runRoutine, uses: []use{{"report <定期タスクID> <実行ID> <JSONファイル|->", "定期タスクの実行の結果を保存します。定期タスクを受け持つ会話が使います。"}}},

		{name: "notice", group: groupSelfCmds, run: runNotice, uses: []use{{"[--task ID] <文章>", "思っていたことと違ったこと、相手について見えたこと、気づいた手間、心が動いたことを書き留めます。夜の書き直しの材料になります。"}}},
		{name: "self", group: groupSelfCmds, run: runSelf, uses: []use{
			{"[show]", "自分についての記録と、次の書き直しに使う書き留めを表示します。"},
			{"tidy YYYY-MM-DD", "指定した日の話題と覚えておく候補を表示します。"},
			{"improve", "仕組みで直せそうなことの候補を表示します。"},
			{"improve <候補のID> task <タスクのID>", "候補をタスクにしたことを残します。"},
			{`improve <候補のID> skip "理由"`, "候補を見送ったことを残します。"},
			{"sleep [--force]", "夜の書き直しをいま始めます。"},
			{"dates", "自分についての記録の項目のうち、日付のないものに日付を付けます。本文は変えません。"},
		}},
		{name: "discord", group: groupSelfCmds, run: runDiscord, uses: []use{
			{"attach --request ID --file <相対パス.pdf>", "サーバーのlocal/にあるPDFを、元のDiscordの依頼へ添付して返します。"},
			{"members", "Discordで発言を受け付ける方の一覧を表示します。"},
			{"pause <名前かID> <分>", "指定した時間、お子さんからの発言の受け付けを止めます。"},
			{"resume <名前かID>", "止めていた発言の受け付けを再開します。"},
		}},

		{name: "setup", group: groupStart, run: runSetup, uses: []use{{"[--repo URL] [--dir 場所] [--name 呼び名] [--github-org 組織] [--notifier] [--no-autostart]", "この端末を、レイシアを使える状態にそろえます。何度実行してもかまいません。\nはじめは、記録のリポジトリーのURL、記録を置く場所、呼び名を尋ね、空のリポジトリーに記録の初期の中身を置いてプッシュします。\n--repoを省くと、記録のリポジトリーを作る手助けをします。ghでログインしていれば非公開のリポジトリーを作り、なければGitHubの作成の画面を開きます。--github-orgか環境変数LACIA_GITHUB_ORGで組織を指定すると、<組織>/<ユーザー名>-lacia-recordsをすすめます。\n実行ファイルを ~/.lacia/binに置き、ログインのときにサーバーが起動するよう登録します（macOS）。--notifierで、この端末の通知で知らせを受け取れるようにします（macOSでは通知アプリを入れ、LinuxとWindowsではlacia agentを常駐として登録します）。\n予定の連携に使うOAuthクライアントは、--google-client-idと--google-client-secretか、環境変数LACIA_GOOGLE_CLIENT_IDとLACIA_GOOGLE_CLIENT_SECRETで渡します。"}}},
		{name: "pack", group: groupStart, run: runPack, uses: []use{
			{"add <組織/リポジトリー> --area 領域 [--branch 枝] [--dir ディレクトリー]", "組織のパックを記録の中に取り込み、確かめる配布元と領域を登録します。"},
			{"status", "組織のパックの配布元、領域、取り込み済みのコミットと更新設定を表示します。"},
			{"read <文書名>", "取り込んだ組織の知識や手順を読みます。"},
			{"update --check | --commit コミット", "組織のパックの候補と差分を表示するか、確認したコミットを取り込みます。"},
			{"mode review|auto-docs", "毎日確かめてからおうかがいするか、文書だけ自動で取り込むかを指定します。"},
			{"rollback", "直前のパックの状態に戻し、自動で取り込む設定を止めます。"},
		}},
		{name: "update", group: groupStart, run: runUpdate, uses: []use{
			{"", "導入のときと同じ手順をもう1度実行して、更新します。~/.lacia/srcにクローンがあればそこでビルドし、なければ導入のスクリプトを使います。"},
			{"--check [--since バージョン]", "更新せずに、新しいリリースがあるかと、セキュリティに関わる変更、更新が記録に及ぼす変化を表示します。--sinceを付けると、そのバージョンからあとに入れたリリースの説明と、記録の直しを表示します。"},
		}},
		{name: "tools", group: groupStart, run: runTools, uses: []use{
			{"", "gh、Claude Code、Codexが、どこに入っていて、どのバージョンかを表示します。"},
			{"install [--again] [gh|claude|codex...]", "入っていない道具を、それぞれの配布元から入れます。--againを付けると、入っていても入れ直します。"},
		}},
		{name: "backup", group: groupStart, run: runBackup, uses: []use{{"[--context C] [--namespace N] [--deployment D] [--dir 場所] [--keep 7] [--force]", "KubernetesのPodで動くサーバーの状態（ボリュームlacia-state）を、kubectlで、この端末の~/.lacia/backupsへ写します。\n依頼や会話が動いているときは取りません。古いものは、--keepの数だけ残して消します。"}}},
		{name: "restore", group: groupStart, run: runRestore, uses: []use{{"[--context C] [--namespace N] [--deployment D] [--file バックアップ] [--yes]", "lacia backupのバックアップを、Podのlacia-stateへ戻します。サーバーを止め、一時的なPodで展開してから起動します。\nいまの状態は/state/home.before-restore-<日時>に残します。--yesを付けないと、戻すものを表示するだけです。"}}},
		{name: "uninstall", group: groupStart, run: runUninstall, uses: []use{{"[--yes]", "サーバーの登録、通知アプリ、~/.local/bin/laciaのリンク、~/.laciaを消します。記録は残します。"}}},
		{name: "calendar", group: groupStart, run: runCalendar, uses: []use{{"list [--period today|tomorrow|week] [--json]", "サーバーが保存した予定と取得状況を読みます。日付は--from、--untilで指定できます。"}}},
		{name: "init", group: groupStart, run: runInit, uses: []use{{"[--user 名前] [--calendar メール]", "記録に、呼び名と、予定を読むアカウントを設定します。"}}},
		{name: "config", group: groupStart, run: runConfig, uses: []use{{"[serve の引数]", "lacia serveの設定ごとに、いまの値と、その値を決めた場所を表示します。夜の処理が動くかも分かります。読むだけです。"}, {"[serve の引数] <名前>", "その設定の値だけを表示します。"}}},
		{name: "version", group: groupStart, run: runVersion, uses: []use{{"", "バージョンと、もとになったコミットを表示します。"}}},
		{name: "rules", group: groupStart, run: runRules, uses: []use{{"[名前 | list]", "会話が従う決まりを表示します。名前を省くと、窓口の会話が読む決まり（core、writing、window、voice）を続けて表示します。coreは、サブエージェントも読む決まり（coreとwriting）を表示します。\n記録にrules/<名前>.mdがあれば、その文書を使います。"}}},
		{name: "words", group: groupStart, run: runWords, uses: []use{{"check <ファイル>...", "聞きなじみのない言葉とたとえの言葉がある箇所を、言い換えの候補と一緒に表示します。言葉の一覧はlacia rules wordsで読めます。"}}},
		{name: "docs", group: groupStart, run: runDesignDocs, uses: []use{{"[名前]", "実行ファイルに入っている設計文書を読みます。名前を省くと一覧を出します。"}}},
		{name: "codex", group: groupStart, run: func(args []string) error { return runLaunch("codex", "", args) }, uses: []use{
			{"[--here] [--login 名前] [--model モデル] [--effort エフォート] [--memory] [引数]", "Codexでわたしとの会話を始めます。決まりと、きょうの状況を渡します。\n記録の外で実行すると、記録の場所へ移って始めます。--hereを付けると、その場で始めます。\n--login <名前> かcodex-<名前> で、ログインのプロファイルを選べます。--yoloは承認とサンドボックスを外します。\nモデルとエフォートは、--modelと--effort、プロファイルの設定、課金の種類によるおすすめの順に決めて、毎回渡します。solのようなシリーズの名前は、そのプロファイルで使える最新のバージョンにします。親と子を分けるときは--model luna/sol、--effort low/mediumのように書きます。\n自動メモリーは、指定しなければ無効です。--memoryを付けると、この起動で有効になります。--memory=falseで無効を指定できます。\n残りの引数は、起動するコマンドに渡します。"},
			{"[--login 名前] <login|status|logout> [引数]", "プロファイルの設定の置き場所（CODEX_HOME）で、ログイン、ログインの状態の確認、ログアウトをします。lacia codex-<名前> loginのようにも書けます。"},
		}},
		{name: "claude", group: groupStart, run: func(args []string) error { return runLaunch("claude", "", args) }, uses: []use{
			{"[--here] [--login 名前] [--model モデル] [--effort エフォート] [--memory] [引数]", "Claude Codeでわたしとの会話を始めます。引数はcodexと同じです。プロファイルはclaude-<名前> でも選べます。"},
			{"[--login 名前] <login|status|logout> [引数]", "プロファイルの設定の置き場所（CLAUDE_CONFIG_DIR）で、ログイン、ログインの状態の確認、ログアウトをします。lacia claude-<名前> loginのようにも書けます。"},
		}},
		{name: "codex-login", group: groupStart, run: runCodexLogin, uses: []use{{"<名前> [--yolo] [引数]", "LACIA_LOGINSのファイルから指定したログインを選び、Codexを起動します。"}}},
		{name: "open", group: groupStart, run: runOpen, uses: []use{{"[タスクのID]", "ブラウザーで、Webのホームの画面を開きます。タスクのIDを付けると、そのタスクのページを開きます。"}}},
		{name: "root", group: groupStart, run: runRoot, uses: []use{{"", `記録の場所を表示します。cd "$(lacia root)" のように使えます。`}}},
		{name: "shell", group: groupStart, run: runShell, uses: []use{{"", "記録の場所で、シェルを開きます。シェルを抜けると、元の場所に戻ります。"}}},
		{name: "hook", group: groupStart, run: runHook, uses: []use{{"claude", "lacia claudeで起動したClaude Codeが、フックとして実行します。ほかの会話からの連絡が届いたら受け取りを記録し、/clearのあとも受け持ちと担当を同じ会話に残し、メインの会話がサブエージェントの終わりを待つ起動を断ります。"}}},
		{name: "notify-main", group: groupStart, run: runNotifyMain, uses: []use{{"\"要点\"", "Codexのサブエージェントが、作業を終えたときに実行します。メインの会話へ要点を入れ、メインが新しいターンを始めます。メインの会話やClaude Codeから実行したときは、何もしません。"}}},
		{name: "who", group: groupStart, run: runWho, uses: []use{{"", "この会話の名前と、最近コマンドを使った会話や進行中のタスクを受け持つ会話を表示します。"}}},
		{name: "restart", group: groupStart, run: runIdleRestart, uses: []use{{"--when-idle", "サーバーに再起動を予約します。処理が終わるとサーバーが終了し、監督プロセスが起動し直します。"}}},
		{name: "busy", group: groupStart, run: runBusy, uses: []use{{"[--within 5m]", "サーバーの再起動前に、処理中や順番待ちの依頼と、最近コマンドを使ったほかの会話を調べます。1件でもあれば終了コードは1です。"}}},
		{name: "schedules", group: groupStart, run: runSchedules, uses: []use{{"[--root DIR] [ID]", "予約ごとに、設定した時刻や間隔と、使う会話を表示します。停止中の予約や設定の誤りも分かります。IDを付けると、その定期タスクの、いまの定義と、本体と記録のどちらから来ているかを表示します。"}}},
		{name: "doctor", group: groupStart, run: runDoctor, uses: []use{
			{"[--root DIR] [--links] [--state DIR]", "記録の形とタスクの状態を点検し、誤りとお知らせを表示します。--linksを付けると相対リンクの行き先も確かめます。\nlacia setupで入れた端末の記録なら、端末の導入の状態も点検し、直すことを表示します。"},
			{"local [--root DIR] [--json]", "この端末にあるlocal/の使用量を読み取ります。"},
		}},
		{name: "agent", group: groupStart, run: runAgent, uses: []use{{"--config FILE --state DIR", "macOSの通知アプリが使います。設定で指定したサーバーに接続します。接続先を省くと、手元のサーバーを使います。"}}},
		{name: "serve", group: groupStart, run: runServe, uses: []use{{"[--config FILE [--profile 名前]] [--root DIR] [--state DIR] [--addr HOST:PORT]", "Webサーバーを起動します。アドレスを指定しなければ、127.0.0.1:10148で待ち受けます。--configを省くと、~/.lacia/config/lacia.confがあれば読みます。\nほかの設定はlacia serve -hで、いまの値はlacia configで見られます。"}}},
		{name: "agents", group: groupStart, run: runAgents, uses: []use{{"[--socket PATH]", "会話（Codex、Claude Code、夜の処理）を、lacia serveの代わりに起動します。lacia serveに環境変数LACIA_AGENTS_SOCKETで同じソケットを渡すと、サーバーは会話の起動をここへ頼みます。同じPodの別のコンテナーなどで、止められるまで動き続けます。"}}},
		{name: "shims", group: groupStart, run: runShims, uses: []use{{"<DIR>", "lacia-browseなど、実行ファイルに含まれるコマンドを書き出します。"}}},

		// Run by the server and by checks of a machine, not by people.
		{name: "codex-stop", run: runCodexStop},
		{name: "codex-probe", run: runCodexProbe},
		{name: "agents-exec", run: runAgentsExec},
	}
}

// findCommand returns the command of the name. `lacia codex-<login>` and
// `lacia claude-<login>` are short for `--login <login>`.
func findCommand(name string) (command, bool) {
	for _, c := range commandTable() {
		if c.name == name {
			return c, true
		}
	}
	for _, kind := range []string{"codex", "claude"} {
		if login, ok := strings.CutPrefix(name, kind+"-"); ok && login != "" {
			return command{name: name, run: func(args []string) error { return runLaunch(kind, login, args) }}, true
		}
	}
	return command{}, false
}

// runCodexLogin becomes Codex on success. On failure it says nothing of
// paths, logins or the prompt.
func runCodexLogin(args []string) error {
	if err := login.Run(args); err != nil {
		fmt.Fprintln(os.Stderr, "codex_login_failed")
		os.Exit(1)
	}
	return nil
}

// helpColumn is where the help of a short form starts.
const helpColumn = 58

const helpHeader = "使い方: lacia <コマンド> [引数]\n"

const helpFooter = `
タスクの状態はtodo、doing、waiting、review、closing、done、cancelledのどれかです。
記録のリポジトリーは--rootか環境変数LACIA_TASKSで指定します。どちらも省くと、いまのディレクトリーから順に親ディレクトリーをたどって探します。
見つからないときは、端末の設定（~/.lacia/config/lacia.conf）のrootを使います。
同じ記録を使うlacia serveが動いていれば、タスクへの変更はそのサーバーに送ります。接続先がなく、手元の記録に書き込めるときは、コマンドが直接ファイルを更新します。
別のサーバーに接続するには、LACIA_APIにURLを指定してください。askなど、依頼を届けるコマンドにはlacia serveへの接続が必要です。
`

func helpText() string {
	var b strings.Builder
	b.WriteString(helpHeader)
	table := commandTable()
	for _, group := range commandGroups {
		fmt.Fprintf(&b, "\n%s\n", group)
		for _, c := range table {
			if c.group == group {
				writeUses(&b, "", c)
			}
		}
	}
	b.WriteString(helpFooter)
	return b.String()
}

// usageError is what a command says when its arguments fit none of its
// forms.
func usageError(name string) error {
	c, _ := findCommand(name)
	var b strings.Builder
	b.WriteString("使い方:\n")
	writeUses(&b, "lacia ", c)
	return errors.New(strings.TrimRight(b.String(), "\n"))
}

func writeUses(b *strings.Builder, prefix string, c command) {
	for _, u := range c.uses {
		head := "  " + prefix + strings.TrimSpace(c.name+" "+u.args)
		if !strings.Contains(u.help, "\n") && textWidth(head) < helpColumn {
			fmt.Fprintf(b, "%s%s%s\n", head, strings.Repeat(" ", helpColumn-textWidth(head)), u.help)
			continue
		}
		b.WriteString(head + "\n")
		for _, line := range strings.Split(u.help, "\n") {
			b.WriteString("    " + line + "\n")
		}
	}
}

// textWidth counts the columns a terminal gives the text: two for the
// letters of Japanese, one for the rest.
func textWidth(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x1100 {
			n++
		}
	}
	return n
}

// subcommands are the words that may follow the command, as its forms
// list them.
func subcommands(name string) []string {
	c, _ := findCommand(name)
	var words []string
	for _, u := range c.uses {
		word, _, _ := strings.Cut(u.args, " ")
		if strings.HasPrefix(word, "[") && strings.HasSuffix(word, "]") {
			word = word[1 : len(word)-1]
		}
		if word != "" && word[0] >= 'a' && word[0] <= 'z' && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}
