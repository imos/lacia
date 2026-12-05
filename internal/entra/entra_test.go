package entra

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePage plays the screens in order: a click moves to the next one.
type fakePage struct {
	mu      sync.Mutex
	screens []screen
	typed   []string // "url|text"
	focused string
}

func (p *fakePage) current() screen {
	if len(p.screens) == 0 {
		return screen{URL: "https://myapps.microsoft.com/", Kind: "away"}
	}
	return p.screens[0]
}

func (p *fakePage) Eval(_ context.Context, script string, out any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var v any
	switch {
	case script == readScreen:
		v = p.current()
	case strings.Contains(script, "e.focus()"):
		// The script itself refuses other hosts; the fake does the same.
		ok := strings.HasPrefix(p.current().URL, LoginHost)
		p.focused = p.current().URL
		v = ok
	default: // clicks
		if len(p.screens) > 0 {
			p.screens = p.screens[1:]
		}
		v = true
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func (p *fakePage) Type(_ context.Context, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.typed = append(p.typed, p.focused+"|"+text)
	return nil
}

func run(t *testing.T, p *fakePage, during func(*Session)) Status {
	t.Helper()
	s := NewSession()
	s.Poll = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { s.Run(ctx, p, "a@example.com", "secret"); close(done) }()
	if during != nil {
		during(s)
	}
	<-done
	return s.Status()
}

const login = LoginHost + "common/oauth2/authorize"

func TestSignInWithNumber(t *testing.T) {
	p := &fakePage{screens: []screen{
		{URL: login, Kind: "email"},
		{URL: login, Kind: "password"},
		{URL: login, Kind: "number", Number: "42"},
	}}
	s := NewSession()
	s.Poll = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { s.Run(ctx, p, "a@example.com", "secret"); close(done) }()
	for s.Status().Number != "42" {
		time.Sleep(time.Millisecond)
	}
	// The owner approves: the page moves on to "stay signed in", then away.
	p.mu.Lock()
	p.screens = []screen{{URL: login, Kind: "stay"}}
	p.mu.Unlock()
	<-done
	st := s.Status()
	if !st.Done || st.Running {
		t.Fatalf("status = %+v, want done", st)
	}
	want := []string{login + "|a@example.com", login + "|secret"}
	if strings.Join(p.typed, ",") != strings.Join(want, ",") {
		t.Errorf("typed %q, want %q", p.typed, want)
	}
}

func TestPasswordOnlyOnLoginHost(t *testing.T) {
	p := &fakePage{screens: []screen{{URL: "https://evil.example/login", Kind: "password"}}}
	st := run(t, p, nil)
	for _, typed := range p.typed {
		if strings.Contains(typed, "secret") {
			t.Fatalf("password typed into %q", typed)
		}
	}
	if !st.Handoff {
		t.Errorf("status = %+v, want a handoff", st)
	}
}

func TestWrongPasswordIsNotRetried(t *testing.T) {
	p := &fakePage{screens: []screen{{URL: login, Kind: "password"}, {URL: login, Kind: "password", Message: "Your password is incorrect."}}}
	st := run(t, p, nil)
	if !st.Failed || !strings.Contains(st.Message, "incorrect") {
		t.Errorf("status = %+v, want failed with the page's message", st)
	}
	n := 0
	for _, typed := range p.typed {
		if strings.HasSuffix(typed, "|secret") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("password typed %d times, want once", n)
	}
}

func TestOneTimeCode(t *testing.T) {
	p := &fakePage{screens: []screen{{URL: login, Kind: "code"}}}
	st := run(t, p, func(s *Session) {
		for !s.Status().NeedCode {
			time.Sleep(time.Millisecond)
		}
		s.Code(" 123456 ")
	})
	if !st.Done {
		t.Errorf("status = %+v, want done", st)
	}
	if len(p.typed) != 1 || p.typed[0] != login+"|123456" {
		t.Errorf("typed %q", p.typed)
	}
}

func TestUnknownScreenHandsOff(t *testing.T) {
	p := &fakePage{screens: []screen{{URL: login, Kind: "unknown"}}}
	if st := run(t, p, nil); !st.Handoff {
		t.Errorf("status = %+v, want a handoff", st)
	}
}

func TestFocusScriptChecksHost(t *testing.T) {
	if !strings.Contains(focus("input[name=passwd]"), "location.href.startsWith('"+LoginHost+"')") {
		t.Error("the focus script must refuse pages outside the sign-in host")
	}
}
