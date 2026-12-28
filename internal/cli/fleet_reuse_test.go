package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/x-mesh/gk/internal/git"

	ghapi "github.com/x-mesh/gk/internal/github"
	"github.com/x-mesh/gk/internal/testutil"
)

type reuseFixture struct {
	repo   *testutil.Repo
	linked string
	ws     *fleetWatchSet
	cache  *fleetScanCache
	sem    chan struct{}
}

// newReuseFixture is a repository with one linked worktree. The main worktree
// always gets a filesystem watcher, the linked one only with watchLinked.
func newReuseFixture(t *testing.T, watchLinked bool) *reuseFixture {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "a\n")
	repo.WriteFile("dir/b.txt", "b\n")
	repo.Commit("init")
	linked, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	linked = filepath.Join(linked, "linked")
	repo.RunGit("worktree", "add", "-q", "-b", "side", linked)

	f := &reuseFixture{repo: repo, linked: linked, sem: newFleetLimiter(fleetConcurrency())}
	watch := []fleetEntryJSON{}
	for _, e := range f.gather(t, nil) {
		if e.Path != linked || watchLinked {
			e.Current = true
			watch = append(watch, e)
		}
	}
	f.ws = newFleetWatchSet(context.Background(), watch)
	t.Cleanup(f.ws.Close)
	for _, e := range watch {
		if !f.ws.hasWatcher(e.Path) {
			t.Skip("no filesystem watcher available here")
		}
	}
	f.cache = newFleetScanCache(f.ws, 2*time.Second)
	return f
}

func (f *reuseFixture) gather(t *testing.T, round *fleetPollRound) []fleetEntryJSON {
	t.Helper()
	runner := &git.ExecRunner{Dir: f.repo.Dir, ExtraEnv: []string{"GIT_OPTIONAL_LOCKS=0"}}
	entries, err := gatherFleetRepo(context.Background(), runner, "repo", f.repo.Dir, f.repo.Dir, f.sem, true, round)
	if err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		entries[i].ActiveAgoS = 0
	}
	return entries
}

func (f *reuseFixture) eventRound() *fleetPollRound { return &fleetPollRound{cache: f.cache} }

