package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/testrecords"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/wait"
	"github.com/imos/lacia-system/internal/web"
)

// kubectl answers for a fake cluster.
type kubectl struct {
	out, errOut string
	code        int
	err         error
	calls       [][]string
}

func (k *kubectl) exec(_ context.Context, _ program.Program, args ...string) (string, string, int, error) {
	k.calls = append(k.calls, args)
	return k.out, k.errOut, k.code, k.err
}

func TestLookReadsTheStateOfAJob(t *testing.T) {
	job := wait.Wait{Kind: wait.Job, Context: "cluster-a", Namespace: "ns", Name: "score-1"}
	cases := []struct {
		name string
		k    kubectl
		seen string
		in   string // expected in the detail
	}{
		{"complete", kubectl{out: `{"status":{"succeeded":1,"conditions":[{"type":"SuccessCriteriaMet","status":"True"},{"type":"Complete","status":"True"}]}}`}, wait.Succeeded, ""},
		{"failed", kubectl{out: `{"status":{"failed":3,"conditions":[{"type":"Failed","status":"True","reason":"BackoffLimitExceeded","message":"Job has reached the specified backoff limit"}]}}`}, wait.Failed, "BackoffLimitExceeded"},
		{"running", kubectl{out: `{"status":{"active":1}}`}, wait.Running, ""},
		{"retrying", kubectl{out: `{"status":{"active":1,"failed":2}}`}, wait.Running, "失敗したPodは2個"},
		{"held by the queue", kubectl{out: `{"spec":{"suspend":true},"status":{"conditions":[{"type":"Suspended","status":"True"}]}}`}, wait.Pending, "Suspended"},
		{"just created", kubectl{out: `{"status":{}}`}, wait.Pending, ""},
		{"deleted", kubectl{code: 1, errOut: `Error from server (NotFound): jobs.batch "score-1" not found`}, wait.Gone, ""},
		{"credentials expired", kubectl{code: 1, errOut: "error: You must be logged in to the server (Unauthorized)\nmore"}, wait.Unseen, "Unauthorized"},
		{"kubectl missing", kubectl{err: errors.New("exec: no such file")}, wait.Unseen, "no such file"},
		{"garbage", kubectl{out: "<html>"}, wait.Unseen, ""},
	}
	for _, c := range cases {
		w := &Watcher{Kubectl: "kubectl", Exec: c.k.exec}
		seen, detail := w.Look(context.Background(), job)
		if seen != c.seen || !strings.Contains(detail, c.in) {
			t.Errorf("%s: seen %q, detail %q", c.name, seen, detail)
		}
	}
	k := kubectl{out: `{"status":{}}`}
	(&Watcher{Kubectl: "kubectl", Exec: k.exec}).Look(context.Background(), job)
	if got := strings.Join(k.calls[0], " "); got != "--context cluster-a -n ns --request-timeout=20s get job score-1 -o json" {
		t.Fatalf("kubectl was called with: %s", got)
	}
}

func TestLookReadsTheFileThatMarksTheEnd(t *testing.T) {
	file := wait.Wait{Kind: wait.File, Context: "cluster-a", Namespace: "ns", Name: "deploy/workspace", Path: "/root/run 1/DONE"}
	cases := []struct {
		name string
		k    kubectl
		seen string
	}{
		{"not yet", kubectl{code: 7}, wait.Running},
		{"done", kubectl{out: "ok 600 lines\nsecond line"}, wait.Succeeded},
		{"empty file", kubectl{}, wait.Succeeded},
		{"failed", kubectl{out: "FAILED: out of memory"}, wait.Failed},
		{"pod not found", kubectl{code: 1, errOut: "Error from server (NotFound): pods not found"}, wait.Unseen},
	}
	for _, c := range cases {
		w := &Watcher{Kubectl: "kubectl", Exec: c.k.exec}
		if seen, _ := w.Look(context.Background(), file); seen != c.seen {
			t.Errorf("%s: seen %q", c.name, seen)
		}
		// The path is an argument of the script, never part of it.
		args := c.k.calls[0]
		if args[len(args)-1] != "/root/run 1/DONE" || strings.Contains(args[len(args)-3], "run 1") {
			t.Fatalf("%s: args = %q", c.name, args)
		}
	}
}

