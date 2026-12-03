package schedule

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/builtin"
	"github.com/imos/lacia-system/internal/rules"
	"github.com/imos/lacia-system/internal/task"
)

// timings replace one another as a whole: a time of the records must not mix
// with a day of the week of the definition that comes with lacia.
var timings = []string{"every", "daily", "weekdays"}

// overridable are the fields routine.local.md may set besides the timings. The
// shape of the result is not among them: it belongs to the text that tells how
// to report.
var overridable = []string{"enabled", "conversation", "to", "profile", "reply", "matters_task", "legacy_name"}

// placedRoutine is a routine as the records hold it.
type placedRoutine struct {
	id, area string
	path     string // of the definition, relative to the root
}

func (p placedRoutine) own() bool { return filepath.Base(p.path) == task.RoutineFile }

// placed lists the routines of the records by path. Of a routine that comes
// with lacia, the one in the system's area runs; shadowed are those elsewhere
// that it keeps from running.
func placed(root string, cfg task.Config) (used, shadowed []placedRoutine) {
	var all []placedRoutine
	system := map[string]bool{}
	for _, area := range cfg.RoutineAreas() {
		dirs, _ := filepath.Glob(filepath.Join(root, task.RoutineBase(area), "*"))
		for _, dir := range dirs {
			id := filepath.Base(dir)
			file, err := task.RoutineDefinition(root, area, id)
			if err != nil {
				file = path.Join(task.RoutineBase(area), id, task.RoutineFile)
			}
			if file == "" {
				continue
			}
			all = append(all, placedRoutine{id, area, file})
			system[id] = system[id] || area == task.SystemArea && task.SystemRoutineID(id)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].path < all[j].path })
	for _, p := range all {
		if system[p.id] && p.area != task.SystemArea {
			shadowed = append(shadowed, p)
		} else {
			used = append(used, p)
		}
	}
	return used, shadowed
}

// layers are the documents a routine is made of: the one that comes with
// lacia and the one of the records, either of which may be missing.
type layers struct {
	base, own task.Doc
	hasBase   bool
}

func (p placedRoutine) read(root string, cfg task.Config) (layers, error) {
	var l layers
	data, err := os.ReadFile(filepath.Join(root, p.path))
	if err != nil {
		return l, err
	}
	if l.own, err = task.ParseDoc(string(data)); err != nil {
		return l, err
	}
	if p.own() {
		return l, nil
	}
	if builtin.Text(p.id) == "" {
		return l, fmt.Errorf("本体に%sの定義がないので、%sだけでは動かせません。番号を確かめてください。本体を前のバージョンに戻したときにも起きます", p.id, task.RoutineLocalFile)
	}
	l.base, l.hasBase = builtinDoc(p.id, cfg), true
	for _, field := range l.own.Fields {
		if field.Key != "id" && !l.overrides(field.Key) && !strings.HasPrefix(field.Key, "x_") {
			return l, fmt.Errorf("%sの%sは、%sでは変えられません。変えるときは、同じ場所に%sを置いて、定義を丸ごと書きます", p.id, field.Key, task.RoutineLocalFile, task.RoutineFile)
		}
	}
	if l.own.Get("id") != p.id {
		return l, fmt.Errorf("idはディレクトリー名%sとそろえてください", p.id)
	}
	return l, nil
}

// builtinDoc is the definition that comes with lacia, fitted to the records as
// the rules are.
func builtinDoc(id string, cfg task.Config) task.Doc {
	text := rules.Fit(builtin.Text(id), cfg.KeepsTasks())
	doc, _ := task.ParseDoc(strings.ReplaceAll(text, rules.OwnerMark, cfg.OwnerName()))
	return doc
}

func (l layers) overrides(key string) bool {
	return slices.Contains(timings, key) || slices.Contains(overridable, key)
}

// Field is one line of the settings of a routine and where it comes from.
type Field struct {
	Key, Value string
	Builtin    bool
	From       string
}

// fields are the settings in effect.
func (l layers) fields() []Field {
	var out []Field
	retimed := slices.ContainsFunc(timings, l.own.Has)
	for _, field := range l.base.Fields {
		if l.own.Has(field.Key) || retimed && slices.Contains(timings, field.Key) {
			continue
		}
		out = append(out, Field{Key: field.Key, Value: field.Value, Builtin: true})
	}
	for _, field := range l.own.Fields {
		if l.hasBase && !l.overrides(field.Key) {
			continue
		}
		out = append(out, Field{Key: field.Key, Value: field.Value})
	}
	return out
}

