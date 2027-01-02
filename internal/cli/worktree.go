package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/x-mesh/gk/internal/branchparent"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/ui"
)

func init() {
	wt := &cobra.Command{
		Use:     "worktree",
		Aliases: []string{"wt"},
		Short:   "Worktree management helpers (interactive TUI when run without a subcommand)",
		Long: `Worktree management helpers.

With no subcommand, gk opens an interactive TUI for listing, adding,
removing, and entering worktrees. Picking a worktree spawns a new
$SHELL in its directory. Inside it, gk wt moves to another worktree
without nesting a shell, its [←] back row returns to the original
shell, and typing 'exit' returns as well (bash, zsh and fish; other
shells nest and return on exit). Press d to remove the worktree under
the cursor. Press x to choose several worktrees to remove in a checkbox
list with their sizes, the same list as gk worktree cleanup -i.

To cd your own shell instead of opening a subshell, add the shell
function from gk shell-init to your startup file:

    # ~/.zshrc (bash: ~/.bashrc and "bash")
    eval "$(gk shell-init zsh)"

The TUI falls back to printing this help on non-interactive stdin/stdout.`,
		RunE: runWorktreeTUI,
	}
	wt.Flags().Bool("print-path", false, "on enter, print the chosen path instead of entering a subshell (for cd $(gk wt --print-path) wrappers)")
	wt.Flags().BoolP("global", "g", false, "list every gk-managed worktree across all projects (toggle inside the TUI with 'g')")

	list := &cobra.Command{
		Use:   "list",
		Short: "List worktrees (table or --json)",
		RunE:  runWorktreeList,
	}

	add := &cobra.Command{
		Use:   "add <name|path> [branch]",
		Short: "Create a worktree checking out [branch] (or HEAD)",
		Long: `Create a worktree.

Path resolution:
  - An absolute path is used as-is.
  - A relative name/path is resolved under the managed base directory:
      <worktree.base>/<worktree.project>/<name>
    Default base is ~/.gk/worktree; project defaults to the repo's
    toplevel basename. Override both in .gk.yaml.

Branch logic:
  - Without --new, [branch] must already exist (local or remote-tracking).
  - With --new (-b), a new branch named [branch] is created from
    --from (default HEAD).
  - A newly created branch records its fork parent
    (branch.<name>.gk-parent = the base branch) so gk status, the
    SOURCE column, and gk land --promote know where it came from.
    Skipped when the base is not a local branch (detached HEAD, remote
    ref, raw SHA). Undo with: gk branch unset-parent.

Examples:
  gk worktree add ai-commit           # ~/.gk/worktree/<project>/ai-commit
  gk worktree add feat-x -b feat/x    # new branch, managed path
  gk worktree add /tmp/exp -b hotfix  # absolute path wins, branch still created
`,
		Args: cobra.RangeArgs(1, 2),
		RunE: runWorktreeAdd,
	}
	add.Flags().BoolP("new", "b", false, "create a new branch named [branch] at --from")
	add.Flags().String("from", "", "base ref for the new branch (default: HEAD)")
	add.Flags().Bool("detach", false, "detach HEAD in the worktree instead of tracking a branch")
	add.Flags().Bool("init", false, "run worktree init (link/copy/run from .gk.yaml) after creating; skips the interactive prompt")
	add.Flags().Bool("no-init", false, "skip worktree init entirely, even when worktree.init is configured")

	rm := &cobra.Command{
		Use:   "remove <path>",
		Short: "Remove a worktree",
		Args:  cobra.ExactArgs(1),
		RunE:  runWorktreeRemove,
	}
	rm.Flags().BoolP("force", "f", false, "force remove a dirty worktree, and unlock+remove a worktree whose lock holder is no longer running")
	rm.Flags().Bool("force-locked", false, "remove even when the lock holder is still running (dangerous: may be in active use)")
	rm.Flags().Bool("deinit-submodules", false, "deinitialize submodules before removing a clean worktree")

	prune := &cobra.Command{
		Use:   "prune",
		Short: "Remove the registrations of worktrees whose directory is gone",
		Long: `Remove the registrations that git keeps in .git/worktrees for worktrees
whose directory no longer exists, for example after rm -rf of a worktree
directory. gk worktree list marks these worktrees as [prunable]. While the
registration exists, git treats its branch as checked out, so gk switch to
that branch fails.

prune runs git worktree prune -v. It deletes no files and no branches. It keeps
the registrations of locked worktrees.

To remove finished worktrees that still have a directory, use
gk worktree cleanup. Cleanup also removes these registrations, except for
detached worktrees and protected branches.`,
		RunE: runWorktreePrune,
	}

	initc := &cobra.Command{
		Use:   "init [path]",
		Short: "Bootstrap a worktree's gitignored state (link/copy/run from .gk.yaml)",
		Long: `Reconstitute the gitignored, per-checkout state a fresh worktree lacks:
secrets (.env), dependency trees (node_modules), virtualenvs (.venv).

Reads worktree.init from .gk.yaml and applies it to the target worktree
(default: the current one):

  link:  symlink each path from the main worktree   (secrets, shared config)
  copy:  copy each path from the main worktree       (per-worktree editable)
  run:   execute each shell command in the worktree  (npm ci, uv sync, …)

The operation is idempotent — re-running fixes only what's missing, so it
doubles as a "retry the failed setup step" command.

When worktree.init is absent, gk detects the project's package manifests
(package-lock.json, pnpm-lock.yaml, uv.lock, requirements.txt, go.mod, …)
and proposes a worktree.init block you can save into .gk.yaml.

Examples:
  gk worktree init                 # bootstrap the current worktree
  gk worktree init ~/.gk/worktree/gk/feat-x
  gk worktree init --save          # also write the detected block to .gk.yaml
`,
		Args: cobra.RangeArgs(0, 1),
		RunE: runWorktreeInit,
	}
	initc.Flags().Bool("save", false, "write the detected worktree.init block to .gk.yaml (only when none is configured)")
	// --dry-run is the inherited persistent flag (root.go) — reused here to
	// preview link/copy/run without performing them.

	wt.AddCommand(list, add, rm, prune, initc,
		newWorktreeAcquireCmd(),
		newWorktreeRunCmd(),
		newWorktreeFinishCmd(),
		newWorktreeCleanupCmd(),
		newWorktreeRenameCmd(),
	)
	rootCmd.AddCommand(wt)
}

// WorktreeEntry represents a single row in `gk worktree list --json`.
type WorktreeEntry struct {
	Path     string `json:"path"`
	Head     string `json:"head"`
	Branch   string `json:"branch,omitempty"`
	Detached bool   `json:"detached"`
	Bare     bool   `json:"bare"`
	Locked   bool   `json:"locked"`
	Prunable bool   `json:"prunable"`
}

// worktreeAddJSON is the machine-readable result of `gk worktree add`: the
// plan under --dry-run, the outcome otherwise. Agent mode wraps it in the
// standard envelope so callers read result.path instead of scraping the
// human success line.
type worktreeAddJSON struct {
	Path         string `json:"path"`
	Branch       string `json:"branch,omitempty"`
	Parent       string `json:"parent,omitempty"`
	From         string `json:"from,omitempty"`
	RequestedRef string `json:"requested_ref,omitempty"`
	ResolvedHead string `json:"resolved_head,omitempty"`
	Created      bool   `json:"created"`
	Reused       bool   `json:"reused"`
	Detached     bool   `json:"detached,omitempty"`
	Managed      bool   `json:"managed"`
	DryRun       bool   `json:"dry_run,omitempty"`
	Init         string `json:"init,omitempty"` // done | skipped (JSON mode only)
}

// worktreeListEntryJSON enriches the raw porcelain record with the same
// where-it-diverged / has-it-uncommitted-work signals the human table shows,
// so `gk worktree list --json` answers "which worktree holds unfinished
// work?" in one call instead of forcing a per-path status probe.
type worktreeListEntryJSON struct {
	Path     string            `json:"path"`
	Head     string            `json:"head,omitempty"`
	Branch   string            `json:"branch,omitempty"`
	Detached bool              `json:"detached,omitempty"`
	Bare     bool              `json:"bare,omitempty"`
	Locked   bool              `json:"locked,omitempty"`
	Prunable bool              `json:"prunable,omitempty"`
	Current  bool              `json:"current,omitempty"`
	Upstream string            `json:"upstream,omitempty"`
	Parent   string            `json:"parent,omitempty"`
	Ahead    int               `json:"ahead,omitempty"`
	Behind   int               `json:"behind,omitempty"`
	Dirty    *contextDirtyJSON `json:"dirty,omitempty"`
	// Untracked names the paths behind dirty.untracked, so a consumer can tell
	// a stray lockfile from a file someone wrote.
	Untracked []string `json:"untracked,omitempty"`
	// StatusError is the error of a git status that failed. dirty is then
	// unknown, not clean.
	StatusError string `json:"status_error,omitempty"`
	// Parent standing, measured against Parent (not the upstream that
	// Ahead/Behind describe): parent_state is same | merged | ahead |
	// diverged, and same/merged mean the branch holds no commit its parent
	// lacks — the precondition for reclaiming the worktree.
	ParentSource string `json:"parent_source,omitempty"` // explicit | inferred
	ParentAhead  int    `json:"parent_ahead,omitempty"`
	ParentBehind int    `json:"parent_behind,omitempty"`
	ParentState  string `json:"parent_state,omitempty"`
}

func runWorktreeList(cmd *cobra.Command, args []string) error {
	runner := &git.ExecRunner{Dir: RepoFlag()}
	entries, err := listWorktreeEntries(cmd.Context(), runner)
	if err != nil {
		return err
	}

	// Enrich entries with branchInfo (upstream, ahead/behind, fork parent,
	// last-commit age) so both the JSON document and the table mirror `gk
	// sw` columns: "where this branch came from" + "how far diverged" +
	// "when last touched". Best-effort: a git failure collapses the
	// enrichment rather than aborting the whole list.
	branchMeta := loadWorktreeBranchMeta(cmd.Context(), runner, worktreeBranchNames(entries))
	currentPath := currentWorktreePath(cmd.Context(), runner)
	// Parent standing is measured only for the branches actually checked out
	// in a worktree — the map is keyed by branch, and a repo's other local
	// branches would each cost a rev-list nobody reads here.
	parentRels := loadWorktreeParentRels(cmd.Context(), runner,
		worktreeBranchNames(entries), worktreeBranchTips(branchMeta))
	statuses := scanWorktreeListStatuses(cmd.Context(), entries)

	if JSONOut() {
		enriched := make([]worktreeListEntryJSON, 0, len(entries))
		for i, e := range entries {
			j := worktreeListEntryJSON{
				Path: e.Path, Head: e.Head, Branch: e.Branch,
				Detached: e.Detached, Bare: e.Bare, Locked: e.Locked, Prunable: e.Prunable,
				Current: currentPath != "" && filepath.Clean(e.Path) == filepath.Clean(currentPath),
			}
			if !e.Bare {
				if m, ok := branchMeta[e.Branch]; ok {
					j.Upstream, j.Ahead, j.Behind, j.Parent = m.Upstream, m.Ahead, m.Behind, m.ForkBranch
				}
				// The measured parent supersedes the fork-point anchor: it is
				// the branch the ahead/behind counts are actually against.
				if rel, ok := parentRels[e.Branch]; ok && rel.Resolved {
					j.Parent, j.ParentSource = rel.Parent, string(rel.Source)
					j.ParentAhead, j.ParentBehind, j.ParentState = rel.Ahead, rel.Behind, rel.State()
				}
				j.Dirty = statuses[i].dirty
				if j.Dirty != nil && j.Dirty.Untracked > 0 {
					j.Untracked = statuses[i].untracked
				}
				if err := statuses[i].err; err != nil && !e.Prunable {
					j.StatusError = err.Error()
				}
			}
			enriched = append(enriched, j)
		}
		return emitAgentResult(cmd.OutOrStdout(), enriched)
	}

	w := cmd.OutOrStdout()

	// "Removable" is cleanup's own verdict with its default flags, so the
	// count here always equals what gk worktree cleanup -y removes.
	cfg, _ := config.Load(cmd.Flags())
	scanned := make(map[string]worktreeListStatus, len(entries))
	for i, e := range entries {
		scanned[e.Path] = statuses[i]
	}
	removable, err := collectWorktreeCleanup(cmd.Context(), runner, cfg, worktreeCleanupOpts{merged: true, scanned: scanned}, "", currentPath)
	if err != nil {
		return err
	}
	removablePaths := make(map[string]bool, len(removable.Candidates))
	for _, c := range removable.Candidates {
		removablePaths[c.Path] = true
	}

	// Build the table body and accumulate per-state counts so the
	// section's title summary can carry the magnitude (n entries · m
	// detached · k locked) without forcing the user to scan the table.
	body := make([]string, 0, len(entries))
	var detached, locked, prunable int
	rows := make([]worktreeRow, 0, len(entries))
	for i, e := range entries {
		branchLabel := e.Branch
		switch {
		case e.Bare:
			branchLabel = "(bare)"
		case e.Detached:
			branchLabel = "(detached HEAD)"
			detached++
		case branchLabel == "":
			branchLabel = "-"
		}
		marks := ""
		// Uncommitted work is flagged beside the parent standing because the
		// two disagree constantly: a branch level with its parent still holds
		// everything that was never committed, and a row reading "● same"
		// without this marker would invite exactly the wrong deletion.
		if d := statuses[i].dirty; d != nil {
			marks += fmt.Sprintf(" [dirty: %s]", formatDirtyCounts(*d, nil))
		}
		// Without this a worktree whose status failed reads as clean. A
		// prunable row has no directory to read and says so already.
		if statuses[i].err != nil && !e.Prunable {
			marks += " [status unreadable]"
		}
		if e.Locked {
			marks += " [locked]"
			locked++
		}
		if e.Prunable {
			marks += " [prunable]"
			prunable++
		} else if removablePaths[e.Path] {
			marks += " [removable]"
		}
		meta := branchMeta[e.Branch]
		rel := parentRels[e.Branch]
		isCurrent := currentPath != "" && filepath.Clean(e.Path) == filepath.Clean(currentPath)
		rows = append(rows, worktreeRow{
			Current:        isCurrent,
			Branch:         branchLabel,
			Head:           shortWorktreeHead(e.Head),
			Parent:         orDash(rel.Parent),
			ParentInferred: rel.Source == branchparent.SourceInferred,
			Rel:            orDash(worktreeParentLabel(rel)),
			RelSafe:        rel.Safe(),
			Age:            ifZeroTime(meta.LastCommit),
			Path:           e.Path,
			Flags:          marks,
		})
	}
	body = append(body, renderWorktreeRows(rows)...)

	summary := fmt.Sprintf("%d %s", len(entries), pluralize(len(entries), "entry", "entries"))
	if len(removable.Candidates) > 0 {
		summary += fmt.Sprintf(" · %d removable", len(removable.Candidates))
	}
	if detached > 0 {
		summary += fmt.Sprintf(" · %d detached", detached)
	}
	if locked > 0 {
		summary += fmt.Sprintf(" · %d locked", locked)
	}
	if prunable > 0 {
		summary += fmt.Sprintf(" · %d prunable", prunable)
	}

	fmt.Fprint(w, ui.RenderSection("worktrees", summary, body, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionInfo,
	}))
	// A long table pushes the header summary off screen, so repeat it beside
	// the command that acts on it.
	if len(removable.Candidates) > 0 {
		fmt.Fprint(w, ui.RenderSection("next", summary, worktreeCleanupNextLines(), ui.SectionOpts{
			Layout: ui.SectionLayoutBar,
			Color:  ui.SectionAction,
		}))
	}
	return nil
}

