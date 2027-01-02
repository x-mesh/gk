package gitsafe

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-mesh/gk/internal/git"
)

// MoveBranch moves refs/heads/<branch> from oldSHA to newSHA, both full SHAs,
// with a compare-and-swap. Call it only after FindBranchUse found no use.
//
// A worktree can take the branch between that check and the move, so MoveBranch
// looks again afterwards. It undoes the move and returns the use when the
// worktree took the old tip. A worktree that took the new tip is consistent,
// and undoing the move would break it.
//
// One case stays undetected: git puts HEAD on the branch only at the end of a
// `git checkout` or `git switch`, so a checkout that is still writing files is
// not visible to either check.
//
// moved says where the branch is when err is not nil: true means at newSHA.
func MoveBranch(ctx context.Context, runner git.Runner, reason, branch, newSHA, oldSHA string) (use *BranchUse, moved bool, err error) {
	ref := "refs/heads/" + branch
	if _, stderr, err := runner.Run(ctx, "update-ref", "-m", reason, ref, newSHA, oldSHA); err != nil {
		return nil, false, fmt.Errorf("update-ref %s: %s: %w", branch, strings.TrimSpace(string(stderr)), err)
	}

	// An interrupt must not stop between the move and its undo.
	ctx = context.WithoutCancel(ctx)
	use, err = FindBranchUse(ctx, runner, branch)
	if err == nil {
		if use == nil {
			return nil, true, nil
		}
		tookNew, terr := tookNewTip(ctx, runner, use, newSHA, oldSHA)
		if terr != nil {
			return nil, true, fmt.Errorf("%s moved from %s to %s while it was %s: %w; check git status there",
				branch, shortSHA(oldSHA), shortSHA(newSHA), use, terr)
		}
		if tookNew {
			return nil, true, nil
		}
	}

	if _, stderr, uerr := runner.Run(ctx, "update-ref", "-m", reason+" (undone)", ref, oldSHA, newSHA); uerr != nil {
		cause := fmt.Sprintf("it is %s", use)
		if err != nil {
			cause = err.Error()
		}
		return nil, true, fmt.Errorf("%s moved from %s to %s and could not be moved back (%s): %s: %w",
			branch, shortSHA(oldSHA), shortSHA(newSHA), cause, strings.TrimSpace(string(stderr)), uerr)
	}
	if err != nil {
		return nil, false, fmt.Errorf("check the worktrees of %s after the move: %w", branch, err)
	}
	return use, false, nil
}

// tookNewTip reports whether the worktree started to use the branch at newSHA
// rather than at oldSHA.
func tookNewTip(ctx context.Context, runner git.Runner, use *BranchUse, newSHA, oldSHA string) (bool, error) {
	tip := use.Tip
	switch use.Op {
	case "bisect":
		// It only checks the branch out by name when it ends.
		return true, nil
	case "":
		// The index holds the tree that was checked out. Ask for the new one
		// first: when both trees are equal, the worktree is consistent.
		for _, sha := range []string{newSHA, oldSHA} {
			_, stderr, err := runner.Run(ctx, "-C", use.Path, "diff-index", "--cached", "--quiet", sha, "--")
			if err == nil {
				return sha == newSHA, nil
			}
			if !git.IsExitCode(err, 1) {
				return false, fmt.Errorf("read its index: %s: %w", strings.TrimSpace(string(stderr)), err)
			}
		}
		// Neither: changes are staged, or `git worktree add` has not written the
		// index yet. The newest HEAD reflog entry names the tip it took.
		out, stderr, err := runner.Run(ctx, "-C", use.Path, "reflog", "-1", "--format=%H", "HEAD")
		if err != nil {
			return false, fmt.Errorf("read its reflog: %s: %w", strings.TrimSpace(string(stderr)), err)
		}
		tip = strings.TrimSpace(string(out))
	}
	switch tip {
	case newSHA:
		return true, nil
	case oldSHA:
		return false, nil
	}
	return false, fmt.Errorf("cannot tell which commit it started from")
}
