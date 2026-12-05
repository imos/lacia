package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/imos/lacia-system/internal/effect/network"
)

func TestBrowserPageShowsTheScreen(t *testing.T) {
	store, _ := setup(t)
	without, err := (&Server{Store: store}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	without.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(rec.Body.String(), `href="/browser"`) {
		t.Error("the menu links to a browser that is not set up")
	}

	screen := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "screen "+r.URL.Path) })
	h, err := (&Server{Store: store, BrowserScreen: screen, BrowserScreenStart: BrowserScreenPath + "index.html?autoconnect=true&x=1"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/browser", nil))
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, `<iframe src="/browser/screen/index.html?autoconnect=true&amp;x=1"`) || !strings.Contains(body, `href="/browser"`) {
		t.Fatalf("browser page = %d\n%s", rec.Code, body)
	}
	// app.js scales the frame inside this box on a narrow screen.
	if body := rec.Body.String(); !strings.Contains(body, `<div class="browser-frame"><iframe`) || !strings.Contains(body, `data-browser-fit="fit"`) || !strings.Contains(body, `data-browser-fit="actual"`) {
		t.Fatalf("browser page lacks the frame box or the size buttons\n%s", body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/browser/screen/index.html", nil))
	if rec.Body.String() != "screen /browser/screen/index.html" {
		t.Fatalf("screen = %q", rec.Body.String())
	}
}

func TestBrowserScreenWebSocketPassesTheGuard(t *testing.T) {
	screen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.Write(r.Context(), websocket.MessageBinary, []byte("hello"))
	}))
	defer screen.Close()
	proxy, _, err := network.LocalScreen(screen.URL, BrowserScreenPath)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := setup(t)
	h, err := (&Server{Store: store, BrowserScreen: proxy}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+BrowserScreenPath, &websocket.DialOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		t.Fatalf("websocket through the guard: %v", err)
	}
	defer c.CloseNow()
	if _, data, err := c.Read(ctx); err != nil || string(data) != "hello" {
		t.Fatalf("read %q, %v", data, err)
	}
}
