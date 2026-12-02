package main

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/imos/lacia-system/internal/update"
)

const plainNotes = "---\nsecurity: false\n---\n\n## 変わること\n\n画面を直しました。\n\n## 記録への影響\n\nありません。\n"

func notes(files map[string]string) fstest.MapFS {
	dir := fstest.MapFS{"README.md": {Data: []byte("# リリースの説明\n")}}
	for name, text := range files {
		dir[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return dir
}

func TestBuildListsTheNotesNewestFirst(t *testing.T) {
	data, err := build(notes(map[string]string{
		"v0.1.9.md":  plainNotes,
		"v0.1.10.md": "---\nsecurity: true\n---\n\n## セキュリティ\n\n認証を直しました。\n\n## 記録への影響\n\nありません。\n",
	}), "v0.1.10")
	if err != nil {
		t.Fatal(err)
	}
	releases, err := update.Parse(data)
	if err != nil || len(releases) != 2 || releases[0].Version != "v0.1.10" || !releases[0].Security || releases[1].Security ||
		!strings.HasPrefix(releases[1].Notes, "## 変わること") {
		t.Errorf("releases = %+v, %v", releases, err)
	}
	// A trial build has no notes of its own.
	if _, err := build(notes(nil), "v0.0.0-try"); err != nil {
		t.Errorf("trial build: %v", err)
	}
}

// A release is not built until the people who release have decided whether
// it is a large change for security and said what it does to the records.
func TestBuildRefusesNotesThatLeaveTheDecisionOut(t *testing.T) {
	for name, tc := range map[string]struct {
		files   map[string]string
		version string
		want    string
	}{
		"no notes of the version":   {map[string]string{"v0.1.9.md": plainNotes}, "v0.1.10", "v0.1.10.md"},
		"notes of a later version":  {map[string]string{"v0.1.9.md": plainNotes, "v0.1.10.md": plainNotes}, "v0.1.9", "新しいバージョンの説明がない"},
		"no mark":                   {map[string]string{"v0.1.9.md": "---\ntitle: 画面の直し\n---\n\n## 記録への影響\n\nありません。\n"}, "v0.1.9", "security"},
		"no settings at all":        {map[string]string{"v0.1.9.md": "## 記録への影響\n\nありません。\n"}, "v0.1.9", "v0.1.9.md"},
		"a mark that is no answer":  {map[string]string{"v0.1.9.md": "---\nsecurity: maybe\n---\n\n## 記録への影響\n\nありません。\n"}, "v0.1.9", "security"},
		"nothing about the records": {map[string]string{"v0.1.9.md": "---\nsecurity: false\n---\n\n## 変わること\n\n画面を直しました。\n"}, "v0.1.9", "記録への影響"},
		"a mark without the reason": {map[string]string{"v0.1.9.md": "---\nsecurity: true\n---\n\n## 記録への影響\n\nありません。\n"}, "v0.1.9", "「セキュリティ」の節"},
		"not a version":             {map[string]string{"vnext.md": plainNotes}, "v0.0.0-try", "ファイルの名前"},
	} {
		if _, err := build(notes(tc.files), tc.version); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
