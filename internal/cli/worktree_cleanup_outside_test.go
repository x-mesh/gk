package cli

import (
	"testing"

	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/git"
)

func TestCleanupOutsideAnyRepo_GitMessages(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   bool
	}{
		{
			name:   "every parent searched",
			stderr: "fatal: not a git repository (or any of the parent directories): .git\n",
			want:   true,
		},
		{
			name:   "search stopped at a mount point",
			stderr: "fatal: not a git repository (or any parent up to mount point /)\nStopping at filesystem boundary (GIT_DISCOVERY_ACROSS_FILESYSTEM not set).\n",
			want:   true,
		},
		{
			name:   "named git dir is broken",
			stderr: "fatal: not a git repository: /work/app/.git/worktrees/feat\n",
			want:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_DIR", "")
			cmd := &cobra.Command{Use: "cleanup"}
			cmd.Flags().String("repo", "", "")
			err := &git.ExitError{Code: 128, Args: []string{"rev-parse", "--git-dir"}, Stderr: tc.stderr}
			if got := cleanupOutsideAnyRepo(cmd, err); got != tc.want {
				t.Errorf("cleanupOutsideAnyRepo(%q) = %v, want %v", tc.stderr, got, tc.want)
			}
		})
	}
}

func TestCleanupOutsideAnyRepo_ExplicitRepoNeverFallsBack(t *testing.T) {
	t.Setenv("GIT_DIR", "")
	cmd := &cobra.Command{Use: "cleanup"}
	cmd.Flags().String("repo", "", "")
	if err := cmd.Flags().Set("repo", "/work/typo"); err != nil {
		t.Fatal(err)
	}
	err := &git.ExitError{Code: 128, Stderr: "fatal: not a git repository (or any parent up to mount point /)\n"}
	if cleanupOutsideAnyRepo(cmd, err) {
		t.Error("an explicit --repo fell back to every project")
	}
}
