package network

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestLocalScreenPassesOnBelowThePrefix(t *testing.T) {
	var got *http.Request
	screen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, "screen")
	}))
	defer screen.Close()
	h, start, err := LocalScreen(screen.URL, "/browser/screen/")
	if err != nil {
		t.Fatal(err)
	}
	if start != "/browser/screen/" {
		t.Errorf("start = %q", start)
	}
	req := httptest.NewRequest("GET", "/browser/screen/js/Client.js?x=1", nil)
	// What a sign-in proxy in front adds stays here, whatever its name.
	req.Header.Set("Cookie", "SessionCookie=secret")
	req.Header.Set("X-Amzn-Oidc-Data", "token")
	req.Header.Set("Authorization", "Bearer token")
	req.Header.Set("X-Forwarded-Email", "owner@example.com")
	req.Header.Set("Origin", "https://lacia.example.test")
	req.Header.Set("Sec-WebSocket-Protocol", "binary")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Body.String() != "screen" || got == nil {
		t.Fatalf("response = %q", rec.Body.String())
	}
	if got.URL.Path != "/js/Client.js" || got.URL.RawQuery != "x=1" {
		t.Errorf("forwarded to %s", got.URL)
	}
	for _, name := range []string{"Cookie", "X-Amzn-Oidc-Data", "Authorization", "X-Forwarded-Email", "X-Forwarded-For"} {
		if got.Header.Get(name) != "" {
			t.Errorf("%s was passed on: %v", name, got.Header)
		}
	}
	if got.Header.Get("Sec-WebSocket-Protocol") != "binary" {
		t.Errorf("the WebSocket header was dropped: %v", got.Header)
	}
	if u, _ := url.Parse(screen.URL); got.Header.Get("Origin") != "http://"+u.Host {
		t.Errorf("origin = %q", got.Header.Get("Origin"))
	}
}

// The page that shows the screen may be named with its path and query;
// requests still go to the same server.
func TestLocalScreenStartsAtThePageNamed(t *testing.T) {
	var path string
	screen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { path = r.URL.Path }))
	defer screen.Close()
	h, start, err := LocalScreen(screen.URL+"/index.html?path=/s/&autoconnect=true", "/s/")
	if err != nil {
		t.Fatal(err)
	}
	if start != "/s/index.html?path=/s/&autoconnect=true" {
		t.Errorf("start = %q", start)
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/s/websockify", nil))
	if path != "/websockify" {
		t.Errorf("forwarded to %q", path)
	}
}

func TestLocalScreenTakesLoopbackOnly(t *testing.T) {
	for _, target := range []string{"http://10.0.0.1:14500", "http://example.com:14500", "https://127.0.0.1:1", "ws://127.0.0.1:1", "http://user@127.0.0.1:1", "/index.html"} {
		if _, _, err := LocalScreen(target, "/s/"); err == nil {
			t.Errorf("%s was accepted", target)
		}
	}
}
