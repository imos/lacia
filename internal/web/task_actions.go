package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/task"
)

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	before, err := s.Store.Get(id)
	if err != nil || before.Routine {
		s.fail(w, http.StatusNotFound, "タスクが見つかりませんでした。")
		return
	}
	back := "/tasks/" + before.ID
	home := r.FormValue("back") == "home"
	if home {
		back = "/"
	}
	from := task.Status(r.FormValue("from"))
	version := r.FormValue("version")
	var t task.Task
	var changed bool
	var operation string
	switch action := r.FormValue("status"); {
	case action == "done" && (!home || from == task.Closing):
		t, operation, err = s.Store.Complete(id, from, version, "Web")
		changed = operation != ""
	case action == "undo":
		t, changed, err = s.Store.UndoCompletion(id, r.FormValue("operation"), "Web")
	case action == "cancelled" && !home && from.Valid() && !from.Closed():
		t, changed, err = s.Store.SetStatusFrom(id, from, task.Cancelled, version, "Web")
	default:
		s.fail(w, http.StatusBadRequest, "いまの画面から操作してください。")
		return
	}
	switch {
	case errors.Is(err, task.ErrNotFound):
		s.fail(w, http.StatusNotFound, "タスクが見つかりませんでした。")
		return
	case err != nil:
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	message := currentTaskStatus(t)
	if changed {
		s.statusChanged(t, operation)
		s.changed()
		message = t.ID + "を「" + taskListLabel(t.Status) + "」にしました。"
	}
	query := url.Values{"flash": {message}}
	if operation != "" {
		query.Set("undo", t.ID)
		query.Set("operation", operation)
	}
	http.Redirect(w, r, back+"?"+query.Encode(), http.StatusSeeOther)
}

func currentTaskStatus(t task.Task) string {
	return t.ID + "はいま「" + taskListLabel(t.Status) + "」です。"
}

type completionUndo struct {
	ID, From, Operation string
	Home                bool
}

func undoView(t task.Task, lines []task.Line, operation string, home bool) *completionUndo {
	if t.Status != task.Done {
		return nil
	}
	if from := task.CompletionOrigin(lines, operation); from != "" {
		return &completionUndo{ID: t.ID, From: taskListLabel(from), Operation: operation, Home: home}
	}
	return nil
}

// unkeep ends the keeping of a task from its page, for a conversation that
// is gone or no longer in charge.
func (s *Server) unkeep(w http.ResponseWriter, r *http.Request) {
	t, changed, err := s.Store.Unkeep(r.PathValue("id"), "", "Web")
	if err != nil {
		s.fail(w, http.StatusNotFound, "タスクが見つかりませんでした。")
		return
	}
	message := t.ID + "には、受け持ちの会話がありません。"
	if changed {
		s.changed()
		message = t.ID + "の受け持ちを外しました。"
	}
	http.Redirect(w, r, "/tasks/"+t.ID+"?flash="+url.QueryEscape(message), http.StatusSeeOther)
}

// upload saves files chosen in the browser into the task's files/ or
// artifacts/ directory.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, task.MaxFileSize*4)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		s.fail(w, http.StatusBadRequest, "ファイルを受け取れませんでした。それぞれのファイルが50 MiB以内か確かめて、件数が多いときは分けて送ってください。")
		return
	}
	kind := r.FormValue("to")
	if kind == "" {
		kind = task.FilesDir
	}
	var names []string
	for _, header := range r.MultipartForm.File["file"] {
		f, err := header.Open()
		if err == nil {
			_, err = s.Store.PutFile(id, kind, filepath.Base(header.Filename), f, "Web")
			f.Close()
		}
		if err != nil {
			s.fail(w, http.StatusBadRequest, err.Error())
			return
		}
		names = append(names, filepath.Base(header.Filename))
	}
	if len(names) == 0 {
		s.fail(w, http.StatusBadRequest, "ファイルを選んでください。")
		return
	}
	if kind == task.ArtifactsDir {
		s.changed()
	}
	http.Redirect(w, r, "/tasks/"+strings.ToUpper(id)+"?flash="+url.QueryEscape(strings.Join(names, "、")+" を "+kind+"/に置きました。"), http.StatusSeeOther)
}

// changeStored removes one stored file, or changes whether the task's
// files/ are kept after it is closed.
func (s *Server) changeStored(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var err error
	message := ""
	switch {
	case r.FormValue("remove") != "":
		err, message = s.Store.RemoveFile(id, r.FormValue("remove"), "Web"), "files/"+r.FormValue("remove")+" を消しました。"
	case r.FormValue("keep") == "1":
		err, message = s.Store.SetPinned(id, true), "タスクを閉じたあともfiles/のファイルを残します。"
	default:
		err, message = s.Store.SetPinned(id, false), "files/のファイルを残す指定を外しました。"
	}
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.changed()
	http.Redirect(w, r, "/tasks/"+strings.ToUpper(id)+"?flash="+url.QueryEscape(message), http.StatusSeeOther)
}

