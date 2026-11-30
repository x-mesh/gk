package branchclean

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// squashMergeFixture builds the exact GitHub "Squash & Merge" shape: a
// two-commit branch whose combined diff lands on main as ONE commit. The
// squashed commit's patch-id matches neither original, so git cherry sees
// only `+` lines.
func squashMergeFixture(t *testing.T) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("base.txt", "base")
	repo.Commit("base")
	repo.CreateBranch("feat/sq")
	repo.WriteFile("f1.txt", "one")
	repo.Commit("c1")
	repo.WriteFile("f2.txt", "two")
	repo.Commit("c2")
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat/sq")
	repo.RunGit("commit", "-m", "feat: squashed")
	return repo
}

// The multi-commit squash is the case the content check exists for. The test
// first proves the premise — cherry alone does NOT see it — so a future git
// that starts seeing it would surface here as "the fallback is redundant",
// not as silent dead code.
func TestDetectSquashMerged_RealMultiCommitSquash(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := squashMergeFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()

	cherryOut, _, err := runner.Run(ctx, "cherry", "main", "feat/sq")
	if err != nil {
		t.Fatal(err)
	}
	if allApplied, _, _ := ParseCherryOutput(string(cherryOut)); allApplied {
		t.Fatalf("premise broken: cherry already detects the squash (%q) — is the content check still needed?", cherryOut)
	}

	d := &SquashDetector{Runner: runner}
	squashed, ambig, warnings := d.DetectSquashMerged(ctx, []string{"feat/sq"}, "main", nil)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if len(squashed) != 1 || squashed[0] != "feat/sq" {
		t.Fatalf("squashed = %v (ambiguous %v) — the content check must catch the multi-commit squash cherry misses", squashed, ambig)
	}

	// The other direction: new work on the branch AFTER the squash must keep
	// it out of the candidates — its tree now differs from main's.
	repo.Checkout("feat/sq")
	repo.WriteFile("f3.txt", "three")
	repo.Commit("c3")
	repo.Checkout("main")
	squashed2, ambig2, _ := d.DetectSquashMerged(ctx, []string{"feat/sq"}, "main", nil)
	if len(squashed2) != 0 || len(ambig2) != 0 {
		t.Fatalf("post-squash new work must stay undetected: squashed=%v ambiguous=%v", squashed2, ambig2)
	}
}

// End to end through the cleaner: a squash-merged candidate deletes with -D
// and WITHOUT --force — `git branch -d` refuses non-ancestors, and requiring
// --force would also surface protected branches, the wrong price to pay.
func TestCleanerRun_DeletesSquashMergedWithoutForce(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := squashMergeFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	c := &Cleaner{Runner: runner, Client: git.NewClient(runner)}

	res, err := c.Run(context.Background(), CleanOptions{
		SquashMerged: true,
		Yes:          true,
		NoAI:         true,
		BaseBranch:   "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || res.Deleted[0] != "feat/sq" {
		t.Fatalf("deleted = %v, failed = %v — squash-merged must delete without --force", res.Deleted, res.Failed)
	}
	if out := strings.TrimSpace(repo.RunGit("branch", "--list", "feat/sq")); out != "" {
		t.Fatalf("feat/sq still exists after clean: %q", out)
	}
}

// squashThenBaseMovesFixture is the shape merge-tree cannot see: the branch
// is squash-merged, and the base then changes the same line again (a later
// PR or a release commit editing CHANGELOG.md). Merging the branch now
// conflicts, but its whole change is already in the base as one commit.
func squashThenBaseMovesFixture(t *testing.T) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n")
	repo.Commit("base")
	repo.CreateBranch("feat/sq")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n")
	repo.Commit("c1")
	repo.WriteFile("f.txt", "f\n")
	repo.Commit("c2")
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat/sq")
	repo.RunGit("commit", "-m", "feat: squashed")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n## 1.0\n\n- one\n- two, released\n")
	repo.Commit("release")
	return repo
}

