package gitsafe

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/gitstate"
)

// FFOutcome classifies the result of a BranchFF call. Callers map it to their
// own reporting (e.g. the agent envelope's ok/blocked state) — gitsafe stays
// ignorant of that layer, returning only this domain classification.
type FFOutcome int

const (
	// FFOk: the branch ref was fast-forwarded to newSHA via a compare-and-swap
	// update-ref, and a backup ref was written first. Result.BackupRef is set.
	FFOk FFOutcome = iota
	// FFUpToDate: the branch already pointed at newSHA. Nothing moved and no
	// backup was written.
	FFUpToDate
	// FFBlocked: the move was refused as a precondition, not an error — newSHA
	// is not a descendant of the branch tip (diverged or ahead), or a worktree
	// has the branch checked out, rebases it, or bisects from it. Result.Reason explains which.
	FFBlocked
	// FFError: an unexpected git failure occurred; the returned error is non-nil.
	FFError
)

// BranchFFResult is the full outcome of a BranchFF call. It is always returned
// populated (OldSHA/NewSHA included even on a blocked/error path) so callers
// can log the attempted move.
type BranchFFResult struct {
	Branch    string
	OldSHA    string
	NewSHA    string
	Outcome   FFOutcome
	Reason    string // human-facing detail for FFBlocked / FFError
	BackupRef string // set only when Outcome == FFOk
}

// BranchFF fast-forwards refs/heads/<branch> to newSHA — safely and recoverably.
// It is the single ref-advance primitive shared by the wrap-up verbs (ship's
// base fast-forward, land --to, promote, pull --with-base), replacing the
// ad-hoc `git branch -f` / bare `update-ref` calls that each implemented only
// part of the contract.
//
// Steps (ordering is the safety invariant — do NOT reorder):
//
//  1. classify — resolve the branch's current tip (oldSHA) and compare to
//     newSHA: equal → FFUpToDate; oldSHA is an ancestor of newSHA → proceed;
//     otherwise → FFBlocked (not fast-forwardable). When git cannot compare
//     them, nothing moves (FFError).
//  2. guard — refuse (FFBlocked) when any worktree has the branch checked out,
//     rebases it, or bisects from it. `git branch -f` refuses this for free; a
//     bare `update-ref` would silently desync that worktree's index, or leave a
//     rebase that cannot finish, so the guard is restored here explicitly. When
//     the worktrees cannot be read, nothing moves (FFError).
//  3. backup — create refs/gk/<kind>-backup/<branch>/<unix> at oldSHA BEFORE the
//     move, so the previous tip is always recoverable via gk timemachine /
//     git reset. An existing backup is never overwritten (see createBackupRef).
//  4. move — `update-ref <ref> newSHA oldSHA`, a compare-and-swap that fails
//     loudly if a concurrent process moved the ref (no silent overwrite, unlike
//     `git branch -f`). MoveBranch then repeats the guard, and undoes the move
//     when a worktree took the old tip in between (FFBlocked). The backup ref is
//     rolled back whenever the branch did not move.
//
// It never moves a ref that is not a strict fast-forward, so no commit can be
// orphaned. The returned error is non-nil only for FFError; FFOk / FFUpToDate /
// FFBlocked all return a nil error — blocked is a result, not a failure.
//
// kind labels the backup ref ("ship", "land", "pull"). now supplies the backup
// timestamp; nil defaults to time.Now.
func BranchFF(ctx context.Context, runner git.Runner, now func() time.Time, kind, branch, newSHA string) (BranchFFResult, error) {
	if now == nil {
		now = time.Now
	}
	res := BranchFFResult{Branch: branch, NewSHA: newSHA}

	// 1. classify.
	oldSHA, err := ResolveRef(ctx, runner, "refs/heads/"+branch)
	if err != nil {
		res.Outcome = FFError
		res.Reason = fmt.Sprintf("resolve %s", branch)
		return res, fmt.Errorf("branch-ff: resolve %s: %w", branch, err)
	}
	res.OldSHA = oldSHA

	if oldSHA == newSHA {
		res.Outcome = FFUpToDate
		return res, nil
	}

	// oldSHA must be a strict ancestor of newSHA for a fast-forward.
	ff, aerr := git.IsAncestor(ctx, runner, oldSHA, newSHA)
	if aerr != nil {
		res.Outcome = FFError
		res.Reason = "compare histories"
		return res, fmt.Errorf("branch-ff: compare %s with %s: %w", branch, shortSHA(newSHA), aerr)
	}
	if !ff {
		res.Outcome = FFBlocked
		res.Reason = fmt.Sprintf("%s (%s) is not fast-forwardable to %s — histories diverged or it is ahead",
			branch, shortSHA(oldSHA), shortSHA(newSHA))
		return res, nil
	}

	// 2. worktree guard — never move a ref that a worktree uses.
	use, werr := FindBranchUse(ctx, runner, branch)
	if werr != nil {
		res.Outcome = FFError
		res.Reason = "read worktrees"
		return res, fmt.Errorf("branch-ff: check the worktrees of %s: %w", branch, werr)
	}
	if use != nil {
		blockInUse(&res, use)
		return res, nil
	}

	// 3. backup before the move.
	backupRef, berr := createBackupRef(ctx, runner, kind, branch, oldSHA, now())
	if berr != nil {
		res.Outcome = FFError
		res.Reason = "write backup ref"
		return res, fmt.Errorf("branch-ff: %w", berr)
	}

	// 4. compare-and-swap move; roll the backup ref back if it fails.
	reason := fmt.Sprintf("gk %s: fast-forward to %s", kind, shortSHA(newSHA))
	use, moved, merr := MoveBranch(ctx, runner, reason, branch, newSHA, oldSHA)
	if !moved {
		_, _, _ = runner.Run(context.WithoutCancel(ctx), "update-ref", "-d", backupRef)
	}
	if merr != nil {
		res.Outcome = FFError
		res.Reason = "concurrent update or update-ref failed"
		return res, fmt.Errorf("branch-ff: %w", merr)
	}
	if use != nil {
		blockInUse(&res, use)
		return res, nil
	}

	res.Outcome = FFOk
	res.BackupRef = backupRef
	// Keep the per-run backup family bounded. Wrap-up verbs (merge/land/promote)
	// call BranchFF on every integration, so without this the kind-namespaced
	// refs/gk/<kind>-backup/* refs would accumulate forever — they sit outside
	// git.PruneBackups, which only scans refs/gk/backup/*. Best-effort: a prune
	// failure never affects the (already completed) advance.
	_ = pruneBackupRefs(ctx, runner, now, kind, branch, 30*24*time.Hour, 10)
	return res, nil
}

