package task

import (
	"slices"
	"strings"
	"testing"
)

func TestLintSpacing(t *testing.T) {
	body := "## ひとことで\n\nCodex を使います。\n\n> 引用は Git を残します。\n\n**大事です。** 続きます。\n\n参照先は https://example.com です。\n\n## 次にすること\n\nWeb で `lacia task show` を使います。\n"
	want := []int{3, 13}
	var got []int
	for _, warning := range Lint(body) {
		if strings.Contains(warning.Message, "詰めて書いてください") {
			got = append(got, warning.Line)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("got spacing warning lines %v, want %v", got, want)
	}
}
