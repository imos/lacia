package wait

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
)

func open(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 19, 1, 0, 0, 0, jst)
	s.Now = func() time.Time { return now }
	return s, &now
}

func job(next string) Wait {
	return Wait{TaskID: "T1", Kind: Job, Context: "ctx", Namespace: "ns", Name: "train-1", By: time.Date(2026, 11, 19, 6, 0, 0, 0, jst), Next: next, Then: "結果を回収します。", From: "local-claude"}
}

func TestAddRefusesWhatKubectlShouldNotSee(t *testing.T) {
	s, _ := open(t)
	bad := []func(*Wait){
		func(w *Wait) { w.Name = "x; rm -rf /" },
		func(w *Wait) { w.Context = "--kubeconfig=/tmp/x" },
		func(w *Wait) { w.By = time.Time{} },
		func(w *Wait) { w.By = time.Date(2026, 11, 18, 0, 0, 0, 0, jst) },
		func(w *Wait) { w.Then = " " },
		func(w *Wait) { w.Next = "someone" },
		func(w *Wait) { w.Kind, w.Path = File, "relative/DONE" },
		func(w *Wait) { w.Kind, w.Path, w.Name = File, "/root/DONE", "deploy/work space" },
	}
	for i, change := range bad {
		w := job(NextCodex)
		change(&w)
		if _, _, err := s.Add(w); err == nil {
			t.Errorf("case %d was accepted: %+v", i, w)
		}
	}
	file := job(NextNone)
	file.Kind, file.Name, file.Path, file.Then = File, "deploy/workspace", "/root/run/DONE", ""
	if _, added, err := s.Add(file); err != nil || !added {
		t.Fatalf("file wait: %v", err)
	}
}

func TestAddingTheSameTargetTwiceKeepsOneWait(t *testing.T) {
	s, _ := open(t)
	first, added, err := s.Add(job(NextCodex))
	if err != nil || !added {
		t.Fatal(err)
	}
	again, added, _ := s.Add(job(NextCodex))
	if added || again.ID != first.ID {
		t.Fatalf("second add = %+v, added %v", again, added)
	}
	// Once the first is over, the same job name may be waited for again.
	s.Observe(first.ID, Succeeded, "")
	if _, added, _ = s.Add(job(NextCodex)); !added {
		t.Fatal("a new wait after the end was refused")
	}
}

func TestAnObservedEndClosesTheWaitOnce(t *testing.T) {
	s, _ := open(t)
	w, _, _ := s.Add(job(NextCodex))
	if got, resolved, _ := s.Observe(w.ID, Running, ""); resolved || got.State != Waiting || got.Seen != Running {
		t.Fatalf("running: %+v", got)
	}
	// The watcher not being able to look is not an end.
	if got, resolved, _ := s.Observe(w.ID, Unseen, "Unauthorized"); resolved || got.State != Waiting {
		t.Fatalf("unseen: %+v", got)
	}
	got, resolved, _ := s.Observe(w.ID, Failed, "BackoffLimitExceeded")
	if !resolved || got.State != Broken || !got.Closed() {
		t.Fatalf("failed: %+v", got)
	}
	if got, resolved, _ = s.Observe(w.ID, Succeeded, ""); resolved || got.State != Broken {
		t.Fatalf("a later report changed the end: %+v", got)
	}
	// The waits survive a restart.
	reopened, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := reopened.Get(w.ID); err != nil || again.State != Broken || again.Detail != "BackoffLimitExceeded" {
		t.Fatalf("after reopen: %+v, %v", again, err)
	}
}

func TestTheDeadlineClosesAnOpenWait(t *testing.T) {
	s, now := open(t)
	w, _, _ := s.Add(job(NextCodex))
	if len(s.Expire()) != 0 {
		t.Fatal("expired early")
	}
	*now = w.By.Add(time.Second)
	expired := s.Expire()
	if len(expired) != 1 || expired[0].State != Overdue || !expired[0].Closed() {
		t.Fatalf("expired = %+v", expired)
	}
	if len(s.Expire()) != 0 {
		t.Fatal("expired twice")
	}
}

