package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/x-mesh/gk/internal/git"
)

// --- fsnotify trigger for the change feed --------------------------------------
//
// The change feed (`gk status --watch`) is polling-first, but a poll only
// sees the NET change between ticks and burns a `git status` on every tick even
// when nothing moved. This adds a filesystem-event trigger: fsnotify wakes the
// feed the instant a file changes (idle cost ≈ 0), while a slow heartbeat poll
// stays as a safety net for changes events can't see (e.g. an index-only `git
// add`). When fsnotify can't be set up — unsupported platform, a tree too large
// for the descriptor budget, or any setup error — the caller falls back to plain
// interval polling, so the feature degrades instead of failing.

const (
	// fsWatchDebounce coalesces the burst of events an editor or agent emits
	// for one logical save (write + chmod, or the create+rename of an atomic
	// write) into a single feed refresh.
	fsWatchDebounce = 200 * time.Millisecond
	// fsWatchMaxDirs caps how many directories we register on platforms where
	// a watch costs one descriptor per DIRECTORY (inotify). kqueue platforms
	// derive a larger, fd-aware budget instead — see fsWatchCostBudget.
	fsWatchMaxDirs = 2048
	// fsWatchMaxCost ceilings the fd-derived budget on kqueue platforms. The
	// derivation (a third of the fd soft limit) is circular on its own: the
	// process raises that limit itself, and a shell can hand it a soft limit of
	// 1<<20, which made the old 1<<16 ceiling the real number — a licence for
	// ONE watcher to hold 65k descriptors. Real trees are nowhere near that
	// (this repo watches ~900 paths), a watcher's value does not scale with
	// tree size, and its cost is systemic: descriptors held here are the ones
	// every later git subprocess needs. Beyond this, polling is the better
	// trade, so the ceiling reflects what a watcher should ever be worth
	// rather than what the process could technically afford.
	fsWatchMaxCost = 8192
	// fsHeartbeatInterval is the safety-net poll cadence while fsnotify drives
	// the feed — slow, because events do the real work; this only catches the
	// rare change no watched path observed.
	fsHeartbeatInterval = 12 * time.Second
)

var errTooManyDirs = errors.New("fs watch: watch budget exceeded")

// fsWatchCostBudget is the process-wide watch budget in COST units. On kqueue
// platforms the true cost of a watch is one descriptor per FILE (fsnotify
// opens each file inside a watched directory), so the budget counts files and
// derives from the fd soft limit — a third of it, leaving the rest for
// subprocess pipes and everything else the process opens. Exceeding the fd
// limit is not a degraded mode, it is an outage: every later git spawn dies
// with EMFILE and the whole dashboard reads "unreachable". On inotify
// platforms watches are not process fds, so the historical directory cap
// stands.
func fsWatchCostBudget() int {
	if !fsWatchCostPerFile {
		return fsWatchMaxDirs
	}
	raiseFDLimit()
	soft := fdSoftLimit()
	if soft == 0 {
		return fsWatchMaxDirs
	}
	budget := int(soft / 3)
	if budget > fsWatchMaxCost {
		budget = fsWatchMaxCost
	}
	if budget < 256 {
		budget = 256
	}
	return budget
}

// isFDExhausted reports whether err is the process (EMFILE) or system
// (ENFILE) descriptor limit — the one failure a watcher must never shrug off
// mid-walk, because the descriptors it already holds are what is starving
// everything else.
func isFDExhausted(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
}

// fsWatcher is a recursive, gitignore-aware filesystem watcher. events emits one
// debounced signal per burst of changes; Close tears it down.
//
// Threading: the loop goroutine is the SOLE owner of w (it Adds directories as
// they appear), so it — not Close() — closes the underlying watcher. Close()
// only signals done and waits for the loop to release the descriptors, which
// avoids racing fw.w.Add against fw.w.Close.
type fsWatcher struct {
	w       *fsnotify.Watcher
	events  chan struct{}
	done    chan struct{}
	closed  chan struct{} // loop closes this after it tears the watcher down
	once    sync.Once     // makes Close() idempotent (no double-close panic)
	ignored map[string]bool
	// runner/ctx let the loop re-check git-ignore status for directories
	// created AFTER startup (the `ignored` set is only the startup snapshot).
	runner git.Runner
	ctx    context.Context
	// cost is owned by loop, like w. It includes every startup watch and every
	// runtime directory admitted afterwards, so a tree that grows while watch
	// is running cannot silently spend past its original share.
	cost    int
	costCap int
	// tree and add are test seams for the runtime admission path. Production
	// uses fsWatchTree and w.Add respectively.
	tree func(string, int) (int, []string, error)
	add  func(string) error
	// epoch counts observed changes, before debouncing. partial is set once
	// some path under the root is known to be unwatched, after which an
	// unchanged epoch no longer proves an unchanged tree.
	epoch   atomic.Uint64
	partial atomic.Bool
	// attrs is the last state seen per path in an attribute-only event. Owned
	// by loop.
	attrs map[string]fsAttrs
}

