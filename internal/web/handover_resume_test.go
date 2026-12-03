package web

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/handover"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/wait"
)

var testLaunchProfile = strings.Repeat("a", 64)
var testLaunchHome = handover.HomeFingerprint("")

func startTestResumption(h http.Handler, id, host, attempt, profile string) int {
	return dispatchMacHandover(h, id, fmt.Sprintf(`{"start":%q,"place":"local","attempt":%q,"launch_profile":%q}`, host, attempt, profile))
}

func endTestContinuation(h http.Handler, id, attempt string, code int) int {
	return dispatchMacHandover(h, id, fmt.Sprintf(`{"attempt":%q,"end":%d,"launch_profile":%q,"launch_home":%q,"tail":"internal output"}`, attempt, code, testLaunchProfile, testLaunchHome))
}

func acknowledgeLaunch(h http.Handler, who caller.Caller, id, attempt string) int {
	return status(h, who, "/api/handovers/"+id, fmt.Sprintf(`{"ack":true,"attempt":%q}`, attempt))
}

func prepareEndedContinuation(t *testing.T, h http.Handler, agent caller.Caller, attempt string, exit int) string {
	t.Helper()
	id := addMacHandover(t, h, caller.Caller{}, "local-"+agent.Agents[0].Kind, "")
	if code := startTestResumption(h, id, "mac", attempt, ""); code != http.StatusOK {
		t.Fatalf("start = %d", code)
	}
	if code := acknowledgeLaunch(h, agent, id, attempt); code != http.StatusOK {
		t.Fatalf("receipt = %d", code)
	}
	if code := endTestContinuation(h, id, attempt, exit); code != http.StatusOK {
		t.Fatalf("end = %d", code)
	}
	return id
}

func TestEndedHandoverRestartsOnTheSameDevice(t *testing.T) {
	for _, initial := range []caller.Caller{macCodex, macClaude} {
		kind := initial.Agents[0].Kind
		t.Run(kind, func(t *testing.T) {
			store, s, h, _ := setupWaits(t)
			setDestinationTestServer(s)
			root := t.TempDir()
			var err error
			s.Handovers, err = handover.Open(testDir(t, root))
			if err != nil {
				t.Fatal(err)
			}
			exit := 0
			if kind == caller.Claude {
				exit = 2
			}
			id := prepareEndedContinuation(t, h, initial, "initial", exit)
			// Reopen the durable outbox and repeat the report.
			s.Handovers, err = handover.Open(testDir(t, root))
			if err != nil {
				t.Fatal(err)
			}
			if code := endTestContinuation(h, id, "initial", exit); code != http.StatusOK {
				t.Fatalf("repeat end = %d", code)
			}
			s.TickWaits()
			nextID := resumeID(id)
			next, err := s.Handovers.Get(nextID)
			if err != nil || next.Version != 2 || next.Resume == nil || next.Resume.Original != id || next.Resume.Profile != testLaunchProfile || next.Next != "local-"+kind ||
				len(s.Handovers.List(nil)) != 2 || strings.Contains(next.Then, "結果を確かめてください。") {
				t.Fatalf("replacement = %+v, %v", next, err)
			}
			got, _ := store.Get("T1001")
			if got.Status != task.Doing || got.OwnerSession != initial.Key() {
				t.Fatalf("owner changed before receipt: %+v", got)
			}
			for _, wrong := range []struct{ host, profile string }{
				{"another-mac", testLaunchProfile},
				{"mac", strings.Repeat("b", 64)},
				{"mac", ""}, // older watchers do not attest their selected profile
			} {
				if code := startTestResumption(h, nextID, wrong.host, "different", wrong.profile); code != http.StatusConflict {
					t.Fatalf("incompatible start = %d", code)
				}
			}
			if code := startTestResumption(h, nextID, "mac", "second", testLaunchProfile); code != http.StatusOK {
				t.Fatalf("replacement start = %d", code)
			}
			recipient := initial
			recipient.Agents = []caller.Agent{{Kind: kind, PID: 400, Session: "replacement"}}
			if code := acknowledgeLaunch(h, recipient, nextID, "not-the-launch"); code != http.StatusConflict {
				t.Fatalf("unrelated receipt = %d", code)
			}
			if code := acknowledgeLaunch(h, recipient, nextID, "second"); code != http.StatusOK {
				t.Fatalf("replacement receipt = %d", code)
			}
			got, _ = store.Get("T1001")
			log := logOf(t, store, got.ID)
			if got.Status != task.Doing || got.OwnerSession != recipient.Key() || strings.Contains(log, "終了コード") || strings.Contains(log, "internal output") {
				t.Fatalf("replacement owner or task log: %+v\n%s", got, log)
			}
		})
	}
}