func TestUpgradeIgnoresClosedLegacyAndRefusesActiveLegacy(t *testing.T) {
	cases := []struct {
		body   string
		active bool
	}{
		{`{"id":"Wold","state":"open"}`, true},
		{`{"id":"Wold","state":"finished","kind":"tell","next":"codex"}`, true},
		{`{"id":"Wold","state":"finished","kind":"tell","next":"codex","acked":"2026-11-19T01:00:00Z"}`, false},
		{`{"id":"Wold","state":"cancelled"}`, false},
		{`{"id":"Wold","state":"overdue","told":"2026-11-19T01:00:00Z"}`, false},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "Wold.json"), []byte(c.body), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(testDir(t, dir))
		if (err != nil) != c.active {
			t.Fatalf("%s: %v", c.body, err)
		}
		if err == nil && len(s.List(nil)) != 0 {
			t.Fatal("legacy wait was reopened")
		}
	}
}

// testDir opens dir as a directory lacia may write in.
func testDir(t *testing.T, dir string) *disk.Dir {
	t.Helper()
	d, err := disk.OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func progressWait(wakeOn string) Wait {
	w := job(NextCodex)
	w.Progress = &Progress{Context: "ctx", Namespace: "ns", Name: "deploy/workspace", Dir: "/root/run/notices", WakeOn: wakeOn, Last: "000003.json"}
	return w
}

func TestProgressRecordsNoticesInOrderWithoutEndingTheWait(t *testing.T) {
	s, _ := open(t)
	w, _, err := s.Add(progressWait(""))
	if err != nil {
		t.Fatal(err)
	}
	got, recorded, ended, err := s.Progress(w.ID, []Notice{{"000005.json", `{"state":"new_events"}`}, {"000002.json", "old"}, {"000004.json", "ok"}, {".000006.json", "writing"}})
	if err != nil || ended || got.State != Waiting || len(recorded) != 2 || recorded[0].Name != "000004.json" || recorded[1].Name != "000005.json" {
		t.Fatalf("wait = %+v, recorded = %v, ended = %v, err = %v", got, recorded, ended, err)
	}
	if got.Progress.Last != "000005.json" || got.Progress.Count != 2 || got.Continues() {
		t.Fatalf("progress = %+v", got.Progress)
	}
	// The same notices again are not recorded twice.
	if _, recorded, _, _ := s.Progress(w.ID, []Notice{{"000005.json", "ok"}}); len(recorded) != 0 {
		t.Fatalf("recorded again: %v", recorded)
	}
}

func TestAProgressNoticeEndsTheWaitOnFailureOrOnTheCondition(t *testing.T) {
	cases := []struct {
		name, wakeOn, line, state string
	}{
		{"failure", "", "  FAILED: out of memory", Broken},
		{"condition", `"state":"(stopped|needs_input)"`, `{"state":"needs_input"}`, Noticed},
	}
	for _, c := range cases {
		s, _ := open(t)
		w, _, _ := s.Add(progressWait(c.wakeOn))
		got, recorded, ended, err := s.Progress(w.ID, []Notice{{"000004.json", "ok"}, {"000005.json", c.line}, {"000006.json", "later"}})
		if err != nil || !ended || got.State != c.state || !got.Continues() || len(recorded) != 2 || got.Progress.Last != "000005.json" || got.Detail != "途中の知らせ000005.json: "+c.line {
			t.Fatalf("%s: wait = %+v, recorded = %v, ended = %v, err = %v", c.name, got, recorded, ended, err)
		}
		// A closed wait records nothing more.
		if _, recorded, _, _ := s.Progress(w.ID, []Notice{{"000006.json", "later"}}); len(recorded) != 0 {
			t.Fatalf("%s: recorded after the end: %v", c.name, recorded)
		}
	}
}

func TestProgressIsCheckedAndKeptApartFromAPlainWait(t *testing.T) {
	s, _ := open(t)
	for i, change := range []func(*Progress){
		func(p *Progress) { p.WakeOn = "(" },
		func(p *Progress) { p.Dir = "relative" },
		func(p *Progress) { p.Name = "a b" },
		func(p *Progress) { p.Last = "a/b" },
	} {
		w := progressWait("")
		change(w.Progress)
		if _, _, err := s.Add(w); err == nil {
			t.Errorf("case %d was accepted", i)
		}
	}
	plain, _, _ := s.Add(job(NextCodex))
	watched, added, _ := s.Add(progressWait(""))
	if !added || watched.ID == plain.ID {
		t.Fatal("a wait with progress was taken for the plain wait on the same job")
	}
	limited := watched
	limited.State, limited.Limited = Finished, time.Now()
	if limited.Continues() {
		t.Fatal("a held-back wait still continues")
	}
	if names := (Progress{Last: "000002"}).New([]string{"000004", "000001", "000003", "x.tmp", "000005"}, 2); len(names) != 2 || names[0] != "000003" || names[1] != "000004" {
		t.Fatalf("new = %v", names)
	}
}
