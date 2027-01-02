package gitsafe

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// fixedTime returns a stable clock so the backup ref name is deterministic.
func fixedTime() func() time.Time {
	at := time.Unix(1700000000, 0)
	return func() time.Time { return at }
}

func TestBranchFF_FastForwardsWithBackup(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "v1")
	sha1 := repo.Commit("c1")
	repo.RunGit("branch", "feature") // feature pinned at sha1
	repo.WriteFile("b.txt", "v2")
	sha2 := repo.Commit("c2") // main advances to sha2; feature behind

	runner := &git.ExecRunner{Dir: repo.Dir}
	res, err := BranchFF(context.Background(), runner, fixedTime(), "ship", "feature", sha2)
	if err != nil {
		t.Fatalf("BranchFF: %v", err)
	}
	if res.Outcome != FFOk {
		t.Fatalf("Outcome = %v, want FFOk (reason: %s)", res.Outcome, res.Reason)
	}
	if res.OldSHA != sha1 || res.NewSHA != sha2 {
		t.Errorf("Old/New = %s/%s, want %s/%s", res.OldSHA, res.NewSHA, sha1, sha2)
	}
	wantBackup := "refs/gk/ship-backup/feature/1700000000"
	if res.BackupRef != wantBackup {
		t.Errorf("BackupRef = %q, want %q", res.BackupRef, wantBackup)
	}
	// feature was actually moved to sha2 ...
	if got := repo.RunGit("rev-parse", "refs/heads/feature"); got != sha2 {
		t.Errorf("feature tip = %s, want %s", got, sha2)
	}
	// ... and the backup ref preserves the pre-move tip (recoverability).
	if got := repo.RunGit("rev-parse", wantBackup); got != sha1 {
		t.Errorf("backup ref tip = %s, want %s (pre-move sha)", got, sha1)
	}
}

func TestBranchFF_UpToDateNoBackup(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "v1")
	sha1 := repo.Commit("c1")
	repo.RunGit("branch", "feature")

	runner := &git.ExecRunner{Dir: repo.Dir}
	res, err := BranchFF(context.Background(), runner, fixedTime(), "ship", "feature", sha1)
	if err != nil {
		t.Fatalf("BranchFF: %v", err)
	}
	if res.Outcome != FFUpToDate {
		t.Fatalf("Outcome = %v, want FFUpToDate", res.Outcome)
	}
	if res.BackupRef != "" {
		t.Errorf("BackupRef = %q, want empty (nothing moved)", res.BackupRef)
	}
}

func TestBranchFF_BlockedWhenNotFastForward(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "v1")
	sha1 := repo.Commit("c1")
	repo.WriteFile("b.txt", "v2")
	sha2 := repo.Commit("c2")
	repo.RunGit("branch", "feature") // feature at sha2 (ahead of sha1)

	runner := &git.ExecRunner{Dir: repo.Dir}
	// Asking to move feature (sha2) "back" to sha1 is not a fast-forward.
	res, err := BranchFF(context.Background(), runner, fixedTime(), "ship", "feature", sha1)
	if err != nil {
		t.Fatalf("BranchFF returned error, want blocked result: %v", err)
	}
	if res.Outcome != FFBlocked {
		t.Fatalf("Outcome = %v, want FFBlocked", res.Outcome)
	}
	if res.Reason == "" {
		t.Errorf("FFBlocked must carry a Reason")
	}
	// feature ref must be untouched.
	if got := repo.RunGit("rev-parse", "refs/heads/feature"); got != sha2 {
		t.Errorf("feature tip = %s, want unchanged %s", got, sha2)
	}
}

func TestPruneBackupRefs_KeepsRecentDeletesOld(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "v1")
	sha := repo.Commit("c1")
	runner := &git.ExecRunner{Dir: repo.Dir}

	// Four backups for kind=ship, branch=main, at increasing timestamps.
	for _, ts := range []int64{1000, 2000, 3000, 4000} {
		repo.RunGit("update-ref", fmt.Sprintf("refs/gk/ship-backup/main/%d", ts), sha)
	}

	// now far in the future + tiny maxAge → all four are "old"; keepRecent=2
	// preserves the two newest (4000, 3000), prunes the rest (2000, 1000).
	now := func() time.Time { return time.Unix(10000, 0) }
	deleted := pruneBackupRefs(context.Background(), runner, now, "ship", "main", time.Second, 2)
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	remaining := repo.RunGit("for-each-ref", "--format=%(refname)", "refs/gk/ship-backup/main/*")
	if strings.Contains(remaining, "/1000") || strings.Contains(remaining, "/2000") {
		t.Errorf("old backups should be pruned, got:\n%s", remaining)
	}
	if !strings.Contains(remaining, "/3000") || !strings.Contains(remaining, "/4000") {
		t.Errorf("recent backups must survive, got:\n%s", remaining)
	}
}