type fsAttrs struct {
	mode  os.FileMode
	size  int64
	mtime int64
}

// attrNoise reports an attribute event that changed nothing git or the feed
// reads. kqueue raises one for an access time or an extended attribute too, and
// on macOS a file written minutes ago keeps receiving them, each of which would
// otherwise cost a poll. The first event of a path always counts: there is
// nothing yet to compare it with.
func (fw *fsWatcher) attrNoise(ev fsnotify.Event) bool {
	if ev.Op != fsnotify.Chmod {
		if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
			delete(fw.attrs, ev.Name)
		}
		return false
	}
	fi, err := os.Lstat(ev.Name)
	if err != nil {
		return false
	}
	now := fsAttrs{mode: fi.Mode(), size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	prev, seen := fw.attrs[ev.Name]
	if fw.attrs == nil {
		fw.attrs = map[string]fsAttrs{}
	}
	fw.attrs[ev.Name] = now
	return seen && prev == now
}

func (fw *fsWatcher) changeEpoch() uint64 {
	if fw == nil {
		return 0
	}
	return fw.epoch.Load()
}

// complete reports whether every change under the root reaches this watcher.
func (fw *fsWatcher) complete() bool {
	return fw != nil && !fw.partial.Load()
}

// newFSWatcher sets up a watcher over the repo's working tree. costCap bounds
// this watcher's share of the process watch budget (fsWatchCostBudget) — the
// whole budget for a solo watcher, a split when several watchers coexist
// (`gk watch` runs one per active worktree). Cost counts directories, plus
// every file on kqueue platforms where each watched file holds a descriptor.
// Returns (nil, false) when fsnotify is unusable (the caller then polls): an
// unsupported platform, a setup error, a tree exceeding costCap, or — the
// case that must abort HARD — descriptor exhaustion mid-walk, where keeping
// the half-built watcher would starve every git subprocess after it.
func newFSWatcher(ctx context.Context, runner *git.ExecRunner, debounce time.Duration, costCap int) (*fsWatcher, bool) {
	raiseFDLimit()
	root := repoToplevel(ctx, runner)
	if root == "" {
		return nil, false
	}
	if costCap <= 0 {
		costCap = fsWatchCostBudget()
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, false
	}

	ignored := ignoredDirs(ctx, runner, root)
	ignored[filepath.Join(root, ".git")] = true // never recurse into the gitdir

	count := 0
	partial := false
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if isFDExhausted(err) {
				// WalkDir's own directory reads hit the fd wall (opendir →
				// EMFILE), not just our Adds — same hard abort, same reason.
				return err
			}
			partial = true
			return nil // unreadable entry — skip, don't abort the walk
		}
		if !d.IsDir() {
			if fsWatchCostPerFile {
				count++ // kqueue: every file in a watched dir costs one fd
				if count > costCap {
					return errTooManyDirs
				}
			}
			return nil
		}
		if ignored[path] {
			return filepath.SkipDir
		}
		if aerr := w.Add(path); aerr != nil {
			if isFDExhausted(aerr) {
				return aerr // hard abort: holding on would starve the process
			}
			partial = true
			return nil // best-effort per directory
		}
		count++
		if count > costCap {
			return errTooManyDirs
		}
		return nil
	})
	if walkErr != nil {
		_ = w.Close()
		return nil, false
	}

	fw := &fsWatcher{
		w: w, events: make(chan struct{}, 1),
		done: make(chan struct{}), closed: make(chan struct{}), ignored: ignored,
		runner: runner, ctx: ctx, cost: count, costCap: costCap,
	}
	fw.partial.Store(partial)
	go fw.loop(debounce)
	return fw, true
}

