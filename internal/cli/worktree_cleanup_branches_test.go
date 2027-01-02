package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// worktree.cleanup.delete_branches makes cleanup delete the branch of each
// removed worktree without --delete-branches, and --keep-branches overrides
// the setting for one run.
func TestWorktreeCleanup_DeleteBranchesFromConfig(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	if err := os.WriteFile(filepath.Join(repo.Dir, ".gk.yaml"), []byte("worktree:\n  cleanup:\n    delete_branches: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &git.ExecRunner{Dir: repo.Dir}

	addCleanupWorktree(t, repo.Dir, "kept")
	dry := runCleanupJSON(t, repo.Dir, "--keep-branches")
	row, ok := cleanupRowFor(t, dry, "kept")
	if !ok || row.Action != cleanupActionRemove {
		t.Fatalf("--keep-branches: want action %q, got %+v", cleanupActionRemove, row)
	}
	applied := runCleanupJSON(t, repo.Dir, "--keep-branches", "-y")
	if len(applied.Removed) != 1 || applied.Removed[0].BranchDeleted {
		t.Fatalf("--keep-branches: want the worktree removed and the branch kept, got removed=%+v failed=%+v", applied.Removed, applied.Failed)
	}
	if !branchExists(context.Background(), runner, "kept") {
		t.Fatal("--keep-branches deleted the branch")
	}

	addCleanupWorktree(t, repo.Dir, "deleted")
	dry = runCleanupJSON(t, repo.Dir)
	row, ok = cleanupRowFor(t, dry, "deleted")
	if !ok || row.Action != cleanupActionRemoveDeleteBranch {
		t.Fatalf("config default: want action %q, got %+v", cleanupActionRemoveDeleteBranch, row)
	}
	applied = runCleanupJSON(t, repo.Dir, "-y")
	if len(applied.Removed) != 1 || !applied.Removed[0].BranchDeleted {
		t.Fatalf("config default: want the worktree and branch removed, got removed=%+v failed=%+v", applied.Removed, applied.Failed)
	}
	if branchExists(context.Background(), runner, "deleted") {
		t.Fatal("config default kept the branch")
	}
}

func TestWorktreeCleanup_DeleteAndKeepBranchesConflict(t *testing.T) {
	repo := testutil.NewRepo(t)
	root, buf := buildWorktreeCmd(t, repo.Dir, "cleanup", "--delete-branches", "--keep-branches")
	if err := root.Execute(); err == nil {
		t.Fatalf("want an error for --delete-branches with --keep-branches, got none\nout: %s", buf.String())
	}
}