// worktreeCleanupNextLines pads by hand because fmt's %-Ns would count the
// ANSI escapes of the bold label.
func worktreeCleanupNextLines() []string {
	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()
	formatOpt := func(cmd, desc string) string {
		const labelWidth = 20
		return bold(cmd) + strings.Repeat(" ", labelWidth-len(cmd)) + faint(desc)
	}
	return []string{
		formatOpt("gk wt cleanup", "preview what would be removed"),
		formatOpt("gk wt cleanup -y", "remove the removable worktrees"),
	}
}

// worktreeListStatus is one worktree's uncommitted state as `gk worktree
// list` reports it. A zero value (nil dirty, nil err) means clean or bare; a
// set err means git status failed and the other fields are unknown.
type worktreeListStatus struct {
	dirty         *contextDirtyJSON
	untracked     []string
	onlyUntracked bool
	// err is a git status that failed. The fields above are then unknown,
	// not clean.
	err error
}

// statusScanWorkers caps the concurrent `git status` runs of a list scan.
// Each status also starts its own preload-index threads: on a 16-CPU Mac,
// 57 worktrees scanned 16 at a time spent 14-20s of system time in lstat
// contention for a 1.6s wall, while 8 at a time with preload off took 1.1s
// and 7s.
const statusScanWorkers = 8

// scanWorktreeListStatuses runs one `status --porcelain -z` per non-bare entry,
// at most statusScanWorkers at a time, and reads both the dirty tally and the
// untracked names from that one scan. Results are indexed like entries, so
// the goroutines never share a map.
func scanWorktreeListStatuses(ctx context.Context, entries []WorktreeEntry) []worktreeListStatus {
	out := make([]worktreeListStatus, len(entries))
	sem := make(chan struct{}, min(runtime.NumCPU(), statusScanWorkers))
	var gitOpts []string
	// Preload threads speed up one large worktree; across several worktrees
	// the scan is already parallel and they only add contention.
	if len(entries) > 1 {
		gitOpts = []string{"-c", "core.preloadIndex=false"}
	}
	var wg sync.WaitGroup
	for i, e := range entries {
		if e.Bare {
			continue
		}
		wg.Add(1)
		go func(i int, path string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = readWorktreeListStatus(ctx, path, gitOpts...)
		}(i, e.Path)
	}
	wg.Wait()
	return out
}

// readWorktreeListStatus runs one `status --porcelain -z` in path, after the
// git options in gitOpts, and reads both the dirty tally and the untracked
// names from it.
func readWorktreeListStatus(ctx context.Context, path string, gitOpts ...string) worktreeListStatus {
	args := append(append([]string(nil), gitOpts...), "status", "--porcelain", "-z")
	raw, stderr, err := (&git.ExecRunner{Dir: path}).Run(ctx, args...)
	if err != nil {
		// git's message alone; the runner's error repeats it after the
		// command line. A chdir into a missing directory prints none.
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		}
		return worktreeListStatus{err: errors.New("git status: " + msg)}
	}
	st := worktreeListStatus{dirty: dirtyPtrIfAny(parseWorktreeScan(string(raw), "").dirty)}
	st.untracked, st.onlyUntracked = parseUntrackedPorcelainZ(string(raw))
	return st
}

// worktreeBranchMeta is the slice of branchInfo we actually consume in
// the worktree-list renderer. Keeping it narrow keeps the test fixtures
// small and lets us evolve listLocalBranches independently.
type worktreeBranchMeta struct {
	Upstream string
	Ahead    int
	Behind   int
	// Hash is the branch tip. It comes free with the branch listing and is
	// what lets parent-standing results be memoised by content — see
	// worktreeParentRelCache.
	Hash       string
	ForkBranch string
	ForkPoint  string
	LastCommit time.Time
}

func loadWorktreeBranchMeta(ctx context.Context, runner *git.ExecRunner, forkFor []string) map[string]worktreeBranchMeta {
	meta, _ := loadWorktreeBranchMetaWithBase(ctx, runner, forkFor)
	return meta
}

// loadWorktreeBranchMetaWithBase also hands back the trunk it resolved. The
// probe is a `symbolic-ref` subprocess, and a caller that needs both (fleet's
// poll: the meta map for every worktree, the trunk for the land-ready check)
// used to fork it a second time — twice per repo per poll, which on a
// 17-repo fleet was 34 subprocesses where 17 would do.
//
// Fork points are computed only for forkFor (the branches checked out in a
// worktree) and their anchors: every caller reads ForkBranch for worktree
// rows only, and each other local branch cost a merge-base on a cold cache.
// The map still holds every local branch, because callers look up a parent's
// or the trunk's Hash.
func loadWorktreeBranchMetaWithBase(ctx context.Context, runner *git.ExecRunner, forkFor []string) (map[string]worktreeBranchMeta, string) {
	// Resolved before the branch listing so a listing failure still yields the
	// trunk — callers use it independently of the meta map.
	defaultBr := resolveDefaultBranchForWorktree(ctx, runner)
	branches, err := listLocalBranches(ctx, runner)
	if err != nil {
		return nil, defaultBr
	}
	out := make(map[string]worktreeBranchMeta, len(branches))
	for _, b := range branches {
		out[b.Name] = worktreeBranchMeta{
			Upstream:   b.Upstream,
			Ahead:      b.Ahead,
			Behind:     b.Behind,
			Hash:       b.Hash,
			LastCommit: b.LastCommit,
		}
	}
	// computeForkPoints needs a default-base hint. Tolerate failures: without a
	// default we lose the fork annotation but still get upstream/diff/age.
	if defaultBr == "" || len(forkFor) == 0 {
		return out, defaultBr
	}
	// The anchors ride along because computeForkPoints fingerprints its cache
	// with the anchor's tip from this slice; without it every call misses.
	want := make(map[string]bool, 2*len(forkFor)+1)
	want[defaultBr] = true
	parents := cachedAllParents(ctx, runner)
	for _, name := range forkFor {
		want[name] = true
		if p := parents[name]; p != "" {
			want[p] = true
		}
	}
	subset := make([]branchInfo, 0, len(want))
	for _, b := range branches {
		if want[b.Name] {
			subset = append(subset, b)
		}
	}
	computeForkPoints(ctx, runner, defaultBr, subset)
	for _, b := range subset {
		m := out[b.Name]
		m.ForkBranch, m.ForkPoint = b.ForkBranch, b.ForkPoint
		out[b.Name] = m
	}
	return out, defaultBr
}

// defaultBranchCache memoises the trunk probe by the refs that can change its
// answer — see defaultBranchKey. The live dashboard re-resolves the trunk for
// every repo on every poll, one `symbolic-ref` fork each (plus two `rev-parse`
// fallbacks when the repo has no origin/HEAD), to re-learn a name that moves
// about as often as a remote is re-pointed.
var defaultBranchCache scopedMemo[string]

// defaultBranchKey fingerprints only what can change the trunk's NAME:
// origin/HEAD, where the answer normally comes from, loose or packed; and
// whether refs/heads/main and refs/heads/master exist, which is all the
// fallback asks of them when origin/HEAD is absent.
//
// The refs/heads DIRECTORY deliberately does not belong here, though it looks
// like the obvious way to notice main appearing. Git rewrites a ref through a
// lockfile and a rename, so every commit anywhere in the repository moves that
// directory's mtime — fingerprinting it discards the entry on each commit and
// re-forks symbolic-ref for a name that did not move. A branch appearing in
// packed-refs instead of loose is still caught: packed-refs is fingerprinted.
func defaultBranchKey(ctx context.Context, runner *git.ExecRunner) (scope, fingerprint string) {
	_, common, ok := repoRootAndCommonDir(ctx, runner.Dir)
	if !ok {
		return "", ""
	}
	return common, strings.Join([]string{
		fileStamp(filepath.Join(common, "refs", "remotes", "origin", "HEAD")),
		fileStamp(filepath.Join(common, "packed-refs")),
		existsStamp(filepath.Join(common, "refs", "heads", "main")),
		existsStamp(filepath.Join(common, "refs", "heads", "master")),
		reftableStamp(common),
	}, "\x00")
}

// reftableStamp covers repositories using the reftable backend, where none of
// the ref stamps above exist: refs/heads/<name>, packed-refs and
// refs/remotes/origin/HEAD are all absent while the refs themselves are
// perfectly real, so every file stamp reads "-" and the fingerprint would never
// move again. tables.list is the one file that does, on every ref update.
//
// It costs a stat and reads "-" on the files backend, so the ordinary case is
// unchanged. On reftable the trade is the reverse of the refs/heads directory:
// a commit invalidates the trunk even though the name did not move, because a
// single file cannot say WHICH ref changed. A re-fork per commit beats an
// answer that can never be corrected.
func reftableStamp(commonDir string) string {
	return fileStamp(filepath.Join(commonDir, "reftable", "tables.list"))
}

// existsStamp records whether a path is there as a regular FILE. That is the
// whole question the trunk fallback asks of refs/heads/main and
// refs/heads/master: a loose ref is a file, and their contents move with every
// commit on those branches without ever renaming the trunk.
//
// The regular-file test is what separates the branch `main` from a directory
// refs/heads/main/ holding only `main/x`. Plain existence cannot tell those
// apart, so renaming main away and creating main/x inside one poll left the
// fingerprint unchanged while the answer had become "no trunk".
func existsStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "-"
	}
	return "+"
}

// fileStamp renders a path's mtime and size as a cache-key fragment. A missing
// path stamps as "-", which is itself a state worth keying on: the file
// appearing is exactly what invalidates the entry.
func fileStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return strconv.FormatInt(fi.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(fi.Size(), 10)
}

// resolveDefaultBranchForWorktree returns the trunk used as the
// computeForkPoints anchor. We deliberately keep this lighter than
// resolveBaseForStatus (no config layer, no provenance) because the
// worktree list is a read-only at-a-glance view — a missing trunk
// only suppresses the fork column, never breaks the table.
func resolveDefaultBranchForWorktree(ctx context.Context, runner *git.ExecRunner) string {
	scope, fingerprint := defaultBranchKey(ctx, runner)
	return defaultBranchCache.do(scope, fingerprint, func() (string, bool) {
		return probeDefaultBranchForWorktree(ctx, runner)
	})
}

// probeDefaultBranchForWorktree returns the trunk, and whether git actually
// answered. An empty name with ok=true means the repository genuinely has no
// trunk to find; ok=false means no probe reached a verdict — a cancelled poll,
// a repository mid-clone, a process out of descriptors.
//
// That distinction has to survive into the cache. Nothing in the fingerprint
// moves when a probe merely fails, so a memoised failure stays for the life of
// the process, and an empty trunk switches off the fork column, ParentBehind
// and land-readiness for that whole repository. Returning the probe's own
// verdict as the `keep` flag is what stops one 3s repo timeout from degrading
// the dashboard until restart.
func probeDefaultBranchForWorktree(ctx context.Context, runner *git.ExecRunner) (string, bool) {
	out, _, err := runner.Run(ctx, "symbolic-ref", "refs/remotes/origin/HEAD")
	if err == nil {
		s := strings.TrimSpace(string(out))
		if local, ok := strings.CutPrefix(s, "refs/heads/"); ok {
			return local, true
		}
		s = strings.TrimPrefix(s, "refs/remotes/")
		if i := strings.Index(s, "/"); i >= 0 {
			return s[i+1:], true
		}
		return s, true
	}
	// A repository with no origin/HEAD exits 128 here; anything else is git
	// failing to answer rather than answering "there is none".
	if !git.IsExitCode(err, 128) {
		return "", false
	}
	// Fallback: probe for the conventional trunk names locally.
	for _, name := range []string{"main", "master"} {
		_, _, err := runner.Run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
		if err == nil {
			return name, true
		}
		// `--verify --quiet` exits 1 for a ref that is not there.
		if !git.IsExitCode(err, 1) {
			return "", false
		}
	}
	return "", true
}

