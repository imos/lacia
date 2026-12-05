package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/entra"
)

type loginsData struct {
	Groups  []loginGroup
	SSO     *ssoView
	Running bool
	Flash   string
	Screen  bool // the page "ブラウザー" is there
	// Profiles shows the form that adds a profile.
	Profiles bool
}

type loginGroup struct {
	Name     string
	Accounts []accountView
}

type accountView struct {
	ID, Title, Missing, Link string
	SignedIn, Removable      bool
	Problem                  string
	Job                      *jobView
}

type jobView struct {
	Lines   [][]lineSegment
	Code    string
	Done    bool
	Failed  bool
	Note    string
	Running bool
}

type lineSegment struct{ Text, URL string }

type ssoView struct {
	Email string
	entra.Status
	Started bool
}

func (s *Server) routeLogins(mux *http.ServeMux) {
	if s.Logins == nil {
		return
	}
	mux.HandleFunc("GET /logins", s.loginsPage)
	mux.HandleFunc("POST /logins/sso/start", s.loginSSOStart)
	mux.HandleFunc("POST /logins/sso/code", s.loginSSOCode)
	mux.HandleFunc("POST /logins/sso/screen", s.loginSSOScreen)
	mux.HandleFunc("POST /logins/profiles", s.loginAddProfile)
	mux.HandleFunc("POST /logins/{id}/remove", s.loginRemoveProfile)
	mux.HandleFunc("POST /logins/{id}/start", s.loginStart)
	mux.HandleFunc("POST /logins/{id}/input", s.loginInput)
	mux.HandleFunc("POST /logins/{id}/stop", s.loginStop)
}

// loginOwner lets only the verified owner see and start sign-ins.
func (s *Server) loginOwner(w http.ResponseWriter, r *http.Request) bool {
	owner, proceed := s.verifyWebOwner(w, r)
	if proceed && !owner {
		s.fail(w, http.StatusForbidden, "ログインのページは、オーナーさんとして確かめられた接続でだけ使えます。")
	}
	return proceed && owner
}

func backToLogins(w http.ResponseWriter, r *http.Request, flash string) {
	target := "/logins"
	if flash != "" {
		target += "?flash=" + url.QueryEscape(flash)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) loginsPage(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	l := s.Logins
	data := loginsData{Flash: r.URL.Query().Get("flash"), Screen: s.BrowserScreen != nil, Profiles: l.AddProfile != nil}
	checked := l.statuses(r.Context())
	for _, a := range l.accounts() {
		v := accountView{ID: a.ID, Title: a.Title, Missing: a.missing(), Link: a.Link, SignedIn: checked[a.ID].signedIn,
			Removable: a.Removable && l.RemoveProfile != nil}
		if err := checked[a.ID].err; err != nil {
			v.Problem = err.Error()
		}
		if j := l.job(a.ID); j != nil {
			v.Job = j.view()
			data.Running = data.Running || v.Job.Running
		}
		if n := len(data.Groups); n == 0 || data.Groups[n-1].Name != a.Group {
			data.Groups = append(data.Groups, loginGroup{Name: a.Group})
		}
		g := &data.Groups[len(data.Groups)-1]
		g.Accounts = append(g.Accounts, v)
	}
	if l.Browser != "" {
		l.mu.Lock()
		v := &ssoView{Email: l.ssoEmail}
		if v.Email == "" {
			v.Email = l.SSOHint
		}
		if l.sso != nil {
			v.Status, v.Started = l.sso.Status(), true
		}
		l.mu.Unlock()
		data.SSO = v
		data.Running = data.Running || v.Running
	}
	s.render(w, http.StatusOK, "logins", "ログイン", data)
}

func (j *loginJob) view() *jobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := &jobView{Done: j.done, Failed: j.failed, Note: j.note, Running: !j.done}
	for _, line := range j.lines {
		if c := loginCode.FindString(line); c != "" {
			v.Code = c
		}
		v.Lines = append(v.Lines, linkify(line))
	}
	return v
}

// linkify splits a line into text and the addresses in it.
func linkify(line string) []lineSegment {
	var out []lineSegment
	for _, m := range loginURL.FindAllStringIndex(line, -1) {
		out = append(out, lineSegment{Text: line[:m[0]]}, lineSegment{Text: line[m[0]:m[1]], URL: line[m[0]:m[1]]})
		line = line[m[1]:]
	}
	return append(out, lineSegment{Text: line})
}

func (s *Server) loginStart(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	a, ok := s.Logins.account(r.PathValue("id"))
	if !ok {
		s.fail(w, http.StatusNotFound, "そのログインは、この端末にありません。")
		return
	}
	backToLogins(w, r, s.Logins.start(a))
}

func (s *Server) loginInput(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	j := s.Logins.job(r.PathValue("id"))
	if j == nil {
		backToLogins(w, r, "そのログインは、いま動いていません。")
		return
	}
	line := strings.TrimSpace(r.PostFormValue("line"))
	j.mu.Lock()
	done := j.done
	j.mu.Unlock()
	if done {
		backToLogins(w, r, "そのログインは、もう終わっています。")
		return
	}
	j.stdin.Write([]byte(line + "\n"))
	backToLogins(w, r, "")
}

