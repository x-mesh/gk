package branchclean

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// developFlowFixture is the develop → main flow: feat/landed and the squash of
// feat/squashed are in develop, feat/open is in neither, and main has none of
// them.
func developFlowFixture(t *testing.T) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("dev.txt", "d\n")
	repo.Commit("develop work")

	repo.CreateBranch("feat/landed")
	repo.WriteFile("landed.txt", "l\n")
	repo.Commit("landed work")
	repo.Checkout("develop")
	repo.RunGit("merge", "--no-ff", "-m", "merge feat/landed", "feat/landed")

	repo.CreateBranch("feat/squashed")
	repo.WriteFile("s1.txt", "1\n")
	repo.Commit("s1")
	repo.WriteFile("s2.txt", "2\n")
	repo.Commit("s2")
	repo.Checkout("develop")
	repo.RunGit("merge", "--squash", "feat/squashed")
	repo.RunGit("commit", "-m", "feat: squashed")

	repo.CreateBranch("feat/open")
	repo.WriteFile("open.txt", "o\n")
	repo.Commit("open work")
	repo.Checkout("main")
	return repo
}

func candidateFor(t *testing.T, cands []CleanCandidate, name string) (CleanCandidate, bool) {
	t.Helper()
	for _, c := range cands {
		if c.Name == name {
			return c, true
		}
	}
	return CleanCandidate{}, false
}

