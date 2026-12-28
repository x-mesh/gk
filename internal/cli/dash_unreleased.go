package cli

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
)

// dashUnreleasedGroup is the pull requests merged into one branch that no
// release holds yet. Since is the tag, or the release branch, the range starts
// after. NotFetched lists the PRs GitHub merged into the branch whose commit
// the local repository does not have: the range cannot hold them until a
// fetch, so the list without them is not the whole answer.
type dashUnreleasedGroup struct {
	Base       string
	Since      string
	Commits    int // every commit of the range, not only those of a PR
	PRs        []releasePR
	NotFetched []int
}

// collectDashUnreleased lists, for the release branch and for each base branch
// of the merged PRs, the pull requests merged into <remote>/<base> after its
// latest tag. A branch that is not the release branch also leaves out what the
// release branch holds. The branches come from the last fetch and the pull
// requests from commit subjects (see listReleasePRs), so the membership needs
// no GitHub data and does not depend on the checked-out branch.
//
// A pull request that several branches hold shows under its base on GitHub
// when that branch holds it, and under the first branch otherwise, the release
// branch first. A branch with no tag and no release branch to compare with has
// no starting point and is left out. A failed read is a note.
func collectDashUnreleased(ctx context.Context, runner git.Runner, remote, releaseBase string, merged []ghapi.DashPR) ([]dashUnreleasedGroup, []string) {
	var notes []string
	releaseBase, err := dashReleaseBase(ctx, runner, remote, releaseBase)
	if err != nil {
		notes = append(notes, "unreleased: release branch unknown (set base_branch): "+err.Error())
	}
	releaseRef := "refs/remotes/" + remote + "/" + releaseBase
	hasRelease := releaseBase != "" && refExists(ctx, runner, releaseRef)

	bases := unreleasedBases(releaseBase, merged)
	type outcome struct {
		group *dashUnreleasedGroup
		notes []string
	}
	outcomes := make([]outcome, len(bases))
	forEach(len(bases), dashForecastWorkers, func(i int) {
		notHeldBy := ""
		if bases[i] != releaseBase && hasRelease {
			notHeldBy = releaseBase
		}
		outcomes[i].group, outcomes[i].notes = unreleasedGroup(ctx, runner, remote, bases[i], notHeldBy)
	})
	var groups []dashUnreleasedGroup
	for _, o := range outcomes {
		notes = append(notes, o.notes...)
		if o.group != nil {
			groups = append(groups, *o.group)
		}
	}

	// A branch cut from another holds that branch's pull requests too.
	holds := map[string]map[int]bool{}
	owner := map[int]string{}
	for _, g := range groups {
		holds[g.Base] = map[int]bool{}
		for _, p := range g.PRs {
			holds[g.Base][p.Number] = true
			if _, ok := owner[p.Number]; !ok {
				owner[p.Number] = g.Base
			}
		}
	}
	for _, m := range merged {
		if holds[m.BaseRef][m.Number] {
			owner[m.Number] = m.BaseRef
		}
	}
	missing := missingMergeCommits(ctx, runner, merged)
	for i := range groups {
		g := &groups[i]
		kept := g.PRs[:0:0]
		for _, p := range g.PRs {
			if owner[p.Number] == g.Base {
				kept = append(kept, p)
			}
		}
		g.PRs = kept
		for _, m := range merged {
			if m.BaseRef == g.Base && missing[m.Number] {
				g.NotFetched = append(g.NotFetched, m.Number)
			}
		}
		sort.Sort(sort.Reverse(sort.IntSlice(g.NotFetched)))
	}
	return groups, notes
}

// unreleasedGroup reads the commits of <remote>/<base> after its latest tag,
// less those that <remote>/<releaseBase> holds when releaseBase is set. It
// returns nil for a branch that does not exist or has no starting point.
func unreleasedGroup(ctx context.Context, runner git.Runner, remote, base, releaseBase string) (*dashUnreleasedGroup, []string) {
	tip := "refs/remotes/" + remote + "/" + base
	if !refExists(ctx, runner, tip) {
		return nil, nil
	}
	revs := []string{tip}
	since := ""
	if out, _, err := runner.Run(ctx, "describe", "--tags", "--abbrev=0", tip); err == nil {
		if tag := strings.TrimSpace(string(out)); tag != "" {
			since = tag
			revs = append(revs, "^refs/tags/"+tag)
		}
	}
	if releaseBase != "" {
		revs = append(revs, "^refs/remotes/"+remote+"/"+releaseBase)
		if since == "" {
			since = remote + "/" + releaseBase
		}
	}
	if since == "" {
		return nil, nil
	}
	prs, err := listReleasePRs(ctx, runner, revs...)
	if err != nil {
		return nil, []string{"unreleased " + base + ": " + err.Error()}
	}
	g := &dashUnreleasedGroup{Base: base, Since: since, PRs: prs}
	out, _, err := runner.Run(ctx, append([]string{"rev-list", "--count"}, revs...)...)
	if err == nil {
		g.Commits, err = strconv.Atoi(strings.TrimSpace(string(out)))
	}
	if err != nil {
		return g, []string{"unreleased " + base + ": count commits: " + err.Error()}
	}
	return g, nil
}

// dashReleaseBase is the release branch: base when the config names one, and
// the remote's default branch otherwise. When neither is known it returns ""
// and why the default branch was not found.
func dashReleaseBase(ctx context.Context, runner git.Runner, remote, base string) (string, error) {
	if base != "" {
		return base, nil
	}
	detected, err := git.NewClient(runner).DefaultBranch(ctx, remote)
	if err != nil {
		return "", err
	}
	return detected, nil
}

// missingMergeCommits returns the numbers of the merged PRs whose merge commit
// the local repository does not have. When git cannot tell, it returns none:
// a PR is reported as not fetched only when that is known.
func missingMergeCommits(ctx context.Context, runner git.Runner, merged []ghapi.DashPR) map[int]bool {
	args := []string{"rev-list", "--no-walk", "--ignore-missing"}
	for _, m := range merged {
		if isHexOID(m.MergeOID) {
			args = append(args, m.MergeOID)
		}
	}
	if len(args) == 3 {
		return nil
	}
	out, _, err := runner.Run(ctx, args...)
	if err != nil {
		return nil
	}
	present := map[string]bool{}
	for _, line := range strings.Fields(string(out)) {
		present[line] = true
	}
	missing := map[int]bool{}
	for _, m := range merged {
		if isHexOID(m.MergeOID) && !present[m.MergeOID] {
			missing[m.Number] = true
		}
	}
	return missing
}

// isHexOID reports whether s is a full object name. The value comes from
// GitHub and goes on a git command line, so anything else is not passed.
func isHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// unreleasedBases orders the branches to scan: the release branch, then the
// base branches of the merged PRs, the one with the most PRs first.
func unreleasedBases(releaseBase string, merged []ghapi.DashPR) []string {
	count := map[string]int{}
	for _, p := range merged {
		if p.BaseRef != "" && p.BaseRef != releaseBase {
			count[p.BaseRef]++
		}
	}
	others := make([]string, 0, len(count))
	for b := range count {
		others = append(others, b)
	}
	sort.Slice(others, func(i, j int) bool {
		if count[others[i]] != count[others[j]] {
			return count[others[i]] > count[others[j]]
		}
		return others[i] < others[j]
	})
	if releaseBase == "" {
		return others
	}
	return append([]string{releaseBase}, others...)
}