// currentWorktreePath returns the absolute path of the worktree this
// invocation runs from. Used to mark the active row with a ★. Empty
// string on failure → no row gets marked, which is harmless.
func currentWorktreePath(ctx context.Context, runner *git.ExecRunner) string {
	out, _, err := runner.Run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(out))
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

// worktreeParentRel is one worktree branch's standing against its parent
// branch. It answers the question the list exists to answer — "can I delete
// this worktree?" — because a branch that is level with (or fully absorbed
// into) its parent holds nothing the parent doesn't already have.
type worktreeParentRel struct {
	Parent   string              // parent branch name ("" when unresolvable)
	Source   branchparent.Source // explicit gk-parent vs inferred
	Ahead    int                 // commits on the branch the parent lacks
	Behind   int                 // commits on the parent the branch lacks
	Resolved bool                // false → parent unknown or its ref is gone
}

// State collapses the divergence counts into the four cases the table
// colours by. Callers treat "same"/"merged" as safe-to-remove and
// "ahead"/"diverged" as carrying work that only lives here.
func (r worktreeParentRel) State() string {
	switch {
	case !r.Resolved:
		return ""
	case r.Ahead == 0 && r.Behind == 0:
		return "same"
	case r.Ahead == 0:
		return "merged"
	case r.Behind == 0:
		return "ahead"
	default:
		return "diverged"
	}
}

// Safe reports whether the branch holds no commit its parent lacks. It is
// deliberately narrower than `gk worktree cleanup`'s verdict — it says
// nothing about uncommitted work, locks, or protection — so the VS PARENT
// column never reads as a blanket "safe to delete".
func (r worktreeParentRel) Safe() bool {
	s := r.State()
	return s == "same" || s == "merged"
}

// worktreeParentLabel renders the VS PARENT cell:
//
//	"● same"     — branch tip and parent tip are the same commit
//	"● merged"   — parent has everything this branch has (and moved on)
//	"↑2"         — 2 commits live only here
//	"↑2 ↓66"     — diverged both ways
//	""           — parent unresolvable, nothing to say
func worktreeParentLabel(r worktreeParentRel) string {
	switch r.State() {
	case "same":
		return "● same"
	case "merged":
		return "● merged"
	case "ahead", "diverged":
		return formatSwitchDiff(r.Ahead, r.Behind)
	default:
		return ""
	}
}

// worktreeBranchNames collects the distinct branch names checked out across
// the given worktrees. Bare and detached entries contribute nothing — they
// have no branch whose parent could be measured.
func worktreeBranchNames(entries []WorktreeEntry) []string {
	seen := make(map[string]bool, len(entries))
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Bare || e.Detached || e.Branch == "" || seen[e.Branch] {
			continue
		}
		seen[e.Branch] = true
		names = append(names, e.Branch)
	}
	return names
}

// orDash renders an empty cell as "-". An absent parent and an unmeasurable
// distance are different from a zero distance, and a blank cell reads as the
// latter — the dash says "gk has no answer here", not "nothing to report".
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// worktreeBranchTips projects the branch listing down to name → tip sha, the
// form loadWorktreeParentRels needs to key its cache by content.
func worktreeBranchTips(meta map[string]worktreeBranchMeta) map[string]string {
	if len(meta) == 0 {
		return nil
	}
	tips := make(map[string]string, len(meta))
	for name, m := range meta {
		if m.Hash != "" {
			tips[name] = m.Hash
		}
	}
	return tips
}

