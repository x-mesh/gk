package branchclean

import (
	"context"
	"fmt"
	"sync"

	"github.com/x-mesh/gk/internal/git"
)

// targetCheckWorkers bounds the branches checked against their merge targets
// at once; each check may wait on a GitHub request.
const targetCheckWorkers = 8

// addTargetMerged checks each local branch that is not yet known to be merged
// against the refs opts.MergeTargets names for it, and records the ones whose
// work is in such a ref as merged (ancestor) or squash-merged (content test).
// A stale or gone entry of a merged branch becomes merged, so the delete step
// re-checks its target.
func (c *Cleaner) addTargetMerged(ctx context.Context, entries []BranchEntry, opts CleanOptions, base string, protected map[string]bool) []BranchEntry {
	known := make(map[string]int, len(entries))
	for i, e := range entries {
		if !e.IsRemote {
			known[e.Name] = i
		}
	}
	var branches []string
	for _, name := range listBranchNames(ctx, c.Runner) {
		if protected[name] || name == base {
			continue
		}
		if i, ok := known[name]; ok && (entries[i].Status == StatusMerged || entries[i].Status == StatusSquashMerged) {
			continue
		}
		branches = append(branches, name)
	}
	if len(branches) == 0 {
		return entries
	}

	type verdict struct {
		status BranchStatus
		target string
		err    error
	}
	verdicts := make([]verdict, len(branches))
	sem := make(chan struct{}, targetCheckWorkers)
	var wg sync.WaitGroup
	for i, name := range branches {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			targets, err := opts.MergeTargets(ctx, name)
			verdicts[i].err = err
			for _, t := range targets {
				if t == "" || t == name || t == base {
					continue
				}
				if status, ok := mergedInto(ctx, c.Runner, name, t); ok {
					verdicts[i].status, verdicts[i].target = status, t
					return
				}
			}
		}(i, name)
	}
	wg.Wait()

	var firstErr error
	failed := 0
	wt := worktreeBranches(ctx, c.Runner)
	for i, v := range verdicts {
		if v.err != nil {
			failed++
			if firstErr == nil {
				firstErr = v.err
			}
		}
		if v.status == "" {
			continue
		}
		name := branches[i]
		if j, ok := known[name]; ok {
			entries[j].Status, entries[j].Target = v.status, v.target
			continue
		}
		entries = append(entries, BranchEntry{
			Name:     name,
			Status:   v.status,
			Target:   v.target,
			Worktree: wt[name],
		})
	}
	if failed > 0 && c.Stderr != nil {
		fmt.Fprintf(c.Stderr, "warning: merge targets of %d branch(es) not fully checked: %v\n", failed, firstErr)
	}
	return entries
}

// mergedInto reports how branch's work is in ref: merged when branch is an
// ancestor of ref, squash-merged when merging it into ref changes nothing.
// Check errors count as not merged, which keeps the branch.
func mergedInto(ctx context.Context, r git.Runner, branch, ref string) (BranchStatus, bool) {
	if _, _, err := r.Run(ctx, "merge-base", "--is-ancestor", branch, ref); err == nil {
		return StatusMerged, true
	}
	if ok, _ := EffectivelyMerged(ctx, r, ref, branch); ok {
		return StatusSquashMerged, true
	}
	return "", false
}

// DeleteFlag returns the git branch flag for deleting a local candidate.
//
// git branch -d judges a branch against its upstream, or HEAD when it has
// none, not against the ref the cleaner proved it merged into. A stacked
// branch whose upstream is its parent feature branch is refused even though
// its work is in the base. A squash-merged candidate is never an ancestor,
// so -d always refuses it. So a merged or squash-merged candidate is checked
// again against its target (Target, else base) right before deletion and
// deleted with -D when the check passes: the branch or the target can move
// between collection and deletion. Anything else keeps -d, unless force asks
// for -D.
func DeleteFlag(ctx context.Context, r git.Runner, c CleanCandidate, base string, force bool) string {
	if force {
		return "-D"
	}
	switch c.Status {
	case StatusMerged, StatusSquashMerged:
		target := c.Target
		if target == "" {
			target = base
		}
		if target == "" {
			return "-d"
		}
		if _, ok := mergedInto(ctx, r, c.Name, target); ok {
			return "-D"
		}
	}
	return "-d"
}
