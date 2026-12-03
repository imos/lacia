package schedule

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/builtin"
	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/update"
)

// records writes a repository with the files, named relative to it.
func records(t *testing.T, config string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files[".lacia/config.json"] = config
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const (
	workRecords = `{"format":2,"areas":["work"]}`
	s0002Local  = "areas/system/routines/S0002/routine.local.md"
	ownS0002    = "---\nid: S0002\ntitle: 自分の点検\ndaily: 11:00\n---\n\n自分の手順で点検します。\n"
)

func onlyJob(t *testing.T, root string) Job {
	t.Helper()
	jobs := Load(root)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	return jobs[0]
}

func TestBuiltinDefinitions(t *testing.T) {
	// A release build also comes with the check for updates.
	builtin.Release = "v0.1.0"
	t.Cleanup(func() { builtin.Release = "" })
	if ids := builtin.IDs(); !slices.Contains(ids, update.RoutineID) || !slices.Contains(ids, "S0005") || len(ids) != 4 {
		t.Fatalf("routines = %v", ids)
	}
	for _, id := range builtin.IDs() {
		if !task.SystemRoutineID(id) {
			t.Errorf("%s is outside S0001 to S0999", id)
		}
		for _, warning := range task.LintDocument("schedule", builtin.Text(id)) {
			t.Errorf("%s: %s", id, warning)
		}
		for _, keepsTasks := range []bool{true, false} {
			cfg := task.Config{Tasks: &keepsTasks}
			job := Job{ID: id}
			if err := parse(builtinDoc(id, cfg).String(), &job); err != nil {
				t.Errorf("%s: %v", id, err)
			}
			if handsOff := strings.Contains(job.Prompt, "`lacia handoff`"); id == "S0003" && handsOff == keepsTasks {
				t.Errorf("keepsTasks %v: hands its proposals over: %v", keepsTasks, handsOff)
			}
			if strings.Contains(job.Prompt, "<!--") || strings.Contains(job.Prompt, "{{") {
				t.Errorf("%s keeps a mark:\n%s", id, job.Prompt)
			}
		}
	}
}

func TestBuiltinOwnerNameLeavesLocalTextIntact(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	const addition = "「ご本人」「{{呼び名}}」をそのまま読む手順です。"
	for _, cfg := range []task.Config{{}, {User: "設定名さん"}, {User: "別の名前さん"}} {
		config := `{"format":2,"areas":["work"],"user":"` + cfg.User + `"}`
		for id, phrase := range map[string]string{
			"S0002": "その理由と、" + cfg.OwnerName() + "に決めていただきたいこと",
			"S0003": cfg.OwnerName() + "の手間を減らし",
		} {
			root := records(t, config, map[string]string{
				"areas/system/routines/" + id + "/routine.local.md": "---\nid: " + id + "\n---\n\n" + addition + "\n",
			})
			prompt := onlyJob(t, root).Prompt
			builtin, _, _ := strings.Cut(prompt, "## この記録で足すこと")
			if !strings.Contains(builtin, phrase) || strings.Contains(builtin, "ご本人") ||
				!strings.HasSuffix(prompt, addition) {
				t.Errorf("%s did not use %q in the bundled text alone", id, cfg.OwnerName())
			}
		}
	}
}

// What the records write in routine.local.md wins, field by field, and their
// text follows the text that comes with lacia.
func TestLocalLaysOnBuiltin(t *testing.T) {
	root := records(t, workRecords, map[string]string{s0002Local: "---\nid: S0002\nlegacy_name: S1016\nto: local-codex\nx_note: 控え\n---\n\n- 別の記録は、読み取りで止めます。\n"})
	job := onlyJob(t, root)
	if job.Err != "" || !job.Enabled || job.Daily != "10:00" || !job.Side || job.To != "local-codex" || job.LegacyName != "S1016" || job.Area != task.SystemArea || filepath.ToSlash(job.Path) != s0002Local {
		t.Errorf("job = %+v", job)
	}
	base := strings.TrimSpace(builtinDoc("S0002", task.Config{}).Body)
	if want := base + "\n\n## この記録で足すこと\n\n上の内容と食い違うときは、ここに書いたほうに従います。\n\n- 別の記録は、読み取りで止めます。"; job.Prompt != want {
		t.Errorf("prompt = %s", job.Prompt)
	}
	definition, _ := Define(root, "s1016", task.JST)
	text := definition.Text("abc", time.Date(2026, 11, 29, 12, 0, 0, 0, task.JST))
	for _, want := range []string{"本体（コミットabc）に、" + s0002Local + "を重ねています", "daily: 10:00            本体", "to: local-codex         記録", "次の実行　2026-11-30 10:00　　前の実行　ありません", "会話へ渡す本文（記録で足した分）\n\n## この記録で足すこと"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	// Nothing but the ID leaves the definition as it comes.
	root = records(t, workRecords, map[string]string{s0002Local: "---\nid: S0002\n---\n"})
	if job := onlyJob(t, root); job.Err != "" || job.Prompt != base || job.Daily != "10:00" || !job.Enabled {
		t.Errorf("job = %+v", job)
	}
}

// The timings are replaced as a whole.
func TestLocalTimings(t *testing.T) {
	const local = "areas/system/routines/S0003/routine.local.md"
	root := records(t, workRecords, map[string]string{local: "---\nid: S0003\ndaily: 09:00\n---\n"})
	if job := onlyJob(t, root); job.Err != "" || job.Daily != "09:00" || job.WeekdayMask != 0 {
		t.Errorf("job = %+v", job)
	}
	root = records(t, workRecords, map[string]string{local: "---\nid: S0003\nenabled: false\n---\n"})
	if job := onlyJob(t, root); job.Err != "" || job.Enabled || job.Daily != "08:00" || job.WeekdayMask != 1<<time.Saturday {
		t.Errorf("job = %+v", job)
	}
}

func TestLocalRefuses(t *testing.T) {
	for local, want := range map[string]string{
		"---\nid: S0002\noutput: none\n---\n":  "outputは、routine.local.mdでは変えられません",
		"---\nid: S0002\ntitle: 題名\n---\n":     "titleは、routine.local.mdでは変えられません",
		"---\nid: S0003\n---\n":                "ディレクトリー名",
		"---\nid: S0002\nweekdays: Mon\n---\n": "everyかdaily",
		"書式がありません。\n":                          "---",
	} {
		root := records(t, workRecords, map[string]string{s0002Local: local})
		if job := onlyJob(t, root); job.Enabled || !strings.Contains(job.Err, want) {
			t.Errorf("%q: err = %q", local, job.Err)
		}
	}
	// A number lacia does not have stops, as after going back a version.
	root := records(t, workRecords, map[string]string{"areas/system/routines/S0900/routine.local.md": "---\nid: S0900\n---\n"})
	if job := onlyJob(t, root); job.Enabled || !strings.Contains(job.Err, "本体にS0900の定義がない") {
		t.Errorf("job = %+v", job)
	}
	// So does a routine of the owner's in the system's area.
	root = records(t, workRecords, map[string]string{"areas/system/routines/S1001/routine.md": "---\nid: S1001\ndaily: 10:00\n---\n\n本文です。\n"})
	if job := onlyJob(t, root); job.Enabled || !strings.Contains(job.Err, "付属の定期タスク") {
		t.Errorf("job = %+v", job)
	}
}

// A definition of the records runs alone, in the system's area and in the
// places the earlier versions put it.
func TestOwnDefinitionRunsAlone(t *testing.T) {
	for _, dir := range []string{"areas/system/routines/S0002/", "areas/work/routines/S0002/"} {
		root := records(t, workRecords, map[string]string{dir + "routine.md": ownS0002, dir + "routine.local.md": "---\nid: S0002\ndaily: 12:00\n---\n\n足します。\n"})
		if job := onlyJob(t, root); job.Err != "" || job.Daily != "11:00" || job.Prompt != "自分の手順で点検します。" || job.Title != "自分の点検" || job.Side {
			t.Errorf("job = %+v", job)
		}
		if definition, _ := Define(root, "S0002", task.JST); definition.Layered() || !strings.Contains(definition.Text("", time.Now()), "使っていない本体の定義") {
			t.Errorf("definition = %+v", definition)
		}
	}
	// routine.local.md counts in the system's area alone.
	root := records(t, workRecords, map[string]string{"areas/work/routines/S0002/routine.local.md": "---\nid: S0002\n---\n"})
	if jobs := Load(root); len(jobs) != 0 {
		t.Errorf("jobs = %+v", jobs)
	}
}

// Records that do not have the routines run none of them, and can still read
// what they would be.
func TestNotInstalled(t *testing.T) {
	root := records(t, `{"format":2,"areas":["family"],"tasks":false}`, map[string]string{})
	if jobs := Load(root); len(jobs) != 0 {
		t.Errorf("jobs = %+v", jobs)
	}
	definition, ok := Define(root, "S0003", task.JST)
	if text := definition.Text("", time.Now()); !ok || definition.Enabled || !strings.Contains(text, "この記録には入れていないので、動きません") || !strings.Contains(text, "次の実行　ありません") {
		t.Errorf("text = %s", text)
	}
	if _, ok := Define(root, "S1001", task.JST); ok {
		t.Error("S1001 has a definition")
	}
}

// Of a number in the system's area and in another, the system's runs, and its
// records are the ones read.
func TestSystemAreaComesFirst(t *testing.T) {
	root := records(t, workRecords, map[string]string{
		s0002Local: "---\nid: S0002\nlegacy_name: S1016\n---\n",
		"areas/system/routines/S0002/runs/2026-11/reviews.jsonl": `{"type":"suppressed","routine_id":"S1016","at":"2026-11-27T10:00:00+09:00","run_id":"old"}` + "\n",
		"areas/work/routines/S0002/routine.md":                   ownS0002,
	})
	if job := onlyJob(t, root); job.Err != "" || job.Daily != "10:00" {
		t.Errorf("job = %+v", job)
	}
	if dir, err := task.RoutineDir(root, "S0002"); err != nil || dir != filepath.Join(root, "areas", "system", "routines", "S0002") {
		t.Errorf("dir = %s, %v", dir, err)
	}
	if snapshot, err := routine.NewStore(root).Snapshot("S0002"); err != nil || len(snapshot.History) != 1 {
		t.Errorf("history = %+v, %v", snapshot.History, err)
	}
}

func TestNotes(t *testing.T) {
	root := records(t, `{"format":2,"areas":["work","system"]}`, map[string]string{
		"areas/system/routines/S0002/routine.md":           ownS0002,
		"areas/work/routines/S0002/routine.md":             ownS0002,
		"areas/work/routines/S0003/routine.md":             "---\nid: S0003\ndaily: 08:00\n---\n\n振り返ります。\n",
		"areas/work/tasks/2026-11/T1001-sample/task.md":    "",
		"areas/system/tasks/2026-11/T1002-sample/notes.md": "",
	})
	var keys []string
	for _, note := range Notes(root) {
		keys = append(keys, note.Key())
	}
	if got := strings.Join(keys, " "); got != "area: own:S0002 own:S0003 shadowed:S0002" {
		t.Errorf("notes = %s", got)
	}
	root = records(t, workRecords, map[string]string{s0002Local: "---\nid: S0002\n---\n"})
	if notes := Notes(root); len(notes) != 1 || notes[0].Key() != "new:S0003" {
		t.Errorf("notes = %+v", notes)
	}
}

// The work lacia has belongs to a routine that comes with lacia. The records
// can move its time and send it to a device, not run it under a profile.
func TestBuiltinExecution(t *testing.T) {
	const local = "areas/system/routines/S0004/routine.local.md"
	job := onlyJob(t, records(t, workRecords, map[string]string{local: "---\nid: S0004\ndaily: 09:30\n---\n"}))
	if job.Err != "" || !job.Builtin || !job.Enabled || job.Daily != "09:30" || job.Output != "matters" {
		t.Errorf("job = %+v", job)
	}
	if job := onlyJob(t, records(t, workRecords, map[string]string{local: "---\nid: S0004\nto: local\n---\n"})); job.Err != "" || !job.Builtin || job.To != "local" {
		t.Errorf("sent to a device: %+v", job)
	}
	if job := onlyJob(t, records(t, workRecords, map[string]string{local: "---\nid: S0004\nprofile: reader\n---\n"})); !strings.Contains(job.Err, "execution: builtin") {
		t.Errorf("run under a profile: %+v", job)
	}
	own := Job{ID: "S1001"}
	if err := parse("---\nid: S1001\ndaily: 09:00\nconversation: side\nexecution: builtin\n---\n\n確かめます。\n", &own); err == nil || own.Builtin {
		t.Errorf("a routine of the records runs the server's work: %v", err)
	}
}
