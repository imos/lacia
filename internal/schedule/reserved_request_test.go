package schedule

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReservedRequestSurvivesRestartAndReleaseRaces(t *testing.T) {
	dispatch, _, routing := setupDispatch(t)
	open := func(id string) bool { return id == "T0001" }
	dispatch.HandoffTaskOpen = open
	now := time.Now()
	owner := OwnerInput{Text: "元の依頼", Active: true}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if e, err := dispatch.ReserveRequest("tell", "chat", "local", "work", "参考資料", owner, "T0001", "child", now); err != nil || e.Status != Reserved {
				t.Errorf("reserve: %s %v", e.Status, err)
			}
		})
	}
	wg.Wait()
	if len(dispatch.List("")) != 1 {
		t.Fatal("duplicate reservations")
	}
	dispatch, err := OpenDispatch(dispatch.State, routing)
	if err != nil {
		t.Fatal(err)
	}
	dispatch.HandoffTaskOpen = open
	for range 8 {
		wg.Go(func() {
			if e, err := dispatch.ReleaseRequest("chat", "child", now); err != nil || e.Status != WaitingConnection || e.ID != "tell" {
				t.Errorf("release: %+v %v", e, err)
			}
		})
	}
	wg.Wait()
	if len(dispatch.List("")) != 1 {
		t.Fatal("duplicate deliveries")
	}
	claim := strings.Repeat("a", 32)
	if err := dispatch.Start("desk", "tell", claim, now); err != nil {
		t.Fatal(err)
	}
	if err := dispatch.Start("desk", "tell", strings.Repeat("b", 32), now); err == nil {
		t.Error("a second claim was accepted")
	}
	if _, err := dispatch.CancelRequest("tell", "T0001", now); err == nil {
		t.Error("an execution already in progress was cancelled")
	}
}

func TestReservedRequestStopsBeforeStart(t *testing.T) {
	for _, scenario := range []string{"expired before release", "expired after release", "cancelled before release", "cancelled after release", "closed after release"} {
		t.Run(scenario, func(t *testing.T) {
			dispatch, _, _ := setupDispatch(t)
			open := true
			dispatch.HandoffTaskOpen = func(string) bool { return open }
			now := time.Now()
			if _, err := dispatch.ReserveRequest("tell", "chat", "local", "work", "資料", OwnerInput{Text: "発言", Active: true}, "T0001", "child", now); err != nil {
				t.Fatal(err)
			}
			if scenario == "expired before release" {
				now = now.Add(ReservedRequestExpiry)
			}
			if scenario == "cancelled before release" {
				if _, err := dispatch.CancelRequest("tell", "T0001", now); err != nil {
					t.Fatal(err)
				}
			}
			e, err := dispatch.ReleaseRequest("chat", "child", now)
			switch scenario {
			case "expired before release":
				if err == nil {
					t.Fatal("expired reservation was released")
				}
			case "cancelled before release":
				if err != nil || e.Status != Skipped {
					t.Fatalf("cancelled reservation was released: %s %v", e.Status, err)
				}
			default:
				if err != nil || e.Status != WaitingConnection {
					t.Fatalf("reservation could not be released: %s %v", e.Status, err)
				}
			}
			switch scenario {
			case "expired after release":
				now = now.Add(ReservedRequestExpiry)
			case "cancelled after release":
				if _, err := dispatch.CancelRequest("tell", "T0001", now); err != nil {
					t.Fatal(err)
				}
			case "closed after release":
				open = false
			}
			if err := dispatch.Start("desk", "tell", strings.Repeat("a", 32), now); err == nil {
				t.Fatal("invalid reservation was accepted by a device")
			}
		})
	}
}
