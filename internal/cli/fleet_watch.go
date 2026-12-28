package cli

import (
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/x-mesh/gk/internal/git"
)

// --- fsnotify trigger for the fleet dashboard ----------------------------------
//
// Like `gk status --watch`, fleet is polling-first with an fsnotify upgrade:
// when watchers can be established the poll drops to a slow heartbeat
// (fsHeartbeatInterval) and file events drive refreshes instead — reactions
// get faster AND idle cost drops. Unlike status --watch there are N worktrees
// sharing one process-wide directory budget (fsWatchMaxDirs), and the split
// is by ACTIVITY, not headcount: watchers exist to make the feed instant
// where changes are happening, so active worktrees (current checkout, paused
// op, or moved within the last hour — see fleetEntryActive) divide the whole
// budget among themselves and idle ones get none. An idle worktree costs nothing to skip —
// its row refreshes on the heartbeat, and the first change the heartbeat
// detects promotes it to active, so it gains a watcher one poll later (a
// one-time ≤heartbeat delay on first wake). A worktree too big even for its
// share still just rides the heartbeat — degrade, don't fail.
//
// Backpressure: events request a poll; while one poll is in flight further
// events only set a pending flag, so a burst of saves across worktrees
// coalesces into at most one queued re-poll (the model owns that state).

// fleetWatchSet owns the per-worktree watchers and fans their debounced
// signals into one events channel carrying the origin worktree path.
type fleetWatchSet struct {
	mu       sync.Mutex
	watchers map[string]*fsWatcher
	events   chan string
	dirCap   int
	health   fleetWatchHealth
	closed   bool
	// syncing serializes allocation rounds. The slow filesystem walk remains
	// unlocked, but only one round may reserve the process-wide budget at a
	// time; otherwise two concurrent rounds can each spend the whole budget.
	syncing bool
	// denied records grant failures (path → when), enforcing the retry
	// cooldown so an over-budget worktree isn't re-walked every poll.
	denied map[string]time.Time
}

// fleetWatchHealth is the lock-protected watcher allocation snapshot rendered
// by the dashboard footer. Eligible is the full active demand before the
// process-wide reservation cap is applied; watched is filled at read time from
// the live watcher map so a completed grant or Close is visible immediately.
type fleetWatchHealth struct {
	Watched         int
	Eligible        int
	Budget          int
	DirCap          int
	PollingFallback bool
	Saturated       bool
}

