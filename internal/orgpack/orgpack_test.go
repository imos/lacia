package orgpack

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
)

const (
	baseCommit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newCommit  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	nextCommit = "cccccccccccccccccccccccccccccccccccccccc"
	rootTree   = "dddddddddddddddddddddddddddddddddddddddd"
	packTreeID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	rulesTree  = "ffffffffffffffffffffffffffffffffffffffff"
)

func sourceForTest(t *testing.T) Source {
	t.Helper()
	source, err := NewSource("Example/Guide", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func TestSource(t *testing.T) {
	source := sourceForTest(t)
	if source != (Source{"example/guide", "main", "defaults"}) {
		t.Fatalf("got %+v", source)
	}
	if _, err := NewSource("example/guide", "release/v1.2", "company/defaults"); err != nil {
		t.Fatal(err)
	}
	for _, input := range [][3]string{
		{"https://github.com/example/guide", "", ""},
		{"example/../guide", "", ""},
		{"example/guide.git", "", ""},
		{"example/guKde", "", ""},
		{"example/guide", "refs/tags/latest", ""},
		{"example/guide", "HEAD", ""},
		{"example/guide", "test.lock/sub", ""},
		{"example/guide", "owner:main", ""},
		{"example/guide", "", "dir/../defaults"},
		{"example/guide", "", "dir//defaults"},
		{"example/guide", "", "/defaults"},
		{"example/guide", "", "dir/.git"},
	} {
		if _, err := NewSource(input[0], input[1], input[2]); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

type gitFixture struct {
	response map[string]any
	blobs    []string
}

func (g *gitFixture) fetcher() Fetcher {
	return Fetcher{get: func(_ context.Context, endpoint string, result any) error {
		value, ok := g.response[endpoint]
		if !ok {
			return fmt.Errorf("unexpected request to %s", endpoint)
		}
		if strings.Contains(endpoint, "/git/blobs/") {
			g.blobs = append(g.blobs, endpoint)
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, result)
	}}
}

func documentFixture(path, body string) (treeEntry, map[string]any) {
	data := []byte(body)
	sha := gitBlobSHA(data)
	return treeEntry{Path: path, Mode: "100644", Type: "blob", Size: len(data), SHA: sha}, map[string]any{
		"sha": sha, "size": len(data), "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data),
	}
}

func treeFixture(id string, entries ...treeEntry) any {
	return map[string]any{"sha": id, "tree": entries}
}

func newGitFixture(manifestJSON string, change func(*treeEntry)) *gitFixture {
	const repo = "repos/example/guide"
	manifest, manifestBlob := documentFixture("pack.json", manifestJSON)
	rule, ruleBlob := documentFixture("local.md", "# Example\n")
	rules := treeEntry{Path: "rules", Mode: "040000", Type: "tree", SHA: rulesTree}
	change(&rule)
	return &gitFixture{response: map[string]any{
		repo:                                map[string]any{"id": 10, "full_name": "Example/Guide", "visibility": "private"},
		repo + "/git/ref/heads/main":        map[string]any{"ref": "refs/heads/main", "object": map[string]string{"type": "commit", "sha": baseCommit}},
		repo + "/git/commits/" + baseCommit: map[string]any{"sha": baseCommit, "tree": map[string]string{"sha": rootTree}},
		repo + "/git/trees/" + rootTree: treeFixture(rootTree,
			treeEntry{Path: "defaults", Mode: "040000", Type: "tree", SHA: packTreeID},
			treeEntry{Path: "private", Mode: "040000", Type: "tree", SHA: strings.Repeat("1", 40)},
		),
		repo + "/git/trees/" + packTreeID:   treeFixture(packTreeID, manifest, rules),
		repo + "/git/trees/" + rulesTree:    treeFixture(rulesTree, rule),
		repo + "/git/blobs/" + manifest.SHA: manifestBlob,
		repo + "/git/blobs/" + rule.SHA:     ruleBlob,
	}}
}

func TestFetchPinnedDocuments(t *testing.T) {
	json := `{"schema":1,"name":"Example","requires":"1.2.3","setup":{"github_org":"example","google_calendar_oauth":{"path":"private/settings.json","commit":"` + newCommit + `"}}}`
	git := newGitFixture(json, func(*treeEntry) {})
	fetcher := git.fetcher()
	source := sourceForTest(t)
	got, err := fetcher.Fetch(t.Context(), source, "", "v1.10.0")
	if err != nil {
		t.Fatal(err)
	}
	if got.Commit != baseCommit || got.Visibility != "private" || got.RepositoryID != 10 ||
		got.Files["rules/local.md"] != "# Example\n" || got.Manifest.Setup.GoogleCalendarOAuth.Commit != newCommit ||
		len(got.Files) != 1 || len(git.blobs) != 2 {
		t.Fatalf("got %+v from %v", got, git.blobs)
	}
	delete(git.response, "repos/example/guide/git/ref/heads/main")
	if _, err := fetcher.Fetch(t.Context(), source, baseCommit, "v1.2.3"); err != nil {
		t.Fatalf("pinned fetch depended on the current branch: %v", err)
	}
}

func TestFetchRejectsInvalidTreeBeforeReadingBlobs(t *testing.T) {
	for label, change := range map[string]func(*treeEntry){
		"symlink":    func(e *treeEntry) { e.Mode = "120000" },
		"gitlink":    func(e *treeEntry) { e.Mode, e.Type = "160000", "commit" },
		"executable": func(e *treeEntry) { e.Mode = "100755" },
		"large":      func(e *treeEntry) { e.Size = maxDocumentBytes + 1 },
		"script":     func(e *treeEntry) { e.Path = "run.sh" },
		"wrong path": func(e *treeEntry) { e.Path = "../outside.md" },
	} {
		t.Run(label, func(t *testing.T) {
			git := newGitFixture(`{"schema":1,"name":"Example"}`, change)
			if _, err := git.fetcher().Fetch(t.Context(), sourceForTest(t), "", ""); err == nil || len(git.blobs) != 0 {
				t.Fatalf("err=%v, blobs fetched=%v", err, git.blobs)
			}
		})
	}
}

func TestFetchRejectsNewerVersionAndCredentialFields(t *testing.T) {
	for _, manifest := range []string{
		`{"schema":1,"name":"Example","requires":"2.0.0"}`,
		`{"schema":1,"name":"Example","requires":"2.0.0","Requires":"1.0.0"}`,
		`{"schema":1,"name":"Example","setup":{"google_client_secret":"fixture-secret"}}`,
		`{"schema":1,"name":"Example","setup":{"google_calendar_oauth":{"path":"https://example.test/token.json","commit":"` + newCommit + `"}}}`,
	} {
		git := newGitFixture(manifest, func(*treeEntry) {})
		_, err := git.fetcher().Fetch(t.Context(), sourceForTest(t), "", "v1.2.3")
		if err == nil || strings.Contains(err.Error(), "fixture-secret") || len(git.blobs) != 1 {
			t.Fatalf("err=%v, blobs fetched=%v", err, git.blobs)
		}
	}
}

func TestFetchRejectsUnmatchedBlob(t *testing.T) {
	git := newGitFixture(`{"schema":1,"name":"Example"}`, func(*treeEntry) {})
	original, _ := documentFixture("local.md", "# Example\n")
	_, changed := documentFixture("local.md", "# Invalid\n")
	changed["sha"] = original.SHA
	git.response["repos/example/guide/git/blobs/"+original.SHA] = changed
	if _, err := git.fetcher().Fetch(t.Context(), sourceForTest(t), "", ""); err == nil {
		t.Fatal("accepted a document differing from its Git object")
	}
}

func TestFastForwardRequiresKnownMergeBase(t *testing.T) {
	git := &gitFixture{response: map[string]any{}}
	path := "repos/example/guide/compare/" + baseCommit + "..." + newCommit + "?per_page=1&page=1"
	for _, tc := range []struct {
		status, mergeBase string
		allowed           bool
	}{
		{"ahead", baseCommit, true},
		{"ahead", nextCommit, false},
		{"behind", baseCommit, false},
		{"diverged", baseCommit, false},
	} {
		git.response[path] = map[string]any{"status": tc.status, "merge_base_commit": map[string]string{"sha": tc.mergeBase}}
		got, err := git.fetcher().FastForward(t.Context(), sourceForTest(t), baseCommit, newCommit)
		if err != nil || got != tc.allowed {
			t.Fatalf("got %t (%v) for %+v", got, err, tc)
		}
	}
}

func sample(t *testing.T, commit, contents string) *Snapshot {
	return &Snapshot{
		Source: sourceForTest(t), Commit: commit, RepositoryID: 10, Visibility: "private",
		Manifest: Manifest{Schema: 1, Name: "Example"}, Files: map[string]string{"rules/local.md": contents},
	}
}

func testStore(t *testing.T) (Store, *disk.Dir) {
	t.Helper()
	dir, err := disk.OpenRecords(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	locks, err := disk.OpenTools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { locks.Close() })
	return NewStore(dir, locks), dir
}

func TestStoreUpdateAndRecovery(t *testing.T) {
	store, dir := testStore(t)
	state, err := store.Load()
	if err != nil || state.Current != nil {
		t.Fatalf("empty store returned %+v, %v", state, err)
	}
	opts := ApplyOptions{Area: "work", DestinationID: 20}
	if _, err := store.Apply(sample(t, baseCommit, "original"), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetAuto(true); err != nil {
		t.Fatal(err)
	}
	opts.Automatic, opts.FastForward, opts.ExpectedBase = true, true, baseCommit
	next := sample(t, newCommit, "changed")
	wrong := opts
	wrong.DestinationID++
	if _, err := store.Apply(next, wrong); !errors.Is(err, ErrPackChanged) {
		t.Fatalf("accepted changed destination: %v", err)
	}
	for _, apply := range []func(){
		func() { opts.FastForward = false },
		func() { opts.FastForward = true; next.Manifest.Setup.GitHubOrg = "another" },
		func() {
			next.Manifest.Setup.GitHubOrg = ""
			next.Manifest.Setup.GoogleCalendarOAuth = OAuthReference{Path: "secrets/calendar.json", Commit: newCommit}
		},
		func() { next.Manifest.Setup.GoogleCalendarOAuth = OAuthReference{}; next.RepositoryID++ },
		func() { next.RepositoryID--; next.Visibility = "public" },
	} {
		apply()
		if _, err := store.Apply(next, opts); err == nil {
			t.Fatal("automatically applied unapproved change")
		}
	}
	next.Visibility = "private"
	state, err = store.Apply(next, opts)
	if err != nil || !state.Auto || state.Current.Commit != newCommit || state.Previous.Commit != baseCommit {
		t.Fatalf("apply returned %+v, %v", state, err)
	}
	contents, err := dir.ReadFile(StateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(StateFile, []byte(strings.Replace(string(contents), "changed", "edited", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("missed a local edit")
	}
	state, err = store.Rollback()
	if err != nil || state.Auto || state.Current.Commit != baseCommit || state.Previous != nil || !maps.Equal(state.Current.Files, map[string]string{"rules/local.md": "original"}) {
		t.Fatalf("rollback returned %+v, %v", state, err)
	}
}

func TestStoreApprovesManifestChangeAndPreservesAutomaticPreference(t *testing.T) {
	store, _ := testStore(t)
	opts := ApplyOptions{Area: "work", DestinationID: 20}
	if _, err := store.Apply(sample(t, baseCommit, "base"), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetAuto(true); err != nil {
		t.Fatal(err)
	}
	candidate := sample(t, newCommit, "base")
	candidate.Manifest.Setup.GoogleCalendarOAuth = OAuthReference{Release: "oauth-v1", Asset: "calendar.json", AssetID: 12}
	opts.ExpectedBase = baseCommit
	state, err := store.Apply(candidate, opts)
	if err != nil || !state.Auto || state.Current.Commit != newCommit {
		t.Fatalf("approved update returned %+v, %v", state, err)
	}
	state, err = store.Rollback()
	if err != nil || state.Auto || state.Current.Commit != baseCommit || state.Previous.Commit != newCommit {
		t.Fatalf("rollback returned %+v, %v", state, err)
	}
}

func TestStoreConcurrentUpdateUsesExpectedBase(t *testing.T) {
	store, _ := testStore(t)
	opts := ApplyOptions{Area: "work", DestinationID: 20}
	if _, err := store.Apply(sample(t, baseCommit, "base"), opts); err != nil {
		t.Fatal(err)
	}
	opts.ExpectedBase = baseCommit
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, commit := range []string{newCommit, nextCommit} {
		candidate := sample(t, commit, commit)
		group.Go(func() {
			_, err := store.Apply(candidate, opts)
			results <- err
		})
	}
	group.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrPackChanged) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful concurrent updates, want one", successes)
	}
}

func TestChangedFilesReportsAddedEmptyAndRemovedFiles(t *testing.T) {
	base := sample(t, baseCommit, "removed")
	next := sample(t, newCommit, "")
	delete(next.Files, "rules/local.md")
	next.Files["knowledge/new.md"] = ""
	next.Manifest.Name = "Updated"
	want := []string{"knowledge/new.md", "pack.json", "rules/local.md"}
	if got := ChangedFiles(base, next); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A repository renamed within its owner is followed: GitHub answers for the
// old name, and the rest is read under the new one. A move to another owner
// is refused.
func TestFetchFollowsRenameWithinOwner(t *testing.T) {
	json := `{"schema":1,"name":"Example","requires":"1.2.3","setup":{"github_org":"example"}}`
	git := newGitFixture(json, func(*treeEntry) {})
	renamed := map[string]any{}
	for endpoint, value := range git.response {
		renamed[strings.Replace(endpoint, "repos/example/guide", "repos/example/handbook", 1)] = value
	}
	renamed["repos/example/guide"] = map[string]any{"id": 10, "full_name": "Example/Handbook", "visibility": "private"}
	git.response = renamed
	got, err := git.fetcher().Fetch(t.Context(), sourceForTest(t), "", "v1.10.0")
	if err != nil {
		t.Fatal(err)
	}
	if got.Source.Repository != "example/handbook" || got.Commit != baseCommit || got.RepositoryID != 10 {
		t.Fatalf("got %+v", got)
	}

	store, _ := testStore(t)
	opts := ApplyOptions{Area: "work", DestinationID: 20}
	if _, err := store.Apply(sample(t, baseCommit, "base"), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetAuto(true); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	next := sample(t, newCommit, "changed")
	next.Source.Repository = "example/handbook"
	if !SameRepository(state.Current, next) || !CanAutoApply(state, next, true) {
		t.Fatal("did not take the renamed repository as the same source")
	}
	opts.Automatic, opts.FastForward, opts.ExpectedBase = true, true, baseCommit
	if state, err = store.Apply(next, opts); err != nil || state.Current.Source.Repository != "example/handbook" {
		t.Fatalf("apply returned %+v, %v", state, err)
	}
	for _, change := range []func(*Snapshot){
		func(s *Snapshot) { s.Source.Repository = "another/handbook" },
		func(s *Snapshot) { s.RepositoryID++ },
		func(s *Snapshot) { s.Source.Directory = "other" },
	} {
		other := sample(t, nextCommit, "changed")
		other.Source.Repository = "example/handbook"
		change(other)
		if SameRepository(state.Current, other) {
			t.Fatalf("took %+v as the same source", other.Source)
		}
	}

	git.response["repos/example/guide"] = map[string]any{"id": 10, "full_name": "Another/Guide", "visibility": "private"}
	if _, err := git.fetcher().Fetch(t.Context(), sourceForTest(t), "", "v1.10.0"); err == nil {
		t.Fatal("followed a move to another owner")
	}
}

// The lock lives in the state of the machine, so that records on a
// directory that keeps no flock (a Mac folder shared into Docker Desktop)
// still keep the record of the pack whole. A new install makes no lock in
// the records.
func TestStoreLocksInState(t *testing.T) {
	store, dir := testStore(t)
	if _, err := store.Apply(sample(t, baseCommit, "original"), ApplyOptions{Area: "work", DestinationID: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Lstat(legacyLock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a lock was made in the records: %v", err)
	}
	if _, err := store.locks.Lstat(LockName(dir.Path())); err != nil {
		t.Fatalf("no lock in the state: %v", err)
	}
	if _, err := NewStore(dir, nil).SetAuto(true); err == nil {
		t.Fatal("a store without a place for the lock changed the record")
	}

	held, err := store.locks.OpenLock(LockName(dir.Path()), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := disk.LockFile(held, true); err != nil {
		t.Fatal(err)
	}
	waitsFor(t, func() { disk.UnlockFile(held) }, func() error { _, err := store.SetAuto(true); return err })
}

// Records of an older install keep local/organization-pack.lock, which a
// command of the old version may hold while the binary is replaced. The new
// version waits for it too.
func TestStoreWaitsForTheLockOfOlderVersions(t *testing.T) {
	store, dir := testStore(t)
	if _, err := store.Apply(sample(t, baseCommit, "original"), ApplyOptions{Area: "work", DestinationID: 20}); err != nil {
		t.Fatal(err)
	}
	old, err := dir.OpenLock(legacyLock, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := disk.LockFile(old, true); err != nil {
		t.Fatal(err)
	}
	waitsFor(t, func() { disk.UnlockFile(old) }, func() error { _, err := store.SetAuto(true); return err })
	if state, err := store.Load(); err != nil || !state.Auto {
		t.Fatalf("change after the old lock: %+v, %v", state, err)
	}
}

// waitsFor runs change while a lock is held, checks that it waits, and
// releases the lock.
func waitsFor(t *testing.T, release func(), change func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- change() }()
	select {
	case err := <-done:
		t.Fatalf("changed while the lock was held: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not change after the lock was released")
	}
}