// server runs the real handlers over a task repository with one task.
func server(t *testing.T) (*task.Store, *wait.Store, *handover.Store, *httptest.Server) {
	t.Helper()
	store, err := task.Open(testrecords.Init(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	// The tests add the wait straight to its store, so the task is put
	// aside here the way registering a wait through the API would.
	item, err := store.Create(task.NewTask{Area: "work", Title: "計算を待つタスク"})
	if err != nil {
		t.Fatal(err)
	}
	testrecords.WaitWithoutCondition(t, store.Root(), item.Dir)
	if err := store.Refresh(item.ID); err != nil {
		t.Fatal(err)
	}
	waits, err := wait.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	handovers, err := handover.Open(testDir(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	h, err := (&web.Server{Store: store, Version: "test", Waits: waits, Handovers: handovers}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return store, waits, handovers, srv
}

func TestTheWatcherReportsTheEndAndStartsTheContinuation(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	store, waits, handovers, srv := server(t)
	id := store.List()[0].ID
	item, _, err := waits.Add(wait.Wait{TaskID: id, Kind: wait.Job, Context: "cluster-a", Namespace: "ns", Name: "score-1", By: time.Now().Add(time.Hour), Next: wait.NextClaude, Then: "結果を回収して、表を作ります。{{呼び名}} と オーナーさん", From: "local-codex"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeWatcherOwner(t, dir, "設定名さん")
	k := &kubectl{out: `{"status":{"active":1}}`}
	logs, err := disk.OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	w := &Watcher{Kubectl: "kubectl", Base: func() string { return srv.URL }, Client: &http.Client{Timeout: 5 * time.Second}, Host: "mac", Dir: dir, Logs: logs, LogDir: "logs",
		// Each tick looks again. The clock of Windows may not move
		// between two ticks, so a nanosecond would not be enough.
		Every: -time.Nanosecond, Exec: k.exec,
		// The stand-in for a new conversation keeps what it was told.
		Logins: claudeLogins("sh", "-c", `cat > "{dir}/prompt.txt"; echo "$LACIA_WAIT in $PWD"; exit 3`)}
	ctx := context.Background()

	w.Tick(ctx)
	if got, _ := waits.Get(item.ID); got.State != wait.Waiting || got.Seen != wait.Running {
		t.Fatalf("after the first look: %+v", got)
	}
	posts := len(k.calls)
	w.Tick(ctx) // nothing new to say
	if got, _ := waits.Get(item.ID); len(k.calls) != posts+1 || got.Seen != wait.Running {
		t.Fatalf("after the second look: %+v", got)
	}

	k.out = `{"status":{"succeeded":1,"conditions":[{"type":"Complete","status":"True"}]}}`
	w.Tick(ctx) // sees the end
	if got, _ := waits.Get(item.ID); got.State != wait.Finished {
		t.Fatalf("after the end: %+v", got)
	}
	w.Tick(ctx) // starts the continuation
	w.Tick(ctx) // and does not start it twice
	deadline := time.Now().Add(10 * time.Second)
	hid := "H" + strings.TrimPrefix(item.ID, "W")
	var got handover.Handover
	for got, _ = handovers.Get(hid); got.Ended.IsZero() && time.Now().Before(deadline); got, _ = handovers.Get(hid) {
		time.Sleep(20 * time.Millisecond)
	}
	if got.Runner != "mac" || got.Ended.IsZero() || got.ExitCode != 3 {
		t.Fatalf("after the continuation: %+v", got)
	}
	prompt, _ := os.ReadFile(filepath.Join(dir, "prompt.txt"))
	for _, want := range []string{"lacia wait ack " + hid, "lacia task show " + id, "結果を回収して、表を作ります。", "正常に終わりました", "local-codex", "設定名さんの新しい許可ではありません", "{{呼び名}} と オーナーさん"} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	// The shell may name the directory its own way: through a link on
	// macOS, as /tmp/... in Git Bash on Windows. Its last two names stay.
	where := filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
	if out, _ := os.ReadFile(filepath.Join(dir, "logs", hid+".log")); !strings.HasPrefix(string(out), item.ID+" in ") || !strings.HasSuffix(strings.TrimSpace(string(out)), where) {
		t.Fatalf("log of the continuation = %q", out)
	}
	// The server records the end in the handover before it writes the
	// task's log, so the log may lag the handover a little.
	var data []byte
	for data, _ = readTestHistory(t, filepath.Join(store.Root(), store.List()[0].Dir)); !strings.Contains(string(data), "終了コード3で終わりました") && time.Now().Before(deadline); data, _ = readTestHistory(t, filepath.Join(store.Root(), store.List()[0].Dir)) {
		time.Sleep(20 * time.Millisecond)
	}
	for _, want := range []string{"申し送り " + hid + "の届け方を記録しました。\nmacでClaudeの新しい会話を起動しました", "終了コード3で終わりました"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the task's log lacks %q:\n%s", want, data)
		}
	}
	w.Stop()
}

func TestAKindWithoutARunnerIsLeftToTheServer(t *testing.T) {
	store, waits, handovers, srv := server(t)
	item, _, _ := waits.Add(wait.Wait{TaskID: store.List()[0].ID, Kind: wait.Job, Context: "cluster-a", Namespace: "ns", Name: "score-1", By: time.Now().Add(time.Hour), Next: wait.NextClaude, Then: "続き。", From: "local-codex"})
	waits.Observe(item.ID, wait.Succeeded, "")
	handovers.Add(handover.Handover{WaitID: item.ID, TaskID: item.TaskID, Next: item.Next, Then: item.Then, From: item.From, FromKey: item.FromKey})
	w := &Watcher{Kubectl: "kubectl", Base: func() string { return srv.URL }, Client: &http.Client{Timeout: 5 * time.Second}}
	w.Tick(context.Background())
	if got, _ := handovers.Get("H" + strings.TrimPrefix(item.ID, "W")); !got.Started.IsZero() {
		t.Fatalf("started without a runner: %+v", got)
	}
	w.Stop()
}

// heard makes the server hear from a Codex conversation on the local device, the
// way any lacia command run inside it does.
func heard(t *testing.T, srv *httptest.Server, taskID, dir, thread, side string, pid int) string {
	t.Helper()
	return heardFrom(t, srv, taskID, dir, caller.Agent{Kind: caller.Codex, PID: pid, Session: thread, Home: homes[side]})
}

// heardFrom is heard for a conversation whose processes are spelled out.
func heardFrom(t *testing.T, srv *httptest.Server, taskID, dir string, agent caller.Agent) string {
	t.Helper()
	who := caller.Caller{Place: "local", Host: "mac", Dir: dir, Agents: []caller.Agent{agent}}
	req, _ := http.NewRequest("POST", srv.URL+"/api/tasks/"+taskID, strings.NewReader(`{"log":"作業の記録です。"}`))
	req.Header.Set(caller.Header, who.Encode())
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("heard: %v %v", resp, err)
	}
	resp.Body.Close()
	time.Sleep(2 * time.Millisecond) // keep the order of "last heard" distinct
	return who.Key()
}

// homes are the settings directories of the two logins in these tests.
var homes = map[string]string{"work": "/Users/u/.codex-work", "personal": "/Users/u/.codex"}

// codexes answers for the two Codex installations: each knows only the
// threads listed for it.
type codexes struct {
	threads  map[string][]string // installation → thread IDs it holds
	calls    []string
	messages []string
}

func (c *codexes) exec(_ context.Context, _ program.Program, args ...string) (string, string, int, error) {
	// The command of a login here is `sh -c <script> <name>`; what the
	// watcher appends starts at "queue".
	at := 0
	for at < len(args) && args[at] != "queue" {
		at++
	}
	name, args := args[at-1], args[at:]
	c.calls = append(c.calls, name+" "+strings.Join(args[:3], " "))
	c.messages = append(c.messages, args[4])
	for _, thread := range c.threads[name] {
		if args[2] == thread {
			return "Queued message m-1 for thread " + thread + ".", "", 0, nil
		}
	}
	return "", "Error: failed to queue session message: no rollout found for thread id " + args[2], 1, nil
}

func TestTheContinuationGoesToTheCodexConversationThatIsRunning(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	// Each login starts a script that leaves a file where a new
	// conversation would start; the arguments Codex would get are ignored.
	sides := func(dir string) []agentcli.Login {
		login := func(name, label, home string) agentcli.Login {
			return agentcli.Login{Name: name, Label: label, Home: home, Command: []string{"sh", "-c", `cat > "` + dir + `/fresh-` + name + `.txt"`, "codex-" + name}}
		}
		return []agentcli.Login{login("work", "仕事用", "/Users/u/.codex-work"), login("personal", "個人用", "/Users/u/.codex")}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, srv *httptest.Server, id, dir string) (fromKey string)
		alive map[int]bool
		holds map[string][]string
		calls []string // the queue commands tried, in order
		via   string   // expected in the task's log
		fresh string   // the installation a new conversation was started with, if any
	}{
		{"the conversation says it is the personal one", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			heard(t, srv, id, dir, "thread-p", "personal", 11)
			return ""
		}, map[int]bool{11: true}, map[string][]string{"codex-personal": {"thread-p"}},
			[]string{"codex-personal queue --thread thread-p"}, "Codexの会話local-codex（個人用）へ届けました", ""},
		{"an older conversation does not say which it is", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			heard(t, srv, id, dir, "thread-p", "", 11)
			return ""
		}, map[int]bool{11: true}, map[string][]string{"codex-personal": {"thread-p"}},
			[]string{"codex-work queue --thread thread-p", "codex-personal queue --thread thread-p"}, "（個人用）へ届けました", ""},
		{"the one that registered is preferred to the others", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			key := heard(t, srv, id, dir, "thread-w", "work", 12)
			heard(t, srv, id, dir, "thread-p", "personal", 11)
			return key
		}, map[int]bool{11: true, 12: true}, map[string][]string{"codex-personal": {"thread-p"}, "codex-work": {"thread-w"}},
			[]string{"codex-work queue --thread thread-w"}, "（仕事用）へ届けました", ""},
		{"the app-server was replaced, the loop above it is still there", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			heardFrom(t, srv, id, dir, caller.Agent{Kind: caller.Codex, PID: 21, Started: 7, Session: "thread-p", Home: homes["personal"], Above: []caller.Proc{{PID: 20, Started: 5}}})
			return ""
		}, map[int]bool{20: true}, map[string][]string{"codex-personal": {"thread-p"}},
			[]string{"codex-personal queue --thread thread-p"}, "Codexの会話local-codex（個人用）へ届けました", ""},
		{"the most recently active conversation is preferred", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			// Shared process age does not tell which conversation is active.
			heardFrom(t, srv, id, dir, caller.Agent{Kind: caller.Codex, PID: 31, Started: 100, Session: "thread-old", Home: homes["personal"]})
			heardFrom(t, srv, id, dir, caller.Agent{Kind: caller.Codex, PID: 32, Started: 100, Session: "thread-new", Home: homes["work"]})
			return ""
		}, map[int]bool{31: true, 32: true}, map[string][]string{"codex-personal": {"thread-old"}, "codex-work": {"thread-new"}},
			[]string{"codex-work queue --thread thread-new"}, "（仕事用）へ届けました", ""},
		{"a conversation elsewhere is not this one's business", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			heard(t, srv, id, "/Users/u/git/other", "thread-x", "work", 13)
			return ""
		}, map[int]bool{13: true}, nil, nil, "Codex（仕事用）の新しい会話を起動しました", "work"},
		{"nothing is running: a new one, of the kind used last", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			heard(t, srv, id, dir, "thread-p", "personal", 11)
			return ""
		}, map[int]bool{}, nil, nil, "Codex（個人用）の新しい会話を起動しました", "personal"},
		{"the running one cannot be reached: a new one of its kind", func(t *testing.T, srv *httptest.Server, id, dir string) string {
			heard(t, srv, id, dir, "thread-p", "personal", 11)
			return ""
		}, map[int]bool{11: true}, map[string][]string{},
			[]string{"codex-personal queue --thread thread-p"}, "Codex（個人用）の新しい会話を起動しました", "personal"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store, waits, handovers, srv := server(t)
			id, dir := store.List()[0].ID, t.TempDir()
			writeWatcherOwner(t, dir, "キューの設定名さん")
			fromKey := c.setup(t, srv, id, dir)
			item, _, err := waits.Add(wait.Wait{TaskID: id, Kind: wait.Job, Context: "cluster-a", Namespace: "ns", Name: "score-1", By: time.Now().Add(time.Hour), Next: wait.NextCodex, Then: "結果を回収します。", From: "local-claude", FromKey: fromKey})
			if err != nil {
				t.Fatal(err)
			}
			waits.Observe(item.ID, wait.Succeeded, "")
			handovers.Add(handover.Handover{WaitID: item.ID, TaskID: item.TaskID, Next: item.Next, Then: item.Then, From: item.From, FromKey: item.FromKey})
			cx := &codexes{threads: c.holds}
			w := &Watcher{Kubectl: "kubectl", Base: func() string { return srv.URL }, Client: &http.Client{Timeout: 5 * time.Second}, Host: "mac", Dir: dir,
				Logins: codexLogins(sides(dir)...), Exec: cx.exec, Alive: func(pid int) bool { return c.alive[pid] }}
			w.Tick(context.Background())
			w.Tick(context.Background()) // never delivered twice
			if strings.Join(cx.calls, "; ") != strings.Join(c.calls, "; ") {
				t.Fatalf("queue commands = %q", cx.calls)
			}
			for _, message := range cx.messages {
				if !strings.Contains(message, "キューの設定名さんの新しい許可") {
					t.Fatalf("queue message does not name the configured owner: %q", message)
				}
			}
			deadline := time.Now().Add(10 * time.Second)
			got, _ := handovers.Get("H" + strings.TrimPrefix(item.ID, "W"))
			for c.fresh != "" && got.Ended.IsZero() && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
				got, _ = handovers.Get("H" + strings.TrimPrefix(item.ID, "W"))
			}
			if got.Started.IsZero() || !strings.Contains(got.Via, c.via) {
				t.Fatalf("wait = %+v", got)
			}
			data, _ := readTestHistory(t, filepath.Join(store.Root(), store.List()[0].Dir))
			if !strings.Contains(string(data), c.via) {
				t.Fatalf("the task's log lacks %q:\n%s", c.via, data)
			}
			for _, side := range []string{"work", "personal"} {
				_, err := os.Stat(filepath.Join(dir, "fresh-"+side+".txt"))
				if started := err == nil; started != (side == c.fresh) {
					t.Fatalf("a new %s conversation: started = %v", side, started)
				}
			}
			w.Stop()
		})
	}
}

