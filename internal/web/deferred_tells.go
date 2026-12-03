package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/imos/lacia-system/internal/login"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/schedule"
)

type reservedTell struct {
	ID, Request, To, Profile, Text, Task, Child string
}

func (s *Server) apiReservedTell(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, message string) {
		writeJSON(w, status, map[string]string{"error": message})
	}
	if !loopbackPeer(r) {
		refuse(http.StatusForbidden, "引き継ぎの予約は、発言を受け付けたサーバーの会話から操作してください")
		return
	}
	if s.ScheduleDispatch == nil {
		refuse(http.StatusNotFound, "このサーバーには、登録した端末がありません")
		return
	}
	var in reservedTell
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		refuse(http.StatusBadRequest, invalidJSONMessage)
		return
	}
	active, ok := s.findRequest(in.Request)
	if !ok || active.Status != request.Running || active.Side || active.ReplyTo != request.Chat {
		refuse(http.StatusBadRequest, "現在窓口が対応しているWebの発言か終了通知を指定してください")
		return
	}
	var e schedule.Execution
	var err error
	switch r.PathValue("action") {
	case "reserve":
		e, err = s.reserveTell(in, active)
	case "release":
		if !active.ChildSucceeded || active.Kind != request.System || active.ParentID == "" {
			refuse(http.StatusBadRequest, "調査担当が無事に終了したという通知を指定してください")
			return
		}
		parent, ok := s.findRequest(active.ParentID)
		if !ok || !originalOwnerChat(parent) || parent.Status != request.Done {
			refuse(http.StatusBadRequest, "元のWebの発言を確認できません")
			return
		}
		e, err = s.ScheduleDispatch.ReleaseRequest(parent.ID, active.ID, s.Now())
	case "cancel":
		if !originalOwnerChat(active) || !matchesTellTask(active, in.Task) || !tellID.MatchString(in.ID) {
			refuse(http.StatusBadRequest, "取り消しを頼んだ対応中のWeb発言と、そのタスクと予約のIDを指定してください")
			return
		}
		e, err = s.ScheduleDispatch.CancelRequest(in.ID, in.Task, s.Now())
	default:
		http.NotFound(w, r)
		return
	}
	switch {
	case errors.Is(err, schedule.ErrDispatchPaused):
		refuse(http.StatusServiceUnavailable, err.Error())
	case err != nil:
		refuse(http.StatusBadRequest, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]string{"id": e.ID, "to": e.To, "status": e.Status, "label": e.StatusLabel()})
	}
}

func (s *Server) reserveTell(in reservedTell, active request.Request) (schedule.Execution, error) {
	if !originalOwnerChat(active) || !tellID.MatchString(in.ID) || strings.TrimSpace(in.Text) == "" ||
		in.To == "" || in.Profile == "" || !login.ValidExecutionProfile(in.Profile) {
		return schedule.Execution{}, errors.New("対応中の本人確認済みの発言と、予約のID、頼むこと、宛先、実行プロファイルを指定してください")
	}
	t, err := s.Store.Get(in.Task)
	if err != nil || t.ID != in.Task || t.Status.Closed() || !matchesTellTask(active, t.ID) {
		return schedule.Execution{}, errors.New("元の発言で頼まれた、続けられるタスクを指定してください")
	}
	if s.ChildNotice == nil {
		return schedule.Execution{}, errors.New("この発言から始めた調査担当を確かめられません")
	}
	notice, ok := s.ChildNotice(active.ID, in.Child)
	if !ok {
		return schedule.Execution{}, errors.New("この発言から始めた調査担当の会話IDを指定してください")
	}
	active.TaskID = t.ID
	owner := schedule.OwnerInput{Text: active.Text, Active: true}
	prompt := devicePrompt(active, s.Requests.Context(active), strings.TrimSpace(in.Text))
	return s.ScheduleDispatch.ReserveRequest(in.ID, active.ID, in.To, in.Profile, prompt, owner, t.ID, notice, s.Now())
}

func originalOwnerChat(r request.Request) bool {
	return r.Kind == request.User && (r.Source == "Web" || r.Source == "Webのチャット") && r.ReplyTo == request.Chat && r.WebOwner && r.ResumeOf == ""
}

var reservedTaskID = regexp.MustCompile(`^T[0-9]+$`)

// General chat has no TaskID. The owner's text, rather than the caller's
// description, must still name the task (chat often omits the initial T).
func matchesTellTask(r request.Request, id string) bool {
	if !reservedTaskID.MatchString(id) {
		return false
	}
	if r.TaskID != "" {
		return r.TaskID == id
	}
	pattern := regexp.MustCompile(`(?i)(^|[^a-z0-9])T?` + id[1:] + `([^a-z0-9]|$)`)
	return pattern.MatchString(r.Text)
}