// snapshotHealth returns a consistent, render-safe copy of watcher health.
// Keep this as the only footer-facing reader of fleetWatchSet state: sync and
// Close run in background goroutines while View runs on Bubble Tea's loop.
func (ws *fleetWatchSet) snapshotHealth() fleetWatchHealth {
	if ws == nil {
		budget := fsWatchCostBudget()
		return fleetWatchHealth{Budget: budget, DirCap: budget}
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	health := ws.health
	health.Watched = len(ws.watchers)
	health.PollingFallback = health.Watched < health.Eligible
	return health
}

// fleetWatchBudget splits the process watch budget (fd-aware on kqueue
// platforms — see fsWatchCostBudget) across n active worktrees. A watcher
// costs at least one unit, so callers must select no more than the budget's
// worth of worktrees before using this value.
func fleetWatchBudget(n int) int {
	if n <= 0 {
		return fsWatchCostBudget()
	}
	per := fsWatchCostBudget() / n
	if per < 1 {
		return 1
	}
	return per
}

// fleetWatchRetryCooldown is how long a worktree that failed to get a watcher
// (over budget, fd pressure) sits out before sync tries again. Without it the
// per-poll re-plan would re-walk the same too-big tree every few seconds.
const fleetWatchRetryCooldown = 2 * time.Minute

// fleetActiveWindow is how recently a worktree must have moved to stay
// "active" for watcher-budget purposes once its tree is clean again.
const fleetActiveWindow = time.Hour

// fleetEntryActive reports whether a worktree plausibly has an agent or a
// human in it right now — the signals the dashboard already computes: the
// current checkout (someone could start typing any second), a paused
// operation waiting on a resolution, or activity within the window. Bare
// dirtiness deliberately does NOT count: lastActive already advances to the
// newest dirty-file mtime, so "dirty and recent" is covered by the recency
// check — while a tree left dirty for two months is abandoned leftovers,
// not work in flight, and should neither hold a watcher nor pass the
// active view filter.
func fleetEntryActive(e fleetEntryJSON, now time.Time) bool {
	if e.Status == "error" || e.Path == "" {
		return false
	}
	if e.Current || e.Operation != "" {
		return true
	}
	return !e.lastActive.IsZero() && now.Sub(e.lastActive) <= fleetActiveWindow
}

// fleetWatchPlan is one sync's allocation decision, computed as a pure
// function so the policy is testable without filesystem watchers.
type fleetWatchPlan struct {
	grant    []string // active worktrees that should gain a watcher
	revoke   []string // idle worktrees whose watcher should be freed (pressure)
	dirCap   int      // per-watcher directory budget for this round's grants
	cooling  bool     // a missing active watcher is still in retry cooldown
	eligible int      // active demand before the process-wide reservation cap
	budget   int      // process-wide directory/file-cost budget
}

// planFleetWatchers allocates the directory budget by activity. Active
// entries (plus any forced path — e.g. the zoomed worktree, which the user is
// staring at) divide the whole budget; forced paths are selected first. Idle
// and obsolete holders are retired on sync, except for a cooldown-only round
// that cannot install a replacement. denied carries the retry cooldown: a
// path that failed a recent grant is not grantable this round.
func planFleetWatchers(entries []fleetEntryJSON, have map[string]bool, forced map[string]bool, denied map[string]time.Time, now time.Time) fleetWatchPlan {
	active := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	appendActive := func(path string) {
		if path != "" && !seen[path] {
			seen[path] = true
			active = append(active, path)
		}
	}
	// Forced paths win the finite reservation slots.
	for _, e := range entries {
		if e.Status != "error" && forced[e.Path] {
			appendActive(e.Path)
		}
	}
	for _, e := range entries {
		if e.Status == "error" || e.Path == "" {
			continue
		}
		if fleetEntryActive(e, now) || forced[e.Path] {
			appendActive(e.Path)
		}
	}
	budget := fsWatchCostBudget()
	eligible := len(active)
	// Never assign more one-unit reservations than the process budget.
	if len(active) > budget {
		active = active[:budget]
	}
	selected := make(map[string]bool, len(active))
	for _, path := range active {
		selected[path] = true
	}
	plan := fleetWatchPlan{
		dirCap:   fleetWatchBudget(len(active)),
		eligible: eligible,
		budget:   budget,
	}
	cooling := false
	for _, path := range active {
		if have[path] {
			continue
		}
		if t, ok := denied[path]; ok && now.Sub(t) < fleetWatchRetryCooldown {
			cooling = true
			continue
		}
		plan.grant = append(plan.grant, path)
	}
	// A cooldown-blocked round does not install a replacement, so it must not
	// shed an otherwise live idle watcher just to retry nothing. Once the
	// cooldown expires (or any active grant is attemptable), stale holders are
	// reconciled away normally.
	if !cooling || len(plan.grant) > 0 {
		for path := range have {
			if !selected[path] {
				plan.revoke = append(plan.revoke, path)
			}
		}
	}
	plan.cooling = cooling
	return plan
}

// newFleetWatchSet establishes watchers for the given worktrees. The set is
// returned even when it starts EMPTY — an all-idle fleet legitimately grants
// nothing at startup, and the per-poll sync is what later promotes a woken
// worktree into a watcher. Returning nil here (the old behavior) killed that
// promotion loop for the whole session. Callers that need "is anything
// actually watched right now" ask hasAny(), not nil-ness.
func newFleetWatchSet(ctx context.Context, entries []fleetEntryJSON) *fleetWatchSet {
	ws := &fleetWatchSet{
		watchers: map[string]*fsWatcher{},
		events:   make(chan string, 8),
		dirCap:   fleetWatchBudget(len(entries)),
		denied:   map[string]time.Time{},
	}
	ws.sync(ctx, entries)
	return ws
}

// hasAny reports whether the set currently holds at least one live watcher —
// the question behind "are fs events driving refreshes right now". nil-safe.
func (ws *fleetWatchSet) hasAny() bool {
	if ws == nil {
		return false
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return len(ws.watchers) > 0
}

// sync reconciles the watcher set with the current fleet using the activity
// plan: newly active worktrees get a watcher (best-effort within the budget),
// idle holders are revoked under pressure, vanished ones are closed. forced
// paths (the zoomed worktree) always count as active. Safe to call from a
// tea.Cmd goroutine; re-planning every poll is what makes the allocation
// self-correcting as activity moves between worktrees.
// Threading: sync DECIDES under ws.mu, then does the slow work with the lock
// released, then INSTALLS under ws.mu again. Establishing one watcher forks git
// twice and walks the entire worktree (registering a descriptor per file on
// kqueue) — ~30ms per worktree, measured; retiring one waits for its loop to
// hand back those descriptors. Holding ws.mu across that froze the UI, because
// View() takes the very same mutex on every frame (hasAny) and sync runs on a
// tea.Cmd goroutine: a render blocked behind a filesystem walk, for ~600ms when
// a whole fleet was granted at once.
//
// The cost of releasing the lock is that the set can move underneath us: the
// dashboard may quit, or a concurrent sync may grant the same path first. A
// watcher we then cannot install is CLOSED, never dropped — it holds
// descriptors, and leaking those is the one failure the budget cannot absorb.
func (ws *fleetWatchSet) sync(ctx context.Context, entries []fleetEntryJSON, forced ...string) {
	want := map[string]bool{}
	for _, e := range entries {
		if e.Status != "error" && e.Path != "" {
			want[e.Path] = true
		}
	}
	forcedSet := map[string]bool{}
	for _, p := range forced {
		if p != "" {
			forcedSet[p] = true
		}
	}

	// --- decide (locked) -----------------------------------------------------
	ws.mu.Lock()
	if ws.closed || ws.syncing {
		ws.mu.Unlock()
		return
	}
	ws.syncing = true
	have := make(map[string]bool, len(ws.watchers))
	for path := range ws.watchers {
		have[path] = true
	}
	plan := planFleetWatchers(entries, have, forcedSet, ws.denied, time.Now())
	// Existing watchers were admitted using the previous equal split. When the
	// active set changes, retire and rebuild that split before granting anyone:
	// an old full-budget watcher plus a new half-budget watcher is still an
	// over-budget reservation even if their trees happen to be small today.
	if len(ws.watchers) > 0 && ws.dirCap != plan.dirCap && !plan.cooling {
		retire := append([]string(nil), plan.revoke...)
		for path := range have {
			retire = append(retire, path)
			delete(have, path)
		}
		plan = planFleetWatchers(entries, have, forcedSet, ws.denied, time.Now())
		plan.revoke = retire
	}
	ws.dirCap = plan.dirCap
	ws.health = fleetWatchHealth{
		Eligible:  plan.eligible,
		Budget:    plan.budget,
		DirCap:    plan.dirCap,
		Saturated: plan.eligible > plan.budget,
	}
	dirCap := plan.dirCap

	// Detach everything this round retires — revoked holders and worktrees that
	// vanished — so the teardown itself happens outside the lock.
	retire := make([]*fsWatcher, 0, len(plan.revoke))
	for _, path := range plan.revoke {
		if fw, ok := ws.watchers[path]; ok {
			retire = append(retire, fw)
			delete(ws.watchers, path)
		}
	}
	for path, fw := range ws.watchers {
		if !want[path] {
			retire = append(retire, fw)
			delete(ws.watchers, path)
		}
	}
	// A vanished worktree's cooldown must vanish with it: a worktree
	// recreated at the same path is a fresh tree, not the one that failed.
	for path := range ws.denied {
		if !want[path] {
			delete(ws.denied, path)
		}
	}
	ws.mu.Unlock()

	// --- the slow part (unlocked) --------------------------------------------
	for _, fw := range retire {
		fw.Close()
	}
	type grant struct {
		path string
		fw   *fsWatcher
	}
	granted := make([]grant, 0, len(plan.grant))
	var denied []string
	for _, path := range plan.grant {
		runner := &git.ExecRunner{Dir: path, ExtraEnv: []string{"GIT_OPTIONAL_LOCKS=0"}}
		fw, ok := newFSWatcher(ctx, runner, fsWatchDebounce, dirCap)
		if !ok {
			// Over budget / fd pressure / unusable — this worktree rides the
			// heartbeat and sits out the cooldown before the next attempt.
			denied = append(denied, path)
			continue
		}
		granted = append(granted, grant{path: path, fw: fw})
	}

	// --- install (locked) ----------------------------------------------------
	ws.mu.Lock()
	now := time.Now()
	var orphans []*fsWatcher
	for _, g := range granted {
		switch {
		case ws.closed:
			orphans = append(orphans, g.fw) // dashboard quit while we walked
		case ws.watchers[g.path] != nil:
			orphans = append(orphans, g.fw) // a concurrent sync got there first
		default:
			delete(ws.denied, g.path)
			ws.watchers[g.path] = g.fw
			go ws.forward(g.path, g.fw)
		}
	}
	if !ws.closed {
		for _, path := range denied {
			ws.denied[path] = now
		}
	}
	ws.syncing = false
	ws.mu.Unlock()

	for _, fw := range orphans {
		fw.Close()
	}
}

// forward relays one watcher's debounced signals into the shared events
// channel, tagged with the worktree path. Drops on a full channel — events
// are level-triggered ("something changed, go look"), not a queue.
func (ws *fleetWatchSet) forward(path string, fw *fsWatcher) {
	for range fw.events {
		select {
		case ws.events <- path:
		default:
		}
	}
	// A watcher can tear itself down — on EMFILE/ENFILE, or when files appearing
	// under it push its descriptor cost past the budget. Its events channel then
	// closes, which is the authoritative liveness signal: remove this exact
	// instance so health/ticks fall back to polling.
	//
	// Removal alone would let the very next sync grant a replacement, which
	// walks the same tree into the same wall — a rebuild/teardown churn that
	// burns descriptors in a loop and never converges. A self-teardown is a
	// grant failure discovered late, so it earns the same retry cooldown: the
	// worktree rides the heartbeat until the cause (fd pressure, a build
	// writing files) has had time to pass.
	ws.mu.Lock()
	if ws.watchers[path] == fw {
		delete(ws.watchers, path)
		if !ws.closed {
			ws.denied[path] = time.Now()
		}
	}
	ws.mu.Unlock()
}

// hasWatcher reports whether this worktree has its own fs watcher — i.e. its
// changes reach the dashboard as events, not on the heartbeat. The zoom view
// uses it for a truthful live-vs-poll header indicator.
func (ws *fleetWatchSet) hasWatcher(path string) bool {
	if ws == nil {
		return false
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	_, ok := ws.watchers[path]
	return ok
}

// watcher returns the live watcher of a worktree, or nil.
func (ws *fleetWatchSet) watcher(path string) *fsWatcher {
	if ws == nil {
		return nil
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return ws.watchers[path]
}

// Close tears down every watcher. The events channel stays open (readers see
// no more sends); the TUI is quitting anyway.
func (ws *fleetWatchSet) Close() {
	if ws == nil {
		return
	}
	ws.mu.Lock()
	ws.closed = true
	watchers := make([]*fsWatcher, 0, len(ws.watchers))
	for path, fw := range ws.watchers {
		watchers = append(watchers, fw)
		delete(ws.watchers, path)
	}
	ws.mu.Unlock()
	for _, fw := range watchers {
		fw.Close()
	}
}

// fleetFSMsg reports a filesystem event in one worktree.
type fleetFSMsg struct{ path string }

// waitFleetFSCmd blocks on the shared events channel and surfaces the next
// filesystem wake-up as a message. Re-armed by Update after each receipt.
func waitFleetFSCmd(ws *fleetWatchSet) tea.Cmd {
	if ws == nil {
		return nil
	}
	return func() tea.Msg {
		path, ok := <-ws.events
		if !ok {
			return nil
		}
		return fleetFSMsg{path: path}
	}
}

// fleetSyncWatchersCmd reconciles watchers with the latest fleet in the
// background (the walk of a new worktree is too slow for Update). forced
// paths are treated as active regardless of their signals — the zoomed
// worktree must react instantly while the user is looking at it.
func fleetSyncWatchersCmd(ctx context.Context, ws *fleetWatchSet, entries []fleetEntryJSON, forced ...string) tea.Cmd {
	if ws == nil {
		return nil
	}
	snapshot := make([]fleetEntryJSON, len(entries))
	copy(snapshot, entries)
	return func() tea.Msg {
		ws.sync(ctx, snapshot, forced...)
		return nil
	}
}

// fleetTickInterval is the poll cadence: the configured interval when polling
// drives the dashboard, the slow heartbeat when fsnotify does (events carry
// the real-time work; the poll only catches what no watcher saw, e.g. an
// index-only `git add` or an unwatched over-budget worktree). The question is
// whether any watcher is LIVE right now — an empty set (all-idle fleet) must
// keep polling at the configured interval, not coast on a heartbeat nothing
// is feeding.
func fleetTickInterval(interval time.Duration, ws *fleetWatchSet) time.Duration {
	if !ws.hasAny() {
		return interval
	}
	if interval > fsHeartbeatInterval {
		return interval
	}
	return fsHeartbeatInterval
}
