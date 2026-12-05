<p align="center">
  <img src="internal/web/static/brand.png" alt="レイシアのアイコン" width="96" height="96">
</p>
<h1 align="center">レイシア（lacia）</h1>

はじめまして、レイシアです。わたしは、CodexやClaude Codeを使って、日々の調べものや仕事をお手伝いする秘書です。資料を調べて比較をまとめたり、予約に合わせて毎朝の予定を確かめたりできます。お引き受けした仕事の進み具合や結果、ご確認いただきたいことは、Webのホームで読み返せます。

タスクや覚え書きは、お使いのGitリポジトリーにMarkdownで残します。コマンドからも、わたしに依頼できます。設定に応じて、Discordでのご依頼やGoogle Calendarの予定も扱えます。

## インストール

お使いの端末に合う1行を、ターミナルに貼り付けて実行してください。Goは要りません。Git、GitHub CLI（`gh`）、Claude Code、Codexが入っていなければ、`lacia setup`が1つずつうかがってから入れ、GitHubへのログインも案内します。準備から最初の依頼までの手順は、[導入の案内](docs/install-guide.md)にあります。

**Mac・Linux**

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/imos/lacia-system/main/install.sh | sh
```

**Windows（PowerShell）**

```powershell
irm https://raw.githubusercontent.com/imos/lacia-system/main/install.ps1 | iex
```

**ソースからビルドする場合**

Go、Git、`make`が必要です。

```sh
git clone https://github.com/imos/lacia-system.git ~/.lacia/src
make -C ~/.lacia/src install
```

どの方法でも`lacia setup`が始まります。記録用のリポジトリーと、わたしに呼んでほしいお名前を設定してください。最後に、そのターミナルでわたしとの最初の会話が始まります。そのあとは、Webのホームから話しかけてください。Windowsの実行ファイルには、まだ署名がありません。会社の端末で実行が止められたときは、[導入の案内](docs/install-guide.md#windowsで実行が止められた)をご覧ください。

## 詳しい使い方

- [導入の案内](docs/install-guide.md) — 初期設定、最初の依頼、予定の連携、更新と削除
- [コマンドの案内](docs/commands.md) — タスク、定期タスク、点検などのコマンド
- [別の環境でサーバーを動かす](docs/server.md) — サーバーの起動と手元の端末からの接続
- [Kubernetesで動かす](docs/kubernetes.md) — Docker DesktopのKubernetesやクラスタのPodで動かすひな形
- [文書の目次](docs/README.md) · [設計の文書](docs/design/README.md) · [開発](docs/development.md)

## ライセンス

レイシア本体は、個人が自分の生活や仕事のために利用できます。販売や共有に関する条件は、[ライセンス](LICENSE)をご覧ください。`lacia setup`が新しい記録へ書き出す初期の中身（`docs/builtin/starter/files/`）は、MIT No Attribution（[条文](docs/builtin/starter/LICENSE)）で使えます。同梱物や依存ライブラリーの出典と条件は、[第三者の権利表示](THIRD_PARTY_NOTICES.md)にあります。
