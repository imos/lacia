package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/imos/lacia-system/internal/builtin"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/routine"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/testrecords"
	"github.com/imos/lacia-system/internal/update"
)

// updateServer is a server whose records follow S0004, a release of this
// machine to check against, and the clock the check reads.
type updateServer struct {
	*serveSchedules
	t         *testing.T
	releases  []update.Release // what the latest release lists; nil fails the fetch
	installed time.Time
}

func newUpdateServer(t *testing.T, current string) *updateServer {
	t.Helper()
	if _, err := os.Stat("/usr/bin/curl"); err != nil {
		t.Skip("no /usr/bin/curl")
	}
	u := &updateServer{t: t}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u.releases == nil || r.URL.Path != "/"+update.Asset {
			http.NotFound(w, r)
			return
		}
		w.Write(update.Encode(append([]update.Release(nil), u.releases...)))
	}))
	t.Cleanup(fake.Close)
	t.Setenv("LACIA_DOWNLOAD_URL", fake.URL)
	// A machine set up from a clone has ~/.lacia/src; this one has none
	// unless the test makes it.
	t.Setenv("LACIA_HOME", t.TempDir())
	oldRelease, oldInstalled := release, installedAt
	release, builtin.Release = current, current
	installedAt = func() (time.Time, error) { return u.installed, nil }
	t.Cleanup(func() { release, builtin.Release, installedAt = oldRelease, oldRelease, oldInstalled })

	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".lacia", "config.json"), `{"format":2,"areas":["work"],"timezone":"Asia/Tokyo"}`)
	writeFile(t, filepath.Join(root, "areas", "system", "routines", update.RoutineID, "routine.local.md"), "---\nid: S0004\n---\n")
	store, err := task.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testrecords.CloseLater(t, store)
	state := testDir(t, t.TempDir())
	queue, err := request.Open(testDir(t, filepath.Join(t.TempDir(), "requests")))
	if err != nil {
		t.Fatal(err)
	}
	routing, err := schedule.LoadRouting("", "", "fixture", "codex", "codex")
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := schedule.OpenDispatch(stateFile(t, filepath.Join(t.TempDir(), "dispatch.json")), routing)
	if err != nil {
		t.Fatal(err)
	}
	c, err := loadServeConfig([]string{"--root", root})
	if err != nil {
		t.Fatal(err)
	}
	reviews := routine.NewStore(root)
	u.serveSchedules = &serveSchedules{serveRun: &serveRun{c: c, dir: root, state: state, store: store, queue: queue, routing: routing},
		dispatch: dispatch, reviews: reviews, actions: routineActionRuntime{state: state, tasks: store, receipts: reviews, queue: queue}}
	u.runs = u.newRunLog()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { queue.Work(ctx, true, u.unlessStopped(nil), nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return u
}

// check runs the occurrence due at the time, as the scheduler does, and
// returns what the history of the runs keeps of it.
func (u *updateServer) check(due string) schedule.Run {
	u.t.Helper()
	slot, err := time.ParseInLocation("2006-01-02 15:04", due, task.JST)
	if err != nil {
		u.t.Fatal(err)
	}
	var job schedule.Job
	for _, loaded := range u.checkJobs(schedule.LoadIn(u.dir, u.store.Location())) {
		if loaded.ID == update.RoutineID {
			job = loaded
		}
	}
	if job.Err != "" || !job.Enabled || !job.Builtin || job.Daily != "17:00" || !job.Side {
		u.t.Fatalf("job = %+v", job)
	}
	job.Slot = slot
	id := "sched-S0004-" + slot.Format("20060102T1504")
	if err := u.submit(id, job); err != nil {
		u.t.Fatal(err)
	}
	lookup := func(id string) (schedule.Result, bool) {
		r, ok := u.queue.Get(id)
		return schedule.Result{Settled: r.Status != request.Queued && r.Status != request.Running, Failed: r.Status != request.Done, Reply: r.Reply, Error: r.Error, Started: r.Started, Finished: r.Finished}, ok
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if res, ok := lookup(id); ok && res.Settled {
			break
		}
		if time.Now().After(deadline) {
			u.t.Fatalf("the check due %s did not finish", due)
		}
	}
	// The server's own work is asked nothing but what the definition says.
	if r, _ := u.queue.Get(id); strings.Contains(r.Text, "lacia run report") || !strings.Contains(r.Text, "## めざすこと") {
		u.t.Errorf("the request tells a conversation what to do:\n%s", r.Text)
	}
	u.syncLocalResults()
	if err := u.runs.Settle(lookup, slot.Add(time.Minute)); err != nil {
		u.t.Fatal(err)
	}
	for _, run := range schedule.ReadRuns(u.dir, update.RoutineID, slot.Format("2006-01")) {
		if run.ID == id {
			return run
		}
	}
	u.t.Fatalf("no run for %s", due)
	return schedule.Run{}
}

func (u *updateServer) pending() []routine.Receipt {
	u.t.Helper()
	snapshot, err := u.reviews.Snapshot(update.RoutineID)
	if err != nil {
		u.t.Fatal(err)
	}
	return snapshot.Pending
}

func release0(version string, security bool) update.Release {
	notes := "## 記録への影響\n\nありません。"
	if security {
		notes = "## セキュリティ\n\n認証を直しました。\n\n" + notes
	}
	return update.Release{Version: version, Security: security, Notes: notes}
}

// The daily check tells the owner of a release only when there is a
// decision to make, and tells the same thing once: the receipts are what
// the home page lists among the things to attend to.
func TestUpdateCheckTellsOnlyWhenTheOwnerHasSomethingToDecide(t *testing.T) {
	u := newUpdateServer(t, "v0.1.3")
	u.installed = time.Date(2026, 12, 2, 17, 30, 0, 0, task.JST)

	u.releases = []update.Release{release0("v0.1.3", false)}
	if run := u.check("2026-12-10 17:00"); run.Outcome != schedule.RunNothing || !strings.Contains(run.Summary, "v0.1.3が最新") || len(u.pending()) != 0 {
		t.Fatalf("no newer release: %+v, %+v", run, u.pending())
	}
	u.releases = append(u.releases, release0("v0.1.4", false))
	if run := u.check("2026-12-15 17:00"); run.Outcome != schedule.RunNothing || !strings.Contains(run.Summary, "まだお知らせしません") || len(u.pending()) != 0 {
		t.Fatalf("before 13 days: %+v, %+v", run, u.pending())
	}
	run := u.check("2026-12-16 17:00")
	if run.Outcome != schedule.RunDone || len(run.Matters) != 1 || run.Matters[0].Key != "update" || run.Matters[0].Revision != "period:2026-12-15" ||
		!strings.Contains(run.Matters[0].Summary, "v0.1.4が出ています（いまはv0.1.3）") {
		t.Fatalf("after 13 days: %+v", run)
	}
	if got := u.pending(); len(got) != 1 || len(got[0].Matters) != 1 {
		t.Fatalf("receipts = %+v", got)
	}
	// While the notice waits, the same one is not given again.
	u.check("2026-12-17 17:00")
	if got := u.pending(); len(got) != 1 {
		t.Fatalf("the same notice was given twice: %+v", got)
	}
	// A release marked for security renews it.
	u.releases = append(u.releases, release0("v0.1.5", true))
	run = u.check("2026-12-18 17:00")
	if got := u.pending(); len(got) != 2 || run.Matters[0].Revision != "security:v0.1.5 period:2026-12-15" || !strings.Contains(got[1].Matters[0].Summary, "セキュリティ上大きな変化") {
		t.Fatalf("a release marked for security: %+v, %+v", run, got)
	}
	// After the update, nothing is told, and what was told no longer waits
	// for the owner.
	release, u.installed = "v0.1.5", time.Date(2026, 12, 18, 18, 0, 0, 0, task.JST)
	if run := u.check("2026-12-19 17:00"); run.Outcome != schedule.RunNothing || len(run.Matters) != 0 || strings.Join(run.Resolved, " ") != "check update" || len(u.pending()) != 0 {
		t.Fatalf("after the update: %+v, %+v", run, u.pending())
	}
}

func TestUpdateCheckTellsAMarkedReleaseBeforeThirteenDays(t *testing.T) {
	u := newUpdateServer(t, "v0.1.3")
	u.installed = time.Date(2026, 12, 16, 9, 0, 0, 0, task.JST)
	u.releases = []update.Release{release0("v0.1.3", false), release0("v0.1.4", true)}
	run := u.check("2026-12-16 17:00")
	if len(run.Matters) != 1 || run.Matters[0].Revision != "security:v0.1.4" || len(u.pending()) != 1 {
		t.Fatalf("run = %+v, receipts = %+v", run, u.pending())
	}
}

// A day the list cannot be read only goes into the history. The owner hears
// of it when it has gone on for three checks, once, until a check succeeds.
func TestUpdateCheckTellsOfFailuresOnlyWhenTheyGoOn(t *testing.T) {
	u := newUpdateServer(t, "v0.1.3")
	u.installed = time.Date(2026, 12, 2, 17, 30, 0, 0, task.JST)
	for _, step := range []struct {
		due      string
		receipts int
		count    string
	}{{"2026-12-03 17:00", 0, "確かめられませんでした（続けて1回目"}, {"2026-12-04 17:00", 0, "確かめられませんでした（続けて2回目"}, {"2026-12-05 17:00", 1, "本体の更新を、12月3日から確かめられていません"}, {"2026-12-06 17:00", 1, "本体の更新を、12月3日から確かめられていません"}} {
		run := u.check(step.due)
		if run.HasProblem() || !strings.HasPrefix(run.Summary, step.count) || !strings.Contains(run.Summary, "リリースの一覧を取得できませんでした") || len(u.pending()) != step.receipts {
			t.Fatalf("%s: %+v, receipts %+v", step.due, run, u.pending())
		}
	}
	if matter := u.pending()[0].Matters[0]; matter.Key != "check" || matter.Revision != "2026-12-03" || !strings.Contains(matter.Summary, "12月3日から確かめられていません") || utf8.RuneCountInString(matter.Summary) > 90 {
		t.Errorf("matter = %+v", matter)
	}
	// When it works again, the notice of the failures is over, and a
	// notice of a release takes its place if there is one.
	u.releases = []update.Release{release0("v0.1.3", false), release0("v0.1.4", true)}
	run := u.check("2026-12-07 17:00")
	if got := u.pending(); run.Outcome != schedule.RunDone || strings.Join(run.Resolved, " ") != "check" || len(got) != 1 || got[0].Matters[0].Key != "update" {
		t.Fatalf("after it works again: %+v, receipts %+v", run, got)
	}
	// The count starts over.
	u.releases = nil
	if run := u.check("2026-12-08 17:00"); !strings.Contains(run.Summary, "続けて1回目") || len(u.pending()) != 1 {
		t.Fatalf("the next failure: %+v", run)
	}
}

// With the matters gathered into the routine's task, the task asks the owner
// while there is a notice, as one item, and stops asking after the update.
func TestUpdateCheckAsksThroughTheRoutineTask(t *testing.T) {
	u := newUpdateServer(t, "v0.1.3")
	u.actions.testMode(t, "tasks")
	u.installed = time.Date(2026, 12, 2, 17, 30, 0, 0, task.JST)
	u.releases = []update.Release{release0("v0.1.3", false), release0("v0.1.4", false)}
	asks := func() []task.RoutineAction {
		t.Helper()
		routineTask, err := u.store.Get(update.RoutineID)
		if err != nil {
			t.Fatal(err)
		}
		var owner []task.RoutineAction
		for _, item := range routineTask.RoutineActions() {
			if item.Owner {
				owner = append(owner, item)
			}
		}
		if (routineTask.Status == task.Review) != (len(owner) > 0) {
			t.Fatalf("status %s with %d items for the owner", routineTask.Status, len(owner))
		}
		return owner
	}
	u.check("2026-12-16 17:00")
	if got := asks(); len(got) != 1 || !strings.Contains(got[0].Text, "v0.1.4が出ています") {
		t.Fatalf("items = %+v", got)
	}
	u.releases = append(u.releases, release0("v0.1.5", true))
	u.check("2026-12-17 17:00")
	if got := asks(); len(got) != 1 || !strings.Contains(got[0].Text, "v0.1.5が出ています") || !strings.Contains(got[0].Text, "セキュリティ上大きな変化") {
		t.Fatalf("items = %+v", got)
	}
	// The owner puts it off: the same notice does not come back, the one of
	// the next two weeks does.
	routineTask, _ := u.store.Get(update.RoutineID)
	detail, err := u.store.Detail(routineTask)
	if err != nil || len(detail.RoutineMatters) != 1 {
		t.Fatalf("matters = %+v, %v", detail.RoutineMatters, err)
	}
	if _, _, err := u.store.ResolveRoutineMatters(update.RoutineID, []string{detail.RoutineMatters[0].Token}, "test"); err != nil {
		t.Fatal(err)
	}
	u.check("2026-12-18 17:00")
	if got := asks(); len(got) != 0 {
		t.Fatalf("asked again within the two weeks: %+v", got)
	}
	u.check("2026-12-29 17:00")
	if got := asks(); len(got) != 0 {
		t.Fatalf("asked again a day before the two weeks: %+v", got)
	}
	u.check("2026-12-30 17:00")
	if got := asks(); len(got) != 1 {
		t.Fatalf("not asked again two weeks later: %+v", got)
	}
	release, u.installed = "v0.1.5", time.Date(2026, 12, 30, 18, 0, 0, 0, task.JST)
	u.check("2026-12-31 17:00")
	if got := asks(); len(got) != 0 {
		t.Fatalf("asked after the update: %+v", got)
	}
}

// A build that is no release has nothing to compare: it neither checks nor
// offers the routine to records that do not have it.
func TestUpdateCheckIsForReleaseBuildsOnly(t *testing.T) {
	u := newUpdateServer(t, "")
	u.releases = []update.Release{release0("v0.1.4", true)}
	if run := u.check("2026-12-16 17:00"); run.Outcome != schedule.RunNothing || !strings.Contains(run.Summary, "比べるクローンもない") || len(u.pending()) != 0 {
		t.Fatalf("run = %+v", run)
	}
	offered := func() string { return fmt.Sprint(builtin.IDs()) }
	if got := offered(); strings.Contains(got, update.RoutineID) {
		t.Errorf("offered by a build from a clone: %s", got)
	}
	builtin.Release = "v0.1.3"
	if got := offered(); !strings.Contains(got, update.RoutineID) {
		t.Errorf("not offered by a release: %s", got)
	}
}

// lacia update --check lays out what the conversation tells the owner, and
// installs nothing.
func TestUpdateCheckExplainsWithoutUpdating(t *testing.T) {
	u := newUpdateServer(t, "v0.1.3")
	u.installed = time.Now().AddDate(0, 0, -20)
	u.releases = []update.Release{release0("v0.1.3", false), release0("v0.1.4", true)}
	var out strings.Builder
	if err := explainUpdate(context.Background(), &out, ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"いまのバージョン　v0.1.3", "20日前です", "新しいバージョン　v0.1.4", "> 認証を直しました。", "## どの更新にも共通のこと", "## 持ち主への伝え方"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	u.releases = nil
	if err := explainUpdate(context.Background(), &out, ""); err == nil || !strings.Contains(err.Error(), "リリースの一覧を取得できませんでした") {
		t.Errorf("without the list: %v", err)
	}
	release = ""
	out.Reset()
	if err := explainUpdate(context.Background(), &out, ""); err != nil || !strings.Contains(out.String(), "リリースではないビルド") {
		t.Errorf("a build from a clone: %v\n%s", err, out.String())
	}
}

// After the update the releases it brought in are no longer above the
// version in use. --since shows them again, with what they say to change in
// the records, for the conversation that goes on to change them.
func TestUpdateCheckLooksBackAtAnUpdate(t *testing.T) {
	u := newUpdateServer(t, "v0.1.5")
	u.installed = time.Now().Add(-time.Hour)
	fixed := release0("v0.1.4", false)
	fixed.Notes += "\n\n## 記録の直し\n\n`memory/now.md`がなければ、空のファイルを作ります。"
	u.releases = []update.Release{release0("v0.1.3", false), fixed, release0("v0.1.5", true), release0("v0.1.6", false)}
	var out strings.Builder
	if err := explainUpdate(context.Background(), &out, "v0.1.3"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"更新の前のバージョン　v0.1.3", "いまのバージョン　　　v0.1.5", "記録の直し　　　　　　v0.1.4にあります", "### v0.1.5（セキュリティ上大きな変化）", "> `memory/now.md`がなければ、空のファイルを作ります。", "## 記録の直しの進め方", "直すファイルが10個まで"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	// What is not installed yet, and what was there before, is left out.
	for _, not := range []string{"### v0.1.6", "### v0.1.3", "## どの更新にも共通のこと"} {
		if strings.Contains(out.String(), not) {
			t.Errorf("%q is in:\n%s", not, out.String())
		}
	}
	if err := explainUpdate(context.Background(), &out, "main"); err == nil {
		t.Error("took a version that is none")
	}
	// Before the update, the fix is told with the rest.
	release = "v0.1.3"
	out.Reset()
	if err := explainUpdate(context.Background(), &out, ""); err != nil || !strings.Contains(out.String(), "記録の直し　　　　v0.1.4にあります。更新のあとに、わたしが記録のリポジトリーで行います") || !strings.Contains(out.String(), "## 記録の直しの進め方") {
		t.Errorf("before the update: %v\n%s", err, out.String())
	}
}

// commitTo commits a file to the repository and returns the commit.
func commitTo(t *testing.T, env []string, dir, name, text string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), text)
	gitOut(t, env, dir, "add", name)
	gitOut(t, env, dir, "commit", "--quiet", "-m", name)
	return gitOut(t, env, dir, "rev-parse", "HEAD")
}

// A build from a clone is compared with the branch its clone follows and
// with the releases, whose notes tell whether the build has them. The fetch
// leaves the work tree and the branch as they were.
func TestUpdateCheckComparesABuildFromAClone(t *testing.T) {
	u := newUpdateServer(t, "")
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL="+os.DevNull)
	upstream := t.TempDir()
	gitOut(t, env, upstream, "init", "--quiet", "-b", "main")
	first := commitTo(t, env, upstream, "docs/releases/v0.1.3.md", "v0.1.3")
	src := filepath.Join(os.Getenv("LACIA_HOME"), "src")
	gitOut(t, env, "", "clone", "--quiet", upstream, src)
	commitTo(t, env, upstream, "a.go", "package a")
	commitTo(t, env, upstream, "docs/releases/v0.1.4.md", "v0.1.4")
	old := buildCommit
	t.Cleanup(func() { buildCommit = old })
	buildCommit = func() string { return first }
	u.installed = time.Date(2026, 12, 2, 17, 30, 0, 0, task.JST)
	u.releases = []update.Release{release0("v0.1.3", false), release0("v0.1.4", false)}

	if run := u.check("2026-12-10 17:00"); run.Outcome != schedule.RunNothing || !strings.Contains(run.Summary, "コミットが2件と、リリースv0.1.4があります。前回の更新から13日たっていない") {
		t.Fatalf("before 13 days: %+v", run)
	}
	run := u.check("2026-12-16 17:00")
	if run.Outcome != schedule.RunDone || len(run.Matters) != 1 || run.Matters[0].Key != "upstream" || run.Matters[0].Revision != "period:2026-12-15" ||
		!strings.Contains(run.Matters[0].Summary, "開発版なので、入れ替えはしません。") || !strings.Contains(run.Matters[0].Summary, "取り込み元（origin/main）のコミットが2件と、リリースv0.1.4です") {
		t.Fatalf("after 13 days: %+v", run)
	}
	if head, status := gitOut(t, env, src, "rev-parse", "HEAD"), gitOut(t, env, src, "status", "--porcelain"); head != first || status != "" {
		t.Errorf("the fetch moved the clone: %s %q", head, status)
	}
	var out strings.Builder
	if err := explainUpdate(context.Background(), &out, ""); err != nil || !strings.Contains(out.String(), "origin/mainに、まだ入っていないコミットが2件あります") || !strings.Contains(out.String(), "## 開発版での扱い") {
		t.Errorf("lacia update --check: %v\n%s", err, out.String())
	}
	// Once the build has taken it all in, the notice is over.
	gitOut(t, env, src, "pull", "--quiet", "--ff-only")
	buildCommit = func() string { return gitOut(t, env, src, "rev-parse", "HEAD") }
	u.installed = time.Date(2026, 12, 16, 18, 0, 0, 0, task.JST)
	if run := u.check("2026-12-17 17:00"); run.Outcome != schedule.RunNothing || strings.Join(run.Resolved, " ") != "check upstream" || len(u.pending()) != 0 {
		t.Fatalf("after taking it in: %+v, %+v", run, u.pending())
	}
	// A build the clone does not know cannot be compared: it counts as a
	// check that failed.
	buildCommit = func() string { return strings.Repeat("0", 40) }
	if run := u.check("2026-12-18 17:00"); !strings.Contains(run.Summary, "続けて1回目") || !strings.Contains(run.Summary, "クローン") {
		t.Fatalf("an unknown build: %+v", run)
	}
}
