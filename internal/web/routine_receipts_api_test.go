package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func receiptsAPI(t *testing.T, h http.Handler, method, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/routines/S1001/receipts", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// A conversation reads the receipts that wait for the owner and, at the
// owner's word, marks them as seen: the page is not the only place to do it.
func TestConversationMarksReceiptsAsSeen(t *testing.T) {
	s, h := setupRoutine(t)
	acceptRoutine(t, s, "S1001", "first")
	acceptRoutine(t, s, "S1001", "second")
	code, body := receiptsAPI(t, h, http.MethodGet, "")
	var pending []pendingReceipt
	if err := json.Unmarshal([]byte(body), &pending); code != 200 || err != nil || len(pending) != 2 || pending[0].Sequence != 1 || !strings.Contains(pending[1].Text, "secondの結果です") {
		t.Fatalf("pending = %d %s", code, body)
	}
	// A token that names no receipt as it reads now closes nothing.
	if code, body := receiptsAPI(t, h, http.MethodPost, `{"complete":["r1-00000000"]}`); code != http.StatusConflict || !strings.Contains(body, "lacia task matters S1001") {
		t.Fatalf("a token of another reading: %d %s", code, body)
	}
	if code, body := receiptsAPI(t, h, http.MethodPost, `{"complete":["`+pending[0].Token+`"],"actor":"local-claude"}`); code != 200 || !strings.Contains(body, `"changed":true`) {
		t.Fatalf("complete: %d %s", code, body)
	}
	snap, err := s.Routines.Snapshot("S1001")
	if err != nil || len(snap.Pending) != 1 || snap.Pending[0].Sequence != 2 {
		t.Fatalf("pending after = %+v, %v", snap.Pending, err)
	}
	if last := snap.History[len(snap.History)-1]; last.Completion == nil || last.Completion.Actor != "local-claude" || len(last.Completion.Sequences) != 1 {
		t.Errorf("history = %+v", last)
	}
	// Again: nothing changes, and nothing fails.
	if code, body := receiptsAPI(t, h, http.MethodPost, `{"complete":["`+pending[0].Token+`"]}`); code != 200 || !strings.Contains(body, `"changed":false`) {
		t.Fatalf("complete again: %d %s", code, body)
	}
	if code, _ := receiptsAPI(t, h, http.MethodGet, ""); code != 200 {
		t.Fatal("list after")
	}
	// Where the routine's task follows the matters, no receipt waits.
	s.RoutineActions = true
	if code, body := receiptsAPI(t, h, http.MethodGet, ""); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Errorf("with the routine's task: %d %s", code, body)
	}
}
