package initx

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

func TestAnalyzeBranches_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	for name, shadows := range map[string][]string{
		"none":  nil,
		"short": {"origin/main"},
		"both":  {"origin/main", "remotes/origin/main"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			repo.RunGit("update-ref", "refs/remotes/origin/main", "HEAD")
			repo.RunGit("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			for _, s := range shadows {
				repo.RunGit("branch", s)
			}
			base, _, patterns := analyzeBranches(context.Background(), &git.ExecRunner{Dir: repo.Dir})
			if base != "main" {
				t.Errorf("base branch = %q, want main", base)
			}
			if strings.Contains(strings.Join(patterns, " "), "refs") {
				t.Errorf("patterns = %q, want no refs prefix", patterns)
			}
		})
	}
}

func TestAnalyzeBranches_BranchInAnotherWorktree(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.RunGit("worktree", "add", "-q", "-b", "develop", filepath.Join(t.TempDir(), "dev"))
	repo.RunGit("worktree", "add", "-q", "-b", "topic/x", filepath.Join(t.TempDir(), "topic"))
	base, protected, patterns := analyzeBranches(context.Background(), &git.ExecRunner{Dir: repo.Dir})
	if base != "develop" {
		t.Errorf("base branch = %q, want develop", base)
	}
	if !slices.Contains(protected, "develop") {
		t.Errorf("protected = %q, want develop in it", protected)
	}
	if len(patterns) != 1 {
		t.Fatalf("patterns = %q, want one combined pattern", patterns)
	}
	re := regexp.MustCompile(patterns[0])
	if !re.MatchString("topic/x") || re.MatchString("+ topic/x") {
		t.Errorf("pattern = %q, want it to match topic/x and not + topic/x", patterns[0])
	}
}

func TestAnalyzeBranches_RemoteHeadOnLocalBranch(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "release/1.x")
	repo.RunGit("symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/release/1.x")
	base, _, _ := analyzeBranches(context.Background(), &git.ExecRunner{Dir: repo.Dir})
	if base != "release/1.x" {
		t.Errorf("base branch = %q, want release/1.x", base)
	}
}
