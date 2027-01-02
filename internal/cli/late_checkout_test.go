package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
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
// what each one reports and whether it reports a failure.
var moveMain = map[string]func(git.Runner) (string, bool){
	"refresh": func(r git.Runner) (string, bool) {
		res := refreshOne(context.Background(), r, "origin", "main", false)
		return string(res.Status) + " " + res.Note, res.Status == refreshError
	},
	"pull --with-base": func(r git.Runner) (string, bool) {
		buf := &bytes.Buffer{}
		out := ffSyncBranch(context.Background(), r, buf, "origin", "main", true, branchLabeler("main"))
		return out.Result + " " + buf.String(), out.Result == "error"
	},
	"sync --fetch": func(r git.Runner) (string, bool) {
		_, _, use, err := fastForwardLocalBase(context.Background(), r, "main", "origin")
		if err != nil {
			return err.Error(), true
		}
		if use == nil {
			return "no use reported", false
		}
		return use.String(), false
	},
	"doctor": func(r git.Runner) (string, bool) {
		o := untrackedDivergent{Branch: "main", Implicit: "origin/main", Behind: 1}
		if err := applyBranchTrackingFix(context.Background(), r, "ff", o, false); err != nil {
			return err.Error(), true
		}
		return "no error", false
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
			got, _ := run(beforeMove{&git.ExecRunner{Dir: downstream.Dir}, func() {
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

// A commit that lands on main after the fast-forward check must survive, and
// the command must say that it did not move main.
func TestMainAdvancesDuringMove(t *testing.T) {
	for name, run := range moveMain {
		t.Run(name, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			advanceRemoteMain(t, upstream, downstream)
			downstream.RunGit("fetch", "-q", "origin")
			local := downstream.RunGit("commit-tree", "main^{tree}", "-p", "main", "-m", "local")
			got, failed := run(beforeMove{&git.ExecRunner{Dir: downstream.Dir}, func() {
				downstream.RunGit("update-ref", "refs/heads/main", local)
			}, new(bool)})
			if tip := downstream.RunGit("rev-parse", "main"); tip != local {
				t.Errorf("main = %s, want the local commit %s (report %q)", tip, local, got)
			}
			if !failed || !strings.Contains(got, "main") {
				t.Errorf("report = %q, want a failed move of main", got)
			}
		})
	}
}

// gk sync must stop on that failure. Going on would integrate the old main and
// report success. The command makes its own runner, so a git in PATH adds the
// commit just before the first call that moves main.
func TestSyncFetchStopsWhenMainAdvances(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--fetch", "--fetch-only"} {
		t.Run(flag, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			advanceRemoteMain(t, upstream, downstream)
			readHead := func() string {
				return downstream.RunGit("rev-parse", "--symbolic-full-name", "HEAD") + " " + downstream.RunGit("rev-parse", "HEAD")
			}
			head := readHead()
			local := downstream.RunGit("commit-tree", "main^{tree}", "-p", "main", "-m", "local")

			bin := t.TempDir()
			done := filepath.Join(bin, "done")
			t.Setenv("TEST_DONE", done)
			t.Setenv("TEST_GIT", realGit)
			t.Setenv("TEST_COMMIT", local)
			script := `#!/bin/sh
case " $* " in
*" update-ref "*" refs/heads/main "*)
	if [ ! -e "$TEST_DONE" ]; then
		: >"$TEST_DONE"
		"$TEST_GIT" update-ref refs/heads/main "$TEST_COMMIT" || exit 99
	fi ;;
esac
exec "$TEST_GIT" "$@"
`
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			cmd, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", flag)
			err := cmd.Execute()
			if _, serr := os.Stat(done); serr != nil {
				t.Fatalf("main was never moved: %v", serr)
			}
			if err == nil || !strings.Contains(err.Error(), "main") {
				t.Errorf("err = %v, want a failed update of main\n%s", err, buf)
			}
			if tip := downstream.RunGit("rev-parse", "main"); tip != local {
				t.Errorf("main = %s, want the local commit %s", tip, local)
			}
			if got := readHead(); got != head {
				t.Errorf("HEAD = %s, want %s", got, head)
			}
		})
	}
}