// apiPutFile saves the request body as a file of the task. A command using
// the server API can attach a file even from a read-only records copy.
func (s *Server) apiPutFile(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("to")
	if kind == "" {
		kind = task.FilesDir
	}
	sess, known := s.session(r)
	if s.floodStopped(w, r.PathValue("id"), sess, known) {
		return
	}
	hash := sha256.New()
	saved, err := s.Store.PutFile(r.PathValue("id"), kind, r.URL.Query().Get("name"), io.TeeReader(r.Body, hash), actorFor(r.URL.Query().Get("actor"), sess, known))
	switch {
	case errors.Is(err, task.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if kind == task.ArtifactsDir {
		s.changed()
	}
	s.floodWrote(r.PathValue("id"), sess, known, "ファイル "+kind+"/"+saved.Path, "file\x00"+kind+"/"+saved.Path+"\x00"+hex.EncodeToString(hash.Sum(nil)))
	writeJSON(w, http.StatusOK, map[string]any{"path": kind + "/" + saved.Path, "size": saved.Size})
}

// apiWriteDoc replaces the body of task.md, or notes.md, with the request
// body. A conversation on a read-only copy saves its text this way, without
// a request to the main conversation. The reply carries what the checks
// still find in task.md, as advice.
func (s *Server) apiWriteDoc(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), r.URL.Query().Get("name")
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, task.MaxDocSize+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "文書を読み取れませんでした。保存できる文書のサイズは" + task.HumanSize(task.MaxDocSize) + "までです"})
		return
	}
	s.Store.Refresh(id)
	sess, known := s.session(r)
	if s.floodStopped(w, id, sess, known) {
		return
	}
	before, _ := s.Store.Get(id)
	if known && before.KeptByOther(sess.Key) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": before.TakenNotice(sess.Key)})
		return
	}
	t, err := s.Store.WriteDoc(id, name, string(data), actorFor(r.URL.Query().Get("actor"), sess, known))
	switch {
	case errors.Is(err, task.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.changed()
	sum := sha256.Sum256(data)
	s.floodWrote(id, sess, known, name, "doc\x00"+name+"\x00"+hex.EncodeToString(sum[:]))
	advice := []string{}
	switch name {
	case task.TaskFile:
		advice = append(advice, task.SaveAdvice(before.Body, t, s.Store.Files(t))...)
	case task.NotesFile:
		for _, warn := range task.LintDocument("notes", string(data)) {
			advice = append(advice, warn.String())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t, "advice": advice, "warning": ownedByOther(before, sess, known)})
}

// StartReady asks Lacia to begin a task whose conditions were met and that
// was marked to start by itself (on_ready). If the request cannot be queued,
// the task asks for review instead, so that it is not forgotten.
func (s *Server) StartReady(t task.Task) {
	req := request.Request{Source: request.Scheduled, TaskID: t.ID, ReplyTo: request.Chat, Text: `タスクの着手条件がそろったので、サーバーがこの依頼を送りました。先にタスクの本文、補足（notes.md）、履歴を読み、待っていたタスクや定期タスクの該当回の結果を確かめてください。
続きの作業は、` + task.OwnerName + `からいただいた許可が補足にあり、いまもその許可の範囲で進められると確かめたときだけ始めてください。指定の日時を大きく過ぎているときは、いま始めても目的を果たせるか確かめてください。
許可、条件、結果のどれかを確かめられなければ、作業は始めず、本文の「次にすること」と履歴を更新して、確認待ちに戻してください。取りやめになった依存先の結果も読んで判断します。ほかの会話がすでに進めているときは、そのままお任せください。`}
	if t.ReadyWake != nil {
		req.Text += "\n条件がそろった記録: " + t.ReadyWake.Text
	}
	if t.ReadyRunRef != "" {
		req.Text += "\n該当する定期タスクの実行への参照: " + t.ReadyRunRef
	}
	to, err := s.targetReady(t)
	if err == nil {
		if to.Place != "" && to.Place != s.Place {
			_, _, err = s.addHandover(handover.Handover{TaskID: t.ID, Next: to.String(), From: req.Source, Then: req.Text})
		} else {
			if to.Kind != "" {
				req.Agent = to.Kind
				req.Kind = request.System
			}
			_, _, err = s.accept(req, "")
		}
	}
	if err != nil {
		s.Store.Ready(t.ID, "条件がそろいましたが、着手の依頼を出せませんでした（"+err.Error()+"）。", false)
	}
}
