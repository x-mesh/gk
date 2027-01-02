package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// beforeMove runs take just before the first call that moves refs/heads/main.
type beforeMove struct {
	git.Runner
	take func()
	done *bool
}

func (b beforeMove) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if args[0] == "update-ref" && slices.Contains(args, "refs/heads/main") && !*b.done {
		*b.done = true
		b.take()
	}
	return b.Runner.Run(ctx, args...)
}

// moveMain holds the commands that move main without a backup ref, and returns
// what each one reports.
var moveMain = map[string]func(git.Runner) string{
	"refresh": func(r git.Runner) string {
		res := refreshOne(context.Background(), r, "origin", "main", false)
		return string(res.Status) + " " + res.Note
	},
	"pull --with-base": func(r git.Runner) string {
		buf := &bytes.Buffer{}
		out := ffSyncBranch(context.Background(), r, buf, "origin", "main", true, branchLabeler("main"))
		return out.Result + " " + buf.String()
	},
	"sync --fetch": func(r git.Runner) string {
		_, _, use, err := fastForwardLocalBase(context.Background(), r, "main", "origin")
		if err != nil || use == nil {
			return "no use reported"
		}
		return use.String()
	},
	"doctor": func(r git.Runner) string {
		o := untrackedDivergent{Branch: "main", Implicit: "origin/main", Behind: 1}
		if err := applyBranchTrackingFix(context.Background(), r, "ff", o, false); err != nil {
			return err.Error()
		}
		return "no error"
	},
}

// A worktree that checks main out after the guard looked must not end up with
// the fetched commit as a staged deletion.
func TestMainCheckedOutDuringMove(t *testing.T) {
	for name, run := range moveMain {
		t.Run(name, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			advanceRemoteMain(t, upstream, downstream)
			downstream.RunGit("fetch", "-q", "origin")
			main := downstream.RunGit("rev-parse", "main")
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "wt")
			got := run(beforeMove{&git.ExecRunner{Dir: downstream.Dir}, func() {
				downstream.RunGit("worktree", "add", "-q", path, "main")
			}, new(bool)})
			if !strings.Contains(got, "checked out in "+path) {
				t.Errorf("report = %q, want the worktree %s", got, path)
			}
			if tip := downstream.RunGit("rev-parse", "main"); tip != main {
				t.Errorf("main = %s, want %s", tip, main)
			}
			if st := testutil.Attach(t, path).RunGit("status", "--porcelain"); st != "" {
				t.Errorf("worktree status = %q, want clean", st)
			}
		})
	}
}

// A commit that lands on main after the fast-forward check must survive.
func TestMainAdvancesDuringMove(t *testing.T) {
	for name, run := range moveMain {
		t.Run(name, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			advanceRemoteMain(t, upstream, downstream)
			downstream.RunGit("fetch", "-q", "origin")
			local := downstream.RunGit("commit-tree", "main^{tree}", "-p", "main", "-m", "local")
			got := run(beforeMove{&git.ExecRunner{Dir: downstream.Dir}, func() {
				downstream.RunGit("update-ref", "refs/heads/main", local)
			}, new(bool)})
			if tip := downstream.RunGit("rev-parse", "main"); tip != local {
				t.Errorf("main = %s, want the local commit %s (report %q)", tip, local, got)
			}
		})
	}
}
