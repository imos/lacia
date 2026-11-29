package task

import (
	"fmt"
	"strings"
	"testing"
)

func TestTitleAdviceNamesTheResult(t *testing.T) {
	for title, warns := range map[string]bool{
		"通知が遅れる原因を調べ、直し方を提案する": true,
		"導入の直後のヒアリングを設計する":     true,
		"移行の方針を決める":            true,
		"通知が遅れないようにする":         false,
		"3社の料金を調べて表にする":        false,
		"提案するための資料を集める":        false,
	} {
		if got := TitleAdvice(title) != ""; got != warns {
			t.Errorf("%s: advice=%v, want %v", title, got, warns)
		}
	}
	body := Body("通知を直します。", "わたしが直します。")
	open := Task{Title: "直し方を提案する", Status: Doing, Body: body}
	if !strings.Contains(fmt.Sprint(Check(open, nil)), "めざす結果") {
		t.Error("an open task with a stage for a title has no advice")
	}
	for _, quiet := range []Task{{Title: "直し方を提案する", Status: Done, Body: body}, {Title: "直し方を提案する", Status: Doing, Body: body, Routine: true}} {
		if strings.Contains(fmt.Sprint(Check(quiet, nil)), "めざす結果") {
			t.Errorf("advice on a closed task or a routine: %+v", quiet)
		}
	}
}

func TestSplitAdviceAsksForTheChildTask(t *testing.T) {
	for line, warns := range map[string]bool{
		"お許しをいただいたら、別のタスクを作ります。":        true,
		"実装は、別のタスクで進めます。":               true,
		"実装のタスクを1件作り、取りかかる順に入れます。":      true,
		"配布用への取り込みは、別のタスク（T1002）で進めます。": false,
		"実装のタスクを作りました（X58）。":            false,
		"このタスクの続きは、同じタスクで進めます。":         false,
		"`別のタスクを作` という言い方を、点検で見つけます。":   false,
		"ほかのタスクとは、別のタスクとして扱います。":        false,
	} {
		body := Body("確かめます。", "わたしが進めます。") + "\n## いまの状況\n\n" + line + "\n"
		if got := strings.Contains(fmt.Sprint(Lint(body)), SplitAdvice); got != warns {
			t.Errorf("task.md %q: advice=%v, want %v", line, got, warns)
		}
		notes := "# T1001 の補足\n\n## ここまでできたら完了\n\n" + line + "\n\n## してよいことと、お尋ねすること\n"
		if got := strings.Contains(fmt.Sprint(LintDocument("notes", notes)), SplitAdvice); got != warns {
			t.Errorf("notes.md %q: advice=%v, want %v", line, got, warns)
		}
	}
	fenced := Body("確かめます。", "わたしが進めます。") + "\n## いまの状況\n\n```\n別のタスクを作ります。\n```\n"
	if strings.Contains(fmt.Sprint(Lint(fenced)), SplitAdvice) {
		t.Error("advice on a fenced example")
	}
}
