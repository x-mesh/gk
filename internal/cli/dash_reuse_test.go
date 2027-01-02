package cli

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
)

func dashReuseEnv(t *testing.T) (dashEnv, func(args ...string) string) {
	t.Helper()
	r, oid := dashCmdRepo(t)
	r.RunGit("tag", "v1", "main")
	runner := &git.ExecRunner{Dir: r.Dir}
	env := dashEnv{
		client: &ghapi.Client{Token: "tok", APIBase: (&dashFake{}).server(t, oid).URL},
		runner: runner, memo: newDashMemo(runner), prefix: "repo:o/r", remote: "origin", deferSlow: true,
	}
	return env, r.RunGit
}

func collectDashAt(t *testing.T, env dashEnv) dashSnapshot {
	t.Helper()
	snap, err := collectDash(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	snap.FetchedAt = time.Time{}
	return snap
}

func TestDashMemo_RefreshReadsOnlyTheWorkingTree(t *testing.T) {
	resetForecastMemo()
	env, _ := dashReuseEnv(t)
	counter := newGitCallCounter(t)
	first := collectDashAt(t, env)
	if counter.get("merge-tree") == 0 || counter.get("describe") == 0 {
		t.Fatalf("the first read skipped its git reads: %v", counter.counts)
	}
	counter.reset()
	second := collectDashAt(t, env)
	if all, status := counter.get(""), counter.get("status"); all != status || status == 0 {
		t.Errorf("a refresh of an unchanged repository ran %d git commands, %d of them status: %v", all, status, counter.counts)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("refresh = %+v\nfirst   = %+v", second, first)
	}
}

// After each kind of change, a read that may reuse answers has to equal one that
// reuses nothing.
func TestDashMemo_MatchesAFreshRead(t *testing.T) {
	env, run := dashReuseEnv(t)
	fresh := env
	collectDashAt(t, env)
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"local commit", func() { run("commit", "-q", "--allow-empty", "-m", "local") }},
		{"remote branch moves", func() { run("update-ref", "refs/remotes/origin/main", "main") }},
		{"merged PR arrives", func() {
			run("commit", "-q", "--allow-empty", "-m", "feat: b (#12)")
			run("update-ref", "refs/remotes/origin/main", "main")
		}},
		{"tag", func() { run("tag", "v2", "main") }},
		{"delete tag", func() { run("tag", "-d", "v2") }},
		{"switch branch", func() { run("switch", "-q", "fix/a") }},
		{"base moves into a conflict", func() {
			run("switch", "-q", "main")
			if err := os.WriteFile(env.runner.Dir+"/a.txt", []byte("other\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run("add", "a.txt")
			run("commit", "-q", "-m", "conflict")
			run("update-ref", "refs/remotes/origin/main", "main")
		}},
		{"pack refs", func() { run("pack-refs", "--all") }},
		{"delete branch", func() { run("branch", "-q", "-D", "fix/a") }},
	} {
		step.do()
		got := collectDashAt(t, env)
		resetForecastMemo()
		fresh.memo = nil
		if want := collectDashAt(t, fresh); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", step.name, got, want)
		}
	}
}

func TestDashMemo_FailuresAndAge(t *testing.T) {
	env, _ := dashReuseEnv(t)
	now := time.Now()
	gen := env.memo.open(context.Background(), now)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := gen.Run(canceled, "rev-parse", "HEAD"); err == nil {
		t.Fatal("a canceled read succeeded")
	}
	if _, _, err := gen.Run(context.Background(), "rev-parse", "HEAD"); err != nil {
		t.Errorf("the canceled read was kept: %v", err)
	}
	if env.memo.open(context.Background(), now.Add(time.Second)) != gen {
		t.Error("an unchanged repository dropped its answers")
	}
	if env.memo.open(context.Background(), now.Add(dashMemoMaxAge)) == gen {
		t.Error("answers outlived dashMemoMaxAge")
	}
	for _, tc := range []struct {
		g    dashForecastGroup
		want bool
	}{
		{dashForecastGroup{}, true},
		{dashForecastGroup{Unknown: []dashForecastUnknown{{A: 1, Reason: dashReasonNoHead}}}, true},
		{dashForecastGroup{Unknown: []dashForecastUnknown{{A: 1, Reason: "time limit"}}}, false},
		{dashForecastGroup{Uncomputed: 1}, false},
	} {
		if got := forecastSettled([]dashForecastGroup{tc.g}); got != tc.want {
			t.Errorf("forecastSettled(%+v) = %v, want %v", tc.g, got, tc.want)
		}
	}
}

