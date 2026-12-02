package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/request"
)

func TestWebOwnerUsesTheExistingHTTPSLogin(t *testing.T) {
	for _, tc := range []struct {
		name                string
		anonymous, signedIn int
		cookie              string
		endpoint, task      string
		code                int
		verified            bool
	}{
		{"chat", 302, 200, "session=valid", "/chat", "", 204, true},
		{"task request", 302, 200, "session=valid", "/requests", "T1002", 303, true},
		{"expired", 302, 302, "session=expired", "/chat", "", 204, false},
		{"public gateway", 200, 200, "session=valid", "/chat", "", 204, false},
		{"no session", 302, 200, "", "/chat", "", 204, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "HEAD" || r.URL.Path != "/chat" || r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected verification request: %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Cookie") == "" {
					w.WriteHeader(tc.anonymous)
				} else {
					w.Header().Set("Location", "/after-login")
					w.WriteHeader(tc.signedIn)
				}
			}))
			defer proxy.Close()
			store, _ := setup(t)
			queue, err := request.Open(testDir(t, t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{Store: store, Requests: queue, Site: proxy.URL, WebOwnerAuth: true}
			handler, err := s.Handler()
			if err != nil {
				t.Fatal(err)
			}
			s.ownerWebGate.client.Transport = proxy.Client().Transport
			form := url.Values{"id": {"chat-abcdef1234"}, "text": {"ブラウザーからの本文"}, "async": {"1"}, "task": {tc.task}}
			r := httptest.NewRequest("POST", proxy.URL+tc.endpoint, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", proxy.URL)
			if tc.cookie != "" {
				r.Header.Set("Cookie", tc.cookie)
			}
			r.Header.Set("Authorization", "not passed to the probe")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code != tc.code {
				t.Fatalf("response = %d, want %d", rec.Code, tc.code)
			}
			got := queue.Recent(10, "", false)
			if tc.verified {
				if len(got) != 1 || !got[0].WebOwner || got[0].TaskID != tc.task {
					t.Fatalf("verified request = %+v", got)
				}
			} else if len(got) != 1 || got[0].WebOwner {
				t.Fatalf("unverified request acquired authority or failed to queue: %+v", got)
			}
		})
	}
}

func TestBrowserOwnerFlagCannotBeSetThroughRequestJSON(t *testing.T) {
	_, queue, h := chatServer(t)
	body := `{"id":"cli-abcdef1234","text":"試験","source":"Web","web_owner":true}`
	r := httptest.NewRequest("POST", "/api/requests", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	got := queue.Recent(10, "", false)
	if w.Code != 201 || len(got) != 1 || got[0].WebOwner {
		t.Fatalf("API response = %d, requests = %+v", w.Code, got)
	}
}

func TestLoopbackHTTPKeepsDirectWebRequests(t *testing.T) {
	for _, tc := range []struct {
		name, listener, site, target, peer, origin string
		enable                                     bool
		code                                       int
		owner                                      bool
	}{
		{"default localhost", "127.0.0.1:10148", "", "http://localhost:10148", "127.0.0.1:52311", "http://localhost:10148", false, 204, true},
		{"explicit localhost", "localhost:10148", "http://localhost:10148", "http://localhost:10148", "127.0.0.1:52311", "http://localhost:10148", true, 204, true},
		{"ipv6 loopback", "[::1]:10148", "http://[::1]:10148", "http://[::1]:10148", "[::1]:52311", "http://[::1]:10148", false, 204, true},
		{"forward into remote server", "0.0.0.0:8080", "https://work.example", "http://127.0.0.1:18190", "127.0.0.1:50222", "", true, 204, false},
		{"local listener with a public site", "127.0.0.1:10148", "https://work.example", "http://localhost:10148", "127.0.0.1:50222", "", false, 204, false},
		{"unexpected peer", "localhost:10148", "", "http://localhost:10148", "192.0.2.10:50222", "", false, 204, false},
		{"different origin", "127.0.0.1:10148", "", "http://localhost:10148", "127.0.0.1:52311", "https://localhost:10148", false, 403, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := setup(t)
			queue, err := request.Open(testDir(t, t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{Store: store, Requests: queue, ListenAddr: tc.listener, Site: tc.site, WebOwnerAuth: tc.enable}
			handler, err := s.Handler()
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", tc.target+"/chat", strings.NewReader("id=chat-1234abcd&text=localhost&async=1"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", tc.origin)
			r.RemoteAddr = tc.peer
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code != tc.code {
				t.Fatalf("response = %d, want %d", rec.Code, tc.code)
			}
			got, queued := queue.Get("chat-1234abcd")
			if queued != (tc.code == 204) || got.WebOwner != tc.owner {
				t.Fatalf("queued = %t, owner = %t", queued, got.WebOwner)
			}
		})
	}
}

func TestALBObservationDoesNotAuthorizeAChat(t *testing.T) {
	store, _ := setup(t)
	queue, err := request.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Store: store, Requests: queue, Site: "https://work.example",
		WebOwnerALBObserve: `{"region":"ap-northeast-1","client":"test-client","issuer":"https://issuer.example/","email":"owner@example.com","message_sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`,
	}
	handler, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", s.Site+"/chat", strings.NewReader("id=chat-1234abcd&text=normal+chat&async=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", s.Site)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	got, queued := queue.Get("chat-1234abcd")
	if rec.Code != 204 || !queued || got.WebOwner {
		t.Fatalf("response = %d, queued = %t, owner = %t", rec.Code, queued, got.WebOwner)
	}
}