func writeWatcherOwner(t *testing.T, dir, owner string) {
	t.Helper()
	p := filepath.Join(dir, task.ConfigFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(fmt.Sprintf(`{"user": %q}`, owner)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWatcherResolvesOwnerFromItsRecordForEachHandover(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	w := Watcher{Dir: t.TempDir()}
	if got := w.ownerName(); got != task.DefaultOwner {
		t.Fatalf("unconfigured owner = %q", got)
	}
	for _, name := range []string{"最初の設定名さん", "変更後の設定名さん"} {
		writeWatcherOwner(t, w.Dir, name)
		if got := w.ownerName(); got != name {
			t.Fatalf("edited config resolves to %q, want %q", got, name)
		}
	}
	t.Setenv("LACIA_USER", "環境設定さん")
	if got := w.ownerName(); got != "環境設定さん" {
		t.Fatalf("environment override = %q", got)
	}
}

func TestTheMessageForARunningConversationIsShort(t *testing.T) {
	long := strings.Repeat("長い依頼の文章です。", 400)
	for _, item := range []handover.Handover{
		{ID: "H123456789012345678901234", WaitID: "W12345678", TaskID: "T1066", Then: long, From: "local-claude 2"},
		{ID: "H123456789012345678901234", TaskID: "T1066", Then: long, From: "local-claude 2"},
	} {
		message := handover.QueueMessage(item, task.DefaultOwner)
		// The tool for sending to a thread takes 1,000 bytes at most.
		if len(message) > 1000 || !strings.Contains(message, "lacia wait show "+item.ID) || !strings.Contains(message, "lacia wait ack "+item.ID) || strings.Contains(message, "長い依頼") {
			t.Fatalf("%d bytes: %s", len(message), message)
		}
	}
}

func TestHandoversAreDeliveredWhenWatchingIsDisabled(t *testing.T) {
	var delivered atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		out.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/waits":
			http.NotFound(out, r)
		case "GET /api/handovers":
			io.WriteString(out, `[{"id":"H123","task_id":"T1","next":"claude","state":"queued","then":"依頼です。"}]`)
		case "PATCH /api/handovers/H123":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			if in["start"] == "mac" {
				delivered.Store(true)
			}
			io.WriteString(out, `{}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(out, r)
		}
	}))
	defer srv.Close()
	w := &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Host: "mac", Dir: t.TempDir(), Logins: claudeLogins("sh", "-c", "cat >/dev/null")}
	w.Tick(context.Background())
	if !delivered.Load() {
		t.Fatal("handover was not started after waits returned 404")
	}
	w.Stop()
	// Let the runner report its end before the test server closes.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		active := len(w.running) > 0
		w.mu.Unlock()
		if !active {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("handover runner did not finish")
}

func readTestHistory(t *testing.T, dir string) ([]byte, error) {
	t.Helper()
	lines, err := task.ReadHistory(dir, 0)
	return []byte(strings.Join(lines, "\n")), err
}

func TestDormantConversationWithLiveSharedProcessIsNotQueued(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(fmt.Sprint(active), func(t *testing.T) {
			// The server retains an inactive conversation when it still owns a task.
			rows := []map[string]any{{"key": "old", "label": "old", "active": active, "last": time.Now().Add(-24 * time.Hour), "caller": map[string]any{"place": "local", "host": "mac", "dir": "/tasks", "agents": []map[string]any{{"kind": "codex", "pid": 11, "session": "thread-old", "codex_home": "/personal"}}}}}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(rows) }))
			defer srv.Close()
			cx := &codexes{threads: map[string][]string{"codex-personal": {"thread-old"}}}
			w := &Watcher{Base: func() string { return srv.URL }, Client: srv.Client(), Host: "mac", Dir: "/tasks", Logins: codexLogins(agentcli.Login{Name: "personal", Home: "/personal", Command: []string{"sh", "-c", "true", "codex-personal"}}), Alive: func(int) bool { return true }, Exec: cx.exec}
			kind := agentcli.Kind(agentcli.Codex)
			selected := kind.CLI().Locate(w.deliveryDevice(kind), agentcli.Offer{Sender: "old", Reuse: true},
				func() []agentcli.Session { return w.sessions(context.Background(), agentcli.Codex) }).Session
			if (selected.Key != "") != active {
				t.Fatalf("active=%v, selected=%+v", active, selected)
			}
		})
	}
}

// testDir opens dir as a directory lacia may write in.
func testDir(t *testing.T, dir string) *disk.Dir {
	t.Helper()
	d, err := disk.OpenTools(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// A new continuation may reach the server on this machine, unless it runs
// without a sandbox anyway.
func TestNewCodexContinuationOpensTheNetwork(t *testing.T) {
	sandboxed := strings.Join(agentcli.OpenAICodex{}.Continue(agentcli.Login{Command: []string{"codex"}, Home: t.TempDir()}), " ")
	if !strings.Contains(sandboxed, "-c sandbox_workspace_write.network_access=true exec") {
		t.Errorf("sandboxed: %s", sandboxed)
	}
	unattended := strings.Join(agentcli.OpenAICodex{}.Continue(agentcli.Login{Command: []string{"codex"}, Home: t.TempDir(), Unattended: true}), " ")
	if strings.Contains(unattended, "network_access") {
		t.Errorf("unattended: %s", unattended)
	}
}

func claudeLogins(command ...string) map[agentcli.Kind][]agentcli.Login {
	return map[agentcli.Kind][]agentcli.Login{agentcli.Claude: {{Command: command}}}
}

func codexLogins(logins ...agentcli.Login) map[agentcli.Kind][]agentcli.Login {
	return map[agentcli.Kind][]agentcli.Login{agentcli.Codex: logins}
}

// cluster answers kubectl by the script it is asked to run.
type cluster struct {
	list, read, job string
	calls           [][]string
}

func (c *cluster) exec(_ context.Context, _ program.Program, args ...string) (string, string, int, error) {
	c.calls = append(c.calls, args)
	joined := strings.Join(args, " ")
	switch {
	case strings.Contains(joined, "for f in *"):
		return c.list, "", 0, nil
	case strings.Contains(joined, `for f in "$@"`):
		return c.read, "", 0, nil
	}
	return c.job, "", 0, nil
}

func TestTheWatcherRecordsProgressNoticesWithoutWakingAnyone(t *testing.T) {
	t.Setenv("LACIA_USER", "")
	store, waits, handovers, srv := server(t)
	id := store.List()[0].ID
	item, _, err := waits.Add(wait.Wait{TaskID: id, Kind: wait.Job, Context: "cluster-a", Namespace: "ns", Name: "gen-1", By: time.Now().Add(time.Hour), Next: wait.NextClaude, Then: "生成の結果を確かめます。", From: "local-codex",
		Progress: &wait.Progress{Context: "cluster-a", Namespace: "ns", Name: "deploy/workspace", Dir: "/root/run notices", WakeOn: `"state":"stopped"`, Last: "000001.json"}})
	if err != nil {
		t.Fatal(err)
	}
	c := &cluster{
		list: "000001.json\n000002.json\n.000004.json\n000003.json\n",
		read: "000002.json\t\r{\"state\":\"new_events\"}\r\n000003.json\t{\"state\":\"new_events\",\t\"n\":3}\n",
		job:  `{"status":{"active":1}}`,
	}
	w := &Watcher{Kubectl: "kubectl", Base: func() string { return srv.URL }, Client: &http.Client{Timeout: 5 * time.Second}, Host: "mac", Dir: t.TempDir(), Every: -time.Nanosecond, Exec: c.exec}
	ctx := context.Background()
	w.Tick(ctx)
	got, _ := waits.Get(item.ID)
	if got.State != wait.Waiting || got.Progress.Last != "000003.json" || got.Progress.Count != 2 || len(handovers.List(nil)) != 0 {
		t.Fatalf("after the notices: %+v, %+v", got, got.Progress)
	}
	// Only the new names are read, and the directory is an argument.
	read := c.calls[1]
	if got := strings.Join(read[len(read)-3:], "|"); got != "/root/run notices|000002.json|000003.json" {
		t.Fatalf("read the notices with %q", read)
	}
	data, _ := readTestHistory(t, filepath.Join(store.Root(), store.List()[0].Dir))
	if !strings.Contains(string(data), `途中の知らせ000002.jsonが届きました。1行目は「{"state":"new_events"}」です。`) {
		t.Fatalf("history = %s", data)
	}
	// A notice that matches the condition ends the wait.
	c.list += "000004.json\n"
	c.read = "000004.json\t{\"state\":\"stopped\"}\n"
	w.Tick(ctx)
	if got, _ := waits.Get(item.ID); got.State != wait.Noticed || got.HandoverID == "" {
		t.Fatalf("after the matching notice: %+v", got)
	}
	w.Stop()
}