// loop debounces raw fsnotify events into fw.events and grows the watch set as
// new directories appear (kqueue/inotify are per-directory, not recursive).
func (fw *fsWatcher) loop(debounce time.Duration) {
	// Defers run LIFO: drain-signal events, then close the watcher (this
	// goroutine owns it), then signal `closed` last so Close() unblocks only
	// after the OS descriptors are released.
	defer close(fw.closed)
	defer func() { _ = fw.w.Close() }()
	defer close(fw.events)
	var timer *time.Timer
	var timerC <-chan time.Time
	for {
		select {
		case ev, ok := <-fw.w.Events:
			if !ok {
				return
			}
			if fw.attrNoise(ev) {
				continue
			}
			fw.epoch.Add(1)
			if filepath.Base(ev.Name) == ".gitignore" {
				// The skipped directories were chosen under the old rules.
				fw.partial.Store(true)
			}
			// A freshly created directory must be watched too, or edits inside
			// it would go unseen until the next heartbeat — UNLESS it's
			// gitignored (e.g. node_modules from an `npm install` mid-watch),
			// which would blow the descriptor budget and spam refreshes. The
			// startup `ignored` set can't know about dirs created later, so
			// re-check with `git check-ignore`. Children of a dir we decline to
			// Add never fire events, so this stays one check per new top dir.
			if ev.Op&fsnotify.Create != 0 {
				fi, serr := os.Stat(ev.Name)
				switch {
				case serr != nil:
					// Gone before we could look — an editor's temp file, or an
					// atomic write's staging name. fsnotify's own open raced the
					// same removal, so charging it would inflate the cost with
					// descriptors nobody holds.
				case fi.IsDir():
					if !fw.ignored[ev.Name] && !fw.isIgnored(ev.Name) {
						err := fw.admitRuntimeDir(ev.Name)
						if isFDExhausted(err) {
							// Keep no half-grown watcher after hitting the process fd
							// wall. Closing it releases its descriptors and lets the
							// caller's heartbeat polling take over completely.
							return
						}
						if err != nil {
							fw.partial.Store(true)
						}
					}
				default:
					// A FILE appearing inside a directory we already watch. On
					// kqueue fsnotify opens a descriptor for it behind our back
					// (dirChange → sendCreateIfNew → internalWatch), so this is
					// the only place the cost can be charged — the startup walk
					// is long past and admitRuntimeDir only ever sees new
					// directories. Left uncharged, a repo that keeps producing
					// files (a build, a test run, an agent) grows the watcher's
					// descriptor set without bound until EMFILE takes down every
					// git subprocess in the process.
					if fw.chargeRuntimeFile() {
						return // over budget — release everything, fall back to polling
					}
				}
			}
			// Removal hands the descriptor back: fsnotify's kqueue backend closes
			// the fd in remove() before it forgets the path. Crediting it keeps a
			// create/delete churn (temp files, atomic writes) from ratcheting the
			// cost up to the cap on a tree that never actually grows.
			if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				fw.releaseRuntimeCost()
			}
			if timer == nil {
				timer = time.NewTimer(debounce)
				timerC = timer.C
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounce)
			}
		case <-timerC:
			// A write can land between a file's Create event and the watch on
			// that file, and is never reported. This wake-up reads the tree
			// after it, so it must not be answered from an earlier scan.
			fw.epoch.Add(1)
			select {
			case fw.events <- struct{}{}:
			default: // a pending signal is already queued — coalesce
			}
			timer, timerC = nil, nil
		case <-fw.w.Errors:
			// Best-effort: a transient watcher error shouldn't kill the feed.
			// It can mean a dropped event or a path left unwatched.
			fw.partial.Store(true)
		case <-fw.done:
			if timer != nil {
				timer.Stop()
			}
			return
		}
	}
}

// chargeRuntimeFile books one descriptor for a file fsnotify started watching
// on its own, and reports whether that pushed the watcher past its budget.
// Only kqueue platforms pay per file; elsewhere a file costs nothing and the
// call is free.
//
// This is detection, not prevention: fsnotify opens the descriptor before the
// event reaches us, so a burst can overshoot before the loop drains it. Bounded
// overshoot followed by a full release is the guarantee — the same one the
// EMFILE path already makes — and it is what keeps the steady state finite.
func (fw *fsWatcher) chargeRuntimeFile() bool {
	if !fsWatchCostPerFile {
		return false
	}
	fw.cost++
	return fw.cost > fw.costCap
}