// A branch merged into a target the callback names, not into the base, is a
// candidate with that target, as merged or squash-merged; a branch in no
// target stays out.
func TestCleanerRun_MergeTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := developFlowFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	c := &Cleaner{Runner: runner, Client: git.NewClient(runner)}
	targets := func(context.Context, string) ([]string, error) { return []string{"develop"}, nil }

	res, err := c.Run(context.Background(), CleanOptions{
		DryRun: true, NoAI: true, BaseBranch: "main", MergeTargets: targets,
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]BranchStatus{"feat/landed": StatusMerged, "feat/squashed": StatusSquashMerged} {
		got, ok := candidateFor(t, res.DryRun, name)
		if !ok || got.Status != want || got.Target != "develop" || !got.Selected {
			t.Errorf("%s: want a selected %s candidate with target develop, got %+v (found %v)", name, want, got, ok)
		}
	}
	if got, ok := candidateFor(t, res.DryRun, "feat/open"); ok {
		t.Errorf("feat/open is in no target but became a candidate: %+v", got)
	}

	res, err = c.Run(context.Background(), CleanOptions{
		Yes: true, NoAI: true, BaseBranch: "main", MergeTargets: targets,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 || len(res.Deleted) != 2 {
		t.Fatalf("want feat/landed and feat/squashed deleted, got deleted=%v failed=%v", res.Deleted, res.Failed)
	}
	if out := strings.TrimSpace(repo.RunGit("branch", "--list", "feat/open")); out == "" {
		t.Fatal("feat/open was deleted")
	}
}

// Without MergeTargets the base stays the only target: nothing merged into
// develop alone is a candidate.
func TestCleanerRun_NoMergeTargetsJudgesBaseOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := developFlowFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	c := &Cleaner{Runner: runner, Client: git.NewClient(runner)}
	res, err := c.Run(context.Background(), CleanOptions{DryRun: true, NoAI: true, BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"feat/landed", "feat/squashed", "feat/open"} {
		if got, ok := candidateFor(t, res.DryRun, name); ok {
			t.Errorf("%s became a candidate without merge targets: %+v", name, got)
		}
	}
}

// A failed target lookup warns once and keeps the targets it returned.
func TestCleanerRun_MergeTargetsErrorWarns(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := developFlowFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	var stderr bytes.Buffer
	c := &Cleaner{Runner: runner, Client: git.NewClient(runner), Stderr: &stderr}
	targets := func(_ context.Context, branch string) ([]string, error) {
		if branch == "feat/landed" {
			return []string{"develop"}, errors.New("rate limited")
		}
		return nil, errors.New("rate limited")
	}
	res, err := c.Run(context.Background(), CleanOptions{DryRun: true, NoAI: true, BaseBranch: "main", MergeTargets: targets})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := candidateFor(t, res.DryRun, "feat/landed"); !ok {
		t.Error("feat/landed: the target returned with the error was not used")
	}
	if n := strings.Count(stderr.String(), "warning: merge targets"); n != 1 || !strings.Contains(stderr.String(), "rate limited") {
		t.Errorf("want one warning naming the error, got %q", stderr.String())
	}
}

// A stacked branch tracks its parent feature branch, which does not hold the
// branch's own commits, so git branch -d refuses it although its work is in
// the base. The cleaner proves the merge into the base and deletes it with -D,
// without --force.
func TestCleanerRun_DeletesMergedBranchWhoseUpstreamLacksIt(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("feat/a")
	repo.WriteFile("a.txt", "a\n")
	repo.Commit("a")
	repo.CreateBranch("feat/b")
	repo.WriteFile("b.txt", "b\n")
	repo.Commit("b")
	repo.Checkout("main")
	repo.RunGit("merge", "--no-ff", "-m", "merge feat/b", "feat/b")
	repo.RunGit("config", "branch.feat/b.remote", ".")
	repo.RunGit("config", "branch.feat/b.merge", "refs/heads/feat/a")

	runner := &git.ExecRunner{Dir: repo.Dir}
	// Premise: a copy of feat/b with the same upstream is refused by -d.
	repo.RunGit("branch", "probe", "feat/b")
	repo.RunGit("config", "branch.probe.remote", ".")
	repo.RunGit("config", "branch.probe.merge", "refs/heads/feat/a")
	if _, _, err := runner.Run(context.Background(), "branch", "-d", "probe"); err == nil {
		t.Fatal("premise broken: git branch -d deleted a branch its upstream lacks")
	}
	repo.RunGit("branch", "-D", "probe")

	c := &Cleaner{Runner: runner, Client: git.NewClient(runner)}
	res, err := c.Run(context.Background(), CleanOptions{Yes: true, NoAI: true, BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("delete failed: %v", res.Failed)
	}
	if out := strings.TrimSpace(repo.RunGit("branch", "--list", "feat/b")); out != "" {
		t.Fatalf("feat/b still exists: %q (deleted %v)", out, res.Deleted)
	}
}

func TestDeleteFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := developFlowFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	cand := func(name string, status BranchStatus, target string) CleanCandidate {
		return CleanCandidate{BranchEntry: BranchEntry{Name: name, Status: status, Target: target}}
	}
	cases := []struct {
		name  string
		c     CleanCandidate
		force bool
		want  string
	}{
		{"merged into its target", cand("feat/landed", StatusMerged, "develop"), false, "-D"},
		{"target no longer holds it", cand("feat/open", StatusMerged, "develop"), false, "-d"},
		{"merged, no target, base lacks it", cand("feat/landed", StatusMerged, ""), false, "-d"},
		{"squash-merged", cand("feat/squashed", StatusSquashMerged, "develop"), false, "-D"},
		{"squash-merged, target lacks it", cand("feat/squashed", StatusSquashMerged, "main"), false, "-d"},
		{"squash-merged, no target, base lacks it", cand("feat/squashed", StatusSquashMerged, ""), false, "-d"},
		{"stale", cand("feat/open", StatusStale, ""), false, "-d"},
		{"force", cand("feat/open", StatusStale, ""), true, "-D"},
	}
	for _, tc := range cases {
		if got := DeleteFlag(ctx, runner, tc.c, "main", tc.force); got != tc.want {
			t.Errorf("%s: DeleteFlag = %s, want %s", tc.name, got, tc.want)
		}
	}

	// A branch that gains a commit after it was collected as squash-merged
	// holds work its target lacks, so it is not force-deleted.
	repo.Checkout("feat/squashed")
	repo.WriteFile("late.txt", "late\n")
	repo.Commit("late work")
	repo.Checkout("main")
	if got := DeleteFlag(ctx, runner, cand("feat/squashed", StatusSquashMerged, "develop"), "main", false); got != "-d" {
		t.Errorf("squash-merged, then moved on: DeleteFlag = %s, want -d", got)
	}
}
