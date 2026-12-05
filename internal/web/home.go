package web

import (
	"html/template"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/project"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

// projectBlock is a project on the home page: its next task as a row like
// any other, and how many more wait behind it.
type projectBlock struct {
	project.Plan
	Rows []Row
}

// MachineIssue is one thing to fix on the machine, the commands that fix it
// (lacia doctor), and the part of the install guide about it.
type MachineIssue struct{ Problem, Fix, Guide string }

type homeData struct {
	Machine            []MachineIssue
	ContinuationHealth []string
	Projects           []projectBlock // active projects, each with its next task
	Chat               *chatData
	Calendar           template.HTML
	Sections           []Section
	RecentRoutines     []routineRecent
	Recent             []task.Task
	Flash              string
	Undo               *completionUndo
	// Tasks is false in a repository that keeps no tasks: the page then
	// shows recurring work that needs attention.
	Tasks bool
}

type homeLink struct {
	Key, Title, Emoji string
	Count             int
}

var homeSectionEmoji = map[string]string{
	"review":  "🔔",
	"closing": "✅",
	"ongoing": "🚄",
	"ready":   "💤",
	"later":   "⏰",
}

func (d homeData) RecentTitle() string {
	if d.Tasks {
		return "最近の完了と取りやめ"
	}
	return "最近確認した定期タスクの結果"
}

// Contents follows the order and visibility of the sections in home.html.
func (d homeData) Contents() []homeLink {
	var links []homeLink
	if len(d.Machine) > 0 {
		links = append(links, homeLink{"machine", "この端末で直すこと", "🛠️", len(d.Machine)})
	}
	if len(d.ContinuationHealth) > 0 {
		links = append(links, homeLink{"continuation-health", "稼働状況", "🛠️", len(d.ContinuationHealth)})
	}
	if d.Chat != nil {
		links = append(links, homeLink{"chat", "チャット", "💬", 0})
	}
	if d.Calendar != "" {
		links = append(links, homeLink{"calendar", "予定", "📆", 0})
	}
	for _, section := range d.Sections {
		if section.Key == "ready" && len(d.Projects) > 0 {
			links = append(links, homeLink{"projects", "プロジェクト", "📚", len(d.Projects)})
		}
		if section.Count > 0 {
			links = append(links, homeLink{section.Key, section.Title, homeSectionEmoji[section.Key], section.Count})
		}
	}
	if d.Tasks || len(d.RecentRoutines) > 0 {
		links = append(links, homeLink{"done", d.RecentTitle(), "🗄️", len(d.Recent) + len(d.RecentRoutines)})
	}
	return links
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	list := s.taskListContext()
	tasks := s.Store.List()
	jobs := s.routineJobs()
	list.origins = s.routineOrigins(tasks, jobs)
	active, inProject := s.activePlans()
	lists := s.homeLists(tasks, list, inProject)
	data := homeData{
		Projects:           s.projectBlocks(active, list),
		Recent:             lists.closed,
		Flash:              r.URL.Query().Get("flash"),
		Tasks:              true,
		ContinuationHealth: s.continuationHealth(list.now),
	}
	data.Sections = []Section{
		s.section("review", "要対応", task.OwnerName+"に結果を読んでいただくか、判断、回答、操作をしていただくのを待っています。", lists.review, list),
		s.section("closing", "完了確認待ち", "作業は終わっています。成果を見て、よろしければ完了にしてください。", lists.closing, list),
		s.section("ongoing", "進行中", "わたしが作業を進めているタスクと、処理が動いているタスクです。", lists.ongoing, list),
		s.section("ready", "着手待ち", "まだ始めていないタスクです。進行中のプロジェクトで次に着手するタスクは「プロジェクト」の欄に表示します。", lists.ready, list),
		s.section("later", "待機", "指定した日時が来るのを待っているタスクや、ほかのタスクや処理が終わるのを待っているタスクです。", lists.later, list),
	}
	if s.Machine != nil {
		data.Machine = s.Machine()
	}
	// Closing a finished task from its row takes one click, so the notice
	// that follows offers to take it back.
	if id, operation := r.URL.Query().Get("undo"), r.URL.Query().Get("operation"); id != "" && operation != "" {
		if t, err := s.Store.Get(id); err == nil {
			data.Undo = undoView(t, taskEvents(s.Store.Root(), t), operation, true)
			if data.Undo == nil {
				data.Flash = currentTaskStatus(t)
			}
		}
	}
	if err := s.addHomeRoutines(&data, list, jobs); err != nil {
		s.fail(w, http.StatusInternalServerError, "定期タスクの結果を読めませんでした。")
		return
	}
	if s.Requests != nil {
		data.Chat = &chatData{Entries: s.chatEntries(homeChatEntries, time.Time{}), Limit: homeChatEntries, Home: true}
	}
	if s.calendar != nil {
		data.Calendar = s.calendarView(list.now)
	}
	s.render(w, http.StatusOK, "home", "レイシア", data)
}

// activePlans lists the active projects. A task of one that has not been
// started is shown as part of the project, which names the one to start
// next.
func (s *Server) activePlans() ([]project.Plan, map[string]bool) {
	var active []project.Plan
	inProject := map[string]bool{}
	for _, plan := range s.plans() {
		if plan.Status == project.Active {
			active = append(active, plan)
			inProject[plan.Area+"/"+plan.Slug] = true
		}
	}
	return active, inProject
}

// closed holds only the eight closed most recently.
type homeTaskLists struct {
	review, closing, ongoing, ready, later, closed []task.Task
}

func (s *Server) homeLists(tasks []task.Task, list taskListContext, inProject map[string]bool) homeTaskLists {
	var l homeTaskLists
	for _, t := range tasks {
		switch list.status(t) {
		case task.Done, task.Cancelled:
			l.closed = append(l.closed, t)
		case task.Waiting:
			l.later = append(l.later, t)
		case task.Review:
			l.review = append(l.review, t)
		case task.Closing:
			l.closing = append(l.closing, t)
		case task.Todo:
			if !inProject[t.Area+"/"+t.Project] {
				l.ready = append(l.ready, t)
			}
		case task.Doing:
			l.ongoing = append(l.ongoing, t)
		}
	}
	sort.SliceStable(l.closed, func(i, j int) bool { return l.closed[i].Done > l.closed[j].Done })
	if len(l.closed) > 8 {
		l.closed = l.closed[:8]
	}
	return l
}

func (s *Server) projectBlocks(active []project.Plan, list taskListContext) []projectBlock {
	var blocks []projectBlock
	for _, plan := range active {
		block := projectBlock{Plan: plan}
		if plan.Next != nil {
			row := s.homeRow(plan.Next.Task, list)
			row.Project = nil
			block.Rows = []Row{row}
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// addHomeRoutines puts the recurring work that needs attention on the home
// page. In a repository that keeps no tasks, it is all the page shows.
func (s *Server) addHomeRoutines(data *homeData, list taskListContext, jobs []schedule.Job) error {
	routineActions := s.routineActions()
	var ongoing Section
	for i := range data.Sections {
		if data.Sections[i].Key == "ongoing" {
			s.addOngoingRoutines(&data.Sections[i], jobs)
			ongoing = data.Sections[i]
			break
		}
	}
	if !s.Store.KeepsTasks() {
		// Tasks closed before the repository stopped keeping them stay on
		// the list of all tasks, not here.
		data.Tasks, data.Projects, data.Recent = false, nil, nil
		data.Sections = nil
		if !routineActions {
			data.Sections = append(data.Sections, s.section("review", "要対応", "定期タスクの未確認の結果や、実行を妨げている問題です。", nil, list))
		}
		if ongoing.Count > 0 {
			data.Sections = append(data.Sections, ongoing)
		}
	}
	if routineActions {
		if !data.Tasks {
			return nil
		}
		s.addRoutineTaskReviews(&data.Sections[0], list.now)
	} else {
		if err := s.addRoutineReview(&data.Sections[0], s.troubles(), list.now); err != nil {
			return err
		}
		data.RecentRoutines = s.recentRoutineReviews()
	}

	review := &data.Sections[0]
	if review.Count > 0 {
		rows := make([]Row, 0, review.Count)
		for _, block := range review.Blocks {
			rows = append(rows, block.Rows...)
		}
		sortByStatusSince(rows)
		review.Blocks = []Block{{Rows: rows}}
	}
	return nil
}

func (s *Server) calendarView(now time.Time) template.HTML {
	// A failed read still yields the last good view; the error is for the log.
	view, err := s.calendar.View(now)
	if err != nil {
		slog.Warn("calendar", "error", err)
	}
	var b strings.Builder
	if err := s.calTmpl.ExecuteTemplate(&b, "calendar", view); err != nil {
		slog.Error("calendar template", "error", err)
		b.Reset()
		b.WriteString(`<p class="notice">予定を表示できませんでした。</p>`)
	}
	return template.HTML(b.String())
}
