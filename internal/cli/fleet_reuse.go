package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/gitstate"
)

// --- answers the dashboard may keep between polls ------------------------------
//
// A poll asks git three things per repository: the worktree list, the branch
// list, and one `status` per worktree. The first two are functions of files
// under the git dir, so stats decide whether they can have moved. A status also
// depends on the working tree, where only a live watcher can say "nothing
// moved" without reading every file.

// fleetResyncInterval bounds how long an answer may be reused with nothing
// having moved. It covers what neither a stat nor an fs event can show: a
// global excludes file, an included config, a write through mmap, a probe that
// failed once.
const fleetResyncInterval = time.Minute

type fleetRepoListing struct {
	entries []WorktreeEntry
	meta    map[string]worktreeBranchMeta
	base    string
	at      time.Time
}

var fleetRepoListingCache scopedMemo[fleetRepoListing]

// loadFleetRepoListing returns one repository's worktrees and branch metadata.
// The result is shared between polls: callers must not write to it. fresh reads
// both again, and keeps the answer for the polls that follow.
func loadFleetRepoListing(ctx context.Context, runner *git.ExecRunner, common string, now time.Time, fresh bool) (fleetRepoListing, []byte, error) {
	// Stamped before git runs: a ref that moves during the listing leaves the
	// entry under the older stamp, which the next poll cannot match.
	stamp := ""
	if common != "" {
		stamp = repoListingStamp(common)
	}
	if l, ok := fleetRepoListingCache.load(common, stamp); ok && !fresh && now.Sub(l.at) < fleetResyncInterval {
		return l, nil, nil
	}
	stdout, stderr, err := runner.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return fleetRepoListing{}, stderr, err
	}
	l := fleetRepoListing{entries: parseWorktreePorcelain(string(stdout)), at: now}
	l.meta, l.base = loadWorktreeBranchMetaWithBase(ctx, runner, worktreeBranchNames(l.entries))
	if l.meta != nil && ctx.Err() == nil {
		fleetRepoListingCache.store(common, stamp, l)
	}
	return l, nil, nil
}

// repoListingStamp fingerprints every file under the common dir that the
// worktree and branch listings read: HEADs, configs, loose and packed refs,
// and the admin directory of each linked worktree. HEADs and loose refs go in by
// content: they keep their size when they move, so on a filesystem with coarse
// timestamps a stat can miss a move.
func repoListingStamp(common string) string {
	var b strings.Builder
	add := func(path string) {
		b.WriteString(path)
		b.WriteByte(0)
		b.WriteString(fileStamp(path))
		b.WriteByte(0)
	}
	addContent := func(path string) {
		b.WriteString(path)
		b.WriteByte(0)
		b.WriteString(contentStamp(path))
		b.WriteByte(0)
	}
	addContent(filepath.Join(common, "HEAD"))
	for _, name := range []string{"config", "config.worktree", "packed-refs"} {
		add(filepath.Join(common, name))
	}
	b.WriteString(reftableStamp(common))
	b.WriteByte(0)

	admin := filepath.Join(common, "worktrees")
	worktrees, _ := os.ReadDir(admin)
	for _, w := range worktrees {
		dir := filepath.Join(admin, w.Name())
		addContent(filepath.Join(dir, "HEAD"))
		for _, name := range []string{"gitdir", "locked", "config.worktree"} {
			add(filepath.Join(dir, name))
		}
		b.WriteString(reftableStamp(dir))
		// A worktree directory deleted by hand turns prunable with nothing
		// under the common dir moving.
		if target, err := os.ReadFile(filepath.Join(dir, "gitdir")); err == nil {
			b.WriteString(existsStamp(strings.TrimSpace(string(target))))
		}
		b.WriteByte(0)
	}
	stampRefTree(&b, filepath.Join(common, "refs", "heads"))
	stampRefTree(&b, filepath.Join(common, "refs", "remotes"))
	return b.String()
}

func stampRefTree(b *strings.Builder, dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.IsDir() {
			stampRefTree(b, path)
			continue
		}
		b.WriteString(path)
		b.WriteByte(0)
		b.WriteString(contentStamp(path))
		b.WriteByte(0)
	}
}

// contentStamp is the content of a one-line ref file, or "-" without one.
func contentStamp(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "-"
	}
	return string(raw)
}

// fleetScanCache keeps the last working-tree scan of each worktree for one
// watch session. It is nil in one-shot runs, which scan everything.
type fleetScanCache struct {
	ws       *fleetWatchSet
	interval time.Duration

	mu        sync.Mutex
	scans     map[string]fleetScanRecord
	lastSweep time.Time
	cwd       string
}

type fleetScanRecord struct {
	key     string
	watcher *fsWatcher
	epoch   uint64
	at      time.Time
	scan    worktreeScan
}

