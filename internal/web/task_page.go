package web

import (
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/project"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/wait"
)

type taskData struct {
	Plan        *project.Plan  // the project the task belongs to
	Entry       *project.Entry // the task's place in it
	Position    int
	Task        task.Task
	ListStatus  task.Status
	Conditions  Row
	Owner       *ownerInfo // the conversation working on the task, if known
	Keeper      *ownerInfo // the conversation in charge of the task, if any
	LastNote    *lastNote  // the newest line a conversation wrote to the history
	Body        template.HTML
	ReviewSince string
	// CanTellPeer shows the form that passes a message on to the chat side.
	CanTellPeer   bool
	Told          []request.Request // what was passed on about this task
	Parent        *task.Task
	Children      []task.Task
	Artifacts     []string
	PastMaterials []pastMaterial
	ArtifactInfo  []artifactInfo
	StoredInfo    []artifactInfo
	History       []historyGroup
	Rounds        []roundView // how the task came to be, oldest first
	OlderRounds   []roundView // the rounds before those
	Unrevised     []string    // why the last change of status was refused at first
	Notes         template.HTML
	Recent        []string // latest entries of the history
	HasLog        bool
	LogName       string // log.md or log.jsonl
	Undo          *completionUndo
	StatusVersion string
	Stored        []task.StoredFile // files/ of the task, which Git does not hold
	StoredSum     string
	Pinned        bool
	ExpiresOn     string
	Flash         string
	CanAsk        bool
	Requests      []request.Exchange
	Warnings      []task.Warning // shape and wording problems, for whoever edits the task next
	Handovers     []handover.Handover
	PastHandovers []handover.Handover
	Notices       []handover.Handover
	Waits         []wait.Wait // what the task waits for outside a conversation
}

func (s *Server) task(w http.ResponseWriter, r *http.Request) {
	t, ok := s.pageTask(w, r)
	if !ok {
		return
	}
	dir := filepath.Join(s.Store.Root(), t.Dir)
	watched := s.waitsOf(t.ID)
	list := s.taskListContext()
	row := list.row(t)
	if t.Status.Closed() {
		row.HandoverConditions = nil
	}
	row.ReadyReviewPending = s.readyReviewPending(t)
	data := taskData{Task: t, ListStatus: row.ListStatus, Conditions: row, Owner: s.ownerOf(t), Keeper: s.keeperOf(t), Waits: watched,
		Body: renderMarkdown(t.Body, t.Dir), Children: s.Store.Children(t.ID), Flash: r.URL.Query().Get("flash")}
	if parent, err := s.Store.Get(t.Parent); t.Parent != "" && err == nil {
		data.Parent = &parent
	}
	data.Artifacts = artifactNames(dir)
	if notes, err := os.ReadFile(filepath.Join(dir, "notes.md")); err == nil {
		data.Notes = renderMarkdown(string(notes), t.Dir)
	}
	data.LogName = s.Store.LogName()
	if lines, err := s.Store.HistoryLines(t, 6); err == nil {
		data.HasLog = true
		for _, line := range lines {
			data.Recent = append(data.Recent, strings.TrimPrefix(line, "- "))
		}
	}
	data.Plan, data.Entry, data.Position = s.placeInProject(t)
	if s.Requests != nil {
		data.CanAsk, data.Requests = true, s.Requests.Exchanges(s.Requests.Recent(5, t.ID, false))
	}
	if s.Peer != nil && t.Area == s.Store.HandoffArea() {
		data.CanTellPeer, data.Told = true, s.told(5, t.ID)
	}
	for _, h := range s.handoversOf(t.ID) {
		if h.IsNotice() {
			data.Notices = append(data.Notices, h)
			continue
		}
		// The task list already determines which skipped handovers still need reassignment.
		if !t.Status.Closed() && (!h.Closed() || h.ClaimPending ||
			h.State == handover.Skipped && slices.ContainsFunc(list.handovers[t.ID], func(current handover.Handover) bool {
				return current.ID == h.ID
			})) {
			data.Handovers = append(data.Handovers, h)
		} else {
			data.PastHandovers = append(data.PastHandovers, h)
		}
	}
	data.Stored, data.Pinned, data.ExpiresOn = s.Store.StoredFiles(t), s.Store.Pinned(t), s.Store.ExpiresOn(t)
	var sum int64
	for _, f := range data.Stored {
		sum += f.Size
	}
	data.StoredSum = task.HumanSize(sum)
	lines := taskEvents(s.Store.Root(), t)
	data.StatusVersion = task.StatusVersion(lines)
	if operation := r.URL.Query().Get("operation"); operation != "" {
		data.Undo = undoView(t, lines, operation, false)
		if data.Undo == nil {
			data.Flash = currentTaskStatus(t)
		}
	}
	data.LastNote = latestNote(lines)
	data.ReviewSince = s.taskReviewSince(t, lines)
	data.PastMaterials = pastMaterials(t, lines, s.Store.Location())
	data.History = groupedHistory(lines, t.Dir, s.Store.Location())
	// The rounds carry the bodies; the page of the whole history has them too.
	for _, group := range data.History {
		for i := range group.Entries {
			group.Entries[i].Body = ""
		}
	}
	rounds := task.Rounds(lines)
	data.Unrevised = task.Unrevised(t, rounds)
	data.OlderRounds, data.Rounds = roundViews(rounds, t.Dir, s.Store.Location())
	s.addMaterialInfo(&data, lines)
	if !t.Status.Closed() {
		data.Warnings = append(task.Check(t, s.Store.Files(t)), task.Lint(t.Body)...)
		data.Warnings = append(data.Warnings, s.Store.FileWarnings(t)...)
	}
	s.render(w, http.StatusOK, "task", t.ID+" "+t.Title, data)
}

