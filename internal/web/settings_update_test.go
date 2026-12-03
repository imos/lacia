package web

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/calendar"
	"github.com/imos/lacia-system/internal/gcal"
)

const desktopUpdateFixture = `{"installed":{"client_id":"new-id","client_secret":"new-secret","token_uri":"http://unexpected.invalid/token"}}`

func calendarUpdateTestRequest(t *testing.T, site, account, confirm, fixture string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	for key, value := range map[string]string{"account": account, "confirm": confirm} {
		if err := m.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	file, err := m.CreateFormFile("client_file", "client.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(fixture)); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", site+"/settings/calendar/connect", &body)
	r.Header.Set("Content-Type", m.FormDataContentType())
	r.Header.Set("Origin", site)
	return r
}

func calendarUpdateCallback(t *testing.T, h http.Handler, state, query string, local bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "http://127.0.0.1:18300/oauth/google/callback?state="+state+"&"+query, nil)
	if local {
		r.RemoteAddr = "127.0.0.1:45678"
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestCalendarClientUpdate(t *testing.T) {
	account := calendar.Scope[0].Account
	previous := gcal.Credential{ClientID: "old-id", ClientSecret: "old-secret", RefreshToken: "old-token", GrantedScope: gcal.Scope, Connected: "old-time"}
	for _, tc := range []struct {
		name, fixture, confirm, callback string
		remoteStart, remoteCallback      bool
		crossSite                        bool
		wrongOwner, noEvents, losesScope bool
		conflict                         bool
		status                           int
		changed                          bool
	}{
		{name: "owner uploads and consents", confirm: "replace", callback: "code=new-code", status: 303, changed: true},
		{name: "cross-site request", confirm: "replace", crossSite: true, status: 403},
		{name: "foreign start", confirm: "replace", remoteStart: true, status: 403},
		{name: "foreign callback", confirm: "replace", callback: "code=new-code", remoteCallback: true, status: 403},
		{name: "explicit confirmation required", status: 400},
		{name: "oversized", fixture: strings.Repeat("x", calendarClientFormLimit), confirm: "replace", status: 400},
		{name: "local server rejects web JSON", fixture: `{"web":{"client_id":"new-id","client_secret":"new-secret"}}`, confirm: "replace", status: 400},
		{name: "same client verifies existing grant", fixture: strings.Replace(desktopUpdateFixture, "new-id", "old-id", 1), confirm: "replace", status: 303, changed: true},
		{name: "same client missing scope needs consent", fixture: strings.Replace(desktopUpdateFixture, "new-id", "old-id", 1), confirm: "replace", losesScope: true, status: 303},
		{name: "Google consent denied", confirm: "replace", callback: "error=access_denied", status: 303},
		{name: "wrong Google account", confirm: "replace", callback: "code=new-code", wrongOwner: true, status: 303},
		{name: "shared calendar no longer readable", confirm: "replace", callback: "code=new-code", noEvents: true, status: 303},
		{name: "refresh insufficient scope", confirm: "replace", callback: "code=new-code", losesScope: true, status: 303},
		{name: "registration changed during consent", confirm: "replace", callback: "code=new-code", conflict: true, status: 303},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := testCalendarUpdateGoogle(t, account, tc.wrongOwner, tc.noEvents, tc.losesScope)
			store, _ := setup(t)
			creds := credentials(t)
			if err := creds.Put(account, previous); err != nil {
				t.Fatal(err)
			}
			connected := 0
			cal := &Calendars{Store: creds, Local: "http://127.0.0.1:18300", ClientID: "managed-id", ClientSecret: "managed-secret",
				Client:    &gcal.Client{Endpoints: gcal.Endpoints{Auth: fake.URL + "/auth", Token: fake.URL + "/token", API: fake.URL + "/api"}},
				Connected: func() { connected++ }}
			shared := calendar.Scope[1]
			cal.Readers = func() map[[2]string]string {
				return map[[2]string]string{{shared.Account, shared.CalendarID}: account}
			}
			h, err := (&Server{Store: store, ListenAddr: "127.0.0.1:18300", Calendars: cal}).Handler()
			if err != nil {
				t.Fatal(err)
			}
			fixture := tc.fixture
			if fixture == "" {
				fixture = desktopUpdateFixture
			}
			req := calendarUpdateTestRequest(t, cal.Local, account, tc.confirm, fixture)
			if !tc.remoteStart {
				req.RemoteAddr = "127.0.0.1:45678"
			}
			if tc.crossSite {
				req.Header.Set("Origin", "https://other.example.invalid")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			target, _ := url.Parse(rec.Header().Get("Location"))
			state := target.Query().Get("state")
			if tc.callback != "" {
				if state == "" {
					t.Fatalf("consent was not started: %d", rec.Code)
				}
				if got, _ := creds.Get(account); got != previous {
					t.Fatal("active connection changed before consent")
				}
				if tc.conflict {
					if err := creds.CompareAndRemove(account, previous); err != nil {
						t.Fatal(err)
					}
				}
				rec = calendarUpdateCallback(t, h, state, tc.callback, !tc.remoteCallback)
			}
			if rec.Code != tc.status || strings.Contains(rec.Body.String()+rec.Header().Get("Location"), "new-secret") {
				t.Fatalf("unexpected HTTP status or credential disclosed: status %d", rec.Code)
			}
			got, ok := creds.Get(account)
			switch {
			case tc.changed:
				if !ok || !got.UpdatedClient || connected != 1 || got.ClientSecret != "new-secret" {
					t.Fatal("newly authorized connection was not saved")
				}
				wantID, wantToken := "new-id", "new-token"
				if state == "" {
					wantID, wantToken = previous.ClientID, previous.RefreshToken
				}
				if got.ClientID != wantID || got.RefreshToken != wantToken || cal.ClientID != "managed-id" {
					t.Fatal("the wrong client-token pair was saved or local settings changed")
				}
				r := httptest.NewRequest("POST", "http://127.0.0.1:18300/settings/calendar/connect", strings.NewReader(url.Values{"account": {account}}.Encode()))
				r.RemoteAddr = "127.0.0.1:45678"
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				reconnect := httptest.NewRecorder()
				h.ServeHTTP(reconnect, r)
				to, _ := url.Parse(reconnect.Header().Get("Location"))
				if to.Query().Get("client_id") != wantID {
					t.Fatal("reauthorization did not remember the updated client")
				}
			case tc.conflict:
				if ok || connected != 0 {
					t.Fatal("late callback restored a disconnected account")
				}
			default:
				if !ok || got != previous || connected != 0 {
					t.Fatal("active connection changed after unsuccessful update")
				}
				if tc.name == "same client missing scope needs consent" && state == "" {
					t.Fatal("missing permission did not require reauthorization")
				}
			}
		})
	}
}

func testCalendarUpdateGoogle(t *testing.T, account string, wrongOwner, noEvents, losesScope bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		response := map[string]string{"access_token": "candidate-access", "scope": gcal.Scope}
		if r.Form.Get("client_secret") != "new-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "new-code" || r.Form.Get("client_id") != "new-id" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			response["refresh_token"] = "new-token"
		case "refresh_token":
			id, token := r.Form.Get("client_id"), r.Form.Get("refresh_token")
			if (id != "new-id" || token != "new-token") && (id != "old-id" || token != "old-token") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if losesScope {
				response["scope"] = gcal.ScopeEvents
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(response)
	})
	mux.HandleFunc("GET /api/calendars/primary", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer candidate-access" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id := account
		if wrongOwner {
			id = "other@example.invalid"
		}
		json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
	mux.HandleFunc("GET /api/calendars/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		if (noEvents && r.PathValue("id") == calendar.Scope[1].CalendarID) || r.Header.Get("Authorization") != "Bearer candidate-access" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"accessRole": "reader"})
	})
	fake := httptest.NewServer(mux)
	t.Cleanup(fake.Close)
	return fake
}

