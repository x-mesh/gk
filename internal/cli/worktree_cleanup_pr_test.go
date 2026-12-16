package cli

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// prCleanupRepo builds main, develop and feat/x, with feat/x merged into
// develop but not main, and a worktree on feat/x that has no gk-parent: the
// shape the trunk-only check called unmerged.
func prCleanupRepo(t *testing.T) (*testutil.Repo, *git.ExecRunner) {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("dev.txt", "d\n")
	repo.Commit("develop work")
	repo.CreateBranch("feat/x")
	repo.WriteFile("x.txt", "x\n")
	repo.Commit("feature work")
	repo.Checkout("develop")
	repo.RunGit("merge", "--no-ff", "-m", "merge feat/x", "feat/x")
	repo.Checkout("main")
	repo.RunGit("worktree", "add", filepath.Join(t.TempDir(), "x-wt"), "feat/x")
	return repo, &git.ExecRunner{Dir: repo.Dir}
}

func fixedPRSource(bases []string, lookupErr, sourceErr error) prSourceFunc {
	return func(context.Context, git.Runner, *config.Config) (prBaseLookup, error) {
		if sourceErr != nil {
			return nil, sourceErr
		}
		return func(context.Context, string) ([]string, error) { return bases, lookupErr }, nil
	}
}

func cleanupRowFor(t *testing.T, rep worktreeCleanupJSON, branch string) (worktreeCleanupEntry, bool) {
	t.Helper()
	for _, c := range rep.Candidates {
		if c.Branch == branch {
			return c, true
		}
	}
	for _, s := range rep.Skipped {
		if s.Branch == branch {
			return s, false
		}
	}
	t.Fatalf("no row for %s in %+v", branch, rep)
	return worktreeCleanupEntry{}, false
}

func TestWorktreeCleanup_MergedPRBase(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	cfg := &config.Config{BaseBranch: "main"}
	cases := []struct {
		name          string
		source        prSourceFunc
		wantCandidate bool
		wantTarget    string
		wantReasons   []string
		noReasons     []string
	}{
		{
			name:          "merged PR base proves the merge",
			source:        fixedPRSource([]string{"develop"}, nil, nil),
			wantCandidate: true,
			wantTarget:    "develop",
			wantReasons:   []string{"pr-base", "merged"},
		},
		{
			name:        "no merged PR says nothing about PRs",
			source:      fixedPRSource(nil, nil, nil),
			wantTarget:  "main",
			wantReasons: []string{"unmerged"},
			noReasons:   []string{"pr-unchecked", "pr-unverified", "pr-base"},
		},
		{
			name:        "PR merged into a target that lacks the work is unverified",
			source:      fixedPRSource([]string{"main"}, nil, nil),
			wantTarget:  "main",
			wantReasons: []string{"pr-unverified", "unmerged"},
			noReasons:   []string{"pr-unchecked", "pr-base"},
		},
		{
			name:        "PR base without the work is unverified",
			source:      fixedPRSource([]string{"release"}, nil, nil),
			wantTarget:  "main",
			wantReasons: []string{"pr-unverified", "unmerged"},
			noReasons:   []string{"pr-unchecked"},
		},
		{
			name:        "PR base missing locally is unverified",
			source:      fixedPRSource([]string{"gone"}, nil, nil),
			wantTarget:  "main",
			wantReasons: []string{"pr-unverified", "unmerged"},
			noReasons:   []string{"pr-unchecked"},
		},
		{
			name:        "failed lookup is reported",
			source:      fixedPRSource(nil, errors.New("rate limited"), nil),
			wantTarget:  "main",
			wantReasons: []string{"pr-unchecked", "unmerged"},
			noReasons:   []string{"pr-unverified"},
		},
		{
			name:        "repository not on GitHub is reported",
			source:      fixedPRSource(nil, nil, errors.New("not github.com")),
			wantTarget:  "main",
			wantReasons: []string{"pr-unchecked", "unmerged"},
		},
		{
			name:        "lookup off (gk worktree list) says nothing about PRs",
			wantTarget:  "main",
			wantReasons: []string{"unmerged"},
			noReasons:   []string{"pr-unchecked"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, runner := prCleanupRepo(t)
			repo.RunGit("branch", "release", "main")
			rep, err := collectWorktreeCleanup(context.Background(), runner, cfg,
				worktreeCleanupOpts{merged: true, prSource: tc.source}, "", repo.Dir)
			if err != nil {
				t.Fatalf("collect: %v", err)
			}
			row, candidate := cleanupRowFor(t, rep, "feat/x")
			if candidate != tc.wantCandidate {
				t.Fatalf("candidate = %v, want %v; row %+v", candidate, tc.wantCandidate, row)
			}
			if row.Target != tc.wantTarget {
				t.Errorf("target = %q, want %q", row.Target, tc.wantTarget)
			}
			for _, r := range tc.wantReasons {
				if !slices.Contains(row.Reasons, r) {
					t.Errorf("reasons %v lack %q", row.Reasons, r)
				}
			}
			for _, r := range tc.noReasons {
				if slices.Contains(row.Reasons, r) {
					t.Errorf("reasons %v must not hold %q", row.Reasons, r)
				}
			}
			if !candidate && row.Reasons[len(row.Reasons)-1] != "unmerged" {
				t.Errorf("verdict must stay last, got %v", row.Reasons)
			}
		})
	}
}