func (s *Server) loginStop(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	if j := s.Logins.job(r.PathValue("id")); j != nil {
		j.cancel()
	}
	backToLogins(w, r, "")
}

func (s *Server) loginSSOStart(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	l := s.Logins
	email, password := strings.TrimSpace(r.PostFormValue("email")), r.PostFormValue("password")
	if l.Browser == "" || email == "" || password == "" {
		backToLogins(w, r, "メールアドレスとパスワードを入力してください。")
		return
	}
	l.mu.Lock()
	if l.sso != nil && l.sso.Status().Running {
		l.mu.Unlock()
		backToLogins(w, r, "会社のアカウントのログインは、もう進めています。")
		return
	}
	session := entra.NewSession()
	l.sso, l.ssoEmail = session, email
	l.mu.Unlock()
	go l.signIn(session, email, password)
	backToLogins(w, r, "")
}

func (l *Logins) startPage() string {
	if l.SSOStart != "" {
		return l.SSOStart
	}
	return entra.DefaultStart
}

// signIn drives the sign-in in a tab of its own. A finished sign-in closes
// the tab; otherwise it is left in front for the owner.
func (l *Logins) signIn(session *entra.Session, email, password string) {
	ctx, cancel := context.WithTimeout(context.Background(), loginSSOLimit)
	defer cancel()
	tab, err := entra.Browser{Base: l.Browser}.Open(ctx, l.startPage())
	if err != nil {
		session.Fail(err.Error())
		return
	}
	session.Run(ctx, tab, email, password)
	closing, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if session.Status().Done {
		tab.Close(closing)
		return
	}
	tab.Front(closing)
	tab.Detach()
}

func (s *Server) loginSSOCode(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	l := s.Logins
	l.mu.Lock()
	session := l.sso
	l.mu.Unlock()
	if session == nil || !session.Code(r.PostFormValue("code")) {
		backToLogins(w, r, "いまは、確認のコードを待っていません。")
		return
	}
	backToLogins(w, r, "")
}

// loginSSOScreen opens the sign-in for the owner to go through by hand.
func (s *Server) loginSSOScreen(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	l := s.Logins
	if l.Browser == "" {
		backToLogins(w, r, "この環境には、そばのブラウザーがありません。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	tab, err := entra.Browser{Base: l.Browser}.Open(ctx, l.startPage())
	if err != nil {
		backToLogins(w, r, err.Error())
		return
	}
	tab.Detach()
	if s.BrowserScreen == nil {
		backToLogins(w, r, "ログインの画面を、そばのブラウザーの新しいタブで開きました。")
		return
	}
	http.Redirect(w, r, "/browser", http.StatusSeeOther)
}

// loginAddProfile adds a profile, and starts its login at once.
func (s *Server) loginAddProfile(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	l := s.Logins
	if l.AddProfile == nil {
		s.fail(w, http.StatusNotFound, "この端末では、ここからプロファイルを足せません。")
		return
	}
	p := NewLoginProfile{Kind: r.PostFormValue("kind"), Name: strings.TrimSpace(r.PostFormValue("id"))}
	billing, err := l.AddProfile(r.Context(), p)
	if err != nil {
		backToLogins(w, r, "プロファイルを足せませんでした: "+err.Error())
		return
	}
	a, ok := l.account(p.Name)
	if !ok {
		backToLogins(w, r, "プロファイル「"+p.Name+"」を足しましたが、一覧に見つかりません。")
		return
	}
	if problem := l.start(a); problem != "" {
		backToLogins(w, r, "プロファイル「"+p.Name+"」を足しました。ログインは始められませんでした: "+problem+billingNote(billing))
		return
	}
	backToLogins(w, r, "プロファイル「"+p.Name+"」を足して、ログインを始めました。"+billingNote(billing))
}

// loginRemoveProfile takes a profile out of the list, after signing it out
// when the owner asks.
func (s *Server) loginRemoveProfile(w http.ResponseWriter, r *http.Request) {
	if !s.loginOwner(w, r) {
		return
	}
	l := s.Logins
	id := r.PathValue("id")
	a, ok := l.account(id)
	if !ok || !a.Removable || l.RemoveProfile == nil {
		backToLogins(w, r, "そのプロファイルは、ここからは外せません。")
		return
	}
	if r.PostFormValue("confirm") != id {
		backToLogins(w, r, "外すときは、確かめのためにプロファイルの名前を入力してください。")
		return
	}
	if j := l.job(id); j != nil {
		j.cancel()
	}
	if err := l.RemoveProfile(r.Context(), id, r.PostFormValue("logout") != ""); err != nil {
		backToLogins(w, r, "プロファイルを外せませんでした: "+err.Error())
		return
	}
	l.mu.Lock()
	delete(l.checked, id)
	delete(l.jobs, id)
	l.mu.Unlock()
	backToLogins(w, r, "プロファイル「"+id+"」を外しました。")
}

// billingNote tells the owner the billing guessed from the name, and where
// to change it when the guess is wrong.
func billingNote(billing string) string {
	word := map[string]string{"flat": "定額", "metered": "従量課金"}[billing]
	if word == "" {
		return ""
	}
	return "課金は、IDから" + word + "と見ました。違うときは、logins.jsonのbillingを直してください。"
}