// addedText is what the records add to the text that comes with lacia.
func (l layers) addedText() string {
	body := strings.TrimSpace(l.own.Body)
	if !l.hasBase || body == "" {
		return ""
	}
	return "## この記録で足すこと\n\n上の内容と食い違うときは、ここに書いたほうに従います。\n\n" + body
}

func (l layers) merged() task.Doc {
	if !l.hasBase {
		return l.own
	}
	doc := task.Doc{Body: strings.TrimSpace(l.base.Body) + "\n\n" + l.addedText()}
	doc.Set("id", l.base.Get("id"))
	for _, field := range l.fields() {
		doc.Set(field.Key, field.Value)
	}
	return doc
}

// Definition is a routine as it runs, with where each part comes from.
type Definition struct {
	Job
	Fields []Field
	// Base is the text that comes with lacia, and Added what the records add
	// to it. A routine of the records alone has only Prompt.
	Base, Added string
	Note        string
	// Local is the file of the records, empty when they do not have the
	// routine.
	Local          string
	unused         string // the definition that comes with lacia, when the records run their own
	root           string
	tidyTemplate   *string
	nightLocalText string
}

// Define reads the definition of a routine by its ID or former name. A routine
// that comes with lacia has one without being in the records.
func Define(root, name string, loc *time.Location) (Definition, bool) {
	cfg, err := task.LoadConfig(root)
	if err != nil {
		return Definition{}, false
	}
	for _, job := range loadIn(root, cfg, loc) {
		if job.ID == "" || !strings.EqualFold(job.Name, name) && (job.LegacyName == "" || !strings.EqualFold(job.LegacyName, name)) {
			continue
		}
		d := Definition{Job: job, Local: filepath.ToSlash(job.Path), root: root}
		l, _ := placedRoutine{job.ID, job.Area, job.Path}.read(root, cfg)
		d.Fields, d.Added = l.fields(), l.addedText()
		if l.hasBase {
			d.Base = strings.TrimSpace(l.base.Body)
		} else if builtin.Text(job.ID) != "" {
			d.unused = builtinDoc(job.ID, cfg).String()
		}
		return d, true
	}
	if name = strings.ToUpper(name); builtin.Text(name) == "" {
		return Definition{}, false
	}
	l := layers{base: builtinDoc(name, cfg), hasBase: true}
	job := Job{Name: name, ID: name, Area: task.SystemArea, location: loc}
	job.Err = errorText(parse(l.merged().String(), &job))
	job.Enabled = false
	return Definition{Job: job, Fields: l.fields(), Base: strings.TrimSpace(l.base.Body), root: root}, true
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Source tells where the definition comes from. version is the commit of the
// binary that carries the routines.
func (d Definition) Source(version string) string {
	if version != "" {
		version = "（コミット" + version + "）"
	}
	home := filepath.ToSlash(filepath.Join(task.RoutineBase(task.SystemArea), d.ID, task.RoutineLocalFile))
	switch {
	case d.ID == task.NightRoutineID && d.Local == "":
		return "本体" + version + "にある夜の処理です"
	case d.Local == "":
		return fmt.Sprintf("本体%sにあります。この記録には入れていないので、動きません。入れるときは、%sの冒頭に「id: %s」を書いて置きます", version, home, d.ID)
	case d.Base != "":
		return fmt.Sprintf("本体%sに、%sを重ねています", version, d.Local)
	case d.unused != "":
		return fmt.Sprintf("%sだけで動いています。本体%sの定義は使っていません", d.Local, version)
	}
	return d.Local + "にあります"
}

// Source is where the effective value came from.
func (f Field) Source() string {
	if f.From != "" {
		return f.From
	}
	if f.Builtin {
		return "本体"
	}
	return "記録"
}

// Settings are the fields a reader asks about.
func (d Definition) Settings() []Field {
	return slices.DeleteFunc(slices.Clone(d.Fields), func(f Field) bool { return f.Key == "id" || f.Key == "title" })
}

// Layered reports whether the records lay their own parts on a definition that
// comes with lacia.
func (d Definition) Layered() bool { return d.Base != "" }

// Text is what lacia schedules shows of one routine.
func (d Definition) Text(version string, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s　%s\n定義　　%s\n", d.Name, d.Title, d.Source(version))
	if d.Err != "" {
		fmt.Fprintf(&b, "問題　　%s\n", d.Err)
	}
	for _, f := range d.Settings() {
		fmt.Fprintf(&b, "  %-24s%s\n", f.Key+": "+f.Value, f.Source())
	}
	if d.Note != "" {
		fmt.Fprintln(&b, d.Note)
	}
	next := "ありません"
	if at := d.Next(now); !at.IsZero() {
		next = at.Format("2006-01-02 15:04")
	}
	fmt.Fprintf(&b, "次の実行　%s　　前の実行　%s\n", next, d.lastRun())
	switch {
	case d.Local != "":
		fmt.Fprintf(&b, "記録の置き場所　%s/\n", filepath.ToSlash(filepath.Dir(d.Local)))
	case d.ID == task.NightRoutineID:
		fmt.Fprintf(&b, "記録の置き場所　%s/\n", filepath.ToSlash(filepath.Join(task.RoutineBase(task.SystemArea), d.ID)))
	}
	body := "会話へ渡す本文"
	if d.Builtin {
		// The server does this work itself: the text is for a reader.
		body = "サーバーが自分で実行します。会話は起動しません。本文は、することの説明です"
	}
	if d.Base == "" {
		fmt.Fprintf(&b, "\n%s\n\n%s\n", body, d.Prompt)
		if d.unused != "" {
			fmt.Fprintf(&b, "\n使っていない本体の定義\n\n%s", d.unused)
		}
		return b.String()
	}
	fmt.Fprintf(&b, "\n%s（本体の分）\n\n%s\n", body, d.Base)
	if d.Added != "" {
		fmt.Fprintf(&b, "\n%s（記録で足した分）\n\n%s\n", body, d.Added)
	}
	return b.String()
}

func (d Definition) lastRun() string {
	for _, month := range Months(d.root, d.Name) {
		for _, run := range ReadRuns(d.root, d.Name, month) {
			text := run.At.In(d.zone()).Format("2006-01-02 15:04") + "（" + run.OutcomeLabel()
			if len(run.Matters) > 0 {
				text += fmt.Sprintf("。用件%d件", len(run.Matters))
			}
			return text + "）"
		}
	}
	return "ありません"
}

// Note is something about the routines that come with lacia for the owner to
// know. Key tells it from the others across versions.
type Note struct {
	Kind, ID, Title, Text string
}

func (n Note) Key() string { return n.Kind + ":" + n.ID }

const (
	// NoteArea: the settings name the area lacia keeps for itself.
	NoteArea = "area"
	// NoteNew: the records do not have a routine that comes with lacia.
	NoteNew = "new"
	// NoteOwn: the records run their own definition instead of the one that
	// comes with lacia, or have it elsewhere than in the system's area.
	NoteOwn = "own"
	// NoteShadowed: the definition in another area does not run.
	NoteShadowed = "shadowed"
)

// Notes compares the routines of the records with those that come with lacia.
func Notes(root string) []Note {
	cfg, err := task.LoadConfig(root)
	if err != nil {
		return nil
	}
	var notes []Note
	if slices.Contains(cfg.Areas, task.SystemArea) {
		notes = append(notes, Note{Kind: NoteArea, Text: "設定のareasにあるsystemは、付属の定期タスクだけを置く領域の名前です。いまある領域は、別の名前に変えてください。"})
	}
	used, shadowed := placed(root, cfg)
	for _, id := range builtin.IDsForRecords(root) {
		title := builtinDoc(id, cfg).Get("title")
		at := slices.IndexFunc(used, func(p placedRoutine) bool { return p.id == id })
		switch {
		case at < 0:
			notes = append(notes, Note{NoteNew, id, title, fmt.Sprintf("付属の定期タスク%s（%s）は、この記録には入れていません。", id, title)})
		case used[at].own() && used[at].area == task.SystemArea:
			notes = append(notes, Note{NoteOwn, id, title, fmt.Sprintf("付属の定期タスク%sは、%sの定義で動いています。本体の定義は使われないので、本体の更新は届きません。", id, filepath.ToSlash(used[at].path))})
		case used[at].own():
			notes = append(notes, Note{NoteOwn, id, title, fmt.Sprintf("付属の定期タスク%sは、以前の置き場所の%sで動いています。本体の更新は届きません。", id, filepath.ToSlash(used[at].path))})
		}
	}
	for _, p := range used {
		if p.id == task.NightRoutineID && p.area != task.SystemArea {
			shadowed = append(shadowed, p)
		}
	}
	for _, p := range shadowed {
		notes = append(notes, Note{NoteShadowed, p.id, "", fmt.Sprintf("%sの定期タスクは、動きません。同じ番号の付属の定期タスクが、領域systemにあるためです。", filepath.ToSlash(filepath.Dir(p.path)))})
	}
	return notes
}
