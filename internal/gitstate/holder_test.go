package gitstate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/gitstate"
	"github.com/x-mesh/gk/internal/testutil"
)

// Each case stops an operation in a linked or the main worktree, and compares
// the answer with git's own: `git branch -f` refuses a held branch.
func TestFindBranchHold(t *testing.T) {
	t.Setenv("GIT_EDITOR", "true")
	tests := []struct {
		name   string
		main   bool // run in the main worktree
		args   [][]string
		branch string
		wantOp string
	}{
		{"merge-backend rebase", false, [][]string{{"rebase", "main"}}, "feature", "rebase"},
		{"apply-backend rebase", false, [][]string{{"rebase", "--apply", "main"}}, "feature", "rebase"},
		{"rebase in the main worktree", true, [][]string{{"checkout", "-q", "top"}, {"rebase", "main"}}, "top", "rebase"},
		{"rebase --update-refs", true, [][]string{{"checkout", "-q", "top"}, {"rebase", "--update-refs", "main"}}, "mid", "rebase"},
		{"bisect", false, [][]string{{"bisect", "start"}, {"bisect", "bad", "HEAD"}, {"bisect", "good", "HEAD~2"}}, "feature", "bisect"},
		{"another branch", false, [][]string{{"rebase", "main"}}, "free", ""},
		{"aborted rebase", false, [][]string{{"rebase", "main"}, {"rebase", "--abort"}, {"checkout", "-q", "--detach"}}, "feature", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			repo.WriteFile("f", "0\n")
			base := repo.Commit("base")
			wt := filepath.Join(t.TempDir(), "wt")
			repo.RunGit("worktree", "add", "-q", "-b", "feature", wt)
			w := testutil.Attach(t, wt)
			w.WriteFile("f", "feature\n")
			w.Commit("feature 1")
			w.WriteFile("g", "2\n")
			w.Commit("feature 2")
			repo.RunGit("checkout", "-q", "-b", "mid")
			repo.WriteFile("f", "mid\n")
			repo.Commit("mid")
			repo.RunGit("checkout", "-q", "-b", "top")
			repo.WriteFile("h", "top\n")
			repo.Commit("top")
			repo.RunGit("checkout", "-q", "main")
			repo.WriteFile("f", "main\n")
			repo.Commit("main")
			repo.RunGit("branch", "free", base)

			at := w
			if tc.main {
				at = repo
			}
			tip := repo.RunGit("rev-parse", tc.branch)
			for _, args := range tc.args {
				out, err := at.TryGit(args...)
				// Every rebase in the cases has to stop on a conflict, and every
				// other command has to work, or the case tests nothing.
				if args[0] == "rebase" && args[1] != "--abort" {
					if err == nil || !strings.Contains(out, "CONFLICT") {
						t.Fatalf("git %v did not stop on a conflict: %v\n%s", args, err, out)
					}
				} else if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}

			got, err := gitstate.FindBranchHold(repo.GitDir, tc.branch)
			if err != nil {
				t.Fatal(err)
			}
			_, gitErr := repo.TryGit("branch", "-f", tc.branch, tc.branch)
			if (got != nil) != (gitErr != nil) {
				t.Errorf("hold = %+v, but git branch -f error = %v", got, gitErr)
			}
			if tc.wantOp == "" {
				if got != nil {
					t.Errorf("hold = %+v, want none", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("no hold, want %s", tc.wantOp)
			}
			if got.Op != tc.wantOp {
				t.Errorf("Op = %q, want %q", got.Op, tc.wantOp)
			}
			if tc.wantOp == "rebase" && got.Tip != tip {
				t.Errorf("Tip = %q, want %q", got.Tip, tip)
			}
			if tc.main != (got.Worktree == "") {
				t.Errorf("Worktree = %q, main = %v", got.Worktree, tc.main)
			}
			if !tc.main && !sameDir(t, got.Worktree, wt) {
				t.Errorf("Worktree = %q, want %q", got.Worktree, wt)
			}
		})
	}
}

func TestFindBranchHold_UnreadableStateIsAnError(t *testing.T) {
	dir := t.TempDir()
	// A directory in place of the file fails to read for every user, root too.
	if err := os.MkdirAll(filepath.Join(dir, "rebase-merge", "head-name"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := gitstate.FindBranchHold(dir, "feature"); err == nil {
		t.Errorf("hold = %+v with no error, want an error", got)
	}
}

func sameDir(t *testing.T, a, b string) bool {
	t.Helper()
	fa, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(fa, fb)
}
