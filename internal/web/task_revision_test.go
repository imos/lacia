package web

import (
	"context"
	"net/http"
	"testing"

	"github.com/imos/lacia-system/internal/testrecords"

	"github.com/imos/lacia-system/internal/task"
)

func TestTaskListAdvertisesPublishedRevision(t *testing.T) {
	store, err := task.Open(testrecords.Init(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	const revision = "0123456789012345678901234567890123456789"
	server := &Server{Store: store, PublishedRevision: func(context.Context) string { return revision }}
	handler, err := server.Handler()
	if err != nil {
		t.Fatal(err)
	}
	status, _, header := get(t, handler, "/api/tasks")
	if status != http.StatusOK || header.Get(task.RevisionHeader) != revision {
		t.Fatalf("status=%d revision=%q", status, header.Get(task.RevisionHeader))
	}
}
