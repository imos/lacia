package jaspacing

import (
	"bytes"
	"reflect"
	"testing"
)

func TestNormalizeMarkdown(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "prose beside Latin names, digits and punctuation",
			in:   "手元で起動する Codex や Claude Code にも、毎日 04:00 に 1 MiB まで。11月18日 08:15 と約 50% の表示。\n",
			want: "手元で起動するCodexやClaude Codeにも、毎日04:00に1 MiBまで。11月18日08:15と約50%の表示。\n",
		},
		{
			name: "links and inline code",
			in:   "手順は `go test ./...` で、詳しくは [使い方](https://example.com/abc) を見ます。 [案内][key] です。\n\n[key]: /path \"title\"\n",
			want: "手順は`go test ./...`で、詳しくは[使い方](https://example.com/abc)を見ます。[案内][key]です。\n\n[key]: /path \"title\"\n",
		},
		{
			name: "headings, lists and table syntax",
			in:   "# GitHub の案内\n\n- [ ] GitHub を試す\n  1. Codex を試す\n\n| 名称 | 説明 |\n| --- | --- |\n| Codex | Git を使います |\n",
			want: "# GitHubの案内\n\n- [ ] GitHubを試す\n  1. Codexを試す\n\n| 名称 | 説明 |\n| --- | --- |\n| Codex | Gitを使います |\n",
		},
		{
			name: "front matter, code and citation",
			in:   "---\r\nstate: 日本語 と英語\r\ntitle: 日本語 と Codex\r\n---\r\n\r\n> 引用は Codex を保つ。\r\n\r\n~~~sh\r\n# コマンド の例 Codex を使う\r\n~~~\r\n\r\n    日本語 と Codex を使う\r\n\r\n「表示は Codex を使う」と書き、詳しくは Git を見る。\r\n",
			want: "---\r\nstate: 日本語 と英語\r\ntitle: 日本語 と Codex\r\n---\r\n\r\n> 引用は Codex を保つ。\r\n\r\n~~~sh\r\n# コマンド の例 Codex を使う\r\n~~~\r\n\r\n    日本語 と Codex を使う\r\n\r\n「表示は Codex を使う」と書き、詳しくはGitを見る。\r\n",
		},
		{
			name: "delimiters and URLs",
			in:   "まず **大事** です。詳しくは **末尾。** 続けます。次は *終わり。* 続きです。\n名前 = 値。参照先は https://example.com を使います。参照先は <https://example.com> を使います。\n",
			want: "まず**大事**です。詳しくは**末尾。** 続けます。次は*終わり。* 続きです。\n名前 = 値。参照先は https://example.com を使います。参照先は<https://example.com>を使います。\n",
		},
		{
			name: "bare email boundaries",
			in:   "連絡は example@example.com です。ブラウザーは Chrome を使います。\n",
			want: "連絡は example@example.com です。ブラウザーはChromeを使います。\n",
		},
		{
			name: "preserved anchor",
			in:   "<!-- ja-spacing: keep-next-line -->\n## GitHub へつなぐ\n\nGitHub へつなぎます。\n",
			want: "<!-- ja-spacing: keep-next-line -->\n## GitHub へつなぐ\n\nGitHubへつなぎます。\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := NormalizeMarkdown([]byte(test.in))
			if err != nil || string(got) != test.want {
				t.Fatalf("got %q, %v\nwant %q", got, err, test.want)
			}
			again, err := NormalizeMarkdown(got)
			if err != nil || !bytes.Equal(again, got) {
				t.Fatalf("second pass got %q, %v", again, err)
			}
		})
	}
}

func TestMarkdownEditsReportSourceLines(t *testing.T) {
	source := []byte("---\ntitle: Git の設定\n---\n\nGit で保存します。\n\nコードは `git status` を使います。\n")
	edits, err := MarkdownEdits(source)
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, edit := range edits {
		lines = append(lines, edit.Line)
		if string(source[edit.Start:edit.End]) != " " {
			t.Errorf("expected an ASCII space at %v", edit)
		}
	}
	if !reflect.DeepEqual(lines, []int{5, 7, 7}) {
		t.Errorf("got lines %v", lines)
	}
}
