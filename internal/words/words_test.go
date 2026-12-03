package words

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func found(t *testing.T, terms []Term, text string) []string {
	t.Helper()
	var out []string
	for _, hit := range Find(terms, text) {
		out = append(out, hit.Term.Word)
	}
	return out
}

func TestEmbeddedList(t *testing.T) {
	terms, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if n, m := len(Of(terms, true)), len(Of(terms, false)); n != 11 || m != 47 {
		t.Fatalf("got %d words to replace and %d to consider", n, m)
	}
	for _, term := range terms {
		if term.First == "" && term.Second == "" {
			t.Errorf("%s has no advice", term.Word)
		}
	}
	for text, want := range map[string]string{
		"既定は5分です。":      "「既定」",
		"新しい版にします。":     "「版」（単独で使うとき）",
		"版：abc":         "「版」（単独で使うとき）",
		"同じ版":           "「版」（単独で使うとき）",
		"別の場所へ配備します。":   "「配備」",
		"保存して読み戻しました。":  "「読み戻す」",
		"変更を退避します。":     "「退避」",
		"待ち行列に入れます。":    "「待ち行列」",
		"資格情報を渡します。":    "「資格情報」",
		"符号化したもの":       "「符号化」",
		"テストが走ります。":     "走る",
		"設定が効きません。":     "効く",
		"小さな穴をふさぎます。":   "穴",
		"1つの生成器から引きます。": "〜から引く",
		"ご依頼を、こう読みました。": "〜と読む",
		"範囲のことだと読みました。": "〜と読む",
		"どう読んだのか":       "〜と読む",
		"別の意味だと、読みます。":  "〜と読む",
		"ご依頼の読み方":       "読み方",
		"全部のように読めます。":   "〜のように読める",
		"数字を読み違えました。":   "読み違い",
		"丸ごと読みます。実行すると読めます。相手と読み合わせます。": "",
		"別の処理に落ちました。":                  "〜に落ちる",
		"2つを突き合わせます。":                  "突き合わせる",
		"改良版、お試し版、旧版、第2版、版権":           "",
		"`codex`版と「お試し」版":              "",
		"無効かどうか、有効けれども、効果":             "",
		"きのうから引き続き、根拠と一緒に落ち着いて伝えます。":   "",
		"`既定`と「既定」と[既定の話](既定.md)":      "「既定」",
		"『退避』と https://example.com/配備": "",
		"> 引用の既定":                      "",
		"```\n既定\n```\n":               "",

		"品質という観点から考えました。": "「〜という観点から」",
		"正しいと言えるでしょう。":    "「〜と言えるでしょう」",
		"正しいと言えます。":       "「〜と言えるでしょう」",
		"設計が鍵となります。":      "「〜が鍵となり」",
		"前の議論を踏まえました。":    "〜を踏まえ",
		"権限の範囲が重要です。":     "重要",
		"図を適切に調整します。":     "適切に",
		"効果的な案です。":        "効果的",
		"もちろん進めます。":       "もちろん",

		"資料を点検しました。":              "点検",
		"資料を読み、リンク先が開くことを確かめました。": "",
		"使用量を確認します。":              "",
		"「消防設備点検」と『法定点検』と`点検モード`": "",
		"> 点検の記録\n```\n点検\n```\n": "",
	} {
		got := strings.Join(found(t, terms, text), " ")
		if got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestFindShowsWhere(t *testing.T) {
	terms, _ := Load("")
	text := "# 題名\n\n" + strings.Repeat("あ", 40) + "既定" + strings.Repeat("い", 40) + "\n版\n"
	hits := Find(terms, text)
	if len(hits) != 2 {
		t.Fatalf("hits = %v", hits)
	}
	want := "3行目 「既定」（置き換えます。文で言うとき：省くと、指定しなければ。名詞が要るとき：デフォルト）\n  …" +
		strings.Repeat("あ", 30) + "既定" + strings.Repeat("い", 30) + "…"
	if hits[0].String() != want {
		t.Errorf("got  %q\nwant %q", hits[0], want)
	}
	if hits[1].Line != 4 || hits[1].Context != "版" {
		t.Errorf("a word alone on its line: %+v", hits[1])
	}
}

func TestRepositoryAddsWords(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "rules"), 0o755)
	local := filepath.Join(root, "rules", "words.local.md")
	write := func(row string) {
		os.WriteFile(local, []byte(replaceHeading+"\n\n| 言葉 | 探す形 | 文で言うとき | 名詞が要るとき |\n| --- | --- | --- | --- |\n"+row+"\n"), 0o644)
	}
	write("| 「稟議」 | `稟議` | 相談する | |")
	terms, err := Load(root)
	if err != nil || strings.Join(found(t, terms, "稟議と既定"), " ") != "「既定」 「稟議」" {
		t.Errorf("%v, %v", found(t, terms, "稟議と既定"), err)
	}
	text, err := Fill(root, replaceMark)
	if err != nil || !strings.HasSuffix(text, "| 「稟議」 | 相談する | |") {
		t.Errorf("%q, %v", text, err)
	}
	for _, row := range []string{"| 「稟議」 | `[` | 相談する | |", "| 「稟議」 | `稟議` | 相談する |"} {
		write(row)
		if _, err := Load(root); err == nil {
			t.Errorf("%s was read", row)
		}
	}
}
