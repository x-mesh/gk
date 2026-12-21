package cli

import (
	"context"

	"github.com/x-mesh/gk/internal/branchparent"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
)

// branchCleanPRSource opens the merged-PR lookup of gk branch clean. Tests
// replace it to avoid GitHub.
var branchCleanPRSource = githubPRSource

// branchCleanMergeTargets returns the refs gk branch clean also counts a
// branch as merged into, the same ones gk worktree cleanup uses: the branch's
// explicit gk-parent, and the base of each of its merged pull requests, read
// as <remote>/<base>, else the local branch. The cleaner still proves the
// merge with the ancestor and content tests; a target only names where to
// look.
//
// A repository whose remote is not on GitHub has no pull requests to read,
// so its branches get only the gk-parent target, without a warning. A failed
// request returns the error with the targets found so far.
func branchCleanMergeTargets(ctx context.Context, runner git.Runner, cfg *config.Config, source prSourceFunc) func(context.Context, string) ([]string, error) {
	remote := "origin"
	if cfg != nil && cfg.Remote != "" {
		remote = cfg.Remote
	}
	parents := branchparent.NewConfig(git.NewClient(runner))
	var lookup prBaseLookup
	if source != nil {
		if l, err := source(ctx, runner, cfg); err == nil {
			lookup = l
		}
	}
	return func(ctx context.Context, branch string) ([]string, error) {
		var targets []string
		if p, err := parents.GetParent(ctx, branch); err == nil && p != "" && git.RefExists(ctx, runner, "refs/heads/"+p) {
			targets = append(targets, p)
		}
		if lookup == nil {
			return targets, nil
		}
		bases, err := lookup(ctx, branch)
		for _, b := range bases {
			if b == branch {
				continue
			}
			if ref := prBaseRef(ctx, runner, remote, b); ref != "" {
				targets = append(targets, ref)
			}
		}
		return targets, err
	}
}