func blockInUse(res *BranchFFResult, use *BranchUse) {
	res.Outcome = FFBlocked
	res.Reason = fmt.Sprintf("%s is %s", res.Branch, use)
	if use.Op != "" {
		res.Reason += " — finish or abort it first"
	}
}

// PruneKindBackups bounds the refs/gk/<kind>-backup/<branch>/<unix> family for
// callers outside BranchFF — notably aicommit's EnsureBackupRef, which writes a
// refs/gk/ai-commit-backup/* ref on every `gk commit` and otherwise has nothing
// to prune it (git.PruneBackups scans only refs/gk/backup/*, and BranchFF's prune
// runs only for its own integration kinds). Same conservative policy: keep the
// keepRecent newest, delete the rest older than maxAge. Best-effort; returns the
// number deleted.
func PruneKindBackups(ctx context.Context, runner git.Runner, kind, branch string, maxAge time.Duration, keepRecent int) int {
	return pruneBackupRefs(ctx, runner, time.Now, kind, branch, maxAge, keepRecent)
}

// pruneBackupRefs deletes BranchFF backup refs for (kind, branch) that are both
// beyond the keepRecent newest AND older than maxAge — the same conservative
// policy git.PruneBackups applies to refs/gk/backup/*, but for the
// kind-namespaced refs/gk/<kind>-backup/<branch>/<unix> family BranchFF writes.
// Best-effort: any enumeration/deletion error is swallowed and reported as 0.
func pruneBackupRefs(ctx context.Context, runner git.Runner, now func() time.Time, kind, branch string, maxAge time.Duration, keepRecent int) int {
	prefix := fmt.Sprintf("refs/gk/%s-backup/%s/", kind, SanitizeBranchSegment(branch))
	out, _, err := runner.Run(ctx, "for-each-ref", "--format=%(refname)", prefix+"*")
	if err != nil {
		return 0
	}

	type entry struct {
		ref string
		ts  int64
	}
	var entries []entry
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		ts, perr := strconv.ParseInt(strings.TrimPrefix(line, prefix), 10, 64)
		if perr != nil {
			continue
		}
		entries = append(entries, entry{ref: line, ts: ts})
	}
	if len(entries) == 0 {
		return 0
	}

	// Newest first, so the first keepRecent entries are the ones to preserve.
	sort.Slice(entries, func(i, j int) bool { return entries[i].ts > entries[j].ts })

	cutoff := now().Add(-maxAge).Unix()
	deleted := 0
	for i, e := range entries {
		if i < keepRecent || e.ts >= cutoff {
			continue
		}
		if _, _, derr := runner.Run(ctx, "update-ref", "-d", e.ref); derr == nil {
			deleted++
		}
	}
	return deleted
}

