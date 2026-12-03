# 組み込みの文面と初期ファイル

レイシアの実行ファイルに入る文面は、ここで読み、編集できます。新しい記録を作るときに`lacia setup`が書き出すのは、`starter/files/`の中身だけです。

| 用途 | ファイル |
| --- | --- |
| `lacia setup`が新しい記録に書き出すファイル | [初期ファイルの一覧](starter/files/)、[初期ファイルのライセンス](starter/LICENSE) |
| `lacia rules`で読む共通の決まり | [決まりの一覧](defaults/rules/) |
| `lacia schedules S0002`または`lacia schedules S0003`で読む付属の定期タスク | [定期タスクの一覧](defaults/routines/) |
| `lacia schedules S0001`で確認できる夜の文面 | [夜の整理](defaults/night/tidy.md)、[長い項目のまとめ直し](defaults/night/shorten.md)、[項目を1つにするか、省く](defaults/night/fewer.md)、[「わたしのこと」の書き直し](defaults/night/rewrite.md)。日数のなかった項目を1度だけ数え直す[項目の日数の数え直し](defaults/night/recount.md)は、S0001には出ません |
| 本体が会話に渡す文面 | [呼び方と宛先の決まり](internal/chat/behavior.md)、[Codexの起動時の指示](internal/codex/instructions.md) |

共通の決まりと付属の定期タスクは、記録ごとに差し替えたり、追記したりできます。記録の中で編集する場所は、[記録ごとの決まりと定期タスク](../design/records.md#記録ごとの決まりと定期タスク)にあります。
