package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/builtin"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
	"github.com/imos/lacia-system/internal/web"
)

// changesServer is a server over records that follow S0002 and have a
// definition of their own of S0003 in the place earlier versions put it.
func changesServer(t *testing.T, config string) *serveRun {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".lacia", "config.json"), config)
	writeFile(t, filepath.Join(root, "areas", "system", "routines", "S0002", "routine.local.md"), "---\nid: S0002\n---\n")
	writeFile(t, filepath.Join(root, "areas", "personal", "routines", "S0003", "routine.md"), "---\nid: S0003\ndaily: 08:00\n---\n\n振り返ります。\n")
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	queue, err := request.Open(testDir(t, filepath.Join(t.TempDir(), "requests")))
	if err != nil {
		t.Fatal(err)
	}
	return &serveRun{dir: root, state: testDir(t, t.TempDir()), store: store, queue: queue, server: &web.Server{Store: store, Version: "abc"}}
}

func (s *serveRun) toldChanges(t *testing.T, now time.Time) []request.Request {
	t.Helper()
	before := s.queue.Pending()
	if err := s.tellRoutineChanges(now); err != nil {
		t.Fatal(err)
	}
	if s.queue.Pending() == before {
		return nil
	}
	return s.queue.Recent(s.queue.Pending()-before, "", true)
}

func TestRoutineChangesAreToldOnce(t *testing.T) {
	now := time.Date(2026, 11, 29, 21, 0, 0, 0, task.JST)
	s := changesServer(t, `{"format":2,"areas":["personal"]}`)
	if got := s.toldChanges(t, now); len(got) != 1 || !strings.Contains(got[0].Text, "S0003は、以前の置き場所の") || strings.Contains(got[0].Text, "S0002") || !strings.Contains(got[0].Text, "`task.md`に書いて確認待ち") || got[0].ReplyTo != "" {
		t.Fatalf("told = %+v", got)
	}
	// Starting again, also after the records moved the definition, says
	// nothing new.
	moved := filepath.Join(s.dir, "areas", "system", "routines", "S0003")
	if err := os.Rename(filepath.Join(s.dir, "areas", "personal", "routines", "S0003"), moved); err != nil {
		t.Fatal(err)
	}
	if got := s.toldChanges(t, now.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("told again: %+v", got)
	}
	// The definitions of the version before differ by a line each. Only the
	// one the records follow is told, and goes into its history.
	state := routineChanges{Told: []string{"own:S0003"}, Definitions: map[string]string{}}
	for _, id := range builtin.IDs() {
		state.Definitions[id] = strings.Replace(builtin.Text(id), "conversation: side\n", "conversation: main\n", 1)
	}
	data, _ := json.Marshal(state)
	s.state.WriteFile(routineChangesFile, data, 0o600)
	got := s.toldChanges(t, now.Add(2*time.Minute))
	if len(got) != 1 || !strings.Contains(got[0].Text, "    - conversation: main\n    + conversation: side\n") || strings.Contains(got[0].Text, "S0003") {
		t.Fatalf("told = %+v", got)
	}
	if log, _ := os.ReadFile(filepath.Join(s.dir, "areas", "system", "routines", "S0002", "log.jsonl")); !strings.Contains(string(log), "本体の定義が変わりました（サーバーのバージョン：abc）。") {
		t.Errorf("log = %s", log)
	}
	if log, err := os.ReadFile(filepath.Join(moved, "log.jsonl")); err == nil {
		t.Errorf("the history of S0003 = %s", log)
	}
	if got := s.toldChanges(t, now.Add(3*time.Minute)); len(got) != 0 {
		t.Fatalf("told again: %+v", got)
	}
}

// Without tasks, what there is to ask goes to the peer profile, or to the
// owner's chat when there is none.
func TestRoutineChangesWithoutTasks(t *testing.T) {
	for peer, replyTo := range map[string]string{"http://peer.example": "", "": request.Chat} {
		s := changesServer(t, `{"format":2,"areas":["personal"],"tasks":false}`)
		s.peerURL = peer
		if got := s.toldChanges(t, time.Now()); len(got) != 1 || !strings.Contains(got[0].Text, "`lacia handoff`で引き継ぎます") || got[0].ReplyTo != replyTo {
			t.Errorf("peer %q: told = %+v", peer, got)
		}
	}
}
