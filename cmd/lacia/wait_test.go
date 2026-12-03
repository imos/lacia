package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/program"
)

// fakeKubectl writes a script that prints the given output.
func fakeKubectl(t *testing.T, output string, code int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubectl")
	out := filepath.Join(filepath.Dir(path), "out.json")
	if err := os.WriteFile(out, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat '" + out + "'\necho 'error: boom' >&2\nexit " + string(rune('0'+code)) + "\n"
	return fakeScript(t, path, script)
}

func TestKubectlJobsFindsTheJobsInWhatWasApplied(t *testing.T) {
	cases := []struct {
		name, output string
		want         []jobRef
	}{
		{"one job", `{"kind":"Job","metadata":{"name":"score-1","namespace":"ns"}}`, []jobRef{{"score-1", "ns"}}},
		{"a list", `{"kind":"List","items":[{"kind":"ConfigMap","metadata":{"name":"c"}},{"kind":"Job","metadata":{"name":"a","namespace":"ns"}},{"kind":"Job","metadata":{"name":"b","namespace":"ns"}}]}`, []jobRef{{"a", "ns"}, {"b", "ns"}}},
		{"several values", "{\"kind\":\"Job\",\"metadata\":{\"name\":\"a\",\"namespace\":\"ns\"}}\n{\"kind\":\"Service\",\"metadata\":{\"name\":\"s\"}}", []jobRef{{"a", "ns"}}},
		{"no job", `{"kind":"Deployment","metadata":{"name":"d"}}`, nil},
	}
	for _, c := range cases {
		got, err := kubectlJobs(fakeKubectl(t, c.output, 0), []string{"apply"})
		if err != nil || len(got) != len(c.want) {
			t.Fatalf("%s: %v, %v", c.name, got, err)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
	if _, err := kubectlJobs(fakeKubectl(t, "", 1), []string{"apply"}); err == nil {
		t.Fatal("a failed kubectl was not reported")
	}
	if _, err := kubectlJobs(fakeKubectl(t, "not json", 0), []string{"apply"}); err == nil {
		t.Fatal("unreadable output was not reported")
	}
}

func TestTellAndWaitCommandsUseSeparateAPIs(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/handovers":
			var in map[string]string
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			switch in["then"] {
			case "依頼です。":
				if in["kind"] != "" || in["next"] != "claude" {
					t.Errorf("handover body = %#v", in)
				}
			case "連絡です。":
				if in["kind"] != "notice" || in["next"] != "local-codex 22" {
					t.Errorf("notice body = %#v", in)
				}
			default:
				t.Errorf("tell body = %#v", in)
			}
			io.WriteString(w, `{"handover":{"id":"H123","task_id":"T1","next":"claude"}}`)
		case r.Method == "PATCH":
			io.WriteString(w, `{"id":"H123","task_id":"T1","acked":"2026-11-24T00:00:00Z","state":"acked"}`)
		case r.URL.Path == "/api/waits/W123":
			io.WriteString(w, `{"id":"W123","task_id":"T1","handover_id":"H123","state":"finished"}`)
		case r.URL.Path == "/api/waits":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":"watching is disabled"}`)
		case r.URL.Path == "/api/handovers/H123":
			io.WriteString(w, `{"id":"H123","task_id":"T1","state":"queued","then":"続きです。"}`)
		default:
			io.WriteString(w, `[]`)
		}
	}))
	defer srv.Close()
	t.Setenv("LACIA_API", srv.URL)
	for _, run := range []func() error{
		func() error { return runTell([]string{"--task", "T1", "--to", "claude", "依頼です。"}) },
		func() error {
			return runTell([]string{"--task", "T1", "--to", "local-codex 22", "--notice", "連絡です。"})
		},
		func() error { return runWait([]string{"ack", "H123"}) },
		func() error { return runWait([]string{"ack", "W123"}) },
		func() error { return runWait([]string{"cancel", "H123"}) },
		func() error { return runWait([]string{"show", "W123"}) },
		func() error { return runWait([]string{"list", "--task", "T1", "--all"}) },
	} {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"POST /api/handovers", "POST /api/handovers", "PATCH /api/handovers/H123", "PATCH /api/waits/W123", "PATCH /api/handovers/H123", "GET /api/waits/W123", "GET /api/handovers/H123", "GET /api/waits?task=T1&all=1", "GET /api/handovers?task=T1&all=1"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("API calls = %q, want %q", calls, want)
	}
}

func TestWaitAckRetriesWhenResponseIsLost(t *testing.T) {
	var calls int
	var identity string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPatch || r.URL.Path != "/api/handovers/H123" {
			t.Errorf("unexpected ack request: %s %s", r.Method, r.URL.Path)
		}
		if calls == 1 {
			identity = r.Header.Get(caller.Header)
			io.WriteString(w, `{"id":"H123",`)
			return
		}
		if r.Header.Get(caller.Header) != identity {
			t.Error("the retry changed the caller")
		}
		io.WriteString(w, `{"id":"H123","task_id":"T1","acked":"2026-11-24T00:00:00Z","state":"acked"}`)
	}))
	defer srv.Close()
	t.Setenv("LACIA_API", srv.URL)
	if err := runWait([]string{"ack", "H123"}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("got %d ack requests, want 2", calls)
	}
}

func TestWaitAddRefusesWhatHasEndedAndReadsWhereProgressStands(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		bodies = append(bodies, in)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"added":true,"wait":{"id":"W1","task_id":"T1","kind":"file","next":"none","progress":{"context":"c","namespace":"ns","name":"pod","dir":"/n","last":"000002.json"}}}`)
	}))
	defer srv.Close()
	t.Setenv("LACIA_API", srv.URL)
	var marker string
	old := waitKubectl
	defer func() { waitKubectl = old }()
	waitKubectl = func(_ context.Context, _ program.Program, args ...string) (string, string, int, error) {
		if strings.Contains(strings.Join(args, " "), "for f in *") {
			return "000002.json\n000001.json\n.000003.json\n", "", 0, nil
		}
		if marker == "" {
			return "", "", 7, nil
		}
		return marker, "", 0, nil
	}
	add := []string{"add", "--task", "T1", "--file", "c/ns/pod:/n/000009.json", "--by", "6h", "--next", "none"}

	marker = `{"state":"new_events"}`
	if err := runWait(add); err == nil || !strings.Contains(err.Error(), "終了の印のファイルが、もうあります") || len(bodies) != 0 {
		t.Fatalf("an ended target was registered: %v, %v", err, bodies)
	}
	marker = ""
	if err := runWait(append(add, "--wake-on", "x")); err == nil {
		t.Fatal("--wake-on without --progress was accepted")
	}
	if err := runWait(append(add, "--progress", "c/ns/pod:/n", "--wake-on", "stopped")); err != nil {
		t.Fatal(err)
	}
	progress, _ := bodies[0]["progress"].(map[string]any)
	if progress["last"] != "000002.json" || progress["dir"] != "/n" || progress["wake_on"] != "stopped" {
		t.Fatalf("progress = %v", bodies[0])
	}
	if err := runWait(append(add, "--progress", "c/ns/pod:/n", "--progress-after", "000001.json")); err != nil {
		t.Fatal(err)
	}
	if progress, _ := bodies[1]["progress"].(map[string]any); progress["last"] != "000001.json" {
		t.Fatalf("progress = %v", bodies[1])
	}
}
