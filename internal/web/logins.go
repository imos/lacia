package web

import (
	"bufio"
	"context"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/entra"
)

// Logins is the page /logins, where the owner signs the tools of this
// machine in from the web: GitHub, Codex, Claude Code, and the company
// account in the nearby browser. Nil hides the page.
type Logins struct {
	// Accounts lists the logins; it is asked on every page, so that a
	// profile added to the list shows without a restart.
	Accounts func() []LoginAccount
	// AddProfile and RemoveProfile change the list of profiles. Nil hides
	// the forms.
	// AddProfile returns the billing it guessed for the profile, "flat" or
	// "metered".
	AddProfile    func(context.Context, NewLoginProfile) (billing string, err error)
	RemoveProfile func(ctx context.Context, name string, logout bool) error
	// Browser is the DevTools port of the nearby browser; empty hides the
	// company account. SSOStart is the first page opened to sign in, and
	// SSOHint the address filled in at first.
	Browser, SSOStart, SSOHint string

	mu       sync.Mutex
	jobs     map[string]*loginJob
	checked  map[string]checkedStatus
	sso      *entra.Session
	ssoEmail string
}

// LoginAccount is one login the page shows and starts.
type LoginAccount struct {
	ID, Group, Title string
	// Missing says why the login cannot be started, such as the command
	// not being installed. It is asked each time: a tool may be installed
	// while the server runs.
	Missing func() string
	// Check reports whether the login is signed in.
	Check func(context.Context) (bool, error)
	// Start makes the command that signs in. After runs once it succeeds.
	Start func(context.Context) (*program.Cmd, error)
	After func(context.Context) error
	// Link is the page where the owner types the code shown.
	Link string
	// Removable is a profile the owner added, which the page may take out.
	Removable bool
}

// NewLoginProfile is what the page asks to add a profile: the kind, and
// the whole name ("codex-team"), which the page fills with the kind at first.
type NewLoginProfile struct {
	Kind, Name string
}

type checkedStatus struct {
	at       time.Time
	signedIn bool
	err      error
}

const (
	loginJobLimit   = 10 * time.Minute
	loginSSOLimit   = 5 * time.Minute
	loginStatusKeep = time.Minute
	loginLines      = 40
)

// loginJob is one running sign-in command. Its output stays in memory.
type loginJob struct {
	mu     sync.Mutex
	lines  []string
	stdin  io.WriteCloser
	done   bool
	failed bool
	note   string
	cancel context.CancelFunc
}

var (
	ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	loginURL   = regexp.MustCompile(`https://[^\s"'<>]+`)
	loginCode  = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4,6}\b`)
)

func (j *loginJob) add(line string) {
	line = strings.TrimRight(ansiEscape.ReplaceAllString(line, ""), " \t")
	if strings.TrimSpace(line) == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.lines = append(j.lines, line); len(j.lines) > loginLines {
		j.lines = j.lines[len(j.lines)-loginLines:]
	}
}

func (j *loginJob) finish(failed bool, note string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.done, j.failed, j.note = true, failed, note
}

func (l *Logins) accounts() []LoginAccount {
	if l.Accounts == nil {
		return nil
	}
	return l.Accounts()
}

func (l *Logins) account(id string) (LoginAccount, bool) {
	for _, a := range l.accounts() {
		if a.ID == id {
			return a, true
		}
	}
	return LoginAccount{}, false
}

// start runs the account's sign-in command, unless one is running.
func (l *Logins) start(a LoginAccount) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.jobs == nil {
		l.jobs = map[string]*loginJob{}
	}
	if j := l.jobs[a.ID]; j != nil && !j.done {
		return ""
	}
	if missing := a.missing(); missing != "" {
		return missing
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginJobLimit)
	cmd, err := a.Start(ctx)
	if err != nil {
		cancel()
		return err.Error()
	}
	j := &loginJob{cancel: cancel}
	out, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	if j.stdin, err = cmd.StdinPipe(); err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return "ログインのコマンドを起動できませんでした: " + err.Error()
	}
	l.jobs[a.ID] = j
	go func() {
		scan := bufio.NewScanner(out)
		scan.Split(splitLines)
		for scan.Scan() {
			j.add(scan.Text())
		}
	}()
	go l.wait(a, j, cmd, w, ctx)
	return ""
}

func (l *Logins) wait(a LoginAccount, j *loginJob, cmd *program.Cmd, w *io.PipeWriter, ctx context.Context) {
	defer j.cancel()
	err := cmd.Wait()
	w.Close()
	switch {
	case ctx.Err() != nil:
		j.finish(true, "ログインを止めました。")
	case err != nil:
		j.finish(true, "ログインのコマンドが失敗しました: "+err.Error())
	case a.After != nil:
		if err := a.After(ctx); err != nil {
			j.finish(true, "ログインのあとの設定に失敗しました: "+err.Error())
			break
		}
		j.finish(false, "ログインが済みました。")
	default:
		j.finish(false, "ログインが済みました。")
	}
	l.mu.Lock()
	delete(l.checked, a.ID)
	l.mu.Unlock()
}

// splitLines splits at a carriage return too, which progress lines use.
func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (l *Logins) job(id string) *loginJob {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.jobs[id]
}

// statuses checks every account at once, keeping answers for a minute.
func (l *Logins) statuses(ctx context.Context) map[string]checkedStatus {
	out := map[string]checkedStatus{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, a := range l.accounts() {
		l.mu.Lock()
		c, ok := l.checked[a.ID]
		l.mu.Unlock()
		if ok && time.Since(c.at) < loginStatusKeep || a.missing() != "" {
			out[a.ID] = c
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			signedIn, err := a.Check(ctx)
			c := checkedStatus{at: time.Now(), signedIn: signedIn, err: err}
			mu.Lock()
			out[a.ID] = c
			mu.Unlock()
			l.mu.Lock()
			if l.checked == nil {
				l.checked = map[string]checkedStatus{}
			}
			l.checked[a.ID] = c
			l.mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func (a LoginAccount) missing() string {
	if a.Missing == nil {
		return ""
	}
	return a.Missing()
}
