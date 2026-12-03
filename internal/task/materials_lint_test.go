package task

import "testing"

func TestMaterialListSpacing(t *testing.T) {
	const heading = "## いまの資料\n\n"
	const spaced = "- [資料A](artifacts/a.md)\n\n- [資料B](artifacts/b.md)\n"
	tests := []struct {
		name string
		body string
		want int
	}{
		{"one blank", heading + spaced, 1},
		{"dates and several blanks", heading + "- 2026-12-03 [資料A](artifacts/a.md)\n \t\n- 2026-12-01：[資料B](artifacts/b.md)\n\n\n- [資料C](artifacts/c.md)\n", 1},
		{"plus markers", heading + "+ [資料A](artifacts/a.md)\n\n+ [資料B](artifacts/b.md)\n", 1},
		{"compact", heading + "- [資料A](artifacts/a.md)\n- [資料B](artifacts/b.md)\n", 0},
		{"list boundaries", heading + "- [資料A](artifacts/a.md)\n- [資料B](artifacts/b.md)\n\n## いまの状況\n\n続けています。\n", 0},
		{"single entry", heading + "- [資料A](artifacts/a.md)\n\n", 0},
		{"unordered lists separated by a heading", heading + spaced + "\n### 過去の資料\n\n- [資料C](artifacts/c.md)\n", 0},
		{"lists with different markers", heading + spaced + "\n* [資料C](artifacts/c.md)\n", 0},
		{"ordered", heading + "1. [資料A](artifacts/a.md)\n\n2. [資料B](artifacts/b.md)\n", 0},
		{"description after link", heading + spaced + "- [資料C](artifacts/c.md)の補足\n", 0},
		{"description before link", heading + spaced + "- 資料の説明 [資料C](artifacts/c.md)\n", 0},
		{"multiple links", heading + spaced + "- [資料C](artifacts/c.md)と[資料D](artifacts/d.md)\n", 0},
		{"nested list", heading + spaced + "  - [補足](artifacts/c.md)\n", 0},
		{"continuation line", heading + spaced + "  説明が続きます。\n", 0},
		{"item paragraph", heading + spaced + "\n  説明が続きます。\n", 0},
		{"item code", heading + spaced + "\n  ```sh\n  echo 1\n  ```\n", 0},
		{"item quote", heading + spaced + "\n  > 備考\n", 0},
		{"section paragraph", heading + spaced + "\n説明を添えます。\n", 0},
		{"elsewhere", "## いまの状況\n\n" + spaced, 0},
		{"fenced heading", "## いまの状況\n\n~~~md\n" + heading + spaced + "~~~\n", 0},
		{"quoted heading", "> ## いまの資料\n>\n> - [資料A](artifacts/a.md)\n>\n> - [資料B](artifacts/b.md)\n", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			count := 0
			for _, warning := range Lint(test.body) {
				if warning.Message == materialSpacingAdvice {
					count++
				}
			}
			if count != test.want {
				t.Fatalf("spacing advisories = %d, want %d", count, test.want)
			}
		})
	}
}