// TestPruneKindBackups covers the exported wrapper aicommit's EnsureBackupRef
// uses to bound refs/gk/ai-commit-backup/* — the family nothing else reclaimed.
// The seeded timestamps (1000-4000) are far below now()-maxAge, so every ref is
// "old" and keepRecent alone decides survivors, independent of the wall clock.
func TestPruneKindBackups(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "v1")
	sha := repo.Commit("c1")
	runner := &git.ExecRunner{Dir: repo.Dir}

	for _, ts := range []int64{1000, 2000, 3000, 4000} {
		repo.RunGit("update-ref", fmt.Sprintf("refs/gk/ai-commit-backup/main/%d", ts), sha)
	}

	deleted := PruneKindBackups(context.Background(), runner, "ai-commit", "main", 30*24*time.Hour, 2)
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	remaining := repo.RunGit("for-each-ref", "--format=%(refname)", "refs/gk/ai-commit-backup/main/*")
	if strings.Contains(remaining, "/1000") || strings.Contains(remaining, "/2000") {
		t.Errorf("old ai-commit backups should be pruned, got:\n%s", remaining)
	}
	if !strings.Contains(remaining, "/3000") || !strings.Contains(remaining, "/4000") {
		t.Errorf("recent ai-commit backups must survive, got:\n%s", remaining)
	}
}

func TestBranchFF_BlockedWhenCheckedOutElsewhere(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "v1")
	sha1 := repo.Commit("c1")
	repo.RunGit("branch", "feature")
	repo.WriteFile("b.txt", "v2")
	sha2 := repo.Commit("c2")

	// Check feature out in a linked worktree — moving its ref would desync it.
	wt := filepath.Join(t.TempDir(), "linked")
	repo.RunGit("worktree", "add", wt, "feature")

	runner := &git.ExecRunner{Dir: repo.Dir}
	res, err := BranchFF(context.Background(), runner, fixedTime(), "ship", "feature", sha2)
	if err != nil {
		t.Fatalf("BranchFF returned error, want blocked result: %v", err)
	}
	if res.Outcome != FFBlocked {
		t.Fatalf("Outcome = %v, want FFBlocked", res.Outcome)
	}
	if !strings.Contains(res.Reason, "checked out") {
		t.Errorf("Reason = %q, want mention of checkout", res.Reason)
	}
	if got := repo.RunGit("rev-parse", "refs/heads/feature"); got != sha1 {
		t.Errorf("feature tip = %s, want unchanged %s", got, sha1)
	}
}

func TestBranchFF_BlockedWhileRebased(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("f", "0\n")
	repo.Commit("base")
	wt := filepath.Join(t.TempDir(), "linked")
	repo.RunGit("worktree", "add", "-b", "feature", wt)
	linked := testutil.Attach(t, wt)
	linked.WriteFile("f", "feature\n")
	tip := linked.Commit("feature")
	repo.WriteFile("f", "main\n")
	repo.Commit("main")
	if out, err := linked.TryGit("rebase", "main"); err == nil {
		t.Fatalf("rebase did not stop: %s", out)
	}
	next := repo.RunGit("commit-tree", "feature^{tree}", "-p", "feature", "-m", "next")

	res, err := BranchFF(context.Background(), &git.ExecRunner{Dir: repo.Dir}, fixedTime(), "merge", "feature", next)
	if err != nil || res.Outcome != FFBlocked {
		t.Fatalf("BranchFF = %+v, %v; want FFBlocked", res, err)
	}
	if !strings.Contains(res.Reason, "rebase") || !strings.Contains(res.Reason, "linked") {
		t.Errorf("Reason = %q, want the operation and the worktree", res.Reason)
	}
	if got := repo.RunGit("rev-parse", "refs/heads/feature"); got != tip {
		t.Errorf("feature tip = %s, want unchanged %s", got, tip)
	}
}

// failRunner fails the git calls that fail selects.
type failRunner struct {
	git.Runner
	fail func(args []string) bool
}

func (f failRunner) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if f.fail(args) {
		return nil, []byte("injected"), &git.ExitError{Code: 128, Args: args, Stderr: "injected"}
	}
	return f.Runner.Run(ctx, args...)
}

func TestBranchFF_ErrorWhenWorktreesAreUnknown(t *testing.T) {
	for _, call := range []string{"worktree list", "--git-common-dir"} {
		t.Run(call, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			repo.RunGit("branch", "feature")
			tip := repo.RunGit("rev-parse", "feature")
			repo.WriteFile("b", "2\n")
			next := repo.Commit("next")
			r := failRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) bool {
				return strings.Contains(strings.Join(args, " "), call)
			}}
			res, err := BranchFF(context.Background(), r, fixedTime(), "ship", "feature", next)
			if err == nil || res.Outcome != FFError {
				t.Errorf("BranchFF = %+v, %v; want FFError", res, err)
			}
			if got := repo.RunGit("rev-parse", "refs/heads/feature"); got != tip {
				t.Errorf("feature tip = %s, want unchanged %s", got, tip)
			}
		})
	}
}

