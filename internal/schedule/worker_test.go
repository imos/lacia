package schedule

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/request"
)

// settle runs rounds until nothing the worker started is left.
func (w *Worker) settle(ctx context.Context) error {
	for {
		if err := w.Tick(ctx); err != nil {
			return err
		}
		w.active.Wait()
		select {
		case <-w.wake:
		default:
			return nil
		}
	}
}

// A server on its own has no device to hand a request to. Everything is
// refused, and nothing waits anywhere.
func TestRequestNeedsARegisteredDevice(t *testing.T) {
	for _, here := range []string{"", "work"} {
		for _, kinds := range [][]string{{"codex"}, {"codex", "claude"}} {
			routing, err := LoadRouting("", "", here, "", kinds...)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "dispatch.json")
			d, err := OpenDispatch(stateFile(t, path), routing)
			if err != nil {
				t.Fatal(err)
			}
			for _, to := range []string{"", "codex", "claude", "local", "local-codex", "local-claude", "desk-codex", "work", "work-codex", "../x"} {
				if _, err := d.EnqueueRequest("tell-1", "chat-1", to, "", "prompt", OwnerInput{}, time.Now()); err == nil {
					t.Errorf("here %q: %q was accepted", here, to)
				}
			}
			if len(d.List("")) != 0 {
				t.Errorf("here %q: something waits: %+v", here, d.List(""))
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("here %q: the state was written", here)
			}
			for _, device := range []string{"", "local", "desk"} {
				if routing.Authorized(device, "") || routing.Authorized(device, strings.Repeat("a", 40)) {
					t.Errorf("here %q: device %q may ask for work", here, device)
				}
			}
		}
	}
}

func TestRequestGoesOnlyToARegisteredPlace(t *testing.T) {
	d, _, _ := setupDispatch(t)
	for _, to := range []string{"", "codex", "work", "work-codex", "elsewhere-codex"} {
		if _, err := d.EnqueueRequest("tell-1", "chat-1", to, "", "prompt", OwnerInput{}, time.Now()); err == nil {
			t.Errorf("%q was accepted", to)
		}
	}
	if _, err := d.EnqueueRequest("tell-1", "chat-1", "work-codex", "", "prompt", OwnerInput{}, time.Now()); !errors.Is(err, ErrServerDestination) {
		t.Errorf("this server: %v", err)
	}
	if len(d.List("")) != 0 {
		t.Fatalf("something waits: %+v", d.List(""))
	}
	for to, want := range map[string]string{"local": "local-codex", "local-claude": "local-claude"} {
		e, err := d.EnqueueRequest("tell-"+to, "chat-1", to, "restricted", "prompt", OwnerInput{}, time.Now())
		if err != nil || e.To != want || e.Device != "desk" || !e.Job.Side || e.Job.Profile != "restricted" || e.Status != WaitingConnection {
			t.Errorf("%q: %+v %v", to, e, err)
		}
	}
	again, err := d.EnqueueRequest("tell-local", "chat-1", "local", "", "another prompt", OwnerInput{}, time.Now())
	if err != nil || again.Prompt != "prompt" || len(d.List("")) != 2 {
		t.Errorf("a repeated id: %+v %v", again, err)
	}
	if _, err := d.EnqueueRequest("tell-local", "chat-2", "local", "", "prompt", OwnerInput{}, time.Now()); err == nil {
		t.Error("an id was taken over by another request")
	}
}

