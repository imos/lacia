// Package entra signs the nearby browser in to a Microsoft account (Entra
// ID) on the owner's behalf: it reads the sign-in page of
// login.microsoftonline.com screen by screen, types the address and the
// password the owner gave on the web page, and passes the second factor
// back to the owner. The password is typed once, only into a page of that
// host, and kept nowhere.
package entra

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// LoginHost is the only origin the password is typed into.
const LoginHost = "https://login.microsoftonline.com/"

// DefaultStart is opened when the settings name no page of their own.
const DefaultStart = "https://myapps.microsoft.com/"

// Page is a tab of the browser.
type Page interface {
	Eval(ctx context.Context, script string, out any) error
	Type(ctx context.Context, text string) error
}

// Status is what the web page shows of a sign-in.
type Status struct {
	Running  bool
	Message  string
	Number   string // the number to choose in the Authenticator app
	NeedCode bool   // a one-time code is asked for
	Done     bool
	Failed   bool
	Handoff  bool // the owner is to go on in the screen of the browser
}

// Session is one sign-in. Its methods are safe to call from the pages
// while Run goes on.
type Session struct {
	mu    sync.Mutex
	st    Status
	codes chan string
	// Poll is how often the page is read; tests shorten it.
	Poll time.Duration
}

func NewSession() *Session {
	return &Session{st: Status{Running: true, Message: "ログインの画面を開いています。"}, codes: make(chan string, 1), Poll: time.Second}
}

func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Session) set(change func(*Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.st)
}

// Code passes the one-time code the owner typed on the web page.
func (s *Session) Code(code string) bool {
	select {
	case s.codes <- strings.TrimSpace(code):
		return true
	default:
		return false
	}
}

type screen struct {
	URL     string `json:"url"`
	Kind    string `json:"kind"`
	Number  string `json:"number"`
	Message string `json:"message"`
}

const readScreen = `(() => {
  const u = location.href;
  const vis = s => { const e = document.querySelector(s); return e && e.offsetParent !== null ? e : null; };
  const text = s => { const e = vis(s); return e ? e.innerText.trim() : ''; };
  if (!u.startsWith('` + LoginHost + `')) return {url: u, kind: document.readyState === 'complete' ? 'away' : 'loading'};
  const err = text('#usernameError') || text('#passwordError') || text('#idTD_Error') || text('.alert-error');
  if (vis('#idRichContext_DisplaySign')) return {url: u, kind: 'number', number: text('#idRichContext_DisplaySign')};
  if (vis('input[name=otc]')) return {url: u, kind: 'code', message: err};
  if (vis('input[name=passwd]')) return {url: u, kind: 'password', message: err};
  if (vis('input[name=loginfmt]')) return {url: u, kind: 'email', message: err};
  if (vis('#KmsiCheckboxField') || vis('input[name=DontShowAgain]')) return {url: u, kind: 'stay'};
  if (vis('#tilesHolder') || vis('#otherTile')) return {url: u, kind: 'pick'};
  if (vis('#idDiv_SAOTCS_Proofs')) return {url: u, kind: 'choose'};
  if (vis('#idDiv_SAOTCAS_Title')) return {url: u, kind: 'approve', message: text('#idDiv_SAOTCAS_Description')};
  if (err) return {url: u, kind: 'error', message: err};
  return {url: u, kind: document.readyState === 'complete' ? 'unknown' : 'loading'};
})()`

// focus empties and focuses an input, only on the sign-in host.
func focus(selector string) string {
	return `(() => { if (!location.href.startsWith('` + LoginHost + `')) return false;
  const e = document.querySelector(` + quote(selector) + `); if (!e || e.offsetParent === null) return false;
  e.value = ''; e.dispatchEvent(new Event('input', {bubbles: true})); e.focus(); return document.activeElement === e; })()`
}

func click(selector string) string {
	return `(() => { const e = document.querySelector(` + quote(selector) + `); if (!e) return false; e.click(); return true; })()`
}

// pickAccount clicks the tile of the address, or "another account".
func pickAccount(email string) string {
	return `(() => { const want = ` + quote(strings.ToLower(email)) + `;
  for (const e of document.querySelectorAll('[data-test-id]')) {
    if ((e.getAttribute('data-test-id') || '').toLowerCase() === want || (e.innerText || '').toLowerCase().includes(want)) { e.click(); return true; }
  }
  const other = document.querySelector('#otherTile'); if (other) { other.click(); return true; } return false; })()`
}

const chooseMethod = `(() => { for (const v of ['PhoneAppNotification', 'PhoneAppOTP']) {
  const e = document.querySelector('[data-value="' + v + '"]'); if (e) { e.click(); return true; } } return false; })()`

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// driver holds what one run has done so far.
type driver struct {
	s        *Session
	page     Page
	email    string
	password string
	sawLogin bool
	sent     map[string]bool
	strange  int
	away     int
}

// Run signs in. It returns when the sign-in is done, has failed, or is
// handed to the owner, or when ctx ends. The page is left as it is; the
// caller closes or shows it according to the status.
func (s *Session) Run(ctx context.Context, page Page, email, password string) {
	d := &driver{s: s, page: page, email: strings.TrimSpace(email), password: password, sent: map[string]bool{}}
	defer func() { d.password = "" }()
	tick := time.NewTicker(s.Poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.finish(func(st *Status) {
				st.Handoff, st.Message = true, "時間内にログインを終えられませんでした。「ブラウザー」のページの画面で、続きを進めてください。"
			})
			return
		case <-tick.C:
		}
		var sc screen
		if err := page.Eval(ctx, readScreen, &sc); err != nil {
			continue // the page is moving to the next one
		}
		if d.step(ctx, sc) {
			return
		}
	}
}