// pageTask finds the task the page shows. It answers by itself when there is
// none, or when the task is shown under another address.
func (s *Server) pageTask(w http.ResponseWriter, r *http.Request) (task.Task, bool) {
	ref := r.PathValue("id")
	// Codex edits task files directly, so read this one fresh.
	if err := s.Store.Refresh(ref); err != nil && !errors.Is(err, task.ErrNotFound) {
		slog.Warn("refresh", "task", ref, "error", err)
	}
	t, err := s.Store.Get(ref)
	if err != nil {
		if job, ok := s.oldRoutineID(ref); ok {
			http.Redirect(w, r, schedule.RoutineURL(job.Name)+routineQuery(r)+"#task", http.StatusFound)
			return task.Task{}, false
		}
		s.fail(w, http.StatusNotFound, ref+" というタスクは見つかりませんでした。")
		return task.Task{}, false
	}
	// A routine's task is shown on the routine's page, above its receipts.
	if t.Routine {
		http.Redirect(w, r, schedule.RoutineURL(t.ID)+routineQuery(r)+"#task", http.StatusFound)
		return task.Task{}, false
	}
	if ref != t.ID {
		http.Redirect(w, r, "/tasks/"+t.ID, http.StatusFound)
		return task.Task{}, false
	}
	return t, true
}

// artifactNames lists the files under the task's artifacts/, skipping
// hidden ones.
func artifactNames(dir string) []string {
	var names []string
	filepath.WalkDir(filepath.Join(dir, "artifacts"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			rel, _ := filepath.Rel(filepath.Join(dir, "artifacts"), p)
			names = append(names, filepath.ToSlash(rel))
		}
		return nil
	})
	return names
}

func (s *Server) placeInProject(t task.Task) (plan *project.Plan, entry *project.Entry, position int) {
	for _, p := range s.plans() {
		if t.Project != p.Slug || t.Area != p.Area {
			continue
		}
		p := p
		plan = &p
		for i := range p.Entries {
			if p.Entries[i].ID == t.ID {
				entry, position = &p.Entries[i], i+1
			}
		}
	}
	return plan, entry, position
}

func (s *Server) addMaterialInfo(data *taskData, lines []task.Line) {
	t := data.Task
	var artifactPaths, storedPaths []string
	for _, name := range data.Artifacts {
		artifactPaths = append(artifactPaths, "artifacts/"+name)
	}
	for _, f := range data.Stored {
		storedPaths = append(storedPaths, "files/"+f.Path)
	}
	data.ArtifactInfo = artifactInfos(s.Store.Root(), t, artifactPaths, lines, s.Store.Location())
	data.StoredInfo = artifactInfos(s.Store.Root(), t, storedPaths, lines, s.Store.Location())
	setMaterialURLs(data.ArtifactInfo, "/tasks/"+t.ID)
	setMaterialURLs(data.StoredInfo, "/tasks/"+t.ID)
}

// lastNote is the first sentence of the newest note a conversation wrote
// with lacia task note. The rules ask for one sentence each time a step of
// the work ends, saying what ended and what comes next, so the line under
// the state tells what the task is at without opening the history. Its time
// also shows when a conversation stopped writing.
type lastNote struct {
	At   time.Time
	Text string
}

func latestNote(lines []task.Line) *lastNote {
	for i := len(lines) - 1; i >= 0; i-- {
		e := lines[i].Event
		// Notes moved from log.md carry their writer and are older than any
		// note written since.
		if !lines[i].OK || e.Type != task.EventNote || e.Imported {
			continue
		}
		at, err := time.Parse(time.RFC3339, e.At)
		text := task.NoteSentence(e.Text)
		if err != nil || text == "" {
			continue
		}
		return &lastNote{At: at, Text: text}
	}
	return nil
}
