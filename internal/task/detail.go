package task

import (
	"io/fs"
	"os"
	"path/filepath"
)

// Detail contains the original Markdown and the adjacent files shown by the CLI.
type Detail struct {
	Dir      string
	Markdown string
	Files    []string
	Children []Task
	// Routine is set for the task of a routine, whose title lives in
	// routine.md rather than in the front matter shown in Markdown.
	Routine        bool            `json:",omitempty"`
	Title          string          `json:",omitempty"`
	RoutineMatters []RoutineMatter `json:",omitempty"`
}

func (s *Store) Detail(t Task) (Detail, error) {
	root := filepath.Join(s.root, t.Dir)
	data, err := s.records.ReadFile(filepath.Join(t.Dir, "task.md"))
	if err != nil {
		return Detail{}, err
	}
	detail := Detail{Dir: t.Dir, Markdown: string(data), Children: s.Children(t.ID)}
	if t.Routine {
		detail.Routine, detail.Title = true, t.Title
		doc, err := ParseDoc(detail.Markdown)
		if err != nil {
			return Detail{}, err
		}
		state, err := readRoutineActions(doc)
		if err != nil {
			return Detail{}, err
		}
		for _, item := range actionList(state) {
			detail.RoutineMatters = append(detail.RoutineMatters, RoutineMatter{item.Key, item.Text, item.resolutionToken()})
		}
	}
	for _, name := range []string{"notes.md", s.LogName()} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			detail.Files = append(detail.Files, name)
		}
	}
	filepath.WalkDir(filepath.Join(root, ArtifactsDir), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			detail.Files = append(detail.Files, filepath.ToSlash(rel))
		}
		return nil
	})
	return detail, nil
}
