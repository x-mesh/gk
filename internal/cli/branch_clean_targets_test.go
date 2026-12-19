package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/testutil"
)

var errNotGitHub = errors.New("remote is not on GitHub")

func buildBranchCleanCmd(t *testing.T, repoDir string, args ...string) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	prev := flagRepo
	flagRepo = repoDir
	t.Cleanup(func() { flagRepo = prev })
	cmd := &cobra.Command{Use: "clean", RunE: runBranchClean, SilenceUsage: true, SilenceErrors: true}
	cmd.Flags().String("repo", repoDir, "")
	for _, name := range []string{"dry-run", "force", "gone", "no-ai", "ai", "all", "remote", "include-remote", "squash-merged", "worktrees"} {
		cmd.Flags().Bool(name, false, "")
	}
	cmd.Flags().Int("stale", 0, "")
	cmd.Flags().String("base", "", "")
	cmd.Flags().BoolP("yes", "y", false, "")
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	cmd.SetContext(context.Background())
	return cmd, &buf
}

func withBranchCleanPRSource(t *testing.T, src prSourceFunc) {
	t.Helper()
	prev := branchCleanPRSource
	branchCleanPRSource = func() prSourceFunc { return src }
	t.Cleanup(func() { branchCleanPRSource = prev })
}

// developFlowRepo has feat/pr merged into develop through a pull request,
// feat/child merged into its gk-parent feat/parent only, and feat/open in
// nothing. main, the base, holds none of them.
func developFlowRepo(t *testing.T) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("dev.txt", "d\n")
	repo.Commit("develop work")
	repo.CreateBranch("feat/pr")
	repo.WriteFile("pr.txt", "p\n")
	repo.Commit("pr work")
	repo.Checkout("develop")
	repo.RunGit("merge", "--no-ff", "-m", "merge feat/pr", "feat/pr")

	repo.CreateBranch("feat/parent")
	repo.WriteFile("parent.txt", "p\n")
	repo.Commit("parent work")
	repo.CreateBranch("feat/child")
	repo.WriteFile("child.txt", "c\n")
	repo.Commit("child work")
	repo.Checkout("feat/parent")
	repo.RunGit("merge", "--no-ff", "-m", "merge feat/child", "feat/child")
	repo.RunGit("config", "branch.feat/child.gk-parent", "feat/parent")

	repo.Checkout("develop")
	repo.CreateBranch("feat/open")
	repo.WriteFile("open.txt", "o\n")
	repo.Commit("open work")
	repo.Checkout("main")
	return repo
}

// gk branch clean counts a branch merged into the base of its merged pull
// request, or into its gk-parent, as merged, names that ref in the report,
// and deletes it with -y.
func TestBranchClean_MergedPRBaseAndParent(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := developFlowRepo(t)
	withBranchCleanPRSource(t, fixedPRSource([]string{"develop"}, nil, nil))

	cmd, buf := buildBranchCleanCmd(t, repo.Dir, "--dry-run", "--base", "main")
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run: %v\n%s", err, buf.String())
	}
	out := buf.String()
	for _, want := range []string{"would delete: feat/pr (merged into develop)", "would delete: feat/child (merged into feat/parent)"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "feat/open") {
		t.Errorf("feat/open is in no target but was listed:\n%s", out)
	}

	cmd, buf = buildBranchCleanCmd(t, repo.Dir, "-y", "--base", "main")
	if err := cmd.Execute(); err != nil {
		t.Fatalf("clean -y: %v\n%s", err, buf.String())
	}
	for _, name := range []string{"feat/pr", "feat/child"} {
		if out := strings.TrimSpace(repo.RunGit("branch", "--list", name)); out != "" {
			t.Errorf("%s still exists after clean -y:\n%s", name, buf.String())
		}
	}
	if out := strings.TrimSpace(repo.RunGit("branch", "--list", "feat/open")); out == "" {
		t.Error("feat/open was deleted")
	}
}

// Without a GitHub repository there are no pull requests to read: the
// gk-parent target still applies and nothing warns.
func TestBranchClean_NoPRSourceKeepsParentTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := developFlowRepo(t)
	withBranchCleanPRSource(t, fixedPRSource(nil, nil, errNotGitHub))

	cmd, buf := buildBranchCleanCmd(t, repo.Dir, "--dry-run", "--base", "main")
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run: %v\n%s", err, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "would delete: feat/child (merged into feat/parent)") {
		t.Errorf("gk-parent target not used:\n%s", out)
	}
	if strings.Contains(out, "feat/pr") || strings.Contains(out, "warning") {
		t.Errorf("want no PR candidate and no warning without a PR source:\n%s", out)
	}
}