func TestTaskMovesOnBeforeAutomaticReceipt(t *testing.T) {
	for _, newStatus := range []task.Status{task.Doing, task.Review} {
		t.Run(string(newStatus), func(t *testing.T) {
			store, s, h, _ := setupWaits(t)
			setDestinationTestServer(s)
			id := prepareEndedContinuation(t, h, macCodex, "initial", 0)
			next := resumeID(id)
			if code := startTestResumption(h, next, "mac", "second", testLaunchProfile); code != http.StatusOK {
				t.Fatalf("start = %d", code)
			}
			if newStatus == task.Doing {
				_, _, _ = store.Claim("T1001", task.Owner{Session: "took-over", Label: "work-codex"}, "fixture", "")
			} else {
				_, _, _ = store.SetStatus("T1001", newStatus, "fixture", "")
			}
			if code := acknowledgeLaunch(h, otherMacCodex, next, "second"); code != http.StatusConflict {
				t.Fatalf("stale receipt = %d", code)
			}
			s.TickWaits()
			got, _ := store.Get("T1001")
			item, _ := s.Handovers.Get(next)
			if got.Status != newStatus || got.OwnerSession == otherMacCodex.Key() || item.State != handover.Skipped {
				t.Fatalf("stale reservation: owner=%+v, handover=%+v", got, item)
			}
		})
	}
}