func TestDashCache_RoundTripAndLimits(t *testing.T) {
	env, _ := dashReuseEnv(t)
	ctx := context.Background()
	cache := openDashCache(ctx, env)
	if cache == nil {
		t.Fatal("no cache path in a repository")
	}
	now := time.Now()
	if _, ok := cache.load(env.prefix, now); ok {
		t.Fatal("loaded a snapshot before one was saved")
	}
	snap, err := collectDash(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	cache.store(cache.encode(snap, nil))
	got, ok := cache.load(env.prefix, now.Add(time.Minute))
	if !ok || len(got.Snapshot.PRs.Items) != len(snap.PRs.Items) || !got.Snapshot.FetchedAt.Equal(snap.FetchedAt) {
		t.Fatalf("loaded %+v, %v", got, ok)
	}
	if fi, err := os.Stat(cache.path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("cache file mode = %v, %v, want 0600", fi.Mode(), err)
	}
	if _, ok := cache.load("repo:o/other", now); ok {
		t.Error("loaded the snapshot of another scope")
	}
	if _, ok := cache.load(env.prefix, now.Add(dashCacheMaxAge+time.Hour)); ok {
		t.Error("loaded a snapshot older than dashCacheMaxAge")
	}
	failed := snap
	failed.PRs.Error = "boom"
	if cache.encode(failed, nil) != nil {
		t.Error("a failed read replaced the last whole snapshot")
	}
	if err := os.WriteFile(cache.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.load(env.prefix, now); ok {
		t.Error("loaded a corrupt file")
	}
	outside := env
	outside.runner = &git.ExecRunner{Dir: t.TempDir()}
	if openDashCache(ctx, outside) != nil {
		t.Error("a cache path outside a repository")
	}
}

func TestDashTUI_OpensWithTheSavedSnapshot(t *testing.T) {
	env, _ := dashReuseEnv(t)
	cache := openDashCache(context.Background(), env)
	m, clock := newTestDashTUI(t, true)
	saved := dashSnapshot{Scope: env.prefix, FetchedAt: clock.now().Add(-time.Hour), Notes: []string{"from the last run"}}
	cache.store(cache.encode(saved, nil))

	m.openSaved(cache, env.prefix)
	m.Init()
	if !strings.Contains(m.View(), "from the last run") || !strings.Contains(m.status(), "saved") || !strings.Contains(m.status(), "refreshing") {
		t.Fatalf("the first screen is not the marked saved snapshot:\n%s", m.View())
	}
	m.Update(dashResultMsg{seq: m.seq, err: context.DeadlineExceeded})
	if !m.saved || m.save() != nil {
		t.Error("a failed read dropped the saved mark or saved again")
	}
	m.Update(key("r"))
	m.Update(dashResultMsg{seq: m.seq, snap: dashSnapshot{Scope: env.prefix, FetchedAt: clock.now()}})
	if m.saved || strings.Contains(m.status(), "saved") || strings.Contains(m.View(), "from the last run") {
		t.Errorf("the saved snapshot outlived the first read:\n%s", m.View())
	}
	m.save()()
	if got, ok := cache.load(env.prefix, clock.now()); !ok || !got.Snapshot.FetchedAt.Equal(clock.now()) {
		t.Errorf("the new snapshot was not saved: %+v, %v", got, ok)
	}
}

func TestDashTUI_ManualRefreshDropsTheReusedAnswers(t *testing.T) {
	resetForecastMemo()
	env, _ := dashReuseEnv(t)
	m := newDashScreen(context.Background(), env, time.Minute, true)
	t.Cleanup(m.cancel)
	read := func() {
		t.Helper()
		snap, err := m.fetch(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		m.Update(dashResultMsg{seq: m.seq, snap: snap})
	}
	m.Init()
	read()
	counter := newGitCallCounter(t)
	m.Update(dashTickMsg{gen: m.gen})
	read()
	if n := counter.get("for-each-ref"); n != 0 {
		t.Fatalf("an auto-refresh listed the branches %d times, want 0", n)
	}
	m.Update(key("r"))
	read()
	if n := counter.get("for-each-ref"); n != 1 {
		t.Errorf("r listed the branches %d times, want 1", n)
	}
}

// A slow read that ends first must not put new counts into the saved snapshot:
// its "saved" mark and time would then be wrong for them.
func TestDashTUI_SlowReadWaitsForTheFirstRead(t *testing.T) {
	env, _ := dashReuseEnv(t)
	cache := openDashCache(context.Background(), env)
	m, clock := newTestDashTUI(t, true)
	note := func(text string) func(*dashSnapshot) {
		return func(s *dashSnapshot) { s.Notes = append(s.Notes, text) }
	}
	m.parts = []*dashPart{{
		fetch:   func(context.Context) (func(*dashSnapshot), error) { return note("new counts"), nil },
		pending: note("pending"),
		failed:  func(*dashSnapshot, error) {},
	}}
	cache.store(cache.encode(dashSnapshot{Scope: env.prefix, FetchedAt: clock.now().Add(-time.Hour), Notes: []string{"old notes"}}, nil))
	m.openSaved(cache, env.prefix)
	m.Init()

	m.Update(dashPartMsg{part: 0, write: note("new counts")})
	if v := m.View(); strings.Contains(v, "new counts") || !strings.Contains(v, "old notes") {
		t.Errorf("the saved snapshot was mixed with a new read:\n%s", v)
	}
	m.Update(dashResultMsg{seq: m.seq, snap: dashSnapshot{Scope: env.prefix, FetchedAt: clock.now()}})
	if v := m.View(); !strings.Contains(v, "new counts") || strings.Contains(v, "old notes") {
		t.Errorf("the first read lost the slow read:\n%s", v)
	}
}

func TestDashCache_AnOlderSaveDoesNotReplaceANewerOne(t *testing.T) {
	env, _ := dashReuseEnv(t)
	cache := openDashCache(context.Background(), env)
	now := time.Now()
	older := cache.encode(dashSnapshot{Scope: env.prefix, FetchedAt: now.Add(-time.Minute)}, nil)
	newer := cache.encode(dashSnapshot{Scope: env.prefix, FetchedAt: now}, nil)
	cache.store(newer)
	cache.store(older)
	if got, ok := cache.load(env.prefix, now); !ok || !got.Snapshot.FetchedAt.Equal(now) {
		t.Errorf("loaded %+v, %v, want the newer snapshot", got, ok)
	}
}
