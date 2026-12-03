package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/imos/lacia-system/internal/calendar"
	"github.com/imos/lacia-system/internal/gcal"
)

const calendarClientFormLimit = 32 << 10

func (s *Server) requireCalendarUpdateOwner(w http.ResponseWriter, r *http.Request) bool {
	owner, proceed := s.verifyWebOwner(w, r, "")
	if proceed && !owner {
		s.fail(w, http.StatusForbidden, "クライアントの更新には、持ち主として確認できる接続が必要です。")
	}
	return proceed && owner
}

func calendarClientForm(w http.ResponseWriter, r *http.Request) (account string, data []byte, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, calendarClientFormLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		return "", nil, err
	}
	fields := map[string][]byte{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		name := part.FormName()
		if _, exists := fields[name]; exists || (name == "client_file") != (part.FileName() != "") {
			return "", nil, errors.New("入力欄が重複しているか、ファイルの選び方を確認できませんでした")
		}
		switch name {
		case "account", "confirm", "client_file":
		default:
			return "", nil, errors.New("更新のための入力欄を確認できませんでした")
		}
		fields[name], err = io.ReadAll(part)
		if err != nil {
			return "", nil, err
		}
	}
	if string(fields["confirm"]) != "replace" || len(fields["client_file"]) == 0 {
		return "", nil, errors.New("ファイルを選び、クライアントを更新することを確認してください")
	}
	return string(fields["account"]), fields["client_file"], nil
}

func (s *Server) calendarUpdateClient(w http.ResponseWriter, r *http.Request) {
	if !s.requireCalendarUpdateOwner(w, r) {
		return
	}
	account, data, err := calendarClientForm(w, r)
	if err != nil || !knownCalendarAccount(account) {
		s.fail(w, http.StatusBadRequest, "対象のGoogleアカウントの欄で、JSONファイルを選んで更新に同意してください。32 KiBまでのファイルを使えます。")
		return
	}
	c := s.Calendars
	id, secret, err := gcal.ParseUpdateClient(data, c.Site, c.redirect())
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	previous, connected := c.Store.Get(account)
	if connected && previous.ClientID == id {
		// A refresh token is bound to its client ID. Try the existing grant
		// only when the ID still matches and the required scope can be verified.
		candidate := previous
		candidate.ClientSecret = secret
		if verified, err := c.verifyCalendarUpdate(r.Context(), account, candidate); err == nil {
			s.saveCalendarUpdate(w, r, account, verified, previous)
			return
		}
	}
	c.startGrant(w, r, pendingGrant{account: account, clientID: id, clientSecret: secret, previous: previous, update: true})
}

func (c *Calendars) verifyCalendarUpdate(ctx context.Context, account string, cred gcal.Credential) (gcal.Credential, error) {
	readers := map[[2]string]string{}
	if c.Readers != nil {
		readers = c.Readers()
	}
	ids := []string{"primary"}
	for _, entry := range calendar.Scope {
		reader := readers[[2]string{entry.Account, entry.CalendarID}]
		if (reader == account || (reader == "" && entry.Account == account)) && !slices.Contains(ids, entry.CalendarID) {
			ids = append(ids, entry.CalendarID)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return c.Client.VerifyUpdatedClient(ctx, cred, account, c.scope(), ids)
}

func (s *Server) finishCalendarUpdate(w http.ResponseWriter, r *http.Request, account string, cred, previous gcal.Credential) {
	verified, err := s.Calendars.verifyCalendarUpdate(r.Context(), account, cred)
	if err != nil {
		message := err.Error() + "。現在の連携を保存したままにしました。"
		http.Redirect(w, r, "/settings/calendar?flash="+url.QueryEscape(message), http.StatusSeeOther)
		return
	}
	s.saveCalendarUpdate(w, r, account, verified, previous)
}

func (s *Server) saveCalendarUpdate(w http.ResponseWriter, r *http.Request, account string, cred, previous gcal.Credential) {
	c := s.Calendars
	message := account + "のOAuthクライアントを更新しました。"
	if err := c.Store.CompareAndPut(account, cred, previous); err != nil {
		message = "連携を更新できませんでした。現在の状態を予定の連携で確かめてから、もう1度手続きしてください。"
	} else if c.Connected != nil {
		c.Connected()
	}
	http.Redirect(w, r, "/settings/calendar?flash="+url.QueryEscape(message), http.StatusSeeOther)
}
