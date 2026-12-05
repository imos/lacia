package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

func loginServer(t *testing.T, accounts ...LoginAccount) http.Handler {
	t.Helper()
	store, _ := setup(t)
	h, err := (&Server{Store: store, ListenAddr: "127.0.0.1:10148", Logins: &Logins{Accounts: func() []LoginAccount { return accounts }}}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func ownerRequest(method, target string, form url.Values) *http.Request {
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	r.RemoteAddr, r.Host = "127.0.0.1:50000", "127.0.0.1:10148"
	return r
}

func TestLoginShowsTheCodeAndTakesInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in command is a /bin/sh script")
	}
	done := make(chan struct{})
	a := LoginAccount{ID: "tool", Group: "道具", Title: "道具",
		Check: func(context.Context) (bool, error) { return false, nil },
		Start: func(ctx context.Context) (*program.Cmd, error) {
			return program.Sh().Command(ctx, "-c", `printf '\033[94mhttps://example.com/device\033[0m\rcode ABCD-EFGH2\n'; read line; echo "got:$line"`), nil
		},
		After: func(context.Context) error { close(done); return nil },
	}
	h := loginServer(t, a)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("POST", "/logins/tool/start", url.Values{}))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	var body string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, ownerRequest("GET", "/logins", nil))
		if body = rec.Body.String(); strings.Contains(body, "ABCD-EFGH2") {
			break
		}
	}
	if !strings.Contains(body, `<strong>ABCD-EFGH2</strong>`) || !strings.Contains(body, `<a href="https://example.com/device"`) || strings.Contains(body, "\x1b") {
		t.Fatalf("page does not show the code and the link:\n%s", body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("POST", "/logins/tool/input", url.Values{"line": {"xyz"}}))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the command did not finish after the input")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("GET", "/logins", nil))
	if !strings.Contains(rec.Body.String(), "got:xyz") {
		t.Errorf("the input did not reach the command:\n%s", rec.Body)
	}
}

func TestLoginsNeedTheOwner(t *testing.T) {
	h := loginServer(t, LoginAccount{ID: "tool", Missing: func() string { return "ありません" }})
	for _, r := range []*http.Request{httptest.NewRequest("GET", "/logins", nil), httptest.NewRequest("POST", "/logins/tool/start", nil)} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", r.Method, r.URL.Path, rec.Code)
		}
	}
	// Without a nearby browser, the company account is not offered.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("GET", "/logins", nil))
	if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Contains(body, "会社のアカウント") || !strings.Contains(body, "ありません") {
		t.Errorf("page = %d\n%s", rec.Code, body)
	}
}

// A profile added from the page shows at once and its login starts; one
// added by the owner can be taken out after the name is typed.
func TestLoginProfilesAreAddedAndTakenOut(t *testing.T) {
	var accounts []LoginAccount
	removed := ""
	store, _ := setup(t)
	logins := &Logins{Accounts: func() []LoginAccount { return accounts }}
	logins.AddProfile = func(_ context.Context, p NewLoginProfile) (string, error) {
		if p.Kind != "codex" || p.Name != "codex-team" {
			t.Errorf("added %+v", p)
		}
		accounts = append(accounts, LoginAccount{ID: p.Name, Group: "Codex", Title: p.Name, Removable: true,
			Missing: func() string { return "入っていません" }})
		return "metered", nil
	}
	logins.RemoveProfile = func(_ context.Context, name string, logout bool) error {
		removed = name
		if !logout {
			t.Error("the owner asked to sign out first")
		}
		return nil
	}
	h, err := (&Server{Store: store, ListenAddr: "127.0.0.1:10148", Logins: logins}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("GET", "/logins", nil))
	if body := rec.Body.String(); !strings.Contains(body, `<label for="profile-id">ID</label>`) || !strings.Contains(body, `name="id" value="codex"`) ||
		strings.Contains(body, `name="billing"`) || strings.Contains(body, `name="label"`) {
		t.Fatalf("the form asks more than the kind and the ID, or not with the kind filled in:\n%s", body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("POST", "/logins/profiles", url.Values{"kind": {"codex"}, "id": {" codex-team "}}))
	if location := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.Contains(location, url.QueryEscape("codex-team")) ||
		!strings.Contains(location, url.QueryEscape("従量課金")) {
		t.Fatalf("add = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("GET", "/logins", nil))
	if body := rec.Body.String(); !strings.Contains(body, "codex-team") || !strings.Contains(body, `action="/logins/codex-team/remove"`) {
		t.Fatalf("the added profile is not shown:\n%s", body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("POST", "/logins/codex-team/remove", url.Values{"logout": {"1"}, "confirm": {"codex"}}))
	if removed != "" {
		t.Fatal("took the profile out without the name typed")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerRequest("POST", "/logins/codex-team/remove", url.Values{"logout": {"1"}, "confirm": {"codex-team"}}))
	if removed != "codex-team" {
		t.Fatalf("remove = %d, removed %q", rec.Code, removed)
	}
}