func TestCalendarClientUpdateWithWebOwner(t *testing.T) {
	account := calendar.Scope[0].Account
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "HEAD" || r.URL.Path != "/chat" {
			t.Error("unexpected owner check")
		}
		if r.Header.Get("Cookie") != "session=owner" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()
	store, _ := setup(t)
	creds := credentials(t)
	fake := testCalendarUpdateGoogle(t, account, false, false, false)
	srv := &Server{Store: store, Site: proxy.URL, ListenAddr: "127.0.0.1:18300", WebOwnerAuth: true,
		Calendars: &Calendars{Store: creds, Site: proxy.URL, Client: &gcal.Client{Endpoints: gcal.Endpoints{
			Auth: fake.URL + "/auth", Token: fake.URL + "/token", API: fake.URL + "/api"}}}}
	h, err := srv.Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv.ownerWebGate.client.Transport = proxy.Client().Transport
	webConfig := `{"web":{"client_id":"new-id","client_secret":"new-secret","redirect_uris":["` + proxy.URL + `/oauth/google/callback"]}}`
	for _, tc := range []struct {
		name, cookie, fixture string
		status                int
	}{
		{"signed in", "session=owner", webConfig, http.StatusSeeOther},
		{"signed out", "", webConfig, http.StatusForbidden},
		{"redirect mismatch", "session=owner", strings.Replace(webConfig, "/oauth/google/callback", "/elsewhere", 1), http.StatusBadRequest},
		{"desktop client", "session=owner", desktopUpdateFixture, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := calendarUpdateTestRequest(t, proxy.URL, account, "replace", tc.fixture)
			r.Header.Set("Cookie", tc.cookie)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.status {
				t.Fatalf("HTTP status = %d, want %d", rec.Code, tc.status)
			}
			if tc.status == http.StatusSeeOther {
				to, _ := url.Parse(rec.Header().Get("Location"))
				q := to.Query()
				if q.Get("redirect_uri") != proxy.URL+"/oauth/google/callback" || q.Get("state") == "" {
					t.Fatal("signed-in request did not begin authorization")
				}
				r := httptest.NewRequest("GET", proxy.URL+"/oauth/google/callback?code=new-code&state="+q.Get("state"), nil)
				r.Header.Set("Cookie", tc.cookie)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				if cred, ok := creds.Get(account); rec.Code != http.StatusSeeOther || !ok || !cred.UpdatedClient {
					t.Fatal("signed-in callback did not complete the update")
				}
			}
		})
	}
}