func TestDetectSquashMerged_PatchIDAfterBaseMoved(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := squashThenBaseMovesFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	baseTree := strings.TrimSpace(repo.RunGit("rev-parse", "main^{tree}"))
	if ok, _ := effectivelyMergedTree(ctx, runner, baseTree, "main", "feat/sq"); ok {
		// The premise: the content check alone misses this shape.
		t.Fatal("premise broken: merge-tree already sees the squash after the base moved")
	}
	before := looseObjects(t, repo)
	if ok, err := patchIDMerged(ctx, runner, "main", "feat/sq"); !ok || err != nil {
		t.Fatalf("patchIDMerged = %v, %v", ok, err)
	}
	if after := looseObjects(t, repo); after != before {
		t.Errorf("the patch-id check wrote objects: %s -> %s", before, after)
	}

	d := &SquashDetector{Runner: runner}
	squashed, _, warnings := d.DetectSquashMerged(ctx, []string{"feat/sq"}, "main", nil)
	if len(warnings) != 0 || len(squashed) != 1 {
		t.Fatalf("squashed = %v, warnings %v — the patch-id check must catch it", squashed, warnings)
	}
	if set := EffectivelyMergedSet(ctx, runner, "main", []string{"feat/sq"}); !set["feat/sq"] {
		t.Errorf("EffectivelyMergedSet disagrees with the cleaner: %v", set)
	}
	if ok, err := EffectivelyMerged(ctx, runner, "main", "feat/sq"); !ok || err != nil {
		t.Errorf("EffectivelyMerged = %v, %v", ok, err)
	}
}

func TestDetectSquashMerged_PatchIDNegatives(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	ctx := context.Background()
	t.Run("new work after the squash", func(t *testing.T) {
		repo := squashThenBaseMovesFixture(t)
		repo.Checkout("feat/sq")
		repo.WriteFile("g.txt", "g\n")
		repo.Commit("c3")
		repo.Checkout("main")
		if got := EffectivelyMergedSet(ctx, &git.ExecRunner{Dir: repo.Dir}, "main", []string{"feat/sq"}); got["feat/sq"] {
			t.Error("a branch with work past the squash is reported merged")
		}
	})
	t.Run("the squash changed the content", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("a.txt", "a\n")
		repo.Commit("base")
		repo.CreateBranch("feat/sq")
		repo.WriteFile("a.txt", "a\nb\n")
		repo.Commit("c1")
		repo.Checkout("main")
		repo.WriteFile("a.txt", "a\nb, edited while merging\n")
		repo.Commit("feat: squashed with an edit")
		if got := EffectivelyMergedSet(ctx, &git.ExecRunner{Dir: repo.Dir}, "main", []string{"feat/sq"}); got["feat/sq"] {
			t.Error("a branch whose change differs from the base commit is reported merged")
		}
	})
	t.Run("changes that cancel out", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("a.txt", "a\n")
		repo.Commit("base")
		repo.CreateBranch("feat/noop")
		repo.WriteFile("a.txt", "x\n")
		repo.Commit("change")
		repo.WriteFile("a.txt", "a\n")
		repo.Commit("revert")
		repo.Checkout("main")
		repo.WriteFile("a.txt", "a\nmain moves\n")
		repo.Commit("main moves")
		// A net-zero branch is the content check's business: the patch-id
		// check must not match an empty diff to anything.
		if ok, _ := patchIDMerged(ctx, &git.ExecRunner{Dir: repo.Dir}, "main", "feat/noop"); ok {
			t.Error("an empty cumulative diff matched a base commit")
		}
	})
}

func looseObjects(t *testing.T, repo *testutil.Repo) string {
	t.Helper()
	for _, l := range strings.Split(repo.RunGit("count-objects", "-v"), "\n") {
		if strings.HasPrefix(l, "count:") {
			return l
		}
	}
	return ""
}

// A PR squash-merged from the first two of three local commits: base holds
// the first two by content although no commit of the branch is reachable
// from it, and git cherry sees all three as unapplied.
func TestMergedPrefix_RealSquash(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("base.txt", "base")
	repo.Commit("base")
	repo.CreateBranch("feat")
	for _, f := range []string{"f1.txt", "f2.txt", "f3.txt"} {
		repo.WriteFile(f, f)
		repo.Commit(f)
	}
	repo.Checkout("main")
	repo.WriteFile("other.txt", "other")
	repo.Commit("other")
	repo.RunGit("merge", "--squash", "feat~1")
	repo.RunGit("commit", "-m", "feat: squashed first two")

	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	commits := strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat"))
	if len(commits) != 3 {
		t.Fatalf("main..feat = %v, want 3 commits", commits)
	}
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 2 {
		t.Fatalf("MergedPrefix = %d, checked %v, %v; want 2", got, checked, err)
	}

	repo.RunGit("merge", "--squash", "feat")
	repo.RunGit("commit", "-m", "feat: squashed the rest")
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 3 {
		t.Fatalf("after the rest is squashed: MergedPrefix = %d, checked %v, %v; want 3", got, checked, err)
	}
}