func (f *reuseFixture) write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestFleetReuse_MatchesAFreshGather is the correctness side: after each kind
// of change, a poll that may reuse answers has to converge on what a poll that
// reuses nothing reports.
func TestFleetReuse_MatchesAFreshGather(t *testing.T) {
	f := newReuseFixture(t, true)
	in := func(dir string) *git.ExecRunner { return &git.ExecRunner{Dir: dir} }
	run := func(dir string, args ...string) {
		t.Helper()
		if _, stderr, err := in(dir).Run(context.Background(), args...); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, stderr)
		}
	}
	main := func(p string) string { return filepath.Join(f.repo.Dir, p) }
	side := func(p string) string { return filepath.Join(f.linked, p) }

	steps := []struct {
		name string
		do   func()
	}{
		{"edit tracked", func() { f.write(t, main("a.txt"), "a\nmore\n") }},
		{"edit same length", func() { f.write(t, main("a.txt"), "a\nMORE\n") }},
		{"stage only", func() { run(f.repo.Dir, "add", "a.txt") }},
		{"unstage only", func() { run(f.repo.Dir, "reset", "-q") }},
		{"commit", func() { run(f.repo.Dir, "commit", "-qam", "more") }},
		{"soft reset", func() { run(f.repo.Dir, "reset", "-q", "--soft", "HEAD~1") }},
		{"new nested dir", func() { f.write(t, side("x/y/z.txt"), "z\n") }},
		{"edit in new dir", func() { f.write(t, side("x/y/z.txt"), "z\nz\n") }},
		{"delete tracked", func() { _ = os.Remove(side("dir/b.txt")) }},
		{"ignore rule in tree", func() { f.write(t, side(".gitignore"), "x/\n") }},
		{"ignore rule in info/exclude", func() { f.write(t, main(".git/info/exclude"), ".gitignore\n") }},
		{"commit in linked", func() { run(f.linked, "commit", "-qam", "side work") }},
		{"switch branch", func() { run(f.linked, "switch", "-qc", "other") }},
		{"detach", func() { run(f.linked, "switch", "-q", "--detach") }},
		{"create branch", func() { run(f.repo.Dir, "branch", "topic/new") }},
		{"pack refs", func() { run(f.repo.Dir, "pack-refs", "--all") }},
		{"add worktree", func() { run(f.repo.Dir, "worktree", "add", "-q", f.linked+"2", "topic/new") }},
		{"remove worktree", func() { run(f.repo.Dir, "worktree", "remove", f.linked+"2") }},
	}
	f.gather(t, f.eventRound())
	for _, s := range steps {
		s.do()
		want := f.gather(t, nil)
		deadline := time.Now().Add(3 * time.Second)
		for {
			got := f.gather(t, f.eventRound())
			if reflect.DeepEqual(got, want) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: reused poll never matched a fresh one\n got %+v\nwant %+v", s.name, got, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

func statusRuns(c *gitCallCounter) int { return c.get("status --porcelain") }

func TestFleetReuse_PollRunsGitOnlyForWhatMoved(t *testing.T) {
	f := newReuseFixture(t, true)
	counter := newGitCallCounter(t)
	f.gather(t, f.eventRound())
	if n := statusRuns(counter); n != 2 {
		t.Fatalf("first poll ran status %d times, want 2", n)
	}

	counter.reset()
	f.gather(t, f.eventRound())
	if n := counter.get(""); n != 0 {
		t.Errorf("poll of an unchanged fleet ran git %d times: %v", n, counter.counts)
	}

	f.write(t, filepath.Join(f.linked, "a.txt"), "changed\n")
	select {
	case <-f.ws.events:
	case <-time.After(3 * time.Second):
		t.Skip("filesystem events are not delivered here")
	}
	counter.reset()
	entries := f.gather(t, f.eventRound())
	if n := statusRuns(counter); n != 1 {
		t.Errorf("poll after one edit ran status %d times, want 1", n)
	}
	for _, e := range entries {
		if e.Path == f.linked && e.LastChange != "a.txt" {
			t.Errorf("the edit is missing from the poll it triggered: %+v", e)
		}
	}
}

// A worktree without a watcher is covered by sweeps, and by its index and HEAD
// in between.
func TestFleetReuse_UnwatchedWorktreeWaitsForASweep(t *testing.T) {
	f := newReuseFixture(t, false)
	linkedDirty := func(round *fleetPollRound) *contextDirtyJSON {
		for _, e := range f.gather(t, round) {
			if e.Path == f.linked {
				return e.Dirty
			}
		}
		t.Fatal("linked worktree missing")
		return nil
	}
	linkedDirty(f.eventRound())
	f.write(t, filepath.Join(f.linked, "a.txt"), "changed\n")
	if d := linkedDirty(f.eventRound()); d != nil {
		t.Fatalf("event poll rescanned an unwatched worktree: %+v", d)
	}
	if d := linkedDirty(&fleetPollRound{cache: f.cache, sweep: true}); d == nil || d.Unstaged != 1 {
		t.Fatalf("sweep missed the edit: %+v", d)
	}
	f.repo.RunGit("-C", f.linked, "add", "a.txt")
	if d := linkedDirty(f.eventRound()); d == nil || d.Staged != 1 {
		t.Fatalf("event poll missed a moved index: %+v", d)
	}
}

func TestFleetScanCache_SweepSchedule(t *testing.T) {
	now := time.Now()
	live := &fleetWatchSet{watchers: map[string]*fsWatcher{"/w": nil}}
	c := newFleetScanCache(live, 2*time.Second)
	if !c.round(now, false).sweep {
		t.Error("the first round must sweep")
	}
	event := now.Add(5 * time.Second)
	if c.round(event, false).sweep {
		t.Error("an event poll between sweeps must not sweep")
	}
	if got, want := c.nextTick(event), fsHeartbeatInterval-5*time.Second; got != want {
		t.Errorf("nextTick = %v, want %v: event polls must not postpone the sweep", got, want)
	}
	if r := c.round(event, true); !r.sweep || !r.force {
		t.Error("a manual refresh must rescan everything")
	}
	idle := newFleetScanCache(&fleetWatchSet{}, 2*time.Second)
	idle.round(now, false)
	if !idle.round(now.Add(time.Millisecond), false).sweep {
		t.Error("with no live watcher every poll must sweep")
	}
}

func TestFleetPollRound_ReuseLimits(t *testing.T) {
	now := time.Now()
	r := &fleetPollRound{}
	whole, partial := &fsWatcher{}, &fsWatcher{}
	partial.partial.Store(true)
	base := fleetScanRecord{key: "k", watcher: whole, at: now}
	for _, tc := range []struct {
		name string
		edit func(*fleetScanRecord)
		want bool
	}{
		{"unchanged", func(*fleetScanRecord) {}, true},
		{"key moved", func(c *fleetScanRecord) { c.key = "k2" }, false},
		{"not keyable", func(c *fleetScanRecord) { c.key = "" }, false},
		{"event seen", func(c *fleetScanRecord) { c.epoch++ }, false},
		{"watcher replaced", func(c *fleetScanRecord) { c.watcher = &fsWatcher{} }, false},
		{"watcher lost", func(c *fleetScanRecord) { c.watcher = nil }, false},
		{"resync due", func(c *fleetScanRecord) { c.at = now.Add(fleetResyncInterval) }, false},
	} {
		curr := base
		tc.edit(&curr)
		if got := r.reusable(base, curr); got != tc.want {
			t.Errorf("%s: reusable = %v, want %v", tc.name, got, tc.want)
		}
	}
	p := fleetScanRecord{key: "k", watcher: partial, at: now}
	if !r.reusable(p, p) || (&fleetPollRound{sweep: true}).reusable(p, p) {
		t.Error("a partial watcher must be rescanned on every sweep, and only then")
	}
}

func TestWorktreeScanKey_SubmodulesAreNotKeyable(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "a")
	repo.Commit("init")
	e := WorktreeEntry{Path: repo.Dir, Head: "h"}
	if worktreeScanKey(context.Background(), e, true) == "" {
		t.Fatal("plain repository must be keyable")
	}
	repo.WriteFile(".gitmodules", "")
	if worktreeScanKey(context.Background(), e, true) != "" {
		t.Error("a submodule commit moves no stamped file, so it must not be keyable")
	}
}

// The dashboard draws before GitHub answers, and a run that had finished by
// then must be the baseline, not a transition.
func TestFleetModel_CIBaselineHoldsPolls(t *testing.T) {
	client := &fakeFleetCIClient{runs: []ghapi.WorkflowRun{{ID: 1, Name: "CI", Status: "completed", Conclusion: "failure"}}}
	ci := newFleetCITracker(client, time.Now())
	e := fleetEntryJSON{Path: "/w", push: &fleetPush{slug: "x-mesh/gk", sha: "abc", at: time.Now()}}
	ci.annotate(&e, time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := fleetModel{ctx: ctx, interval: time.Second, entries: []fleetEntryJSON{e}}
	m.awaitCIBaseline(ci)

	next, _ := m.Update(fleetRepollMsg{seq: m.tickSeq})
	if m = next.(fleetModel); !m.lastPollStart.IsZero() {
		t.Fatal("a poll started before the CI baseline arrived")
	}
	next, _ = m.Update(m.ciBaselineCmd()())
	m = next.(fleetModel)
	if m.polling || m.entries[0].CI == nil || m.entries[0].CI.State != "failure" {
		t.Fatalf("baseline not applied: polling=%v ci=%+v", m.polling, m.entries[0].CI)
	}
	after := fleetEntryJSON{Path: "/w", push: e.push}
	ci.annotate(&after, time.Now())
	for _, ev := range fleetTransitions(m.entries, []fleetEntryJSON{after}, time.Now()) {
		if strings.HasPrefix(ev.Kind, "ci-") {
			t.Errorf("finished run reported as a fresh event: %+v", ev)
		}
	}
}

func TestFSWatcher_AttrNoise(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fw := &fsWatcher{}
	chmod := fsnotify.Event{Name: path, Op: fsnotify.Chmod}
	if fw.attrNoise(chmod) {
		t.Error("the first attribute event has nothing to compare with and must count")
	}
	if !fw.attrNoise(chmod) {
		t.Error("a repeat with the same mode, size and mtime must be noise")
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if fw.attrNoise(chmod) {
		t.Error("a mode change must count: git reports it")
	}
	if fw.attrNoise(fsnotify.Event{Name: path, Op: fsnotify.Write | fsnotify.Chmod}) {
		t.Error("an event that carries a write must count")
	}
}

func TestChangeDiffProfile_RunsOnlyTheDiffsWithOutput(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "a\n")
	repo.Commit("init")
	counter := newGitCallCounter(t)
	for _, tc := range []struct {
		name             string
		setup            func()
		unstaged, staged int
	}{
		{"untracked", func() { repo.WriteFile("new.txt", "n\n") }, 0, 0},
		{"unstaged", func() { repo.WriteFile("a.txt", "b\n") }, 1, 0},
		{"staged", func() { repo.RunGit("add", "a.txt") }, 0, 1},
		{"both", func() { repo.WriteFile("a.txt", "c\n") }, 1, 1},
	} {
		tc.setup()
		counter.reset()
		changeSnapshot(context.Background(), &git.ExecRunner{Dir: repo.Dir}, repo.Dir)
		if u, s := counter.get("diff -U0"), counter.get("diff --cached"); u != tc.unstaged || s != tc.staged {
			t.Errorf("%s: ran unstaged=%d staged=%d, want %d and %d", tc.name, u, s, tc.unstaged, tc.staged)
		}
	}
}

// On a filesystem with coarse timestamps, two updates of a ref or of HEAD can
// share one mtime, and their files always have the same size.
func TestRepoListingStamp_SeesARefMoveWithinOneTimestamp(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "a")
	repo.Commit("init")
	repo.CreateBranch("aa")
	repo.CreateBranch("bb")
	repo.Checkout("aa")
	repo.RunGit("config", "gk.test", "a")
	gitDir := filepath.Join(repo.Dir, ".git")
	for _, tc := range []struct {
		name, file string
		move       func()
	}{
		{"branch tip", "refs/heads/aa", func() { repo.RunGit("commit", "-q", "--allow-empty", "-m", "next") }},
		{"HEAD", "HEAD", func() { repo.Checkout("bb") }},
		{"config", "config", func() { repo.RunGit("config", "gk.test", "b") }},
		{"packed branch tip", "packed-refs", func() {
			repo.RunGit("commit", "-q", "--allow-empty", "-m", "packed")
			repo.RunGit("pack-refs", "--all", "--prune")
		}},
	} {
		tick := time.Now().Add(-time.Hour).Truncate(time.Second)
		sameTick := func() {
			if err := os.Chtimes(filepath.Join(gitDir, tc.file), tick, tick); err != nil {
				t.Fatal(err)
			}
		}
		if tc.file == "packed-refs" {
			repo.RunGit("pack-refs", "--all", "--prune")
		}
		sameTick()
		before := repoListingStamp(gitDir)
		tc.move()
		sameTick()
		if repoListingStamp(gitDir) == before {
			t.Errorf("%s: the stamp did not move", tc.name)
		}
	}
}

func TestFleetReuse_ManualRefreshReadsTheListings(t *testing.T) {
	f := newReuseFixture(t, true)
	f.gather(t, f.eventRound())
	counter := newGitCallCounter(t)
	f.gather(t, &fleetPollRound{cache: f.cache, sweep: true, force: true})
	if wt, br := counter.get("worktree list"), counter.get("for-each-ref"); wt != 1 || br != 1 {
		t.Errorf("manual refresh ran worktree list %d times and for-each-ref %d times, want 1 and 1", wt, br)
	}
	counter.reset()
	f.gather(t, nil)
	if counter.get("worktree list") != 1 {
		t.Error("a nil round reused the listings")
	}
}