// shortWorktreeHead trims a worktree's HEAD to the 7-char form the rest of
// gk prints (fork points, `gk log`, `gk context`), so the same commit reads
// identically wherever it appears.
func shortWorktreeHead(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// worktreeParentRelCache memoises the ahead/behind measurement, scoped to the
// branch and parent compared and fingerprinted by their tips. It exists for the
// worktree TUI, which rebuilds its rows on every loop iteration and every 'g'
// toggle and would otherwise re-fork one `rev-list` per worktree per rebuild.
// Explicit and inferred parents share an entry, so a hit carries the Source of
// whichever measured it first; callers overwrite it with the current one.
var worktreeParentRelCache scopedMemo[worktreeParentRel]

// worktreeParentResolution is one resolver answer, kept whether or not a
// parent was found: an ambiguous branch costs the same reflog walk as an
// inferable one.
type worktreeParentResolution struct {
	parent string
	source branchparent.Source
	ok     bool
}

// worktreeParentResolutionCache memoises resolver answers for branches with
// no gk-parent, scoped to the branch and fingerprinted by every local branch
// tip (worktreeAllTipsFingerprint), because inference reads which branches
// contain the branchpoint and any branch moving can change that answer.
var worktreeParentResolutionCache scopedMemo[worktreeParentResolution]

// resolveWorktreeParent runs the resolver under its own timeout. cacheable is
// false when that timeout or the caller's cancellation cut it short: the
// "no parent" it then reports says nothing about the branch.
func resolveWorktreeParent(ctx context.Context, runner git.Runner, branch string) (res worktreeParentResolution, cacheable bool) {
	resolveCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p, s, ok := branchparent.NewResolver(git.NewClient(runner)).ResolveParent(resolveCtx, branch)
	return worktreeParentResolution{parent: p, source: s, ok: ok}, resolveCtx.Err() == nil
}

// worktreeAllTipsFingerprint digests every name=tip pair. Empty tips yield
// "", which scopedMemo treats as not memoisable.
func worktreeAllTipsFingerprint(tips map[string]string) string {
	if len(tips) == 0 {
		return ""
	}
	names := make([]string, 0, len(tips))
	for name := range tips {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		fmt.Fprintf(h, "%s=%s\x00", name, tips[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// measureParentRel resolves one branch's parent and measures the divergence
// between the two tips. explicitParent short-circuits the resolver when the
// caller already batch-read the gk-parent config; pass "" to resolve from
// scratch (explicit config first, then history inference).
//
// Runner is interface-typed so single-branch callers outside the list — the
// TUI's remove confirmation, for one — can reuse it.
//
// Any failure returns the zero value, i.e. Resolved=false: a parent that
// resolves to nothing, a ref that no longer exists, a rev-list that times
// out. Callers must not read that as "no divergence".
func measureParentRel(ctx context.Context, runner git.Runner, branch, explicitParent string) worktreeParentRel {
	if branch == "" {
		return worktreeParentRel{}
	}
	parent, source := explicitParent, branchparent.SourceExplicit
	if parent == "" || parent == branch {
		res, _ := resolveWorktreeParent(ctx, runner, branch)
		if !res.ok {
			return worktreeParentRel{}
		}
		parent, source = res.parent, res.source
	}
	return measureParentDivergence(ctx, runner, branch, parent, source)
}

// measureParentDivergence counts the commits branch and parent each lack.
func measureParentDivergence(ctx context.Context, runner git.Runner, branch, parent string, source branchparent.Source) worktreeParentRel {
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// left...right: left-only commits are what the branch is behind by,
	// right-only what it is ahead by. An unknown ref (deleted parent) errors
	// here, which is exactly the unresolved case.
	stdout, _, err := runner.Run(callCtx, "rev-list", "--left-right", "--count", parent+"..."+branch)
	if err != nil {
		return worktreeParentRel{}
	}
	fields := strings.Fields(string(stdout))
	if len(fields) != 2 {
		return worktreeParentRel{}
	}
	behind, err1 := strconv.Atoi(fields[0])
	ahead, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil {
		return worktreeParentRel{}
	}
	return worktreeParentRel{
		Parent: parent, Source: source,
		Ahead: ahead, Behind: behind, Resolved: true,
	}
}

// loadWorktreeParentRels resolves each branch's parent and measures the
// divergence in one pass. Explicit gk-parent metadata is read as a single
// batch (AllParents) and only the branches it misses fall through to
// reflog inference, so the common case costs one config read plus one
// rev-list per worktree rather than a resolver walk per worktree. The trunk
// without a gk-parent is skipped: it has no parent, and inferring one would
// walk its reflog for nothing.
//
// tips maps branch name → tip sha (the branch listing already has them).
// Supplying it makes results cacheable; passing nil just means every call
// resolves and measures afresh.
//
// Every failure degrades to an unresolved relationship: a missing parent
// ref, a timed-out rev-list, or a detached worktree simply leaves the
// VS PARENT column blank instead of failing the listing.
func loadWorktreeParentRels(ctx context.Context, runner *git.ExecRunner, branches []string, tips map[string]string) map[string]worktreeParentRel {
	if len(branches) == 0 {
		return nil
	}
	explicit := cachedAllParents(ctx, runner)
	defaultBr := resolveDefaultBranchForWorktree(ctx, runner)
	allTips := worktreeAllTipsFingerprint(tips)

	type result struct {
		branch string
		rel    worktreeParentRel
	}
	out := make(chan result, len(branches))
	sem := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for _, name := range branches {
		if name == "" {
			continue
		}
		parent := explicit[name]
		if parent == name {
			parent = ""
		}
		if parent == "" && name == defaultBr {
			continue
		}
		wg.Add(1)
		go func(branch, parent string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			// Both paths are cacheable once the parent is known: an explicit
			// parent comes from the batched config read, an inferred one from
			// the resolution memo, which a later rebuild hits until a branch
			// tip moves.
			source := branchparent.SourceExplicit
			if parent == "" {
				res := worktreeParentResolutionCache.do(runner.Dir+"\x00"+branch, allTips, func() (worktreeParentResolution, bool) {
					return resolveWorktreeParent(ctx, runner, branch)
				})
				if !res.ok {
					return
				}
				parent, source = res.parent, res.source
			}
			scope := twoRefScope(runner.Dir, branch, parent)
			fingerprint := twoTipFingerprint(tips[branch], tips[parent])
			if rel, found := worktreeParentRelCache.load(scope, fingerprint); found {
				rel.Source = source
				out <- result{branch, rel}
				return
			}
			rel := measureParentDivergence(ctx, runner, branch, parent, source)
			if !rel.Resolved {
				return
			}
			worktreeParentRelCache.store(scope, fingerprint, rel)
			out <- result{branch, rel}
		}(name, parent)
	}
	wg.Wait()
	close(out)

	rels := make(map[string]worktreeParentRel, len(branches))
	for r := range out {
		rels[r.branch] = r.rel
	}
	return rels
}

// ifZeroTime renders LastCommit as a compact age, or "" when the
// branch lookup failed entirely. shortAge handles the sub-minute case
// itself ("now"); we drop that to "" so the AGE column stays quiet
// for rows we couldn't enrich.
func ifZeroTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return shortAge(t)
}

type worktreeRow struct {
	Current bool
	Branch  string
	Head    string
	Parent  string
	// ParentInferred marks a parent gk guessed from history rather than one
	// recorded by `gk wt add` / `gk branch --parent`. Rendered faint so a
	// guessed anchor never reads as authoritative when the row says "merged".
	ParentInferred bool
	Rel            string
	RelSafe        bool
	Age            string
	Path           string
	Flags          string
}

// renderWorktreeRows formats rows as fixed-width columns. Widths are
// computed from the actual content so columns hug their data; long
// paths are middle-ellipsised once we exceed a generous cap so the
// table doesn't blow out narrow terminals. ANSI codes are applied
// after width computation to keep alignment intact.
//
// The column set is chosen for one question — "is this worktree still
// holding work?" — so it pairs each branch's tip with its parent and the
// distance between them, rather than the upstream/push view `gk sw` gives.
func renderWorktreeRows(rows []worktreeRow) []string {
	const pathCap = 60
	wBranch, wHead, wParent := len("BRANCH"), len("HEAD"), len("PARENT")
	wRel, wAge := len("VS PARENT"), len("AGE")
	for _, r := range rows {
		if w := runeLen(r.Branch); w > wBranch {
			wBranch = w
		}
		if w := runeLen(r.Head); w > wHead {
			wHead = w
		}
		if w := runeLen(r.Parent); w > wParent {
			wParent = w
		}
		if w := runeLen(r.Rel); w > wRel {
			wRel = w
		}
		if w := runeLen(r.Age); w > wAge {
			wAge = w
		}
	}
	faint := color.New(color.Faint).SprintFunc()
	green := color.GreenString
	yellow := color.YellowString
	header := fmt.Sprintf("  %s  %s  %s  %s  %s  %s",
		padRight("BRANCH", wBranch),
		padRight("HEAD", wHead),
		padRight("PARENT", wParent),
		padRight("VS PARENT", wRel),
		padRight("AGE", wAge),
		"PATH",
	)
	out := make([]string, 0, len(rows)+1)
	out = append(out, faint(header))
	for _, r := range rows {
		marker := "  "
		branchCell := r.Branch
		if r.Current {
			marker = yellow("★") + " "
			branchCell = yellow(r.Branch)
		}
		parentCell := r.Parent
		if r.ParentInferred || parentCell == "-" {
			parentCell = faint(parentCell)
		}
		relCell := r.Rel
		switch {
		case relCell == "" || relCell == "-":
			relCell = faint(relCell)
		case r.RelSafe:
			relCell = green(relCell)
		default:
			relCell = yellow(relCell)
		}
		pathDisplay := compactPath(r.Path, pathCap)
		flags := r.Flags
		if flags != "" {
			flags = faint(flags)
		}
		line := fmt.Sprintf("%s%s  %s  %s  %s  %s  %s%s",
			marker,
			padRightVisible(branchCell, wBranch),
			padRightVisible(faint(r.Head), wHead),
			padRightVisible(parentCell, wParent),
			padRightVisible(relCell, wRel),
			padRightVisible(r.Age, wAge),
			pathDisplay,
			flags,
		)
		out = append(out, line)
	}
	return out
}

// padRight pads s with trailing spaces to reach `width` runes. Counts
// runes, not bytes, so Unicode characters don't break alignment.
func padRight(s string, width int) string {
	pad := width - runeLen(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

// padRightVisible is padRight that ignores ANSI escape sequences when
// measuring width — so coloured cells don't shrink the visual column.
func padRightVisible(s string, width int) string {
	visible := runeLen(stripANSIForWidth(s))
	pad := width - visible
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

func runeLen(s string) int { return len([]rune(s)) }

// compactPath ellipsises a path's *middle* segments when it overflows
// max. The leading "/" and trailing basename are always kept so the
// reader can still tell the repo + worktree name at a glance.
func compactPath(p string, max int) string {
	if runeLen(p) <= max {
		return p
	}
	base := filepath.Base(p)
	dir := filepath.Dir(p)
	// Keep ~30 chars of dir prefix, ellipsis, full basename.
	keepDir := max - runeLen(base) - 4 // 4 = "/…/" + 1 safety
	if keepDir < 8 {
		// Too narrow to be worth compacting; truncate basename instead.
		return "…" + string([]rune(p)[runeLen(p)-max+1:])
	}
	r := []rune(dir)
	return string(r[:keepDir]) + "/…/" + base
}

// parseWorktreePorcelain parses the output of `git worktree list --porcelain`.
// Records are separated by blank lines. Each record contains key/value lines:
//
//	worktree <path>
//	HEAD <sha>
//	branch refs/heads/<name>   (or: "detached" / "bare")
//	locked [reason...]
//	prunable [reason...]
//
// worktreeDiffsFromBranches projects per-branch upstream divergence
// (Ahead/Behind already populated by listLocalBranches) onto a
// worktree-entry list, keyed by branch name. Bare/detached worktrees,
// branches not in the list, and zero-diff branches are excluded so
// the caller can quickly check `_, ok := diffs[branch]`.
func worktreeDiffsFromBranches(entries []WorktreeEntry, branches []branchInfo) map[string][2]int {
	byName := make(map[string]branchInfo, len(branches))
	for _, b := range branches {
		byName[b.Name] = b
	}
	out := map[string][2]int{}
	for _, e := range entries {
		if e.Bare || e.Detached || e.Branch == "" {
			continue
		}
		b, ok := byName[e.Branch]
		if !ok {
			continue
		}
		if b.Ahead == 0 && b.Behind == 0 {
			continue
		}
		out[e.Branch] = [2]int{b.Ahead, b.Behind}
	}
	return out
}

func parseWorktreePorcelain(raw string) []WorktreeEntry {
	var out []WorktreeEntry
	var cur *WorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			flush()
			continue
		}
		if cur == nil {
			cur = &WorktreeEntry{}
		}
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			cur.Path = val
		case "HEAD":
			cur.Head = val
		case "branch":
			cur.Branch = strings.TrimPrefix(val, "refs/heads/")
		case "detached":
			cur.Detached = true
		case "bare":
			cur.Bare = true
		case "locked":
			cur.Locked = true
		case "prunable":
			cur.Prunable = true
		}
	}
	flush()
	return out
}

func runWorktreeAdd(cmd *cobra.Command, args []string) error {
	runner := &git.ExecRunner{Dir: RepoFlag()}
	ctx := cmd.Context()
	w := cmd.OutOrStdout()
	cfg, _ := config.Load(cmd.Flags())

	rawPath := args[0]
	branch := ""
	if len(args) == 2 {
		branch = args[1]
	}
	newBranch, _ := cmd.Flags().GetBool("new")
	from, _ := cmd.Flags().GetString("from")
	detach, _ := cmd.Flags().GetBool("detach")

	if newBranch && detach {
		return fmt.Errorf("--new and --detach are mutually exclusive")
	}
	if from != "" && !newBranch {
		return fmt.Errorf("--from requires --new")
	}

	resolvedPath, err := resolveWorktreePath(ctx, runner, cfg, rawPath)
	if err != nil {
		return err
	}
	managed := resolvedPath != rawPath
	Dbg("worktree add: raw=%q resolved=%q managed=%v", rawPath, resolvedPath, managed)

	gitArgs := []string{"worktree", "add"}
	if detach {
		gitArgs = append(gitArgs, "--detach")
	}
	if newBranch {
		if branch == "" {
			return fmt.Errorf("--new requires a branch name (e.g. gk worktree add <path> <branch> -b)")
		}
		gitArgs = append(gitArgs, newBranchTrackArgs(ctx, runner, branch, from)...)
		gitArgs = append(gitArgs, "-b", branch)
	}
	gitArgs = append(gitArgs, resolvedPath)

	if newBranch {
		if from != "" {
			gitArgs = append(gitArgs, from)
		}
	} else if branch != "" {
		gitArgs = append(gitArgs, branch)
	}

	requestedRef := ""
	requestedHead := ""
	trackRef := ""
	if branch != "" && !newBranch {
		requestedRef = branch
		out, stderr, rerr := runner.Run(ctx, "rev-parse", "--verify", branch+"^{commit}")
		if rerr != nil && !detach {
			var cands []string
			trackRef, cands = remoteTrackingBranch(ctx, runner, branch)
			if trackRef == "" && len(cands) > 1 {
				return WithBlocked(
					fmt.Errorf("worktree add: branch %q is on several remotes (%s) and checkout.defaultRemote picks none", branch, strings.Join(cands, ", ")),
					"worktree-ref-not-found",
					"name the remote with --new --from <remote>/"+branch+", or set checkout.defaultRemote",
					errRemedy{Command: selfCmd("context --include=remotes"), Safety: "safe"},
				)
			}
			if trackRef != "" {
				out, stderr, rerr = runner.Run(ctx, "rev-parse", "--verify", "refs/remotes/"+trackRef+"^{commit}")
			}
		}
		if rerr != nil {
			return WithBlocked(
				fmt.Errorf("worktree add: resolve requested ref %q: %s: %w", branch, strings.TrimSpace(string(stderr)), rerr),
				"worktree-ref-not-found",
				"fetch or correct the requested ref before creating the worktree",
				errRemedy{Command: selfCmd("context --include=remotes"), Safety: "safe"},
			)
		}
		requestedHead = strings.TrimSpace(string(out))
	}
	if trackRef != "" {
		gitArgs = []string{"worktree", "add", "--track", "-b", branch, resolvedPath, "refs/remotes/" + trackRef}
		from = trackRef
	}

	// Decide the summary shape before git runs: once `worktree add`
	// creates the auto-named branch, existence no longer distinguishes
	// "created new" from "checked out existing".
	sumBranch := branch
	sumNew := newBranch || trackRef != ""
	if !detach && branch == "" {
		sumBranch = filepath.Base(resolvedPath)
		sumNew = !branchExists(ctx, runner, sumBranch)
	}

	doInit, _ := cmd.Flags().GetBool("init")
	noInit, _ := cmd.Flags().GetBool("no-init")

	// Build the machine-readable plan up front: --dry-run, --json, and the
	// human success line all describe the same intent, so compute it once.
	res := worktreeAddJSON{
		Path:         resolvedPath,
		Branch:       sumBranch,
		Created:      sumNew,
		From:         from,
		RequestedRef: requestedRef,
		ResolvedHead: requestedHead,
		Detached:     detach,
		Managed:      managed,
	}
	if sumNew && !detach {
		res.Parent = predictWorktreeParent(ctx, runner, from)
	}

	// --dry-run must not touch anything: no mkdir, no git, no init. Report
	// the plan and stop. (Pre-fix bug: add ran git regardless of --dry-run.)
	if DryRun() {
		res.DryRun = true
		if JSONOut() {
			return emitAgentResult(w, res)
		}
		fmt.Fprintf(w, "would add worktree at %s%s\n", resolvedPath,
			worktreeAddDetail(ctx, runner, sumNew, sumBranch, from, detach))
		return nil
	}

	// Only create intermediate dirs when the path was rewritten through
	// the managed layout. An absolute path is the user's responsibility.
	if managed {
		if err := os.MkdirAll(filepath.Dir(resolvedPath), 0o755); err != nil {
			return fmt.Errorf("ensure worktree base: %w", err)
		}
	}

	stdout, stderr, err := runner.Run(ctx, gitArgs...)
	if err != nil {
		return fmt.Errorf("worktree add: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	actualOut, actualErrOut, actualErr := runner.Run(ctx, "-C", resolvedPath, "rev-parse", "--verify", "HEAD^{commit}")
	if actualErr != nil {
		return fmt.Errorf("worktree add: verify created HEAD: %s: %w", strings.TrimSpace(string(actualErrOut)), actualErr)
	}
	res.ResolvedHead = strings.TrimSpace(string(actualOut))
	if requestedHead != "" && res.ResolvedHead != requestedHead {
		return WithBlocked(
			fmt.Errorf("worktree add: requested ref %q resolved to %s but created worktree HEAD is %s", requestedRef, shortSHA(requestedHead), shortSHA(res.ResolvedHead)),
			"worktree-ref-mismatch",
			"the created worktree does not match the requested ref; inspect it before use",
			errRemedy{Command: selfCmd("worktree list --json"), Safety: "safe"},
		)
	}
	if sumNew {
		recordWorktreeParent(ctx, runner, sumBranch, from)
	}

	// JSON mode: bootstrap emits human prose (link/copy/run logs) that would
	// corrupt the envelope, so run it silently and report only the outcome.
	if JSONOut() {
		if noInit {
			res.Init = "skipped"
		} else {
			if ierr := bootstrapWorktree(ctx, io.Discard, runner, cfg, resolvedPath, worktreeInitOpts{
				explicitInit: doInit,
				prompt:       false,
				fromAdd:      true,
			}); ierr != nil {
				return ierr
			}
			if doInit {
				res.Init = "done"
			} else {
				res.Init = "skipped"
			}
		}
		return emitAgentResult(w, res)
	}

	if len(stdout) > 0 {
		_, _ = w.Write(stdout)
	}
	fmt.Fprintf(w, "added worktree at %s%s\n", resolvedPath,
		worktreeAddDetail(ctx, runner, sumNew, sumBranch, from, detach))

	if noInit {
		return nil
	}
	return bootstrapWorktree(ctx, w, runner, cfg, resolvedPath, worktreeInitOpts{
		explicitInit: doInit,
		prompt:       !doInit,
		fromAdd:      true,
	})
}

// remoteTrackingBranch finds <remote>/<branch> for a branch with no local
// ref, the way `git worktree add <path> <branch>` guesses one: the only
// remote that has it, or checkout.defaultRemote among several. It returns
// "" and every candidate when no single remote is chosen.
func remoteTrackingBranch(ctx context.Context, runner git.Runner, branch string) (string, []string) {
	out, _, err := runner.Run(ctx, "remote")
	if err != nil {
		return "", nil
	}
	var cands []string
	for _, remote := range strings.Fields(string(out)) {
		ref := remote + "/" + branch
		if _, _, err := runner.Run(ctx, "show-ref", "--verify", "--quiet", "refs/remotes/"+ref); err == nil {
			cands = append(cands, ref)
		}
	}
	if len(cands) == 1 {
		return cands[0], cands
	}
	def, _, _ := runner.Run(ctx, "config", "--get", "checkout.defaultRemote")
	for _, ref := range cands {
		if d := strings.TrimSpace(string(def)); d != "" && ref == d+"/"+branch {
			return ref, cands
		}
	}
	return "", cands
}

// newBranchTrackArgs returns the tracking flag for a branch that
// `git worktree add -b <branch>` cuts from <from>. With git's default
// branch.autoSetupMerge, a branch cut from a remote-tracking ref tracks
// that ref, so a feature branch cut from origin/develop pulls from and
// pushes to develop. Only <remote>/<branch>, the same branch on a remote,
// keeps the default; the first push sets the upstream of every other new
// branch.
func newBranchTrackArgs(ctx context.Context, runner git.Runner, branch, from string) []string {
	if from == "" {
		return nil
	}
	name := strings.TrimPrefix(strings.TrimPrefix(from, "refs/"), "remotes/")
	if out, _, err := runner.Run(ctx, "remote"); err == nil {
		for _, remote := range strings.Fields(string(out)) {
			if name == remote+"/"+branch {
				return nil
			}
		}
	}
	return []string{"--no-track"}
}

// recordWorktreeParent best-effort writes `branch.<branch>.gk-parent`
// after `worktree add` created <branch> — creation is the only moment
// the fork parent is known for certain (git itself records only
// "Created from HEAD" in the reflog), so this is where parent-aware
// surfaces (SOURCE column, gk status, gk land --promote) get their
// anchor without a manual `gk branch set-parent`.
//
// The parent is the explicit --from when it names a local branch,
// otherwise the invoking worktree's current branch. A remote-tracking
// --from (origin/develop) records the local branch of the same name when
// one exists, because that is the branch the work merges back into.
// Detached HEAD, raw SHAs, remote refs without a local counterpart, and
// anything else ValidateSet rejects record nothing. Failures are silent: metadata is decoration, never a
// reason to fail the add. Undo with `gk branch unset-parent`.
func recordWorktreeParent(ctx context.Context, runner git.Runner, branch, from string) {
	parent := predictWorktreeParent(ctx, runner, from)
	if parent == "" {
		return
	}
	client := git.NewClient(runner)
	if branchparent.ValidateSet(ctx, client, branch, parent) != nil {
		return
	}
	_ = branchparent.NewConfig(client).SetParent(ctx, branch, parent)
}

// predictWorktreeParent computes the gk-parent recordWorktreeParent would
// write — the explicit --from (minus refs/heads/, or mapped from a
// remote-tracking ref to its local branch) or, absent that, the invoking
// worktree's current branch — without persisting it. It feeds the
// --dry-run / --json preview before git runs. Best-effort: returns "" when
// no parent can be determined, and skips the ValidateSet check the real
// write applies, so a previewed parent may still be dropped at write time.
func predictWorktreeParent(ctx context.Context, runner git.Runner, from string) string {
	if local := localBranchForRemoteRef(ctx, runner, from); local != "" {
		return local
	}
	parent := strings.TrimPrefix(from, "refs/heads/")
	if parent != "" {
		return parent
	}
	cur, err := git.NewClient(runner).CurrentBranch(ctx)
	if err != nil {
		return ""
	}
	return cur
}

// localBranchForRemoteRef maps a remote-tracking ref (origin/develop or
// refs/remotes/origin/develop) to the local branch of the same name. It
// returns "" when ref is not a remote-tracking ref of a configured remote
// or when no such local branch exists.
func localBranchForRemoteRef(ctx context.Context, runner git.Runner, ref string) string {
	name := strings.TrimPrefix(ref, "refs/remotes/")
	if name == "" || strings.HasPrefix(name, "refs/") {
		return ""
	}
	out, _, err := runner.Run(ctx, "remote")
	if err != nil {
		return ""
	}
	for _, remote := range strings.Fields(string(out)) {
		local, ok := strings.CutPrefix(name, remote+"/")
		if !ok || local == "" {
			continue
		}
		if !git.RefExists(ctx, runner, "refs/remotes/"+name) {
			continue
		}
		if git.RefExists(ctx, runner, "refs/heads/"+local) {
			return local
		}
	}
	return ""
}

// worktreeAddDetail names the branch that landed in the new worktree
// and, for a newly created branch, the ref it was cut from — `git
// worktree add` bases new branches on HEAD, which is invisible in the
// bare success line and routinely misread as "from main". Best-effort:
// any rev-parse failure returns "" so the success message never blocks
// on decoration.
func worktreeAddDetail(ctx context.Context, runner git.Runner, newBranch bool, branch, from string, detach bool) string {
	short := func(ref string) string {
		out, _, err := runner.Run(ctx, "rev-parse", "--short", ref)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	switch {
	case detach:
		if sha := short("HEAD"); sha != "" {
			return fmt.Sprintf(" (detached @%s)", sha)
		}
	case newBranch:
		base := from
		if base == "" {
			out, _, err := runner.Run(ctx, "rev-parse", "--abbrev-ref", "HEAD")
			if err != nil {
				return ""
			}
			base = strings.TrimSpace(string(out))
		}
		if sha := short(base); sha != "" {
			return fmt.Sprintf(" (new branch %s from %s@%s)", branch, base, sha)
		}
	default:
		if sha := short(branch); sha != "" {
			return fmt.Sprintf(" (%s@%s)", branch, sha)
		}
	}
	return ""
}

// resolveWorktreePath expands a worktree path argument into a concrete
// filesystem path using gk's managed layout:
//
//  1. absolute path → use as-is (user intent is explicit)
//  2. relative path → <base>/<project>/<input>, where:
//     base    = cfg.Worktree.Base (default "~/.gk/worktree"), ~ expanded
//     project = cfg.Worktree.Project (explicit), else basename of the
//     git toplevel directory for the current repo
//
// When the managed base cannot be resolved (empty config, no home dir,
// no git toplevel) the raw input is returned so git falls back to
// placing the worktree relative to the caller's cwd — matching the
// pre-v0.9 behaviour of `gk worktree add`.
func resolveWorktreePath(ctx context.Context, runner git.Runner, cfg *config.Config, input string) (string, error) {
	if filepath.IsAbs(input) {
		return input, nil
	}
	if cfg == nil || cfg.Worktree.Base == "" {
		return input, nil
	}
	base := expandHome(cfg.Worktree.Base)
	if base == "" {
		return input, nil
	}

	project := cfg.Worktree.Project
	if project == "" {
		slug, derr := deriveWorktreeProjectSlug(ctx, runner)
		if derr != nil || slug == "" {
			// No toplevel? Fall back to cwd behavior rather than
			// surprising the user with a failed mkdir.
			return input, nil
		}
		project = slug
	}
	if strings.ContainsAny(project, "/\\") || strings.Contains(project, "..") {
		return "", fmt.Errorf("invalid worktree.project %q: must not contain path separators or '..'", project)
	}
	return filepath.Join(base, project, input), nil
}

// deriveWorktreeProjectSlug returns basename(toplevel) so two clones at
// /Users/me/work/gk and /Users/me/personal/gk still share the layout
// unless `worktree.project` is set explicitly.
func deriveWorktreeProjectSlug(ctx context.Context, runner git.Runner) (string, error) {
	out, _, err := runner.Run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return "", fmt.Errorf("empty toplevel")
	}
	return filepath.Base(top), nil
}

// uniqueWorktreeBySuffix mirrors git's worktree lookup by trailing path
// components ("agent-x", "worktrees/agent-x"): it returns the one entry
// whose path ends with target on a component boundary, and false when none
// or several match so git reports the ambiguity itself.
func uniqueWorktreeBySuffix(entries []WorktreeEntry, target string) (string, bool) {
	suffix := string(filepath.Separator) + filepath.Clean(target)
	match := ""
	for _, e := range entries {
		if strings.HasSuffix(filepath.Clean(e.Path), suffix) {
			if match != "" {
				return "", false
			}
			match = e.Path
		}
	}
	return match, match != ""
}

func runWorktreeRemove(cmd *cobra.Command, args []string) error {
	runner := &git.ExecRunner{Dir: RepoFlag()}
	ctx := cmd.Context()
	w := cmd.OutOrStdout()
	force, _ := cmd.Flags().GetBool("force")
	forceLocked, _ := cmd.Flags().GetBool("force-locked")
	deinitSubmodules, _ := cmd.Flags().GetBool("deinit-submodules")
	path := args[0]
	// `worktree list` reports absolute paths, so a relative argument would
	// never match its lock entry and skip the lock gate. Resolve it against
	// the directory git runs in, as git itself does. A target that is not a
	// path on disk stays as typed: git also accepts a unique trailing path
	// component (e.g. "agent-x") and resolves that itself.
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(filepath.Join(RepoFlag(), path)); err == nil {
			if _, statErr := os.Stat(abs); statErr == nil {
				path = abs
			} else if entries, lerr := listWorktreeEntries(ctx, runner); lerr == nil {
				if p, ok := uniqueWorktreeBySuffix(entries, path); ok {
					path = p
				}
			}
		}
	}

	// --dry-run: report and stop BEFORE the lock gate — clearing a stale
	// lock under --force is itself a mutation a preview must not perform.
	// This branch is what admits "worktree remove" to dryRunAware.
	if DryRun() {
		fmt.Fprintf(w, "[dry-run] would remove worktree %s", path)
		if force {
			fmt.Fprint(w, " (--force: uncommitted changes in it would be discarded)")
		}
		if deinitSubmodules {
			fmt.Fprint(w, " (submodules would be deinitialized first)")
		}
		fmt.Fprintln(w)
		return nil
	}

	if deinitSubmodules {
		if force || forceLocked {
			return WithBlocked(
				fmt.Errorf("worktree remove: --deinit-submodules requires a clean, unlocked worktree"),
				"worktree-submodule-clean-required",
				"inspect and clean the worktree before deinitializing its submodules",
				errRemedy{Command: selfCmd("worktree list --json"), Safety: "safe"},
			)
		}
		// deinit --force and the doubled --force below discard changes, so
		// the clean check must also see what submodule.<name>.ignore and
		// status.showUntrackedFiles hide from a plain git status.
		if err := checkNoHiddenChanges(ctx, runner, path); err != nil {
			if !errors.Is(err, errHiddenChanges) {
				// Commit or stash cannot clear a git status that fails, for
				// example on a submodule whose git directory is missing.
				return WithBlocked(
					fmt.Errorf("worktree remove: refusing to deinitialize submodules: %w", err),
					"worktree-status-failed",
					"git status failed in the worktree; check that the worktree and its submodules are intact",
					errRemedy{Command: selfCmd("worktree list --json"), Safety: "safe"},
				)
			}
			return WithBlocked(
				fmt.Errorf("worktree remove: refusing to deinitialize submodules: %w", err),
				"worktree-submodule-clean-required",
				"commit or stash changes, including inside submodules, before deinitializing submodules",
				errRemedy{Command: selfCmd("context --include=diff"), Safety: "safe"},
			)
		}
		if lock := worktreeLockInfo(ctx, runner, path); lock.Locked {
			return WithBlocked(
				fmt.Errorf("worktree remove: refusing to deinitialize submodules in locked worktree %s: %s", path, lock.Reason),
				"worktree-locked",
				"stop the lock holder and unlock the worktree first",
				errRemedy{Command: selfCmd("worktree list --json"), Safety: "safe"},
			)
		}
		if _, stderr, err := runner.Run(ctx, "-C", path, "submodule", "deinit", "--all", "--force"); err != nil {
			return WithBlocked(
				fmt.Errorf("worktree remove: deinitialize submodules: %s: %w", strings.TrimSpace(string(stderr)), err),
				"worktree-submodule-deinit-failed",
				"repair the submodule registration, then retry the same command",
				errRemedy{Command: selfCmd("worktree list --json"), Safety: "safe"},
			)
		}
	}

	// A locked worktree needs special handling: a single `--force` does
	// NOT clear a lock (git wants `-f -f`). Decide by whether the lock
	// holder is still running — stale locks unlock under --force, live
	// ones require the explicit --force-locked to avoid yanking a worktree
	// out from under an active process (e.g. a running claude agent).
	if lock := worktreeLockInfo(ctx, runner, path); lock.Locked {
		if err := checkWorktreeLockGate(lock, force, forceLocked); err != nil {
			return err
		}
		return forceRemoveWorktree(ctx, runner, w, path)
	}

	gitArgs := []string{"worktree", "remove"}
	if deinitSubmodules {
		// Git refuses worktrees that have ever registered submodules unless
		// remove is forced twice, even after a successful deinit. The gates
		// above prove this worktree is clean and unlocked before using that
		// escape hatch.
		gitArgs = append(gitArgs, "--force", "--force")
	} else if force {
		gitArgs = append(gitArgs, "--force")
	}
	gitArgs = append(gitArgs, path)
	if _, stderr, err := runner.Run(ctx, gitArgs...); err != nil {
		msg := strings.TrimSpace(string(stderr))
		if isSubmoduleRemoveRefusal(msg) {
			return WithBlocked(
				fmt.Errorf("worktree remove: %s: %w", msg, err),
				"worktree-contains-submodules",
				"deinitialize submodules before removing this clean worktree",
				errRemedy{Command: selfCmd("worktree remove --deinit-submodules " + statusShellQuote(path)), Safety: "safe"},
			)
		}
		if strings.Contains(msg, "cannot remove a locked working tree") {
			return WithBlocked(
				fmt.Errorf("worktree remove: %s: %w", msg, err),
				"worktree-locked",
				"the worktree is locked; rerun with --force for a stale lock or --force-locked for a running holder",
				errRemedy{Command: selfCmd("worktree list --json"), Safety: "safe"},
			)
		}
		return fmt.Errorf("worktree remove: %s: %w", msg, err)
	}
	fmt.Fprintf(w, "removed worktree %s\n", path)
	return nil
}

func runWorktreePrune(cmd *cobra.Command, args []string) error {
	runner := &git.ExecRunner{Dir: RepoFlag()}
	stdout, stderr, err := runner.Run(cmd.Context(), "worktree", "prune", "-v")
	if err != nil {
		return fmt.Errorf("worktree prune: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	if len(stdout) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "nothing to prune")
		return nil
	}
	_, _ = cmd.OutOrStdout().Write(stdout)
	return nil
}

// runWorktreeTUI is the handler for bare `gk wt` / `gk worktree`. It
// drives a REPL-style loop over the worktree list and dispatches to
// add/remove/cd actions. All interactive rendering is kept on stderr so
// a caller can safely wrap the command in `$(gk wt)` and capture the
// chosen path for a cd alias.
func runWorktreeTUI(cmd *cobra.Command, args []string) error {
	if !promptAllowed() {
		return cmd.Help()
	}

	runner := &git.ExecRunner{Dir: RepoFlag()}
	ctx := cmd.Context()
	cfg, _ := config.Load(cmd.Flags())
	stderr := cmd.ErrOrStderr()

	startGlobal, _ := cmd.Flags().GetBool("global")
	printPath, _ := cmd.Flags().GetBool("print-path")
	herePath := currentWorktreePath(ctx, runner)

	// Menu action sentinels. Using clearly reserved keys avoids any
	// collision with a real worktree path a user might pick.
	const (
		keyAddNew = "__gk_add_new__"
		keyQuit   = "__gk_quit__"
	)

	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()

	// The loaders take the mode as an argument instead of reading the loop's
	// state: the 'g' toggle runs them off the UI goroutine.
	loadRows := func(global bool) (worktreeRowSource, error) {
		if global {
			gws, gErr := listGlobalWorktrees(ctx, cfg)
			if gErr != nil {
				return worktreeRowSource{}, gErr
			}
			return globalWorktreeRowSource(gws), nil
		}
		ents, lErr := listWorktreesForTUI(ctx, runner)
		if lErr != nil {
			return worktreeRowSource{}, lErr
		}
		return worktreeRowSource{entries: ents}, nil
	}

	// loadBranchMeta reads upstream / ahead-behind / fork-parent for the
	// current repo's branches in one shot. Skipped in global mode
	// (cross-repo iteration is out of scope) — global rows still show
	// the branch but lose the SOURCE/DIFF columns. nil on failure.
	loadBranchMeta := func(global bool, rs worktreeRowSource) map[string]worktreeBranchMeta {
		if global {
			return nil
		}
		return loadWorktreeBranchMeta(ctx, runner, worktreeBranchNames(rs.entries))
	}

	// loadParentRels measures each listed branch against its parent — the
	// signal that answers "is this worktree still holding work?" at the exact
	// moment the user is about to press [d]. Skipped in global mode, where
	// another project's parents aren't resolvable from this repo. Results are
	// memoised by commit pair, so the rebuild this runs on every loop
	// iteration and every 'g' toggle costs no subprocess until a tip
	// actually moves.
	loadParentRels := func(global bool, rs worktreeRowSource, meta map[string]worktreeBranchMeta) map[string]worktreeParentRel {
		if global {
			return nil
		}
		return loadWorktreeParentRels(ctx, runner,
			worktreeBranchNames(rs.entries), worktreeBranchTips(meta))
	}

	buildItems := func(global bool, rs worktreeRowSource) (items []ui.PickerItem, headers []string) {
		meta := loadBranchMeta(global, rs)
		parentRels := loadParentRels(global, rs, meta)
		appendDiff := func(branch string) string {
			m, ok := meta[branch]
			if !ok {
				return branch
			}
			suffix := colorSwitchDiff(m.Ahead, m.Behind)
			if suffix == "" {
				return branch
			}
			return branch + "  " + suffix
		}
		// parentCellsFor renders the PARENT / VS PARENT pair for one branch.
		// Inside picker cells we must use cell* helpers, not fatih color
		// helpers, because fatih emits `\x1b[0m` (full reset) which clobbers
		// bubbles/table's cursor-row background mid-cell — leaving a torn
		// highlight bar plus poor contrast on the active row. The cell*
		// helpers reset only the foreground / bold bit they set.
		parentCellsFor := func(branch string) (parentCell, relCell string) {
			rel, ok := parentRels[branch]
			if !ok || !rel.Resolved {
				return cellFaint("-"), cellFaint("-")
			}
			parentCell = rel.Parent
			if rel.Source == branchparent.SourceInferred {
				parentCell = cellFaint(parentCell)
			}
			label := worktreeParentLabel(rel)
			if rel.Safe() {
				return parentCell, cellGreen(label)
			}
			return parentCell, cellYellow(label)
		}
		// ageFor reads the branch tip's commit age from the bulk-loaded meta
		// (empty for detached worktrees and in global mode, where cross-project
		// commit times aren't resolvable from this repo). hashFor takes the
		// worktree's actual HEAD sha straight off the porcelain entry, so it
		// works for detached and bare worktrees too.
		ageFor := func(branch string) string {
			return ifZeroTime(meta[branch].LastCommit)
		}
		hashFor := func(e WorktreeEntry) string {
			return shortWorktreeHead(e.Head)
		}
		if global {
			// No AGE column here: across projects the branch meta isn't loaded
			// (commit times aren't resolvable from this repo), so the column
			// would be uniformly empty — worse than absent. HASH still shows,
			// straight off each entry's HEAD.
			headers = []string{"PROJECT", "BRANCH", "HASH", "PATH", "FLAGS"}
			items = make([]ui.PickerItem, 0, len(rs.entries)+1)
			for _, e := range rs.entries {
				branch, flagsPlain := worktreeRowPartsPlain(e)
				items = append(items, ui.PickerItem{
					Display: worktreeTUILabel(e, bold, faint),
					Cells:   []string{rs.projectByPath[e.Path], appendDiff(branch), hashFor(e), e.Path, flagsPlain},
					Key:     e.Path,
				})
			}
			// global mode hides [+] add — adds belong to the current
			// repo and would surprise the user when scrolling other
			// projects' worktrees.
			if back, ok := worktreeBackRow(faint); ok {
				back.Cells = []string{"", back.Cells[0], "", ""}
				items = append(items, back)
			}
			items = append(items, ui.PickerItem{
				Display: faint("[q] quit"),
				Cells:   []string{"", "[q] quit", "", ""},
				Key:     keyQuit,
			})
			return items, headers
		}
		headers = []string{"BRANCH", "PARENT", "VS PARENT", "HASH", "AGE", "PATH", "FLAGS"}
		items = make([]ui.PickerItem, 0, len(rs.entries)+2)
		for _, e := range rs.entries {
			branch, flagsPlain := worktreeRowPartsPlain(e)
			parentCell, relCell := parentCellsFor(e.Branch)
			items = append(items, ui.PickerItem{
				Display: worktreeTUILabel(e, bold, faint),
				Cells: []string{
					appendDiff(branch), parentCell, relCell,
					hashFor(e), ageFor(e.Branch), e.Path, flagsPlain,
				},
				Key: e.Path,
			})
		}
		items = append(items, ui.PickerItem{
			Display: faint("[+] add new worktree"),
			Cells:   []string{"[+] add new worktree", "", "", ""},
			Key:     keyAddNew,
		})
		if back, ok := worktreeBackRow(faint); ok {
			items = append(items, back)
		}
		items = append(items, ui.PickerItem{
			Display: faint("[q] quit"),
			Cells:   []string{"[q] quit", "", "", ""},
			Key:     keyQuit,
		})
		return items, headers
	}

	// global is the mode the next iteration opens in. Only a 'g' toggle whose
	// rows reached the screen changes it, so a failed load leaves the screen
	// and the next iteration in the same mode.
	global := startGlobal
	for {
		// shown is this iteration's own copy of the mode, the one its OnPress
		// reads. A load still running after Pick returned reads this copy,
		// never the next iteration's.
		shown := global
		rs, err := loadRows(shown)
		if err != nil {
			return err
		}

		items, headers := buildItems(shown, rs)
		// commit runs from the picker's Apply, on this goroutine, before Pick
		// returns, so the loop below sees the rows the user picked from.
		commit := func(mode bool, rs2 worktreeRowSource) {
			shown, global, rs = mode, mode, rs2
		}
		picker := &ui.TablePicker{
			Headers:        headers,
			ColumnPriority: worktreeColumnPriority(),
			Extras: []ui.TablePickerExtraKey{
				{
					Key:       "g",
					FilterKey: "ctrl+g",
					Help:      "g toggle global",
					OnPress: func() (ui.TablePickerReload, error) {
						return worktreeTUIToggle(shown, loadRows, buildItems, commit)
					},
				},
				{Key: "d", FilterKey: "ctrl+d", Help: "d remove", Exit: true},
				{Key: "x", FilterKey: "ctrl+x", Help: "x clean up several", Exit: true},
			},
		}
		picked, err := picker.Pick(ctx, "worktree", items)
		if err != nil {
			if errors.Is(err, ui.ErrPickerAborted) {
				return nil
			}
			return err
		}

		// Look up the full entry so remove (and its branch drop) sees
		// branch/locked/prunable state, not just the path. The [+] and [q]
		// rows have no entry, so d on them does nothing.
		entry := findWorktreeEntry(rs.entries, picked.Key)
		if picked.ExtraAction == "d" {
			if entry != nil {
				actRunner, actProtected := worktreeTUIActionTarget(rs, *entry, runner, cfgProtected(cfg))
				if err := worktreeTUIRemove(ctx, actRunner, stderr, *entry, actProtected); err != nil {
					fmt.Fprintf(stderr, "%s %v\n", color.RedString("error:"), err)
				}
			}
			continue
		}
		if picked.ExtraAction == "x" {
			if shown {
				fmt.Fprintln(stderr, color.YellowString("x cleans up the repository you are in; press g to leave the global view first"))
				continue
			}
			fmt.Fprintln(stderr, "opening the cleanup list (gk worktree cleanup -i)...")
			if err := runWorktreeCleanupSelect(ctx, stderr, runner, cfg, worktreeCleanupOpts{merged: true}, herePath); err != nil {
				fmt.Fprintf(stderr, "%s %v\n", color.RedString("error:"), err)
			}
			continue
		}

		switch picked.Key {
		case keyQuit:
			return nil
		case worktreeKeyBack:
			// The gk function ends this subshell once the control file
			// holds the marker; the gk that owns it returns to the parent.
			writeSubshellCtl(ctlBack)
			return nil
		case keyAddNew:
			if err := worktreeTUIAdd(ctx, runner, cfg); err != nil {
				fmt.Fprintf(stderr, "%s %v\n", color.RedString("error:"), err)
			}
		default:
			if entry == nil {
				continue
			}
			// A prunable worktree's directory is gone, so neither a subshell
			// nor a printed path can reach it. Keep the picker open for d.
			if entry.Prunable {
				fmt.Fprintln(stderr, color.YellowString("%s no longer exists; press d to remove it", entry.Path))
				continue
			}
			if printPath {
				// Scripting path: `cd $(gk wt --print-path)`. All picker
				// rendering is on stderr, so stdout carries only the path.
				fmt.Fprintln(cmd.OutOrStdout(), entry.Path)
				return nil
			}
			if herePath != "" && filepath.Clean(entry.Path) == herePath {
				fmt.Fprintf(stderr, "already in %s\n", entry.Path)
				return nil
			}
			return enterWorktreeSubshell(cmd, entry.Path)
		}
	}
}

// worktreeRowSource holds the entries one `gk wt` picker pass shows.
type worktreeRowSource struct {
	entries []WorktreeEntry
	// projectByPath surfaces the owning project slug for the global
	// mode rendering. Empty in local mode.
	projectByPath map[string]string
	// mainByPath maps a global-mode entry to its owning repository's main
	// worktree. Empty in local mode.
	mainByPath map[string]string
}

// worktreeTUIToggle loads and builds the rows of the mode opposite to shown.
// It runs off the UI goroutine, so it only reads; commit runs from the
// reload's Apply once the rows are on screen. A failed load returns the
// error and never commits, leaving the screen and the caller in shown.
func worktreeTUIToggle(
	shown bool,
	load func(global bool) (worktreeRowSource, error),
	build func(global bool, rs worktreeRowSource) ([]ui.PickerItem, []string),
	commit func(global bool, rs worktreeRowSource),
) (ui.TablePickerReload, error) {
	next := !shown
	rs, err := load(next)
	if err != nil {
		return ui.TablePickerReload{}, err
	}
	items, headers := build(next, rs)
	return ui.TablePickerReload{
		Items:   items,
		Headers: headers,
		Apply:   func() { commit(next, rs) },
	}, nil
}

func globalWorktreeRowSource(gws []globalWorktree) worktreeRowSource {
	rs := worktreeRowSource{
		entries:       make([]WorktreeEntry, 0, len(gws)),
		projectByPath: make(map[string]string, len(gws)),
		mainByPath:    make(map[string]string, len(gws)),
	}
	for _, gw := range gws {
		rs.entries = append(rs.entries, gw.Entry)
		rs.projectByPath[gw.Entry.Path] = gw.Project
		rs.mainByPath[gw.Entry.Path] = gw.Main
	}
	return rs
}

// worktreeTUIActionTarget returns the runner and protected-branch list an
// action on entry runs with. A global-mode entry can belong to another
// repository: the cwd runner would measure its branch against nothing and
// run worktree remove, prune, and branch -D in the wrong repository. Its
// owning repository's main worktree is used instead of entry.Path because
// the orphan-branch step runs after that path is gone.
func worktreeTUIActionTarget(rs worktreeRowSource, entry WorktreeEntry, runner *git.ExecRunner, protected []string) (*git.ExecRunner, []string) {
	main := rs.mainByPath[entry.Path]
	if main == "" {
		return runner, protected
	}
	repoFlags := pflag.NewFlagSet("worktree-tui-global", pflag.ContinueOnError)
	repoFlags.String("repo", main, "")
	repoCfg, _ := config.Load(repoFlags)
	return &git.ExecRunner{Dir: main}, cfgProtected(repoCfg)
}

// globalWorktree pairs a parsed WorktreeEntry with the gk project slug
// it belongs to, so the global-mode picker can prefix the row. Main is the
// owning repository's main worktree, where actions on the entry run.
type globalWorktree struct {
	Project string
	Main    string
	Entry   WorktreeEntry
}

// listGlobalWorktrees scans the gk-managed base directory (default
// ~/.gk/worktree) and returns one row per real git worktree found under it.
// It runs `git worktree list --porcelain` once per repository (not per
// worktree): each root's .git names its repository's common dir, and a root
// whose repository was already listed is skipped without a fork. A root whose
// .git cannot be read that way is forked on its own, and the main-worktree
// check drops its repository if it was already listed. Worktrees whose
// repository git cannot read are left out.
func listGlobalWorktrees(ctx context.Context, cfg *config.Config) ([]globalWorktree, error) {
	if cfg == nil {
		return nil, nil
	}
	base := expandHome(cfg.Worktree.Base)
	if base == "" {
		base = expandHome("~/.gk/worktree")
	}
	roots, err := managedWorktreeRoots(base)
	if err != nil {
		return nil, fmt.Errorf("scan worktree base %q: %w", base, err)
	}
	base = resolvePath(base)

	var out []globalWorktree
	seen := map[string]bool{}
	listed := map[string]bool{}
	for _, root := range roots {
		common := worktreeRootCommonDir(root.Path)
		if common != "" && listed[common] {
			continue
		}
		r := &git.ExecRunner{Dir: root.Path}
		stdout, _, lErr := r.Run(ctx, "worktree", "list", "--porcelain")
		if lErr != nil {
			continue
		}
		entries := parseWorktreePorcelain(string(stdout))
		if len(entries) == 0 {
			continue
		}
		// Marked only after a listing that worked: a failure on this root
		// must not hide the repository's other roots.
		if common != "" {
			listed[common] = true
		}
		main := resolvePath(entries[0].Path)
		if seen[main] {
			continue
		}
		seen[main] = true
		for _, e := range entries {
			project := managedProjectOf(base, e.Path)
			if project == "" {
				continue
			}
			out = append(out, globalWorktree{Project: project, Main: main, Entry: e})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		return out[i].Entry.Path < out[j].Entry.Path
	})
	return out, nil
}

// worktreeRootCommonDir reads the common dir that root's .git designates,
// without forking git: the .git directory itself, or the gitdir a .git file
// names, followed through its commondir file when there is one (a linked
// worktree's gitdir sits under <common>/worktrees/). A submodule or a
// --separate-git-dir checkout has no commondir file, and git then uses the
// gitdir as the common dir too. Empty when .git cannot be read, so the
// caller forks git for this root.
func worktreeRootCommonDir(root string) string {
	gitPath := filepath.Join(root, ".git")
	fi, err := os.Stat(gitPath)
	if err != nil {
		return ""
	}
	gitDir := gitPath
	if !fi.IsDir() {
		data, err := os.ReadFile(gitPath)
		if err != nil {
			return ""
		}
		rest, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
		if !ok {
			return ""
		}
		gitDir = strings.TrimSpace(rest)
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(root, gitDir)
		}
	}
	common := gitDir
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	switch {
	case err == nil:
		common = strings.TrimSpace(string(data))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
	case !os.IsNotExist(err):
		return ""
	}
	return resolvePath(common)
}

type managedWorktreeRoot struct {
	Project string
	Path    string
}

// managedWorktreeRoots returns every directory under base/<project> that holds
// a .git entry. Worktree names may contain "/" (fix/foo, tm/xm/<id>), so a
// worktree root can sit at any depth below the project directory. A missing
// base is normal on a fresh install and yields no roots.
func managedWorktreeRoots(base string) ([]managedWorktreeRoot, error) {
	projects, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var roots []managedWorktreeRoot
	for _, proj := range projects {
		if !proj.IsDir() {
			continue
		}
		_ = filepath.WalkDir(filepath.Join(base, proj.Name()), func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr != nil {
				return nil
			}
			roots = append(roots, managedWorktreeRoot{Project: proj.Name(), Path: path})
			return filepath.SkipDir
		})
	}
	return roots, nil
}

// managedProjectOf returns the project directory name of path under the
// already resolved base, or "" when path is outside base.
func managedProjectOf(base, path string) string {
	rel, err := filepath.Rel(base, resolvePath(path))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return strings.SplitN(rel, string(filepath.Separator), 2)[0]
}

// findWorktreeEntry locates the entry whose Path matches path, returning
// nil when not found (stale menu selection vs. concurrent change).
func findWorktreeEntry(entries []WorktreeEntry, path string) *WorktreeEntry {
	for i := range entries {
		if entries[i].Path == path {
			return &entries[i]
		}
	}
	return nil
}

// listWorktreesForTUI returns the current worktrees parsed from
// `git worktree list --porcelain`. Shared with the non-interactive
// `gk worktree list` command so both see identical data.
func listWorktreesForTUI(ctx context.Context, runner *git.ExecRunner) ([]WorktreeEntry, error) {
	stdout, stderr, err := runner.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("worktree list: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	return parseWorktreePorcelain(string(stdout)), nil
}

// worktreeTUILabel formats one row for the picker. The branch (or
// "(detached)"/"(bare)") is bolded so it scans first; path is faint.
// Flags like [locked] / [prunable] append as red-on-default suffixes.
// Used as the single-column Display fallback when the active picker
// can't render Cells (FallbackPicker).
func worktreeTUILabel(e WorktreeEntry, bold, faint func(a ...interface{}) string) string {
	branch, flags := worktreeRowParts(e)
	tail := ""
	if flags != "" {
		tail = "  " + flags
	}
	return fmt.Sprintf("%-20s  %s%s", bold(branch), faint(e.Path), tail)
}

// worktreeRowParts splits a WorktreeEntry into the branch label and the
// (ANSI-coloured) flag suffix used by the legacy single-column label
// (FallbackPicker fallback path).
func worktreeRowParts(e WorktreeEntry) (branch, flags string) {
	branch, _ = worktreeRowPartsPlain(e)
	var parts []string
	if e.Locked {
		parts = append(parts, color.RedString("[locked]"))
	}
	if e.Prunable {
		parts = append(parts, color.RedString("[prunable]"))
	}
	flags = strings.Join(parts, " ")
	return branch, flags
}

// worktreeColumnPriority maps the worktree picker's column titles to
// keep-weights for the responsive layout (see ui.TablePicker.ColumnPriority).
// BRANCH is the identity column and survives; PROJECT (global view) ranks just
// under it; AGE is the short, glanceable signal kept next, then PATH (where the
// worktree lives), SOURCE, FLAGS, and finally HASH — a bare SHA — drops first.
// Keyed by title so the one map serves both the local and global layouts, even
// across a `g` toggle that reorders the columns.
func worktreeColumnPriority() map[string]int {
	return map[string]int{
		"BRANCH":  100,
		"PROJECT": 90,
		// VS PARENT outranks AGE: age only hints that a worktree is
		// abandoned, whereas the parent standing says whether removing it
		// would lose anything. PARENT itself sits lower — it names the
		// yardstick, and the reading survives losing the name.
		"VS PARENT": 85,
		"AGE":       80,
		"PATH":      60,
		"PARENT":    50,
		"FLAGS":     30,
		"HASH":      10,
	}
}

// worktreeRowPartsPlain returns the branch label and the flag suffix
// without ANSI styling. TablePicker cells use this so width-based
// truncation (runewidth.Truncate) measures visible characters only.
func worktreeRowPartsPlain(e WorktreeEntry) (branch, flags string) {
	switch {
	case e.Bare:
		branch = "(bare)"
	case e.Detached:
		branch = "(detached)"
	case e.Branch != "":
		branch = e.Branch
	default:
		branch = "-"
	}
	var parts []string
	if e.Locked {
		parts = append(parts, "[locked]")
	}
	if e.Prunable {
		parts = append(parts, "[prunable]")
	}
	flags = strings.Join(parts, " ")
	return branch, flags
}

// enterWorktreeSubshell launches the user's shell inside the worktree path and
// blocks until the user exits it. stdin/stdout/stderr are inherited so
// the subshell is fully interactive. On exit the caller's shell is
// still at its original cwd — this is the standard "tool shell" pattern
// used by nix-shell, poetry shell, etc.
//
// Under bash, zsh and fish the shell starts with the hop bootstrap (see
// worktree_subshell.go), so gk run inside it replaces the shell instead
// of nesting one: this loop runs one shell per hop until the user leaves.
//
// We expose the original PWD via GK_WT_PARENT_PWD so an advanced user
// can `cd "$GK_WT_PARENT_PWD"` from within the subshell if they want
// to peek back at the outer tree without exiting.
func enterWorktreeSubshell(cmd *cobra.Command, path string) error {
	// Called through the gk shell-init function, the calling shell cds
	// itself, so no subshell is needed. A write that fails opens one.
	if f := os.Getenv(envCdFile); f != "" {
		if err := os.WriteFile(f, []byte(path), 0o600); err == nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "%s %s\n", color.New(color.Bold).Sprint("▸ cd"), path)
			return nil
		}
	}
	// Inside a bootstrapped subshell the gk that owns the shell takes over:
	// hand it the target and let the gk function end this shell.
	if writeSubshellCtl(path) {
		return nil
	}
	var passwd io.Reader = strings.NewReader("")
	if f, err := os.Open("/etc/passwd"); err == nil {
		defer f.Close()
		passwd = f
	}
	sh := resolveSubshell(os.Getenv("SHELL"), passwd, os.Getuid())
	origPWD, _ := os.Getwd()
	for {
		next, err := runWorktreeSubshell(cmd.ErrOrStderr(), sh, path, origPWD)
		if err != nil || next == "" {
			return err
		}
		path = next
	}
}

// runWorktreeSubshell runs one subshell in path and blocks until it exits.
// It returns the next worktree to enter, or "" when the user is done.
func runWorktreeSubshell(stderr io.Writer, sh, path, origPWD string) (string, error) {
	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()

	sub := exec.Command(sh)
	sub.Dir = path
	sub.Stdin = os.Stdin
	sub.Stdout = os.Stdout
	sub.Stderr = os.Stderr
	sub.Env = append(os.Environ(),
		envWTParent+"="+origPWD,
		"GK_WT="+path,
		// Only the gk function sets this, per call; a value inherited from
		// the caller must not mark every gk in the new shell.
		envWTFn+"=",
	)
	hint := "(type `exit` to return)"

	// The bootstrap is best effort: when it cannot be written the shell
	// starts plain, as before, and gk inside it nests.
	ctl := ""
	if fam := subshellFamilyOf(sh); fam != shellOther {
		if dir, err := os.MkdirTemp("", "gk-wt-"); err == nil {
			defer func() { _ = os.RemoveAll(dir) }()
			if boot, err := prepareSubshellBootstrap(dir, fam); err == nil {
				ctl = filepath.Join(dir, "ctl")
				sub.Args = append(sub.Args, boot.Args...)
				sub.Env = append(sub.Env, boot.Env...)
				sub.Env = append(sub.Env, envWTCtl+"="+ctl)
				hint = "(gk wt moves or goes back · exit returns)"
			}
		}
	}
	fmt.Fprintf(stderr, "%s %s  %s\n", bold("▸ entered"), path, faint(hint))

	// A non-zero exit from the user's shell (Ctrl+D after a failing
	// last command, e.g.) is not our failure. Swallow *ExitError so gk
	// returns 0 when the subshell closes cleanly from the user's POV.
	if err := sub.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return "", fmt.Errorf("enter subshell: %w", err)
		}
	}
	if ctl == "" {
		return "", nil
	}
	content, _ := os.ReadFile(ctl)
	if action, target := parseSubshellCtl(string(content)); action == ctlHop {
		return target, nil
	}
	return "", nil
}

// resolveSubshell picks $SHELL, then the passwd login shell for uid, then
// /bin/sh. The passwd step matters because bash fills SHELL without
// exporting it, so a terminal launcher that never sets SHELL leaves gk with
// an empty value and the user's exported bash PS1 would be rendered by dash.
// Like tmux, a passwd shell that is not an absolute path to an executable
// file falls through to /bin/sh, since exec would otherwise fail and leave
// the user without a subshell. A set $SHELL is trusted as given.
func resolveSubshell(shellEnv string, passwd io.Reader, uid int) string {
	if shellEnv != "" {
		return shellEnv
	}
	want := strconv.Itoa(uid)
	sc := bufio.NewScanner(passwd)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), ":", 7)
		if len(f) != 7 || f[2] != want {
			continue
		}
		if sh := f[6]; filepath.IsAbs(sh) {
			if info, err := os.Stat(sh); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
				return sh
			}
		}
		break
	}
	return "/bin/sh"
}