// The squashed commits edit one line three times, and more local commits
// follow. A merge of the first commit alone into base conflicts with the
// value the squash left, so that commit does not look held on its own: base
// holds the first three as one state, not each of them. The count is 3.
func TestMergedPrefix_SquashOfOverlappingCommits(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("v.txt", "v=0\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	for _, v := range []string{"v=1\n", "v=2\n", "v=3\n"} {
		repo.WriteFile("v.txt", v)
		repo.Commit("set " + strings.TrimSpace(v))
	}
	for _, f := range []string{"f4.txt", "f5.txt", "f6.txt", "f7.txt"} {
		repo.WriteFile(f, f)
		repo.Commit(f)
	}
	repo.Checkout("main")
	repo.WriteFile("other.txt", "other")
	repo.Commit("other")
	repo.RunGit("merge", "--squash", "feat~4")
	repo.RunGit("commit", "-m", "feat: squashed the three edits of v")

	runner := &git.ExecRunner{Dir: repo.Dir}
	commits := strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat"))
	if len(commits) != 7 {
		t.Fatalf("main..feat = %v, want 7 commits", commits)
	}
	if got, checked, err := MergedPrefix(context.Background(), runner, "main", commits); err != nil || !checked || got != 3 {
		t.Fatalf("MergedPrefix = %d, checked %v, %v; want 3", got, checked, err)
	}
}

// The base changed the same line again after the squash: a release commit
// that edits CHANGELOG.md, as every release of a project with a changelog
// does. A merge of any local commit into base now conflicts, and base still
// holds them. The verdict has to be the one that branch clean deletes on.
func TestMergedPrefix_BaseMovedAfterTheSquash(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	ctx := context.Background()

	// Every local commit is in the squash.
	repo := squashThenBaseMovesFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	commits := strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat/sq"))
	if len(commits) != 2 {
		t.Fatalf("main..feat/sq = %v, want 2 commits", commits)
	}
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 2 {
		t.Fatalf("all squashed: MergedPrefix = %d, checked %v, %v; want 2", got, checked, err)
	}

	// The squash is of the first two commits, and three local commits follow.
	repo = testutil.NewRepo(t)
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n")
	repo.Commit("c1")
	repo.WriteFile("f.txt", "f\n")
	repo.Commit("c2")
	for _, f := range []string{"g.txt", "h.txt", "i.txt"} {
		repo.WriteFile(f, f)
		repo.Commit(f)
	}
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat~3")
	repo.RunGit("commit", "-m", "feat: squashed the first two")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n## 1.0\n\n- one\n- two, released\n")
	repo.Commit("release")
	runner = &git.ExecRunner{Dir: repo.Dir}
	commits = strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat"))
	if len(commits) != 5 {
		t.Fatalf("main..feat = %v, want 5 commits", commits)
	}
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 2 {
		t.Fatalf("first two squashed: MergedPrefix = %d, checked %v, %v; want 2", got, checked, err)
	}
}

// An older commit merges into base with no change, and a newer one that base
// also holds conflicts, because base changed its lines after the squash. The
// newer one gives the count: the walk does not stop at the first commit that
// merges clean when a commit after it is held by patch-id.
func TestMergedPrefix_NewerCommitHeldByPatchID(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	repo.WriteFile("f.txt", "f\n")
	repo.Commit("c1") // base holds this one whatever the changelog does
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n")
	repo.Commit("c2")
	repo.WriteFile("g.txt", "g\n")
	repo.Commit("c3") // not in the squash
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat~1")
	repo.RunGit("commit", "-m", "feat: squashed c1 and c2")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n## 1.0\n\n- one\n- two, released\n")
	repo.Commit("release")

	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	commits := strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat"))
	if len(commits) != 3 {
		t.Fatalf("main..feat = %v, want 3 commits", commits)
	}
	// The premise: c1 alone merges clean, and c2 does not.
	baseTree := strings.TrimSpace(repo.RunGit("rev-parse", "main^{tree}"))
	if ok, _ := effectivelyMergedTree(ctx, runner, baseTree, "main", commits[0]); !ok {
		t.Fatal("premise broken: c1 does not merge clean into main")
	}
	if ok, conflict, _ := mergeTreeVerdict(ctx, runner, baseTree, "main", commits[1]); ok || !conflict {
		t.Fatalf("premise broken: the merge of c2 is ok=%v conflict=%v, want a conflict", ok, conflict)
	}
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 2 {
		t.Fatalf("MergedPrefix = %d, checked %v, %v; want 2", got, checked, err)
	}
}