// maxBackupNames bounds the search for a free backup name. Each taken name is
// another move of the same branch name within as many seconds.
const maxBackupNames = 30

// createBackupRef creates a backup ref for branch at sha and returns its name.
// The name has one-second resolution, and "feat/a" and "feat-a" share it, so a
// name can be taken already. The ref is created only if it does not exist, and
// a taken name moves on to the next second. The caller therefore owns the ref
// that it gets, and can delete it without deleting the backup of another run.
func createBackupRef(ctx context.Context, runner git.Runner, kind, branch, sha string, at time.Time) (string, error) {
	for i := 0; i < maxBackupNames; i++ {
		ref := BackupRefName(kind, branch, at.Add(time.Duration(i)*time.Second))
		// The empty old value makes update-ref fail when the ref exists.
		_, stderr, err := runner.Run(ctx, "update-ref", ref, sha, "")
		if err == nil {
			return ref, nil
		}
		if _, _, verr := runner.Run(ctx, "rev-parse", "--verify", "--quiet", ref); verr != nil {
			return "", fmt.Errorf("backup %s: %s: %w", ref, strings.TrimSpace(string(stderr)), err)
		}
	}
	return "", fmt.Errorf("backup of %s: the names of the next %d seconds are all taken", branch, maxBackupNames)
}

// BranchUse says how a worktree uses a branch whose ref must therefore not move.
type BranchUse struct {
	Op   string // "rebase" or "bisect" when one is unfinished; "" for a checkout
	Path string // the worktree
	Tip  string // for a rebase, the commit that the branch pointed at when it began
}

func (u BranchUse) String() string {
	if u.Op == "" {
		return "checked out in " + u.Path
	}
	return fmt.Sprintf("in use by an unfinished %s in %s", u.Op, u.Path)
}

// FindBranchUse returns the worktree that uses branch, or nil when none does.
// Ask it before MoveBranch, which every move of a local branch ref goes through. `git worktree list`
// shows only a checkout: a worktree that is in the middle of a rebase or a
// bisect is listed as detached, so those are looked up separately.
func FindBranchUse(ctx context.Context, runner git.Runner, branch string) (*BranchUse, error) {
	out, stderr, err := runner.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("worktree list: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	target := "refs/heads/" + branch
	mainPath, curPath := "", ""
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			curPath = strings.TrimPrefix(line, "worktree ")
			if mainPath == "" {
				mainPath = curPath
			}
		case strings.HasPrefix(line, "branch "):
			if strings.TrimPrefix(line, "branch ") == target {
				return &BranchUse{Path: curPath}, nil
			}
		}
	}

	out, stderr, err = runner.Run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, fmt.Errorf("git common dir: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	// Only the newline: the path itself can end in a space.
	commonDir := strings.TrimSuffix(string(out), "\n")
	if commonDir == "" {
		return nil, fmt.Errorf("git common dir: empty answer")
	}
	hold, err := gitstate.FindBranchHold(commonDir, branch)
	if err != nil {
		return nil, fmt.Errorf("read the operation state: %w", err)
	}
	if hold == nil {
		return nil, nil
	}
	path := hold.Worktree
	if path == "" {
		path = mainPath
	}
	return &BranchUse{Op: hold.Op, Path: path, Tip: hold.Tip}, nil
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}
