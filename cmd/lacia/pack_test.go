package main

import (
	"context"
	"strings"
	"testing"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/orgpack"
	"github.com/imos/lacia-system/internal/rules"
)

func TestPackAreaUsesOnlyConfiguredArea(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/.lacia/config.json", `{"format":2,"areas":["business","personal"]}`)
	for _, area := range []string{"", "work", "system"} {
		if err := requirePackArea(root, area); err == nil {
			t.Errorf("accepted %q", area)
		}
	}
	if err := requirePackArea(root, "business"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseSetup([]string{"--pack", "org/guide"}); err == nil {
		t.Fatal("setup accepted a pack without an area")
	}
}

func TestPackDestinationApproval(t *testing.T) {
	ctx := context.Background()
	source, err := orgpack.NewSource("group/guide", "", "")
	if err != nil {
		t.Fatal(err)
	}
	pack := &orgpack.Snapshot{Source: source, Visibility: "internal"}
	for _, tc := range []struct {
		name    string
		dst     packDestination
		prev    int64
		confirm bool
		ok      bool
	}{
		{"private in same organization", packDestination{101, "group/records", "private"}, 0, false, true},
		{"private without cross-organization approval", packDestination{101, "someone/records", "private"}, 0, false, false},
		{"private with cross-organization approval", packDestination{101, "someone/records", "private"}, 0, true, true},
		{"previously approved", packDestination{101, "someone/records", "private"}, 101, false, true},
		{"new destination under same name", packDestination{102, "someone/records", "private"}, 101, false, false},
		{"public with explicit approval", packDestination{101, "someone/records", "public"}, 101, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := packRemoteDestination
			t.Cleanup(func() { packRemoteDestination = original })
			packRemoteDestination = func(context.Context, string) (packDestination, error) { return tc.dst, nil }
			if id, err := verifyPackDestination(ctx, "", pack, tc.prev, tc.confirm); (err == nil) != tc.ok || tc.ok && tc.dst.ID != id {
				t.Fatalf("id = %d, error = %v", id, err)
			}
		})
	}
}

func TestPackRulesReadInOrder(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/.lacia/config.json", `{"format":2,"areas":["work"]}`)
	writeFile(t, root+"/rules/reports.local.md", "利用者の追記")
	source, err := orgpack.NewSource("group/guide", "", "")
	if err != nil {
		t.Fatal(err)
	}
	records, err := disk.OpenRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	pack := &orgpack.Snapshot{
		Source: source, Commit: strings.Repeat("a", 40), RepositoryID: 1, Visibility: "internal",
		Manifest: orgpack.Manifest{Schema: 1, Name: "検証"},
		Files: map[string]string{
			"rules/local.md":         "# 組織の共通の決まり",
			"rules/reports.local.md": "組織の追記",
			"rules/expense.md":       "# 経費の決まり\n\n費用を精算するときに読みます。",
			"rules/writing.md":       "# 置き換えできない本体の決まり",
			"knowledge/contacts.md":  "# 連絡先",
		},
	}
	store, closeStore, err := openPackStore(records)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	if _, err := store.Apply(pack, orgpack.ApplyOptions{Area: "work", DestinationID: 2}); err != nil {
		t.Fatal(err)
	}
	report, err := rules.Load(root, "reports", "オーナーさん")
	if err != nil || strings.Index(report, "組織の追記") < 0 || strings.Index(report, "利用者の追記") <= strings.Index(report, "組織の追記") {
		t.Fatalf("order lost: %v\n%s", err, report)
	}
	core, err := rules.Load(root, "core", "オーナーさん")
	if err != nil || !strings.Contains(core, "knowledge/contacts.md") || !strings.Contains(core, "経費の決まり") && !strings.Contains(core, "expense") ||
		strings.Contains(core, "置き換えできない本体の決まり") {
		t.Fatalf("pack indices or rule precedence lost: %v", err)
	}
	expenses, err := rules.Load(root, "expense", "オーナーさん")
	if err != nil || !strings.Contains(expenses, "費用を精算するときに読みます。") {
		t.Fatalf("custom document: %q (%v)", expenses, err)
	}
}

func TestDailyPackRequiresReviewForSettings(t *testing.T) {
	root := t.TempDir()
	records, err := disk.OpenRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	source, err := orgpack.NewSource("group/guide", "", "")
	if err != nil {
		t.Fatal(err)
	}
	base := &orgpack.Snapshot{
		Source: source, Commit: strings.Repeat("a", 40), RepositoryID: 1, Visibility: "internal",
		Manifest: orgpack.Manifest{Schema: 1, Name: "検証"},
		Files:    map[string]string{"rules/local.md": "最初の文書"},
	}
	store, closeStore, err := openPackStore(records)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	if _, err := store.Apply(base, orgpack.ApplyOptions{Area: "work", DestinationID: 2}); err != nil {
		t.Fatal(err)
	}
	sc := &serveSchedules{serveRun: &serveRun{dir: root}}
	noFetch := func(context.Context, orgpack.Source, string, string) (bool, error) {
		t.Fatal("checked history in a case where we already know we need a decision")
		return false, nil
	}
	current, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	next := *base
	next.Commit = strings.Repeat("b", 40)
	next.Files = map[string]string{"rules/local.md": "新しい文書"}
	if res, err := sc.applyDailyPack(context.Background(), store, current, &next, noFetch); err != nil || len(res.Matters) != 1 || res.Matters[0].Revision != next.Commit {
		t.Fatalf("default should ask before applying: %+v, %v", res, err)
	}
	current, err = store.SetAuto(true)
	if err != nil {
		t.Fatal(err)
	}
	settings := next
	settings.Manifest.Setup.GoogleCalendarOAuth = orgpack.OAuthReference{Path: "auth/calendar.json", Commit: strings.Repeat("c", 40)}
	if res, err := sc.applyDailyPack(context.Background(), store, current, &settings, noFetch); err != nil || len(res.Matters) != 1 || !strings.Contains(res.Matters[0].Summary, "Google Calendar") {
		t.Fatalf("settings changes should ask: %+v, %v", res, err)
	}
	prev := packRemoteDestination
	t.Cleanup(func() { packRemoteDestination = prev })
	packRemoteDestination = func(context.Context, string) (packDestination, error) {
		return packDestination{2, "group/records", "private"}, nil
	}
	forward := func(context.Context, orgpack.Source, string, string) (bool, error) { return true, nil }
	if res, err := sc.applyDailyPack(context.Background(), store, current, &next, forward); err != nil || len(res.Matters) != 0 {
		t.Fatalf("documents should apply automatically: %+v, %v", res, err)
	}
	current, err = store.Load()
	if err != nil || current.Current == nil || current.Current.Commit != next.Commit {
		t.Fatalf("wrong applied snapshot: %+v, %v", current.Current, err)
	}
}
