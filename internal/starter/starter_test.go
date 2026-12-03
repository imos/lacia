package starter

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	records, err := disk.OpenRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	paris, _ := time.LoadLocation("Europe/Paris")
	if err := Write(records, `田中"さん`, "仕事用", "codex", time.Date(2026, 12, 1, 0, 30, 0, 0, paris)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".lacia", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		User, Timezone string
		Format         int
	}
	if err := json.Unmarshal(data, &config); err != nil || config.User != `田中"さん` || config.Format != 2 || config.Timezone != "Europe/Paris" {
		t.Errorf("config.json = %s (%v)", data, err)
	}
	profile, _ := os.ReadFile(filepath.Join(dir, "memory", "profile.md"))
	if !strings.Contains(string(profile), "\n- 呼び名：田中\"さん\n- 主な使い道：仕事用\n") {
		t.Errorf("profile lacks the name and the usage:\n%s", profile)
	}
	for _, name := range []string{".gitignore", "AGENTS.md", "CLAUDE.md", "areas/work/tasks/.gitkeep", "rules/local.md", "areas/personal/procedures/recommended-setup.md"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The records run the routines that come with lacia as they come, and
	// hold no copy of them. S1001 onward is the owner's
	// (docs/design/records.md).
	var got []string
	for _, job := range schedule.Load(dir) {
		if job.Err != "" {
			t.Errorf("%s: %s", job.Path, job.Err)
		}
		got = append(got, job.ID+" "+job.Daily+" "+strconv.Itoa(int(job.WeekdayMask))+" "+strconv.FormatBool(job.Enabled))
	}
	// The weekly review runs on Saturday mornings only.
	if want := []string{"S0002 10:00 0 true", "S0003 08:00 " + strconv.Itoa(1<<time.Saturday) + " true", "S0004 17:00 0 true"}; !slices.Equal(got, want) {
		t.Errorf("routines = %q, want %q", got, want)
	}
	for _, id := range []string{"S0002", "S0003", "S0004"} {
		if local, _ := os.ReadFile(filepath.Join(dir, "areas", "system", "routines", id, "routine.local.md")); string(local) != "---\nid: "+id+"\n---\n" {
			t.Errorf("%s = %s", id, local)
		}
	}
	// The first task waits for the owner, dated in their zone, and passes
	// lacia task lint; the owner's own tasks follow it.
	task.SetOwner(dir)
	defer task.SetOwner("")
	store, err := task.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	welcome, err := store.Get("T1000")
	if err != nil || welcome.Status != task.Review || welcome.Created != "2026-12-01" || welcome.Dir != "areas/personal/tasks/2026-12/T1000-welcome" || !strings.Contains(welcome.Title, `田中"さん`) {
		t.Errorf("T1000 = %+v, %v", welcome, err)
	}
	warnings := append(task.Check(welcome, store.Files(welcome)), task.Lint(welcome.Body)...)
	if warnings = append(warnings, task.LintNotesFile(filepath.Join(dir, welcome.Dir, "notes.md"))...); len(warnings) > 0 {
		t.Errorf("T1000 has warnings: %v", warnings)
	}
	// The last question of the first task leads to the procedure for the
	// recommended setup, by a link that reaches it from where it is written.
	notes, _ := os.ReadFile(filepath.Join(dir, welcome.Dir, "notes.md"))
	link := "../../../procedures/recommended-setup.md"
	if _, err := os.Stat(filepath.Join(dir, welcome.Dir, filepath.FromSlash(link))); err != nil || !strings.Contains(string(notes), "]("+link+")") {
		t.Errorf("T1000 does not lead to the recommended setup: %v", err)
	}
	if next, err := store.Create(task.NewTask{Area: "work", Title: "最初の用件"}); err != nil || next.ID != "T1001" {
		t.Errorf("the next task is %s, %v", next.ID, err)
	}
	// Nothing is left for the owner to fill in by an example: the first
	// task asks instead.
	fs.WalkDir(files, "files", func(path string, entry fs.DirEntry, err error) error {
		data, _ := fs.ReadFile(files, path)
		for _, word := range []string{"記入例", "書き始める", "架空", "設定するときにここに"} {
			if strings.Contains(string(data), word) {
				t.Errorf("%s says %q", path, word)
			}
		}
		return err
	})
	// The tools of the template stay out of the records.
	for _, name := range []string{"Makefile", "LICENSE", "tools", "LACIA_SOURCE"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was written", name)
		}
	}
}

// The first task tells to go on with it in the conversation of the agent
// lacia setup chose, and names both when none is known.
func TestWriteNamesAgent(t *testing.T) {
	for _, c := range []struct{ agent, want, not string }{
		{"claude", "ターミナルで`lacia claude`を実行して", "`lacia codex`"},
		{"codex", "ターミナルで`lacia codex`を実行して", "`lacia claude`"},
		{"", "ターミナルで`lacia codex`か`lacia claude`を実行して", "AGENT"},
	} {
		dir := t.TempDir()
		records, err := disk.OpenRecords(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := Write(records, "田中さん", "", c.agent, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		records.Close()
		body, _ := os.ReadFile(filepath.Join(dir, "areas", "personal", "tasks", "2026-12", "T1000-welcome", "task.md"))
		if !strings.Contains(string(body), c.want) || strings.Contains(string(body), c.not) {
			t.Errorf("%+v: T1000 says otherwise:\n%s", c, body)
		}
	}
}