// Fail ends the session before it ran, such as when no tab could be opened.
func (s *Session) Fail(message string) {
	s.finish(func(st *Status) { st.Failed, st.Message = true, message })
}

func (s *Session) finish(change func(*Status)) {
	s.set(func(st *Status) {
		st.Running, st.Number, st.NeedCode = false, "", false
		change(st)
	})
}

func (d *driver) fail(message string) bool {
	d.s.finish(func(st *Status) { st.Failed, st.Message = true, message })
	return true
}

func (d *driver) handoff(message string) bool {
	d.s.finish(func(st *Status) { st.Handoff, st.Message = true, message })
	return true
}

func (d *driver) say(message string) {
	d.s.set(func(st *Status) { st.Message, st.Number, st.NeedCode = message, "", false })
}

// step acts on one reading of the page. It reports whether the run ends.
func (d *driver) step(ctx context.Context, sc screen) bool {
	if sc.Kind != "unknown" {
		d.strange = 0
	}
	switch sc.Kind {
	case "loading":
		return false
	case "away":
		d.away++
		// The first page may sign in at once, or pass through other pages
		// before it reaches the sign-in.
		if d.sawLogin && d.away >= 3 || d.away >= 20 {
			d.s.finish(func(st *Status) { st.Done, st.Message = true, "ログインが済みました。" })
			return true
		}
		return false
	}
	d.sawLogin, d.away = true, 0
	switch sc.Kind {
	case "email":
		if d.sent["email"] {
			if sc.Message != "" {
				return d.fail("メールアドレスが受け付けられませんでした：" + sc.Message)
			}
			return false
		}
		d.sent["email"] = true
		d.say("メールアドレスを入力しています。")
		return d.enter(ctx, "input[name=loginfmt]", d.email, "#idSIButton9")
	case "pick":
		if !d.sent["pick"] {
			d.sent["pick"] = true
			var ok bool
			d.page.Eval(ctx, pickAccount(d.email), &ok)
		}
	case "password":
		if d.sent["password"] {
			if sc.Message != "" {
				return d.fail("パスワードが受け付けられませんでした：" + sc.Message + "　同じパスワードでは、もう試しません。")
			}
			return false
		}
		d.sent["password"] = true
		d.say("パスワードを入力しています。")
		password := d.password
		d.password = ""
		return d.enter(ctx, "input[name=passwd]", password, "#idSIButton9")
	case "number":
		d.s.set(func(st *Status) {
			st.Number, st.NeedCode = sc.Number, false
			st.Message = "スマートフォンのAuthenticatorに出た確認で、この番号を選んで承認してください。"
		})
	case "approve":
		d.say("スマートフォンのAuthenticatorに出た確認を承認してください。" + sc.Message)
	case "code":
		return d.code(ctx, sc)
	case "stay":
		if !d.sent["stay"] {
			d.sent["stay"] = true
			var ok bool
			d.page.Eval(ctx, click("#idSIButton9"), &ok)
		}
	case "choose":
		if d.sent["choose"] {
			return false
		}
		d.sent["choose"] = true
		var ok bool
		if d.page.Eval(ctx, chooseMethod, &ok); !ok {
			return d.handoff("この画面では、確認の方法を選べませんでした。「ブラウザー」のページの画面で、続きを進めてください。")
		}
	case "error":
		return d.fail("ログインの画面にエラーが出ました：" + sc.Message)
	default:
		if d.strange++; d.strange >= 10 {
			return d.handoff("わたしが見分けられない画面になりました。「ブラウザー」のページの画面で、続きを進めてください。")
		}
	}
	return false
}

// enter types text into an input of the sign-in page and presses the button.
func (d *driver) enter(ctx context.Context, input, text, button string) bool {
	var focused bool
	if err := d.page.Eval(ctx, focus(input), &focused); err != nil || !focused {
		return d.handoff("入力欄を見つけられなかったので、入力しませんでした。「ブラウザー」のページの画面で、続きを進めてください。")
	}
	if err := d.page.Type(ctx, text); err != nil {
		return d.fail("入力できませんでした: " + err.Error())
	}
	var ok bool
	d.page.Eval(ctx, click(button), &ok)
	return false
}

func (d *driver) code(ctx context.Context, sc screen) bool {
	if d.sent["code"] {
		if sc.Message != "" {
			return d.fail("確認のコードが受け付けられませんでした：" + sc.Message)
		}
		return false
	}
	d.s.set(func(st *Status) {
		st.NeedCode, st.Number = true, ""
		st.Message = "スマートフォンのAuthenticatorか、届いたメッセージにある確認のコードを入力してください。"
	})
	select {
	case <-ctx.Done():
		return false
	case code := <-d.s.codes:
		d.sent["code"] = true
		d.say("確認のコードを入力しています。")
		return d.enter(ctx, "input[name=otc]", code, "#idSubmit_SAOTCC_Continue")
	}
}