// The remote-tracking ref wins over a local base branch nobody pulled: the
// local develop predates the merge, origin/develop holds it.
func TestWorktreeCleanup_MergedPRBasePrefersRemoteRef(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo, runner := prCleanupRepo(t)
	repo.AddRemote("origin", t.TempDir())
	repo.RunGit("update-ref", "refs/remotes/origin/develop", "develop")
	repo.RunGit("branch", "-f", "develop", "develop~1")

	rep, err := collectWorktreeCleanup(context.Background(), runner, &config.Config{BaseBranch: "main"},
		worktreeCleanupOpts{merged: true, prSource: fixedPRSource([]string{"develop"}, nil, nil)}, "", repo.Dir)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	row, candidate := cleanupRowFor(t, rep, "feat/x")
	if !candidate || row.Target != "origin/develop" {
		t.Fatalf("want candidate with target origin/develop, got candidate=%v %+v", candidate, row)
	}
}

// Deleting the branch re-checks the merge against the row's target, so a row
// proven through its PR base must carry that base, or branch -D is refused.
func TestWorktreeCleanup_MergedPRBaseDeletesBranch(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo, runner := prCleanupRepo(t)
	opts := worktreeCleanupOpts{merged: true, deleteBranches: true, prSource: fixedPRSource([]string{"develop"}, nil, nil)}
	rep, err := collectWorktreeCleanup(context.Background(), runner, &config.Config{BaseBranch: "main"}, opts, "", repo.Dir)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	var progress strings.Builder
	removed, failed := applyWorktreeCleanup(context.Background(), &progress, runner, rep.Candidates, opts)
	if len(failed) != 0 || len(removed) != 1 || !removed[0].BranchDeleted {
		t.Fatalf("removed %+v failed %+v\n%s", removed, failed, progress.String())
	}
	if _, err := repo.TryGit("rev-parse", "--verify", "refs/heads/feat/x"); err == nil {
		t.Error("feat/x still exists")
	}
}

func TestCleanupSkipNote_PRNotes(t *testing.T) {
	row := worktreeCleanupEntry{Reasons: []string{"clean", "pr-unchecked", "unmerged"}, verdict: reasonUnmerged}
	if got := cleanupSkipNote(row); !strings.Contains(got, "merged pull requests not checked") {
		t.Errorf("note = %q", got)
	}
	row.Reasons = []string{"clean", "pr-unverified", "unmerged"}
	if got := cleanupSkipNote(row); !strings.Contains(got, "fetch and run again") {
		t.Errorf("note = %q", got)
	}
	row.Reasons = []string{"clean", "unmerged"}
	if got := cleanupSkipNote(row); strings.Contains(got, "pull requests") {
		t.Errorf("note = %q, must not mention PRs", got)
	}
}
