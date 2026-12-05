package entra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/imos/lacia-system/internal/effect/network"
)

// Browser is the DevTools port of the nearby browser (browser-cdp). Tabs it
// opens belong to its default context, the one the owner signed in to.
type Browser struct{ Base string }

type target struct {
	ID  string `json:"id"`
	URL string `json:"webSocketDebuggerUrl"`
}

func (b Browser) call(ctx context.Context, method, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(b.Base, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := network.Internet(15 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("そばのブラウザー（%s）に接続できません: %w", b.Base, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err == nil && res.StatusCode != http.StatusOK {
		err = fmt.Errorf("そばのブラウザー（%s）が%sに%dを返しました", b.Base, path, res.StatusCode)
	}
	return body, err
}

// Open opens address in a new tab and brings it to the front.
func (b Browser) Open(ctx context.Context, address string) (*Tab, error) {
	body, err := b.call(ctx, http.MethodPut, "/json/new?"+url.QueryEscape(address))
	if err != nil {
		return nil, err
	}
	var t target
	if err := json.Unmarshal(body, &t); err != nil || t.ID == "" || t.URL == "" {
		return nil, errors.New("そばのブラウザーが、開いたタブを知らせませんでした")
	}
	b.call(ctx, http.MethodGet, "/json/activate/"+url.PathEscape(t.ID))
	return &Tab{browser: b, id: t.ID, ws: t.URL}, nil
}

// Tab is one tab, driven through its DevTools WebSocket.
type Tab struct {
	browser Browser
	id, ws  string
	mu      sync.Mutex
	conn    *websocket.Conn
	next    int
}

func (t *Tab) send(ctx context.Context, method string, params any, result any) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == nil {
		conn, err := network.WebSocket(ctx, t.ws)
		if err != nil {
			return fmt.Errorf("そばのブラウザーのタブに接続できません: %w", err)
		}
		conn.SetReadLimit(8 << 20)
		t.conn = conn
	}
	t.next++
	id := t.next
	if err := wsjson.Write(ctx, t.conn, map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		var msg struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := wsjson.Read(ctx, t.conn, &msg); err != nil {
			return err
		}
		if msg.ID != id {
			continue // events and stale replies
		}
		if msg.Error != nil {
			return errors.New(msg.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(msg.Result, result)
	}
}

// Eval runs script in the page and decodes what it returns into out.
func (t *Tab) Eval(ctx context.Context, script string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := t.send(ctx, "Runtime.evaluate", map[string]any{"expression": script, "returnByValue": true}, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		return errors.New("ページの中の処理が失敗しました: " + r.Exception.Text)
	}
	return json.Unmarshal(r.Result.Value, out)
}

// Type types text into the element that has the focus, as keystrokes do.
// The text does not appear in any script.
func (t *Tab) Type(ctx context.Context, text string) error {
	return t.send(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}

// Front brings the tab to the front of the screen.
func (t *Tab) Front(ctx context.Context) error {
	_, err := t.browser.call(ctx, http.MethodGet, "/json/activate/"+url.PathEscape(t.id))
	return err
}

// Close closes the tab and the connection to it.
func (t *Tab) Close(ctx context.Context) {
	t.mu.Lock()
	if t.conn != nil {
		t.conn.Close(websocket.StatusNormalClosure, "")
		t.conn = nil
	}
	t.mu.Unlock()
	t.browser.call(ctx, http.MethodGet, "/json/close/"+url.PathEscape(t.id))
}

// Detach drops the connection and leaves the tab open.
func (t *Tab) Detach() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn != nil {
		t.conn.Close(websocket.StatusNormalClosure, "")
		t.conn = nil
	}
}