func TestRequestRunsBesideScheduledJobs(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	now := time.Now()
	if err := d.Enqueue("morning", testRemoteJob(), "prompt", now); err != nil {
		t.Fatal(err)
	}
	other := testRemoteJob()
	other.Name = "other"
	if err := d.Enqueue("other", other, "prompt", now.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"tell-1", "tell-2", "tell-3"} {
		if _, err := d.EnqueueRequest(id, "chat-1", "local", "", "prompt", OwnerInput{}, now.Add(time.Duration(i)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	drop := false
	server := workerServer(t, d, &drop)
	defer server.Close()
	var mu sync.Mutex
	started := map[string]chan struct{}{}
	release := func(id string) chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		if started[id] == nil {
			started[id] = make(chan struct{})
		}
		return started[id]
	}
	var order []string
	w := &Worker{Config: WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}, State: stateFile(t, filepath.Join(t.TempDir(), "worker.json")),
		RunConversation: func(_ context.Context, e Execution, _ string) (string, error) {
			mu.Lock()
			order = append(order, e.ID)
			mu.Unlock()
			<-release(e.ID)
			return "done " + e.ID, nil
		}}
	running := func() (n int) {
		for _, e := range d.List("") {
			if e.Status == Executing {
				n++
			}
		}
		return n
	}
	if err := w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if running() != 3 {
		t.Fatalf("%d run at once, want one job and two requests: %+v", running(), d.List(""))
	}
	if e, _ := d.Get("other"); e.Status != WaitingConnection {
		t.Errorf("a second job began beside the first: %s", e.Status)
	}
	// A request ends while the job goes on; the next one takes its place.
	close(release("tell-1"))
	for range 200 {
		if e, _ := d.Get("tell-1"); e.Status == Completed {
			break
		}
		select {
		case <-w.wake:
		case <-time.After(10 * time.Millisecond):
		}
		if err := w.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if e, _ := d.Get("tell-1"); e.Status != Completed || e.Result.Reply != "done tell-1" {
		t.Fatalf("the request did not end while the job went on: %+v", e)
	}
	if running() != 3 {
		t.Errorf("%d run after one ended", running())
	}
	for _, id := range []string{"tell-2", "tell-3", "morning", "other"} {
		close(release(id))
	}
	if err := w.settle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(order) != 5 || running() != 0 {
		t.Errorf("order = %v, %d still run", order, running())
	}
}

// The device was asleep, or the connection was down, when it was asked.
func TestRequestWaitsForTheConnectionAndRunsOnce(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	drop := false
	server := workerServer(t, d, &drop)
	defer server.Close()
	executed := 0
	connected := false
	state := filepath.Join(t.TempDir(), "worker.json")
	newWorker := func() *Worker {
		return &Worker{Config: WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}, State: stateFile(t, state),
			Available:       func() bool { return connected },
			RunConversation: func(context.Context, Execution, string) (string, error) { executed++; return "done", nil }}
	}
	w := newWorker()
	if _, err := d.EnqueueRequest("tell-1", "chat-1", "local", "", "prompt", OwnerInput{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := w.settle(context.Background()); err == nil {
			t.Fatal("a round went through without a connection")
		}
	}
	if d.Connected("desk", time.Now()) || executed != 0 {
		t.Fatal("the device counts as connected")
	}
	connected = true
	for range 3 {
		if err := w.settle(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	e, _ := d.Get("tell-1")
	if executed != 1 || e.Status != Completed || !d.Connected("desk", time.Now()) || d.Connected("desk", time.Now().Add(2*time.Minute)) {
		t.Errorf("executed %d times: %+v", executed, e)
	}
	// Nor does it run again after the device starts over.
	if err := newWorker().settle(context.Background()); err != nil || executed != 1 {
		t.Errorf("executed %d times after a restart: %v", executed, err)
	}
}

// The device stopped in the middle: nobody knows what was done, and it is
// not done again.
func TestInterruptedRequestIsNotRepeated(t *testing.T) {
	for _, stop := range []string{"worker stopped", "process became unresponsive"} {
		t.Run(stop, func(t *testing.T) {
			d, secret, _ := setupDispatch(t)
			drop := false
			server := workerServer(t, d, &drop)
			defer server.Close()
			d.EnqueueRequest("tell-1", "chat-1", "local", "", "prompt", OwnerInput{}, time.Now())
			state := filepath.Join(t.TempDir(), "worker.json")
			executed := 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			config := WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}
			w := &Worker{Config: config, State: stateFile(t, state), RunConversation: func(ctx context.Context, _ Execution, _ string) (string, error) {
				executed++
				if stop == "process became unresponsive" {
					return "", testUnresponsiveDeviceError{}
				}
				cancel()
				<-ctx.Done()
				return "", ctx.Err()
			}}
			if stop == "worker stopped" {
				if err := w.Run(ctx); err != nil {
					t.Fatal(err)
				}
			} else if err := w.settle(ctx); err != nil {
				t.Fatal(err)
			}
			w2 := &Worker{Config: config, State: stateFile(t, state), RunConversation: func(context.Context, Execution, string) (string, error) { executed++; return "", nil }}
			if err := w2.settle(context.Background()); err != nil {
				t.Fatal(err)
			}
			e, _ := d.Get("tell-1")
			if executed != 1 || e.Status != Unknown || !e.Result.Failed {
				t.Errorf("executed %d times: %+v", executed, e)
			}
			if stop == "process became unresponsive" && e.Result.Error != (testUnresponsiveDeviceError{}).VisibleMessage() {
				t.Errorf("safe error text not returned: %q", e.Result.Error)
			}
		})
	}
}

type testUnresponsiveDeviceError struct{}

func (testUnresponsiveDeviceError) Error() string { return "private error" }
func (testUnresponsiveDeviceError) Unwrap() error { return request.ErrUncertain }
func (testUnresponsiveDeviceError) VisibleMessage() string {
	return "端末のCodexの応答が途絶えました。"
}

func TestRequestExpires(t *testing.T) {
	d, secret, cfg := setupDispatch(t)
	now := time.Now()
	d.EnqueueRequest("tell-old", "chat-1", "local", "", "prompt", OwnerInput{}, now.Add(-RequestExpiry))
	d.EnqueueRequest("tell-late", "chat-1", "local", "", "prompt", OwnerInput{}, now.Add(-RequestExpiry))
	d.EnqueueRequest("tell-new", "chat-1", "local", "", "prompt", OwnerInput{}, now.Add(-RequestExpiry+time.Minute))
	// It may not begin even before anyone noticed that it is over.
	if err := d.Start("desk", "tell-late", strings.Repeat("c", 32), now); err == nil {
		t.Error("an expired request began")
	}
	if err := d.SkipOver(now); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"tell-old": Missed, "tell-late": Missed, "tell-new": WaitingConnection} {
		if e, _ := d.Get(id); e.Status != want || e.Result.Settled != (want == Missed) {
			t.Errorf("%s: %+v", id, e)
		}
	}
	again, err := OpenDispatch(d.State, cfg)
	if err != nil {
		t.Fatal(err)
	}
	drop := false
	server := workerServer(t, again, &drop)
	defer server.Close()
	var ran []string
	w := &Worker{Config: WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}, State: stateFile(t, filepath.Join(t.TempDir(), "worker.json")),
		RunConversation: func(_ context.Context, e Execution, prompt string) (string, error) {
			ran = append(ran, e.ID)
			if !strings.Contains(prompt, "届いた経路: チャットからの依頼\n") || strings.Contains(prompt, "予約") {
				t.Errorf("prompt = %q", prompt)
			}
			return "", nil
		}}
	if err := w.settle(context.Background()); err != nil || strings.Join(ran, " ") != "tell-new" {
		t.Errorf("ran %v, %v", ran, err)
	}
}

// Losing the outcome of one conversation stops the worker, as a worker that
// cannot remember must not go on.
func TestWorkerStopsWhenAnOutcomeCannotBeSaved(t *testing.T) {
	d, secret, _ := setupDispatch(t)
	drop := false
	server := workerServer(t, d, &drop)
	defer server.Close()
	d.EnqueueRequest("tell-1", "chat-1", "local", "", "prompt", OwnerInput{}, time.Now())
	dir := t.TempDir()
	state := stateFile(t, filepath.Join(dir, "worker.json"))
	w := &Worker{Config: WorkerConfig{URL: server.URL, Device: "desk", SecretFile: secret, Root: t.TempDir()}, State: state,
		RunConversation: func(context.Context, Execution, string) (string, error) {
			os.Chmod(dir, 0o500)
			return "done", nil
		}}
	defer os.Chmod(dir, 0o700)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.Run(ctx); !errors.Is(err, errWorkerState) {
		t.Errorf("Run = %v", err)
	}
}
