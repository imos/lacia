package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/task"
)

// session records the conversation behind a request from the lacia command.
// The second result is false for the browser and for a command that no
// agent ran.
func (s *Server) session(r *http.Request) (caller.Session, bool) {
	value := r.Header.Get(caller.Header)
	if value == "" || s.Sessions == nil {
		return caller.Session{}, false
	}
	return s.Sessions.Seen(caller.Decode(value))
}

// actorFor is the name for the log: the one the command gave, else the
// conversation, else the plain "コマンド".
func actorFor(given string, sess caller.Session, known bool) string {
	switch {
	case given != "":
		return given
	case known:
		return sess.Actor()
	}
	return "コマンド"
}

// ownedByOther says, for the caller, that another conversation keeps the
// task or is working on it. It is empty when that is not so.
func ownedByOther(t task.Task, sess caller.Session, known bool) string {
	if !known {
		return ""
	}
	return t.TakenNotice(sess.Key)
}

// SessionRow is one conversation with the tasks it is working on.
type SessionRow struct {
	Label   string        `json:"label"`
	Key     string        `json:"key"`
	Caller  caller.Caller `json:"caller"`
	First   time.Time     `json:"first"`
	Last    time.Time     `json:"last"`
	Active  bool          `json:"active"` // ran a command recently
	Tasks   []OwnedTask   `json:"tasks"`
	Details string        `json:"details"` // where it runs, for people
}

type OwnedTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// sessionRows lists the conversations that ran a command recently or still
// own a task, the most recently heard first.
func (s *Server) sessionRows() []SessionRow {
	if s.Sessions == nil {
		return nil
	}
	owned := map[string][]OwnedTask{}
	for _, t := range s.Store.List() {
		if t.Status == task.Doing && t.OwnerSession != "" {
			owned[t.OwnerSession] = append(owned[t.OwnerSession], OwnedTask{t.ID, t.Title})
		}
	}
	now := s.Now()
	rows := []SessionRow{}
	for _, sess := range s.Sessions.List() {
		active := now.Sub(sess.Last) < caller.Active
		if sess.Subagent || !active && len(owned[sess.Key]) == 0 {
			continue
		}
		rows = append(rows, SessionRow{Label: sess.Label(), Key: sess.Key, Caller: sess.Caller, First: sess.First, Last: sess.Last,
			Active: active, Tasks: owned[sess.Key], Details: sessionDetails(sess)})
	}
	return rows
}

// sessionDetails says where a conversation runs: the host, the directory,
// the process, and the agents that called it.
func sessionDetails(sess caller.Session) string {
	c := sess.Caller
	var parts []string
	if c.Host != "" {
		parts = append(parts, c.Host)
	}
	if c.Dir != "" {
		parts = append(parts, c.Dir)
	}
	if len(c.Agents) > 0 && c.Agents[0].Login != "" {
		parts = append(parts, "ログイン "+c.Agents[0].Login)
	}
	if len(c.Agents) > 0 && c.Agents[0].PID != 0 {
		parts = append(parts, fmt.Sprintf("プロセス%d", c.Agents[0].PID))
	}
	if len(c.Agents) > 0 && c.Agents[0].Thread != "" {
		parts = append(parts, "最後にコマンドを使ったのはサブエージェント（"+caller.ShortThread(c.Agents[0].Thread)+"）")
	}
	if via := c.Via(); len(via) > 0 {
		parts = append(parts, strings.Join(via, "、")+"から呼ばれています")
	}
	return strings.Join(parts, "、")
}

type ownerInfo struct {
	Label   string
	Details string
	Last    time.Time
	Known   bool // the registry still remembers the conversation
	Quiet   bool // ran no command for caller.Active
}

// ownerOf describes the owner of a task for its page.
func (s *Server) ownerOf(t task.Task) *ownerInfo {
	if t.Status != task.Doing || t.Owner == "" {
		return nil
	}
	return s.conversation(t.Owner, t.OwnerSession)
}

// keeperOf describes the conversation that keeps a task.
func (s *Server) keeperOf(t task.Task) *ownerInfo {
	if t.Keeper == "" {
		return nil
	}
	return s.conversation(t.Keeper, t.KeeperSession)
}

func (s *Server) conversation(label, session string) *ownerInfo {
	info := &ownerInfo{Label: label}
	if s.Sessions != nil {
		if sess, ok := s.Sessions.Get(session); ok {
			info.Quiet = s.Now().Sub(sess.Last) >= caller.Active
			info.Details, info.Last, info.Known = sessionDetails(sess), sess.Last, true
		}
	}
	return info
}

func (s *Server) apiSessions(w http.ResponseWriter, r *http.Request) {
	// Asking who is working also counts as a sign of life.
	s.session(r)
	writeJSON(w, http.StatusOK, s.sessionRows())
}

// apiSessionMoved is called by Claude Code's hook after /clear, from the
// conversation's new session. What the old one kept and worked on moves to
// it, so that messages about those tasks still come to this conversation.
func (s *Server) apiSessionMoved(w http.ResponseWriter, r *http.Request) {
	sess, known := s.session(r)
	if !known {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "会話を特定できませんでした"})
		return
	}
	before, ok := s.Sessions.Follow(sess.Key)
	moved := []string{}
	if ok {
		sess, _ = s.Sessions.Get(sess.Key)
		for _, t := range s.Store.List() {
			if t.KeeperSession != before.Key && t.OwnerSession != before.Key {
				continue
			}
			if _, changed, err := s.Store.MoveSession(t.ID, before.Key, task.Owner{Label: sess.Label(), Session: sess.Key}, sess.Actor()); err != nil {
				slog.Warn("move a task to the new session", "task", t.ID, "error", err)
			} else if changed {
				moved = append(moved, t.ID)
			}
		}
		s.changed()
	}
	writeJSON(w, http.StatusOK, map[string]any{"label": sess.Label(), "tasks": moved})
}

func (s *Server) who(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusOK, "who", "動いている会話", s.sessionRows())
}
