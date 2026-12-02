package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/imos/lacia-system/internal/routine"
)

// pendingReceipt is a receipt that waits for the owner, as a conversation
// reads it.
type pendingReceipt struct {
	Token    string
	Sequence uint64
	Text     string
}

// apiRoutineReceipts lists the receipts of a routine that wait for the
// owner, so that a conversation can read them and, at the owner's word, mark
// them as seen: the page is not the only place to do it. Where the routine's
// task follows the matters, no receipt waits.
func (s *Server) apiRoutineReceipts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.findRoutine(id); !ok || s.Routines == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("%sという定期タスクは見つかりません", id)})
		return
	}
	pending := []pendingReceipt{}
	if !s.routineActions() {
		snap, err := s.Routines.Snapshot(id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "受付を読めませんでした。"})
			return
		}
		for _, receipt := range snap.Pending {
			text := receiptBrief(receipt)
			if text == "" {
				text = "実行の問題の記録です。"
			}
			pending = append(pending, pendingReceipt{receipt.Token(), receipt.Sequence, text})
		}
	}
	writeJSON(w, http.StatusOK, pending)
}

// apiCompleteRoutineReceipts marks the receipts named by their tokens as
// seen. A token that names no receipt as it reads now is refused; one whose
// receipt is already marked is passed over, so that a retry is safe.
func (s *Server) apiCompleteRoutineReceipts(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Complete []string
		Actor    string
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": invalidJSONMessage})
		return
	}
	id := r.PathValue("id")
	if _, ok := s.findRoutine(id); !ok || s.Routines == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("%sという定期タスクは見つかりません", id)})
		return
	}
	snap, err := s.Routines.Snapshot(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "受付を読めませんでした。"})
		return
	}
	var sequences []uint64
	for _, token := range in.Complete {
		at := slices.IndexFunc(snap.Receipts, func(receipt routine.Receipt) bool { return receipt.Token() == token })
		if at < 0 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("印%sは、いまの受付と合いません。lacia task matters %sで読み直してください", token, id)})
			return
		}
		if !snap.Receipts[at].Reviewed {
			sequences = append(sequences, snap.Receipts[at].Sequence)
		}
	}
	if len(sequences) > 0 {
		sess, known := s.session(r)
		sum := sha256.Sum256([]byte(strings.Join(in.Complete, "\n")))
		if _, err := s.Routines.Complete(id, routine.Completion{OperationID: fmt.Sprintf("conversation-%x", sum[:8]), Actor: actorFor(in.Actor, sess, known), Sequences: sequences}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "確認の履歴を保存できませんでした。"})
			return
		}
		s.changed()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"changed": len(sequences) > 0})
}