// releaseRuntimeCost credits back the descriptor a removed or renamed path
// held. It floors at zero: events for paths that never cost anything (files on
// inotify, a path removed twice during a rename) must not drive the count
// negative and hand out budget the watcher never had.
func (fw *fsWatcher) releaseRuntimeCost() {
	if fw.cost > 0 {
		fw.cost--
	}
}

// admitRuntimeDir applies the same cost cap used during startup before adding
// a directory created after the watcher began. A cap miss deliberately leaves
// the existing watcher alive: the feed's heartbeat poll then observes changes
// below that directory. Descriptor exhaustion is returned to loop so it can
// release all watcher descriptors and fall back to polling for the whole tree.
func (fw *fsWatcher) admitRuntimeDir(path string) error {
	if fw.cost >= fw.costCap {
		return errTooManyDirs
	}
	cost, dirs, err := fw.runtimeWatchTree(path, fw.costCap-fw.cost)
	if err != nil {
		return err
	}
	if fw.cost+cost > fw.costCap {
		return errTooManyDirs
	}
	add := fw.add
	if add == nil {
		add = fw.w.Add
	}
	for _, dir := range dirs {
		if err := add(dir); err != nil {
			if isFDExhausted(err) {
				return err
			}
			fw.partial.Store(true)
			// Match startup's best-effort behavior for ordinary per-directory
			// failures. Reserve the cost nevertheless: a failed Add can have
			// opened descriptors before returning, and undercounting is unsafe.
		}
	}
	fw.cost += cost
	return nil
}

// runtimeWatchTree keeps runtime subtree growth subject to the same skip rules
// as startup. In particular, a newly-created parent can already contain an
// ignored child or nested .git directory before its Create event is handled.
func (fw *fsWatcher) runtimeWatchTree(root string, limit int) (int, []string, error) {
	if fw.tree != nil {
		return fw.tree(root, limit)
	}
	return fsWatchTree(root, limit, fw.skipRuntimeDir)
}

// fsWatchTree returns the startup-equivalent cost and all directories that
// must be added for a newly-created subtree. limit is the remaining budget;
// stopping the walk early avoids scanning a huge generated directory that is
// going to use polling anyway.
func fsWatchTree(root string, limit int, skipDir func(string) bool) (int, []string, error) {
	cost := 0
	dirs := make([]string, 0, 1)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if isFDExhausted(err) {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if skipDir != nil && skipDir(path) {
				return filepath.SkipDir
			}
			dirs = append(dirs, path)
			cost++
		} else if fsWatchCostPerFile {
			cost++
		}
		if cost > limit {
			return errTooManyDirs
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return cost, dirs, nil
}

func (fw *fsWatcher) skipRuntimeDir(path string) bool {
	if filepath.Base(path) == ".git" {
		return true
	}
	return fw.ignored[path] || fw.isIgnored(path)
}

// isIgnored reports whether path is gitignored, via `git check-ignore -q`
// (exit 0 = ignored). Any error (not ignored, or check failed) → false, so the
// directory is watched — conservative: only a confirmed-ignored dir is skipped.
func (fw *fsWatcher) isIgnored(path string) bool {
	if fw.runner == nil {
		return false
	}
	_, _, err := fw.runner.Run(fw.ctx, "check-ignore", "-q", "--", path)
	return err == nil
}

// Close stops the debounce loop and waits for it to release the OS watch
// descriptors. Idempotent and safe to call from any goroutine: the loop owns
// the watcher, so Close() never touches fw.w directly.
func (fw *fsWatcher) Close() {
	if fw == nil {
		return
	}
	fw.once.Do(func() { close(fw.done) })
	<-fw.closed // wait for the loop's teardown (drain + watcher close)
}

// repoToplevel returns the working-tree root, or "" on any error.
func repoToplevel(ctx context.Context, runner *git.ExecRunner) string {
	out, _, err := runner.Run(ctx, "--no-optional-locks", "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ignoredDirs returns the absolute paths of gitignored directories so the
// watcher never recurses into node_modules/.venv/target/etc. — the usual
// source of a descriptor blowup. Only directory entries (trailing "/") are
// collected; individually-ignored files are harmless (a stray wake at most).
func ignoredDirs(ctx context.Context, runner *git.ExecRunner, root string) map[string]bool {
	set := map[string]bool{}
	out, _, err := runner.Run(ctx, "--no-optional-locks", "ls-files", "-z",
		"--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory")
	if err != nil {
		return set
	}
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" || !strings.HasSuffix(rel, "/") {
			continue
		}
		set[filepath.Join(root, rel)] = true
	}
	return set
}