func newFleetScanCache(ws *fleetWatchSet, interval time.Duration) *fleetScanCache {
	return &fleetScanCache{ws: ws, interval: interval, scans: map[string]fleetScanRecord{}}
}

// fleetPollRound is one poll's view of the cache. A sweep scans every worktree
// that has no complete watcher; any other round scans only what moved. The nil
// round and a forced round reuse nothing.
type fleetPollRound struct {
	cache *fleetScanCache
	sweep bool
	force bool
}

// fresh reports whether the round must read everything again.
func (r *fleetPollRound) fresh() bool { return r == nil || r.force }

// round opens a poll. force is the manual refresh: it reads everything.
func (c *fleetScanCache) round(now time.Time, force bool) *fleetPollRound {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The slack keeps a ticker that fires a hair early from skipping the sweep
	// and doubling the wait of an unwatched worktree.
	limit := fleetTickInterval(c.interval, c.ws)
	sweep := force || !c.ws.hasAny() || now.Sub(c.lastSweep) >= limit-limit/10
	if sweep {
		c.lastSweep = now
	}
	return &fleetPollRound{cache: c, sweep: sweep, force: force}
}

// nextTick is the wait before the next timed poll. It counts from the last
// sweep, not from the last poll, so a stream of event polls cannot postpone
// the rescan of the worktrees that have no watcher.
func (c *fleetScanCache) nextTick(now time.Time) time.Duration {
	limit := fleetTickInterval(c.interval, c.ws)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastSweep.IsZero() {
		return limit
	}
	return min(limit, max(c.lastSweep.Add(limit).Sub(now), fsWatchDebounce))
}

// cwdWorktree is processCwdWorktree, asked again on sweeps only: the process
// does not move, but the directory it stands in can become a repository.
func (r *fleetPollRound) cwdWorktree(ctx context.Context) string {
	if r == nil {
		return processCwdWorktree(ctx)
	}
	if r.sweep {
		cwd := processCwdWorktree(ctx)
		r.cache.mu.Lock()
		r.cache.cwd = cwd
		r.cache.mu.Unlock()
		return cwd
	}
	r.cache.mu.Lock()
	defer r.cache.mu.Unlock()
	return r.cache.cwd
}

// scan returns the worktree's change state, from the previous poll when nothing
// can have moved it since.
func (r *fleetPollRound) scan(ctx context.Context, runner *git.ExecRunner, e WorktreeEntry, withStats bool, now time.Time) worktreeScan {
	if r == nil {
		return scanWorktreeChanges(ctx, runner, e.Path, withStats)
	}
	// Both are read before git runs, so a change that lands during the scan
	// leaves the record out of date instead of passing for current.
	watcher := r.cache.ws.watcher(e.Path)
	rec := fleetScanRecord{
		key:     worktreeScanKey(ctx, e, withStats),
		watcher: watcher,
		epoch:   watcher.changeEpoch(),
		at:      now,
	}
	r.cache.mu.Lock()
	prev, seen := r.cache.scans[e.Path]
	r.cache.mu.Unlock()
	if seen && !r.force && r.reusable(prev, rec) {
		return prev.scan
	}
	rec.scan = scanWorktreeChanges(ctx, runner, e.Path, withStats)
	if rec.scan.sigs != nil && ctx.Err() == nil { // nil sigs: git status failed
		r.cache.mu.Lock()
		r.cache.scans[e.Path] = rec
		r.cache.mu.Unlock()
	}
	return rec.scan
}

func (r *fleetPollRound) reusable(prev, curr fleetScanRecord) bool {
	if curr.key == "" || prev.key != curr.key || prev.watcher != curr.watcher || prev.epoch != curr.epoch {
		return false
	}
	if curr.watcher.complete() {
		return curr.at.Sub(prev.at) < fleetResyncInterval
	}
	return !r.sweep
}

// worktreeScanKey fingerprints what `git status` reads outside the working
// tree. It is empty when the worktree cannot be keyed: with submodules, a
// commit inside one changes the parent's status and moves none of these files.
func worktreeScanKey(ctx context.Context, e WorktreeEntry, withStats bool) string {
	common, gitDir, err := gitstate.Dirs(ctx, e.Path)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(e.Path, ".gitmodules")); !os.IsNotExist(err) {
		return ""
	}
	return strings.Join([]string{
		e.Head,
		strconv.FormatBool(withStats),
		fileStamp(filepath.Join(gitDir, "index")),
		fileStamp(filepath.Join(gitDir, "config.worktree")),
		fileStamp(filepath.Join(common, "config")),
		fileStamp(filepath.Join(common, "info", "exclude")),
		fileStamp(filepath.Join(common, "info", "attributes")),
	}, "\x00")
}
