package schedule

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/task"
)

func TestNightDefinitionUsesOnlyItsSystemOverride(t *testing.T) {
	const dir = "areas/system/routines/S0001/"
	const local = dir + "routine.local.md"
	const older = "---\nid: S0001\nenabled: false\ndaily: 08:00\n---\n記入例です。"
	root := records(t, workRecords, map[string]string{
		"areas/work/routines/S0001/routine.md": older,
		dir + "routine.md":                     older,
	})
	d := NightDefinition(root, task.JST, NightOptions{At: "03:30"})
	if !d.Enabled || d.Daily != "03:30" || d.Local != "" || len(Load(root)) != 0 {
		t.Fatalf("old example: %+v", d.Job)
	}
	if got, err := task.RoutineDir(root, task.NightRoutineID); err != nil || !strings.HasSuffix(got, filepath.FromSlash("areas/system/routines/S0001")) {
		t.Fatalf("history directory = %q, %v", got, err)
	}
	if notes := Notes(root); len(notes) != 3 || notes[2].Key() != "shadowed:S0001" {
		t.Fatalf("notes = %+v", notes)
	}

	root = records(t, workRecords, map[string]string{local: "---\nid: S0001\ndaily: 02:40\nenabled: false\n---\n\n## 夜の整理に足すこと\n\n{{EXCHANGES}}\n\n## 書き直しに足すこと\n\n文を残します。"})
	d = NightDefinition(root, task.JST, NightOptions{At: "03:30"})
	tidy, rewrite := d.NightAdditions()
	if d.Enabled || d.Daily != "02:40" || d.Local != local || tidy != "{{EXCHANGES}}" || rewrite != "文を残します。" {
		t.Fatalf("override: %+v, %q, %q", d.Job, tidy, rewrite)
	}
	if text := d.Text("test", time.Now()); !strings.Contains(text, "daily: 02:40") || !strings.Contains(text, local) {
		t.Fatalf("display = %q", text)
	}

	root = records(t, workRecords, map[string]string{local: "---\nid: S0001\ndaily: 02:40\nto: local\n---"})
	d = NightDefinition(root, task.JST, NightOptions{At: "03:30"})
	if d.Enabled || d.Err == "" || len(Load(root)) != 0 {
		t.Fatalf("unsafe override accepted: %+v", d.Job)
	}
}