// worktreeTUIRemove removes a worktree, handling the common failure
// modes git surfaces as a terse one-line error:
//
//   - "is dirty" / "contains modified or untracked files" → offer --force
//   - "is locked" → offer --force (bypasses the lock)
//   - "is a main working tree" → refuse up front; git would anyway
//   - "not a working tree" / stale admin entry → auto-run `worktree prune`
//
// After a successful removal we also offer to delete the branch that
// was checked out, but only when no other worktree still owns it.
// Confirm defaults to yes because the user already picked "remove" in
// the action menu — a second No-by-default prompt feels redundant. The
// exception is a branch carrying commits its parent lacks: there the
// default flips to No, because that is the one case where confirming out
// of habit loses work that exists nowhere else.
//
// runner/w are interface-typed (not *ExecRunner/*cobra.Command) so the
// flow is reusable outside the worktree TUI — `gk switch`'s d action
// redirects here when the targeted branch lives in another worktree.
// `protected` is forwarded to the orphan-branch offer so a protected branch
// is never casually -D'd; it is the caller's repo-correct list.
func worktreeTUIRemove(ctx context.Context, runner git.Runner, w io.Writer, entry WorktreeEntry, protected []string) error {
	stderr := w

	if entry.Bare {
		return fmt.Errorf("cannot remove the bare/main worktree: %s", entry.Path)
	}
	// git refuses to remove the main worktree, but only after the confirm
	// prompt, and d sits on the picker's first row, which is the main one.
	// Its .git is a directory; a linked worktree's .git is a file.
	if info, err := os.Stat(filepath.Join(entry.Path, ".git")); err == nil && info.IsDir() {
		return fmt.Errorf("cannot remove the main worktree: %s", entry.Path)
	}

	// State the branch's standing against its parent before asking. The
	// worktree is about to go, and this is the last point where "it holds
	// two commits nobody else has" is still actionable.
	defaultYes := true
	if rel := measureParentRel(ctx, runner, entry.Branch, ""); rel.Resolved {
		switch {
		case rel.Ahead > 0:
			fmt.Fprintf(stderr, "%s\n", color.YellowString(
				"%s has %d commit(s) %s doesn't have", entry.Branch, rel.Ahead, rel.Parent))
			defaultYes = false
		default:
			fmt.Fprintf(stderr, "%s\n", color.New(color.Faint).Sprintf(
				"%s holds nothing %s lacks", entry.Branch, rel.Parent))
		}
	}

	ok, err := ui.Confirm(fmt.Sprintf("remove %s?", entry.Path), defaultYes)
	if err != nil || !ok {
		return nil
	}

	// Check the lock state up front: git won't clear a lock with a single
	// --force, and a live lock holder means the worktree is in active use.
	if lock := worktreeLockInfo(ctx, runner, entry.Path); lock.Locked {
		if lock.Alive {
			fmt.Fprintf(stderr, "locked and still in use: %s\n", lock.Reason)
			force, _ := ui.Confirm("the lock holder is still running — force-remove anyway?", false)
			if !force {
				return nil
			}
		} else {
			fmt.Fprintf(stderr, "stale lock (holder no longer running): %s\n", lock.Reason)
			ok, _ := ui.Confirm("unlock and remove?", true)
			if !ok {
				return nil
			}
		}
		if err := forceRemoveWorktree(ctx, runner, stderr, entry.Path); err != nil {
			return err
		}
		return maybeDeleteOrphanBranch(ctx, runner, stderr, entry, protected)
	}

	// First try: plain remove.
	_, rerr, err := runner.Run(ctx, "worktree", "remove", entry.Path)
	if err != nil {
		msg := strings.ToLower(strings.TrimSpace(string(rerr)) + " " + err.Error())
		switch {
		case strings.Contains(msg, "dirty") ||
			strings.Contains(msg, "contains modified") ||
			strings.Contains(msg, "contains untracked"):
			// Dirty — surface the exact git message, then ask whether to
			// force (a single --force is enough for dirty/untracked).
			fmt.Fprintln(stderr, strings.TrimSpace(string(rerr)))
			force, _ := ui.Confirm("force-remove anyway?", false)
			if !force {
				return nil
			}
			if _, rerr2, err := runner.Run(ctx, "worktree", "remove", "--force", entry.Path); err != nil {
				return fmt.Errorf("worktree remove --force: %s: %w", strings.TrimSpace(string(rerr2)), err)
			}
		case strings.Contains(msg, "not a working tree") ||
			strings.Contains(msg, "is not a working tree") ||
			strings.Contains(msg, "already deleted"):
			// The on-disk path is gone or never was — git's admin
			// record is stale. Prune and treat as success.
			fmt.Fprintln(stderr, "worktree entry is stale — pruning admin records")
			if _, perr, err := runner.Run(ctx, "worktree", "prune", "-v"); err != nil {
				return fmt.Errorf("worktree prune: %s: %w", strings.TrimSpace(string(perr)), err)
			}
		default:
			return fmt.Errorf("worktree remove: %s: %w", strings.TrimSpace(string(rerr)), err)
		}
	}
	fmt.Fprintf(stderr, "removed %s\n", entry.Path)
	return maybeDeleteOrphanBranch(ctx, runner, stderr, entry, protected)
}

