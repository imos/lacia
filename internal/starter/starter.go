// Package starter holds the first content of new records: the files that
// lacia setup writes into an owner's empty repository. They were the
// template repository before; the binary carries them now, so that the
// owner's records hold no tools.
//
// The files under docs/builtin/starter/files/ are under the MIT No
// Attribution license next to that directory: what lacia
// writes into an owner's records is theirs to use as they like, with no
// notice to keep.
package starter

import (
	"encoding/json"
	"io/fs"
	"strings"
	"time"

	"github.com/imos/lacia-system/docs/builtin"
	"github.com/imos/lacia-system/internal/effect/disk"
)

var files, _ = fs.Sub(builtin.Starter, "starter/files")

// placeholder is the name the files call the owner by until one is set.
const placeholder = "オーナーさん"

// profileName and profileUsage are the lines of memory/profile.md that
// carry the name and what the records are mainly for.
const (
	profileName  = "- 呼び名："
	profileUsage = "- 主な使い道："
)

// welcome marks the first task, T1000, which asks the owner about
// themselves: its directory is dated as lacia task new would date it.
const welcome = "YYYY-MM"

// talk marks where the first task names the command that starts a
// conversation.
const talk = "`lacia AGENT`"

// Write puts the files into the records, calling the owner by name. usage
// is what the owner said the records are mainly for, or "" if undecided. now
// dates the first task, and its location is the time zone of the records.
// agent is what the conversations run on, claude or codex, for the first
// task to tell how to go on with it; with none known, it names both. The
// first task is for the first days, so it keeps the agent of the setup.
// A file already there is replaced.
func Write(records *disk.Dir, name, usage, agent string, now time.Time) error {
	command := "`lacia " + agent + "`"
	if agent == "" {
		command = "`lacia codex`か`lacia claude`"
	}
	return fs.WalkDir(files, ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, _ := fs.ReadFile(files, rel)
		text := string(data)
		switch {
		case rel == ".lacia/config.json":
			quoted, _ := json.Marshal(name)
			text = strings.Replace(text, `"user": "`+placeholder+`"`, `"user": `+string(quoted), 1)
			text = strings.Replace(text, `"timezone": "Asia/Tokyo"`, `"timezone": "`+now.Location().String()+`"`, 1)
		case rel == "memory/profile.md":
			text = strings.Replace(text, "\n"+profileName+"\n", "\n"+profileName+name+"\n", 1)
			text = strings.Replace(text, "\n"+profileUsage+"\n", "\n"+profileUsage+usage+"\n", 1)
		case strings.Contains(rel, welcome):
			rel = strings.Replace(rel, welcome, now.Format("2006-01"), 1)
			text = strings.NewReplacer(welcome+"-DD", now.Format(time.DateOnly), placeholder, name, talk, command).Replace(text)
		}
		return records.WriteFile(rel, []byte(text), 0o644)
	})
}
