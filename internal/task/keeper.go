package task

import (
	"errors"
	"fmt"
	"time"
)

// ErrTaken refuses a handover that would move a task away from the
// conversation that keeps it or works on it.
var ErrTaken = errors.New("別の会話が受け持っているか進めているので、担当を替えませんでした。作業は始めず、用件をlacia task noteで履歴に書いて、その会話に任せてください")

// KeptByOther reports whether another conversation keeps the task. An empty
// session, which is the browser or a command outside an agent, is never refused.
func (t Task) KeptByOther(session string) bool {
	return session != "" && t.KeeperSession != "" && t.KeeperSession != session
}

// TakenNotice says, in sentences for the conversation that asks, that
// another one keeps the task or is working on it.
func (t Task) TakenNotice(session string) string {
	switch {
	case t.KeptByOther(session):
		return fmt.Sprintf("%sは、%sが受け持っています。状態、本文、補足は変えずに、用件をlacia task note %sで履歴に書いて、受け持ちの会話へ知らせてください。%sから引き取るよう指示があったときは、lacia task claim %sを実行してください。担当と受け持ちの決まりは、lacia rules sessionsにあります。", t.ID, t.Keeper, t.ID, OwnerName, t.ID)
	case session != "" && t.Status == Doing && t.OwnerSession != "" && t.OwnerSession != session:
		return fmt.Sprintf("%sは、いま%sが進めています。引き継ぐときは、lacia task claim %sを実行してください。担当と受け持ちの決まりは、lacia rules sessionsにあります。", t.ID, t.Owner, t.ID)
	}
	return ""
}

// Keep records that the conversation stays in charge of the task whatever
// its status becomes. A task another conversation has is taken with Claim.
func (s *Store) Keep(ref string, owner Owner, actor string) (Task, bool, error) {
	if owner.Label == "" || owner.Session == "" {
		return Task{}, false, errors.New("受け持つ会話を特定できませんでした。CodexかClaudeの会話から実行してください")
	}
	return s.update(ref, func(doc *Doc, _ time.Time) (Event, error) {
		t, err := parseTask(*doc, ValidRoutineID(doc.Get("id")))
		if err != nil {
			return Event{}, err
		}
		switch notice := t.TakenNotice(owner.Session); {
		case t.Routine:
			return Event{}, errors.New("定期タスクには、受け持ちの会話を決められません")
		case t.Status.Closed():
			return Event{}, errors.New("閉じたタスクには、受け持ちの会話を決められません")
		case notice != "":
			return Event{}, errors.New(notice)
		case t.KeeperSession == owner.Session:
			return Event{}, nil
		}
		setKeeper(doc, owner)
		return keeperEvent(actor, owner.Label, fmt.Sprintf("受け持ちを%sにしました。", owner.Label)), nil
	})
}

// Unkeep ends what Keep began. Only the keeper, or a caller without a
// session, may do it.
func (s *Store) Unkeep(ref, session, actor string) (Task, bool, error) {
	return s.update(ref, func(doc *Doc, _ time.Time) (Event, error) {
		keeper := doc.Get("keeper")
		if keeper == "" {
			return Event{}, nil
		}
		if session != "" && doc.Get("keeper_session") != session {
			return Event{}, fmt.Errorf("%sの受け持ちは%sなので、この会話からは外せません", doc.Get("id"), keeper)
		}
		setKeeper(doc, Owner{})
		return keeperEvent(actor, "", keeper+"の受け持ちを外しました。"), nil
	})
}

func setKeeper(doc *Doc, owner Owner) {
	doc.Set("keeper", owner.Label)
	doc.Set("keeper_session", owner.Session)
}

func keeperEvent(actor, value, text string) Event {
	return Event{Type: EventField, By: actor, Key: "keeper", Value: ptr(value), Text: text}
}

// ClaimFrom is Claim for a handover sent by the conversation from. It leaves
// the task alone when a third conversation keeps it or works on it.
func (s *Store) ClaimFrom(ref string, owner Owner, from, actor, note, id string) (Task, bool, error) {
	if s.noTasks {
		return Task{}, false, ErrNoTasks
	}
	return s.update(ref, func(doc *Doc, _ time.Time) (Event, error) {
		if Status(doc.Get("status")).Closed() {
			return Event{}, nil
		}
		if taken(doc, owner.Session, from) {
			return Event{}, ErrTaken
		}
		e := claim(doc, owner, actor, note)
		if e.Type != "" {
			doc.Set(ownerHandoverField, id)
			e.Handover = id
		}
		return e, nil
	})
}

func taken(doc *Doc, session, from string) bool {
	other := func(key string) bool {
		v := doc.Get(key)
		return v != "" && v != session && v != from
	}
	return other("keeper_session") || Status(doc.Get("status")) == Doing && other("owner_session")
}

// MoveSession gives what one conversation keeps and works on to another,
// for a conversation that went on under a new session ID (Claude Code's
// /clear). The status does not change.
func (s *Store) MoveSession(ref string, from string, to Owner, actor string) (Task, bool, error) {
	return s.update(ref, func(doc *Doc, _ time.Time) (Event, error) {
		moved := false
		if doc.Get("keeper_session") == from {
			setKeeper(doc, to)
			moved = true
		}
		if doc.Get("owner_session") == from {
			doc.Set("owner", to.Label)
			doc.Set("owner_session", to.Session)
			moved = true
		}
		if !moved {
			return Event{}, nil
		}
		return Event{Type: EventField, By: actor, Key: "owner_session", Value: ptr(to.Session), Text: fmt.Sprintf("会話のIDが替わったので（/clear）、受け持ちと担当を%sの新しい会話へ移しました。", to.Label)}, nil
	})
}