// maybeDeleteOrphanBranch offers to delete the branch a just-removed
// worktree had checked out. Guardrails: only when the branch name is
// known, it isn't detached, no other worktree still owns it, and it
// isn't a protected branch (main/master/develop by default) — removing a
// worktree must never become a casual `branch -D` of trunk that discards
// unmerged work. Intentional protected deletion stays on `gk branch`.
//
// `protected` is the caller's already-resolved protected list (which
// honors --repo and includes the built-in defaults); resolving it here via
// config.Load(nil) would read the cwd's config, not the target repo's.
func maybeDeleteOrphanBranch(ctx context.Context, runner git.Runner, stderr io.Writer, entry WorktreeEntry, protected []string) error {
	if entry.Branch == "" || entry.Detached {
		return nil
	}
	if branchInUse(ctx, runner, entry.Branch) {
		return nil
	}
	if isProtectedBranchName(entry.Branch, protected) {
		return nil
	}
	drop, _ := ui.Confirm(fmt.Sprintf("also delete branch %q?", entry.Branch), false)
	if !drop {
		return nil
	}
	// AllowProtected: the protected names were already filtered out above,
	// so reaching here means this branch is not one of them. Passing the
	// list twice would need cfg plumbed in for no added safety.
	if err := deleteBranchGuarded(ctx, runner, nil, entry.Branch,
		branchDeleteOpts{Force: true, AllowProtected: true}); err != nil {
		fmt.Fprintf(stderr, "warn: %v\n", err)
		return nil
	}
	fmt.Fprintf(stderr, "deleted branch %s\n", entry.Branch)
	return nil
}