func TestRecoveryCreatesAnOutboxEntryAfterRestart(t *testing.T) {
	store, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	root := t.TempDir()
	var err error
	s.Handovers, err = handover.Open(testDir(t, root))
	if err != nil {
		t.Fatal(err)
	}
	id := addMacHandover(t, h, caller.Caller{}, "local-codex", "")
	if code := startTestResumption(h, id, "mac", "initial", ""); code != http.StatusOK {
		t.Fatalf("start = %d", code)
	}
	if code := acknowledgeLaunch(h, macCodex, id, "initial"); code != http.StatusOK {
		t.Fatalf("ack = %d", code)
	}
	if _, _, err := s.Handovers.Update(id, func(item *handover.Handover) bool {
		item.Ended, item.LaunchProfile, item.LaunchHome = *now, testLaunchProfile, testLaunchHome
		return true
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s.Handovers, err = handover.Open(testDir(t, root))
		if err != nil {
			t.Fatal(err)
		}
		s.TickWaits()
	}
	item, err := s.Handovers.Get(resumeID(id))
	got, _ := store.Get("T1001")
	if err != nil || item.State != handover.Queued || len(s.Handovers.List(nil)) != 2 ||
		got.Status != task.Doing || got.OwnerSession != macCodex.Key() {
		t.Fatalf("outbox recovery: %+v, %v; task %+v", item, err, got)
	}
}

func TestOldEndedHandoverDoesNotStartOnUpgradeOrReplay(t *testing.T) {
	store, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	id := addMacHandover(t, h, caller.Caller{}, "local-codex", "")
	if code := startTestResumption(h, id, "mac", "old", ""); code != http.StatusOK {
		t.Fatalf("start = %d", code)
	}
	as(t, h, macCodex, "POST", "/api/handovers/"+id, `{"ack":true}`)
	if code := dispatchMacHandover(h, id, `{"attempt":"old","end":0}`); code != http.StatusOK {
		t.Fatalf("legacy end = %d", code)
	}
	if code := endTestContinuation(h, id, "old", 0); code != http.StatusOK {
		t.Fatalf("legacy end replay = %d", code)
	}
	s.TickWaits()
	got, _ := store.Get("T1001")
	if got.Status != task.Doing || got.OwnerSession != macCodex.Key() || len(s.Handovers.List(nil)) != 1 {
		t.Fatalf("upgrading old state started a task: %+v", got)
	}
}

func TestChildThatEndsBeforeReceiptIsRetriedAtBoundedRate(t *testing.T) {
	store, s, h, now := setupWaits(t)
	setDestinationTestServer(s)
	initial := prepareEndedContinuation(t, h, macCodex, "initial", 0)
	id := resumeID(initial)
	for n := 0; n < wait.WakeLimit; n++ {
		attempt := fmt.Sprintf("attempt-%d", n)
		if code := startTestResumption(h, id, "mac", attempt, testLaunchProfile); code != http.StatusOK {
			t.Fatalf("start %d = %d", n, code)
		}
		if code := dispatchMacHandover(h, id, fmt.Sprintf(`{"attempt":%q,"via":"started"}`, attempt)); code != http.StatusOK {
			t.Fatalf("via %d = %d", n, code)
		}
		if code := endTestContinuation(h, id, attempt, 1); code != http.StatusOK {
			t.Fatalf("end %d = %d", n, code)
		}
		id = resumeID(id)
	}
	got, _ := store.Get("T1001")
	_, home, _ := get(t, h, "/")
	_, detail, _ := get(t, h, "/tasks/T1001")
	if got.Status != task.Doing || got.OwnerSession != macCodex.Key() ||
		!strings.Contains(home, "異常終了が6件") || !strings.Contains(home, "正常終了のあとに続きを始めたのは1件") ||
		strings.Contains(detail, "異常終了") || strings.Contains(logOf(t, store, got.ID), "終了コード") {
		t.Fatalf("notice or task changed: %+v, notices=%v", got, s.continuationHealth(*now))
	}
	if code := startTestResumption(h, id, "mac", "limited", testLaunchProfile); code != http.StatusConflict {
		t.Fatalf("over limit = %d", code)
	}
	*now = now.Add(wait.WakeWindow)
	if code := startTestResumption(h, id, "mac", "after-pause", testLaunchProfile); code != http.StatusOK {
		t.Fatalf("after pause = %d", code)
	}
	if len(s.continuationHealth(*now)) != 0 {
		t.Fatal("stale operational notice stayed visible")
	}
}

func TestReceiptProofIsVisibleOnlyToTheRegisteredWorker(t *testing.T) {
	_, s, h, _ := setupWaits(t)
	setDestinationTestServer(s)
	id := prepareEndedContinuation(t, h, macCodex, "original-proof", 0)
	next := resumeID(id)
	if code := startTestResumption(h, next, "mac", "replacement-proof", testLaunchProfile); code != http.StatusOK {
		t.Fatalf("replacement start = %d", code)
	}
	for _, path := range []string{"/api/handovers/" + next, "/api/handovers?task=T1001&all=1"} {
		_, page, _ := get(t, h, path)
		if strings.Contains(page, "replacement-proof") || strings.Contains(page, "original-proof") {
			t.Fatalf("public response exposed receipt proof: %s", path)
		}
	}
	worker := httptest.NewRequest("GET", "/api/handovers/"+next, nil)
	worker.Header.Set("Authorization", "Bearer fixture-key")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, worker)
	if !strings.Contains(out.Body.String(), "replacement-proof") {
		t.Fatal("registered worker could not reconcile its reservation")
	}
	wrongHome := otherMacCodex
	wrongHome.Agents = []caller.Agent{{Kind: caller.Codex, PID: 45, Session: "wrong-home", Home: "/other"}}
	if code := acknowledgeLaunch(h, wrongHome, next, "replacement-proof"); code != http.StatusConflict {
		t.Fatalf("receipt from a different settings directory = %d", code)
	}
	req := httptest.NewRequest("PATCH", "/api/handovers/"+next, strings.NewReader(`{"ack":true,"attempt":"replacement-proof"}`))
	req.Header.Set(caller.Header, otherMacCodex.Encode())
	for range 2 {
		out = httptest.NewRecorder()
		h.ServeHTTP(out, req.Clone(req.Context()))
		if out.Code != http.StatusOK || strings.Contains(out.Body.String(), "replacement-proof") {
			t.Fatalf("receipt = %d %s", out.Code, out.Body.String())
		}
		req.Body = io.NopCloser(strings.NewReader(`{"ack":true,"attempt":"replacement-proof"}`))
	}
}