// feat/a and feat-a share one backup name, so the second move in a second must
// take another name and leave the first backup alone.
func TestBranchFF_KeepsBackupOfSameSecond(t *testing.T) {
	repo := testutil.NewRepo(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	backups := map[string]string{}
	for _, b := range []string{"feat/a", "feat-a"} {
		tip := repo.RunGit("commit-tree", "main^{tree}", "-p", "main", "-m", b)
		repo.RunGit("branch", b, tip)
		next := repo.RunGit("commit-tree", "main^{tree}", "-p", tip, "-m", "next")
		res, err := BranchFF(context.Background(), runner, fixedTime(), "merge", b, next)
		if err != nil || res.Outcome != FFOk {
			t.Fatalf("BranchFF(%s) = %+v, %v", b, res, err)
		}
		backups[res.BackupRef] = tip
	}
	if len(backups) != 2 {
		t.Fatalf("backups = %v, want two names", backups)
	}
	for ref, tip := range backups {
		if got := repo.RunGit("rev-parse", ref); got != tip {
			t.Errorf("%s = %s, want %s", ref, got, tip)
		}
	}
}

// A move that fails removes its own backup only.
func TestBranchFF_RollbackKeepsOtherBackup(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	tip := repo.RunGit("rev-parse", "feature")
	repo.WriteFile("b", "2\n")
	next := repo.Commit("next")
	other := BackupRefName("merge", "feature", fixedTime()())
	repo.RunGit("update-ref", other, tip)

	r := failRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) bool {
		return args[0] == "update-ref" && args[1] == "-m"
	}}
	if res, err := BranchFF(context.Background(), r, fixedTime(), "merge", "feature", next); err == nil {
		t.Fatalf("BranchFF = %+v, want an error", res)
	}
	if got := repo.RunGit("for-each-ref", "--format=%(refname)", "refs/gk/"); got != other {
		t.Errorf("refs = %q, want only %q", got, other)
	}
}

// A git dir path can end in a space, and a trimmed path holds no state files.
func TestFindBranchUse_GitDirWithTrailingSpace(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("f", "0\n")
	repo.Commit("base")
	repo.RunGit("branch", "feature")
	repo.WriteFile("f", "main\n")
	repo.Commit("main")
	bare := filepath.Join(t.TempDir(), "repo.git ")
	repo.RunGit("clone", "-q", "--bare", repo.Dir, bare)
	wt := filepath.Join(t.TempDir(), "linked")
	testutil.Attach(t, bare).RunGit("worktree", "add", wt, "feature")
	linked := testutil.Attach(t, wt)
	linked.WriteFile("f", "feature\n")
	linked.RunGit("add", ".")
	linked.RunGit("commit", "-m", "feature")
	if out, err := linked.TryGit("rebase", "main"); err == nil {
		t.Fatalf("rebase did not stop: %s", out)
	}
	use, err := FindBranchUse(context.Background(), &git.ExecRunner{Dir: bare}, "feature")
	if err != nil || use == nil || use.Op != "rebase" {
		t.Errorf("FindBranchUse = %+v, %v; want the rebase", use, err)
	}
}

// git allows U+00A0 at the end of a branch name, and it is not the same branch
// without it.
func TestFindBranchUse_NameWithTrailingNoBreakSpace(t *testing.T) {
	const name = "feature\u00a0"
	for _, op := range []string{"", "rebase", "bisect"} {
		t.Run("op="+op, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			repo.WriteFile("f", "0\n")
			repo.Commit("base")
			repo.RunGit("branch", "feature")
			wt := filepath.Join(t.TempDir(), "linked")
			repo.RunGit("worktree", "add", "-b", name, wt)
			linked := testutil.Attach(t, wt)
			linked.WriteFile("f", "feature\n")
			linked.Commit("feature")
			repo.WriteFile("f", "main\n")
			repo.Commit("main")
			switch op {
			case "rebase":
				if out, err := linked.TryGit("rebase", "main"); err == nil {
					t.Fatalf("rebase did not stop: %s", out)
				}
			case "bisect":
				linked.RunGit("bisect", "start")
				linked.RunGit("checkout", "-q", "--detach")
			}
			runner := &git.ExecRunner{Dir: repo.Dir}
			use, err := FindBranchUse(context.Background(), runner, name)
			if err != nil || use == nil || use.Op != op {
				t.Errorf("FindBranchUse(%q) = %+v, %v; want op %q", name, use, err, op)
			}
			if use, err := FindBranchUse(context.Background(), runner, "feature"); err != nil || use != nil {
				t.Errorf("FindBranchUse(feature) = %+v, %v; want none", use, err)
			}
		})
	}
}

// Only exit code 1 of merge-base means that the branch cannot fast-forward.
func TestBranchFF_ErrorWhenMergeBaseFails(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	tip := repo.RunGit("rev-parse", "feature")
	repo.WriteFile("b", "2\n")
	next := repo.Commit("next")
	r := failRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) bool { return args[0] == "merge-base" }}
	res, err := BranchFF(context.Background(), r, fixedTime(), "merge", "feature", next)
	if err == nil || res.Outcome != FFError {
		t.Errorf("BranchFF = %+v, %v; want FFError", res, err)
	}
	if got := repo.RunGit("rev-parse", "refs/heads/feature"); got != tip {
		t.Errorf("feature tip = %s, want unchanged %s", got, tip)
	}
}