// worktreeTUIAdd collects a worktree name + branch choice from the user
// and dispatches to git worktree add via the managed-path resolver.
// addModel renders on stderr so stdout stays reserved for the `cd`
// action in the outer loop.
func worktreeTUIAdd(ctx context.Context, runner *git.ExecRunner, cfg *config.Config) error {
	// Resolve the current branch so the form can label its default base
	// ("blank = <branch>") instead of an opaque HEAD. Detached or failed
	// lookup → "" → the form falls back to the literal "HEAD".
	head := ""
	if br, berr := git.NewClient(runner).CurrentBranch(ctx); berr == nil {
		head = br
	}
	inputs, err := runWorktreeAddTUI(ctx, head)
	if errors.Is(err, errAddPickExisting) {
		// The user chose "existing": resolve the branch (and the name it
		// implies) through the picker instead of the form.
		inputs, err = collectExistingBranchInputs(ctx, runner, cfg, os.Stderr)
	}
	if err != nil {
		if errors.Is(err, errAddCancelled) {
			return nil
		}
		return err
	}
	name := inputs.Name
	createBranch := inputs.CreateBranch
	branchName := inputs.BranchName
	fromRef := inputs.FromRef
	trackRef := inputs.TrackRef

	resolved, err := resolveWorktreePath(ctx, runner, cfg, name)
	if err != nil {
		return err
	}
	if resolved != name {
		if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
			return fmt.Errorf("ensure worktree base: %w", err)
		}
	}

	// Pre-flight: refuse up-front when the target path is non-empty or
	// the requested new branch already exists. Without this, a
	// `git worktree add -b <br> <path>` that aborts at the path-create
	// step still creates `<br>` and leaves it orphaned — next retry
	// fails with "branch already exists" and the user sees a half-
	// completed state.
	if exists, err := nonEmptyDirExists(resolved); err != nil {
		return err
	} else if exists {
		return fmt.Errorf("target path already exists and is non-empty: %s", resolved)
	}
	if createBranch && branchExists(ctx, runner, branchName) {
		// Conflict resolution: creating a branch that already exists
		// would fail deep inside `git worktree add -b`. Handle it here
		// so the user has real choices instead of a dead-end error.
		// A branch already in use by another worktree cannot be either
		// re-used (git refuses) or silently deleted (would strand the
		// other worktree), so we bail out cleanly in that case.
		if branchInUse(ctx, runner, branchName) {
			return fmt.Errorf("branch %q is checked out in another worktree — pick a different name or remove that worktree first", branchName)
		}
		// A protected branch is never offered for deletion here: "delete
		// and recreate" is about clearing debris from a failed add, and
		// trunk is not debris. Hiding the choice beats confirming it —
		// the safest option cannot be mis-selected if it is not shown.
		nameProtected := isProtectedBranchName(branchName, protectedBranchNames(cfg))
		resolution, err := promptOrphanBranchResolution(branchName,
			orphanBranchTip(ctx, runner, branchName), nameProtected)
		if err != nil {
			return err
		}
		switch resolution {
		case orphanReuse:
			// Switch modes: check out the existing branch instead of
			// recreating it. The git command below already handles
			// `worktree add <path> <branch>` when createBranch=false.
			createBranch = false
		case orphanDelete:
			if err := deleteBranchGuarded(ctx, runner, cfg, branchName,
				branchDeleteOpts{Force: true}); err != nil {
				return err
			}
		case orphanCancel:
			return nil
		}
	}

	// A remote-only pick has no local branch yet. Racing another process
	// (or a fetch-and-checkout elsewhere) can create it between the pick
	// and now; a plain checkout is then correct, not a duplicate create.
	if trackRef != "" && branchExists(ctx, runner, branchName) {
		trackRef = ""
	}

	gitArgs := []string{"worktree", "add"}
	switch {
	case createBranch:
		gitArgs = append(gitArgs, newBranchTrackArgs(ctx, runner, branchName, fromRef)...)
		gitArgs = append(gitArgs, "-b", branchName, resolved)
		if fromRef != "" {
			gitArgs = append(gitArgs, fromRef)
		}
	case trackRef != "":
		// Mirror what `gk sw` does for a remote row: materialise the local
		// branch with its upstream wired up, in the same command that
		// creates the worktree. Explicit --track beats git's DWIM, which
		// is ambiguous when several remotes carry the same branch name.
		gitArgs = append(gitArgs, "--track", "-b", branchName, resolved, trackRef)
	default:
		gitArgs = append(gitArgs, resolved, branchName)
	}
	if _, gitErr, err := runner.Run(ctx, gitArgs...); err != nil {
		// Defensive rollback: even with the pre-flight above, a race or
		// an unexpected git failure can still leave a new branch behind.
		// If we asked git to create the branch and it was left dangling
		// (no worktree entry points at it), remove it so the user's
		// next attempt is not blocked by a phantom branch. --track
		// creates a branch too, so it needs the same cleanup.
		if (createBranch || trackRef != "") && branchExists(ctx, runner, branchName) && !branchInUse(ctx, runner, branchName) {
			// SelfCreated: this branch exists only because the command we
			// are unwinding asked git to make it.
			_ = deleteBranchGuarded(ctx, runner, cfg, branchName,
				branchDeleteOpts{Force: true, SelfCreated: true})
		}
		return fmt.Errorf("worktree add: %s: %w", strings.TrimSpace(string(gitErr)), err)
	}
	if createBranch {
		recordWorktreeParent(ctx, runner, branchName, fromRef)
	}
	// Surface the resolved path on stderr so the user sees where it
	// landed without polluting stdout.
	fmt.Fprintf(os.Stderr, "added worktree at %s%s\n", resolved,
		worktreeAddDetail(ctx, runner, createBranch, branchName, fromRef, false))
	return nil
}

