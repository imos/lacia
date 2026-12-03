package main

import (
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
	"github.com/imos/lacia-system/internal/web"
)

// Where the matters of a routine are followed in its receipts, lacia task
// matters shows the receipts that wait for the owner and closes the ones
// named: the owner need not open the page to put a notice off.
func TestTaskMattersClosesReceipts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".lacia", "config.json"), `{"format":2,"areas":["work"]}`)
	writeFile(t, filepath.Join(root, "areas", "work", "routines", "S1001", "routine.md"), "---\nid: S1001\ntitle: 更新の確認\ndaily: \"17:00\"\n---\n\n確かめます。\n")
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	routines := routine.NewStore(root)
	if _, _, err := routines.Accept("S1001", routine.Result{RunID: "first", Summary: "本体の新しいバージョンv0.1.4が出ています。",
		Matters: []routine.Matter{{Key: "update", Revision: "period:2026-12-15", Summary: "本体の新しいバージョンv0.1.4が出ています。"}}}); err != nil {
		t.Fatal(err)
	}
	handler, err := (&web.Server{Store: store, Routines: routines}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	t.Setenv("LACIA_API", server.URL)

	out, _, err := captureMirrorTask(t, "matters", "--root", root, "S1001")
	token := regexp.MustCompile(`r1-[0-9a-f]+`).FindString(out)
	if err != nil || token == "" || !strings.Contains(out, "受付1  本体の新しいバージョンv0.1.4が出ています。") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if out, _, err := captureMirrorTask(t, "matters", "--root", root, "S1001", token); err != nil || !strings.Contains(out, "解決を記録しました") {
		t.Fatalf("close: %v\n%s", err, out)
	}
	if snapshot, err := routines.Snapshot("S1001"); err != nil || len(snapshot.Pending) != 0 {
		t.Fatalf("pending = %+v, %v", snapshot.Pending, err)
	}
	if out, _, err := captureMirrorTask(t, "matters", "--root", root, "S1001", token); err != nil || !strings.Contains(out, "すでに記録されています") {
		t.Errorf("close again: %v\n%s", err, out)
	}
	if out, _, err := captureMirrorTask(t, "matters", "--root", root, "S1001"); err != nil || !strings.Contains(out, "用件はありません") {
		t.Errorf("list after: %v\n%s", err, out)
	}
	if _, _, err := captureMirrorTask(t, "matters", "--root", root, "S9999"); err == nil {
		t.Error("a routine that does not exist has matters")
	}
}