// olderSquashFixture: c1 and c2 were squashed into main, c3 was not, and a
// release changed the changelog after the squash, so every local commit
// conflicts with main and only patch-id can tell what main holds.
func olderSquashFixture(t *testing.T) (*testutil.Repo, []string) {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n")
	repo.Commit("c1")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n- three\n")
	repo.Commit("c2")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n- three\n- four\n")
	repo.Commit("c3") // not in the squash
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat~1")
	repo.RunGit("commit", "-m", "feat: squashed c1 and c2")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n## 1.0\n\n- one\n- two\n- three, released\n")
	repo.Commit("release")
	commits := strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat"))
	if len(commits) != 3 {
		t.Fatalf("main..feat = %v, want 3 commits", commits)
	}
	return repo, commits
}

// The newest commit conflicts and its change is not in main; an older one
// conflicts and is. The count comes from the pass over the older commits.
func TestMergedPrefix_OlderCommitHeldByPatchID(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	ctx := context.Background()
	repo, commits := olderSquashFixture(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	baseTree := strings.TrimSpace(repo.RunGit("rev-parse", "main^{tree}"))
	for i, c := range commits {
		if ok, conflict, _ := mergeTreeVerdict(ctx, runner, baseTree, "main", c); ok || !conflict {
			t.Fatalf("premise broken: the merge of c%d is ok=%v conflict=%v, want a conflict", i+1, ok, conflict)
		}
	}
	if ok, _ := patchIDMerged(ctx, runner, "main", commits[2]); ok {
		t.Fatal("premise broken: the change up to c3 matches main by patch-id")
	}
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 2 {
		t.Fatalf("MergedPrefix = %d, checked %v, %v; want 2", got, checked, err)
	}
}

// failingRunner fails the git calls whose arguments are in fail.
type failingRunner struct {
	*git.ExecRunner
	fail map[string]bool
}

func (r failingRunner) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if r.fail[strings.Join(args, " ")] {
		return nil, nil, fmt.Errorf("boom")
	}
	return r.ExecRunner.Run(ctx, args...)
}

// A check of the older commits that fails is an error, not "not held".
func TestMergedPrefix_OlderPatchIDCheckFails(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo, commits := olderSquashFixture(t)
	runner := failingRunner{&git.ExecRunner{Dir: repo.Dir}, map[string]bool{"merge-base main " + commits[1]: true}}
	if got, checked, err := MergedPrefix(context.Background(), runner, "main", commits); err == nil {
		t.Fatalf("MergedPrefix = %d, checked %v; want the error of the check", got, checked)
	}
}

// The patch-id of a commit is of the whole change up to it, not of the commit
// alone. main took the change of c2 without c1, which adds a file, and then
// changed the line again: the merge of c2 conflicts and c2 alone is in main,
// but c1 is not, so main holds no commit.
func TestMergedPrefix_NewestPatchAloneIsNotHeld(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	ctx := context.Background()
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	repo.WriteFile("a.txt", "1 local\n2\n3\n4\n5\n6\n7\n8\n")
	repo.WriteFile("b.txt", "b\n")
	repo.Commit("c1")
	repo.WriteFile("a.txt", "1 local\n2\n3\n4\n5\n6\n7\n8 again\n")
	repo.Commit("c2")
	repo.Checkout("main")
	repo.WriteFile("a.txt", "1\n2\n3\n4\n5\n6\n7\n8 again\n")
	repo.Commit("the change of c2 alone")
	repo.WriteFile("a.txt", "1\n2\n3\n4\n5\n6\n7\n8 once more\n")
	repo.Commit("changed again")

	runner := &git.ExecRunner{Dir: repo.Dir}
	commits := strings.Fields(repo.RunGit("rev-list", "--reverse", "main..feat"))
	if len(commits) != 2 {
		t.Fatalf("main..feat = %v, want 2 commits", commits)
	}
	baseTree := strings.TrimSpace(repo.RunGit("rev-parse", "main^{tree}"))
	if ok, conflict, _ := mergeTreeVerdict(ctx, runner, baseTree, "main", commits[1]); ok || !conflict {
		t.Fatalf("premise broken: the merge of c2 is ok=%v conflict=%v, want a conflict", ok, conflict)
	}
	if got, checked, err := MergedPrefix(ctx, runner, "main", commits); err != nil || !checked || got != 0 {
		t.Fatalf("MergedPrefix = %d, checked %v, %v; want 0", got, checked, err)
	}
}