// orphanResolution enumerates the choices presented when the user asks
// for a new branch whose name already exists as an orphan (branch
// present, not checked out in any worktree — typically left behind by a
// previous failed `worktree add`).
type orphanResolution int

const (
	orphanCancel orphanResolution = iota
	orphanReuse
	orphanDelete
)

// promptOrphanBranchResolution asks the user what to do with an orphan
// branch that collides with their requested new name. The tip preview
// (e.g. "a12bc3f4 fix: something · 2h") helps decide whether it is safe
// to delete. On a non-TTY session this returns orphanCancel so callers
// surface a clear error rather than guessing.
// protected suppresses the destructive choice entirely rather than
// guarding it behind a confirm: this prompt exists to clear debris from a
// failed add, and a protected branch is never that.
func promptOrphanBranchResolution(name, tip string, protected bool) (orphanResolution, error) {
	if !promptAllowed() {
		if protected {
			return orphanCancel, fmt.Errorf("branch %q already exists and is protected — pick another branch name", name)
		}
		return orphanCancel, fmt.Errorf("branch %q already exists (orphan) — re-run interactively to resolve, or delete with `git branch -D %s`", name, name)
	}
	title := fmt.Sprintf("branch %q already exists (orphan — no worktree uses it)", name)
	desc := tip
	if desc == "" {
		desc = "choose how to proceed"
	}
	items := []ui.PickerItem{
		{Key: "reuse", Display: "check out the existing branch in the new worktree"},
	}
	if protected {
		title = fmt.Sprintf("branch %q already exists and is protected", name)
		desc = "delete is not offered for protected branches"
	} else {
		items = append(items, ui.PickerItem{
			Key: "delete", Display: fmt.Sprintf("delete %q and create a fresh branch", name),
		})
	}
	items = append(items, ui.PickerItem{Key: "cancel", Display: "cancel"})
	picker := &ui.TablePicker{Headers: []string{title + " — " + desc}}
	choice, err := picker.Pick(context.Background(), "orphan branch", items)
	if err != nil {
		if errors.Is(err, ui.ErrPickerAborted) {
			return orphanCancel, nil
		}
		return orphanCancel, err
	}
	switch choice.Key {
	case "reuse":
		return orphanReuse, nil
	case "delete":
		return orphanDelete, nil
	default:
		return orphanCancel, nil
	}
}

// orphanBranchTip returns a single-line preview of the branch's tip
// commit ("a12bc3f  fix: X  · 2h") for the orphan-branch prompt.
// Silent empty-string on failure — the prompt still works, just without
// the age cue.
func orphanBranchTip(ctx context.Context, runner git.Runner, branch string) string {
	out, _, err := runner.Run(ctx, "log", "-1",
		"--format=%h\x1f%s\x1f%ar",
		"refs/heads/"+branch,
	)
	if err != nil {
		return ""
	}
	parts := strings.SplitN(strings.TrimRight(string(out), "\n"), "\x1f", 3)
	if len(parts) != 3 {
		return ""
	}
	return fmt.Sprintf("tip: %s  %s  · %s", parts[0], parts[1], parts[2])
}

// nonEmptyDirExists reports whether path is a directory with at least
// one entry. Returns false when the path does not exist. Used to avoid
// the confusing half-succeeded worktree add — git creates the branch
// before checking the destination, so colliding paths orphan branches.
func nonEmptyDirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	if !info.IsDir() {
		return true, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	return len(entries) > 0, nil
}

// branchExists reports whether refs/heads/<name> resolves. Uses
// show-ref --verify --quiet so the signal is a pure exit code without
// stderr noise that would otherwise leak into the TUI output.
func branchExists(ctx context.Context, runner git.Runner, name string) bool {
	_, _, err := runner.Run(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// branchInUse reports whether any existing worktree currently has the
// named branch checked out. This guards the rollback step: if a parallel
// invocation already owns the branch, we must not delete it.
func branchInUse(ctx context.Context, runner git.Runner, name string) bool {
	out, _, err := runner.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	needle := "branch refs/heads/" + name
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == needle {
			return true
		}
	}
	return false
}
