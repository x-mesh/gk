package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
)

// failMergeBase fails the merge-base calls from number first on, with the code
// that git uses for an error. Exit code 1 would mean "not an ancestor".
type failMergeBase struct {
	git.Runner
	first int
	calls *int
}

func (f failMergeBase) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if args[0] == "merge-base" {
		*f.calls++
		if *f.calls >= f.first {
			return nil, []byte("injected"), &git.ExitError{Code: 128, Args: args, Stderr: "injected"}
		}
	}
	return f.Runner.Run(ctx, args...)
}

// A failed merge-base says nothing about the history, so no command may report
// it as diverged or move on as if the branch could not fast-forward.
func TestMergeBaseFailureIsNotDivergence(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T, first int) (git.Runner, func()) {
		upstream, downstream := setupFeatureFromMain(t)
		advanceRemoteMain(t, upstream, downstream)
		downstream.RunGit("fetch", "-q", "origin")
		main := downstream.RunGit("rev-parse", "main")
		if first == 2 {
			downstream.Checkout("main")
			downstream.WriteFile("local.txt", "local\n")
			main = downstream.Commit("local")
			downstream.Checkout("feat/x")
		}
		return failMergeBase{&git.ExecRunner{Dir: downstream.Dir}, first, new(int)}, func() {
			if got := downstream.RunGit("rev-parse", "main"); got != main {
				t.Errorf("main moved: %s -> %s", main, got)
			}
		}
	}

	t.Run("refresh", func(t *testing.T) {
		r, unmoved := setup(t, 1)
		if res := refreshOne(ctx, r, "origin", "main", false); res.Status != refreshError || !strings.Contains(res.Note, "injected") {
			t.Errorf("result = %+v, want the merge-base error", res)
		}
		unmoved()
	})
	for first, name := range map[int]string{1: "pull --with-base", 2: "pull --with-base, second check"} {
		t.Run(name, func(t *testing.T) {
			r, unmoved := setup(t, first)
			buf := &bytes.Buffer{}
			out := ffSyncBranch(ctx, r, buf, "origin", "main", true, branchLabeler("main"))
			if out.Result != "error" || !strings.Contains(buf.String(), "injected") {
				t.Errorf("result = %q, want error\n%s", out.Result, buf)
			}
			unmoved()
		})
	}
	t.Run("sync --fetch", func(t *testing.T) {
		r, unmoved := setup(t, 1)
		if _, _, _, err := fastForwardLocalBase(ctx, r, "main", "origin"); err == nil || !strings.Contains(err.Error(), "injected") {
			t.Errorf("err = %v, want the merge-base error", err)
		}
		unmoved()
	})
	t.Run("sync --upstream-only", func(t *testing.T) {
		r, _ := setup(t, 1)
		_, err := syncOne(ctx, r, "feat/x", "refs/remotes/origin/main", true)
		var diverged *DivergedError
		if err == nil || errors.As(err, &diverged) || !strings.Contains(err.Error(), "injected") {
			t.Errorf("err = %v, want the merge-base error", err)
		}
	})
	t.Run("ship", func(t *testing.T) {
		r, _ := setup(t, 1)
		cfg := testShipConfig()
		_, err := buildShipPlan(ctx, r, cfg, shipFlags{})
		if err == nil || stateFrom(err) == envStateBlocked || !strings.Contains(err.Error(), "injected") {
			t.Errorf("err = %v, want the merge-base error", err)
		}
	})
}
