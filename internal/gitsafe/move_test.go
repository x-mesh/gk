package gitsafe

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// moveHook runs before or after the call that moves refs/heads/feature to next.
type moveHook struct {
	git.Runner
	next          string
	before, after func()
}

func (h moveHook) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	move := args[0] == "update-ref" && slices.Index(args, h.next) == slices.Index(args, "refs/heads/feature")+1
	if move && h.before != nil {
		h.before()
	}
	out, stderr, err := h.Runner.Run(ctx, args...)
	if move && h.after != nil {
		h.after()
	}
	return out, stderr, err
}

// When the second look at the worktrees fails, the branch goes back.
func TestBranchFF_UndoesMoveWhenRecheckFails(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	old := repo.RunGit("rev-parse", "feature")
	repo.WriteFile("new", "new\n")
	next := repo.Commit("next")
	looks := 0
	r := failRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) bool {
		if args[0] == "worktree" {
			looks++
		}
		return args[0] == "worktree" && looks == 2
	}}
	res, err := BranchFF(context.Background(), r, fixedTime(), "merge", "feature", next)
	if err == nil || res.Outcome != FFError {
		t.Errorf("BranchFF = %+v, %v; want FFError", res, err)
	}
	if got := repo.RunGit("rev-parse", "feature"); got != old {
		t.Errorf("feature = %s, want %s", got, old)
	}
	if got := repo.RunGit("for-each-ref", "refs/gk/"); got != "" {
		t.Errorf("backup refs left: %s", got)
	}
}

// A worktree can take the branch after the guard looked. One that took the old
// tip must get it back. One that took the new tip must keep it.
func TestBranchFF_WorktreeTakesBranchDuringMove(t *testing.T) {
	t.Setenv("GIT_EDITOR", "true")
	takes := map[string]func(t *testing.T, repo *testutil.Repo, wt string){
		"worktree add": func(t *testing.T, repo *testutil.Repo, wt string) {
			repo.RunGit("worktree", "remove", wt)
			repo.RunGit("worktree", "add", "-q", wt, "feature")
		},
		"checkout": func(t *testing.T, _ *testutil.Repo, wt string) {
			testutil.Attach(t, wt).RunGit("checkout", "-q", "feature")
		},
		"checkout with a staged change": func(t *testing.T, _ *testutil.Repo, wt string) {
			w := testutil.Attach(t, wt)
			w.RunGit("checkout", "-q", "feature")
			w.WriteFile("staged", "x\n")
			w.RunGit("add", "staged")
		},
		"rebase": func(t *testing.T, _ *testutil.Repo, wt string) {
			if out, err := testutil.Attach(t, wt).TryGit("rebase", "side", "feature"); err == nil {
				t.Fatalf("rebase did not stop: %s", out)
			}
		},
	}
	for name, take := range takes {
		for _, when := range []string{"before", "after"} {
			t.Run(name+" "+when+" the move", func(t *testing.T) {
				repo := testutil.NewRepo(t)
				repo.WriteFile("f", "0\n")
				repo.Commit("base")
				repo.RunGit("branch", "side")
				repo.WriteFile("f", "feature\n")
				old := repo.Commit("feature")
				repo.RunGit("branch", "feature")
				repo.WriteFile("new", "new\n")
				next := repo.Commit("next")
				dir, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				wt := filepath.Join(dir, "wt")
				repo.RunGit("worktree", "add", "-q", wt, "side")
				w := testutil.Attach(t, wt)
				w.WriteFile("f", "side\n")
				w.Commit("side")

				h := moveHook{Runner: &git.ExecRunner{Dir: repo.Dir}, next: next}
				want, tip, backups := FFOk, next, 1
				if when == "before" {
					h.before = func() { take(t, repo, wt) }
					want, tip, backups = FFBlocked, old, 0
				} else {
					h.after = func() { take(t, repo, wt) }
				}
				res, err := BranchFF(context.Background(), h, fixedTime(), "merge", "feature", next)
				if err != nil || res.Outcome != want {
					t.Errorf("BranchFF = %+v, %v; want outcome %d", res, err, want)
				}
				if want == FFBlocked && !strings.Contains(res.Reason, " in "+wt) {
					t.Errorf("reason = %q, want the worktree %s", res.Reason, wt)
				}
				if got := repo.RunGit("rev-parse", "feature"); got != tip {
					t.Errorf("feature = %s, want %s", got, tip)
				}
				if got := len(strings.Fields(repo.RunGit("for-each-ref", "--format=%(refname)", "refs/gk/"))); got != backups {
					t.Errorf("%d backup refs, want %d", got, backups)
				}
				wantStatus := ""
				switch name {
				case "checkout with a staged change":
					wantStatus = "A  staged"
				case "rebase":
					w.WriteFile("f", "resolved\n")
					w.RunGit("add", "f")
					w.RunGit("rebase", "--continue")
				}
				if got := w.RunGit("status", "--porcelain"); got != wantStatus {
					t.Errorf("worktree status = %q, want %q", got, wantStatus)
				}
			})
		}
	}
}
