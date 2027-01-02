package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/testutil"
)

// setupSelfBehind returns a clone on feat/x, which has a local main to
// integrate and an origin/feat/x that is one commit ahead.
func setupSelfBehind(t *testing.T) *testutil.Repo {
	t.Helper()
	upstream, downstream := setupFeatureFromMain(t)
	advanceRemoteMain(t, upstream, downstream)
	downstream.RunGit("push", "-q", "-u", "origin", "feat/x")
	old := downstream.RunGit("rev-parse", "HEAD")
	downstream.WriteFile("remote.txt", "from the other machine\n")
	downstream.Commit("remote")
	downstream.RunGit("push", "-q")
	downstream.RunGit("reset", "-q", "--hard", old)
	downstream.RunGit("fetch", "-q", "origin", "main:main")
	return downstream
}

// When gk cannot catch up with origin/<self>, going on would rebase the branch
// without the commits that are there, and report success.
func TestSyncStopsWhenSelfFFFails(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt func(t *testing.T, repo *testutil.Repo)
		want    string
	}{
		"comparison": {func(t *testing.T, _ *testutil.Repo) {
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			script := `#!/bin/sh
case " $* " in
*" merge-base --is-ancestor "*" refs/remotes/origin/feat/x "*) echo injected >&2; exit 128 ;;
esac
exec "$TEST_GIT" "$@"
`
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TEST_GIT", realGit)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		}, "injected"},
		"untracked file in the way": {func(t *testing.T, repo *testutil.Repo) {
			repo.WriteFile("remote.txt", "mine\n")
		}, "remote.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := setupSelfBehind(t)
			head := repo.RunGit("rev-parse", "HEAD")
			tc.breakIt(t, repo)
			cmd, buf := buildSyncCmd(t, repo.Dir, "--base", "main")
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "origin/feat/x") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one with origin/feat/x and %q\n%s", err, tc.want, buf)
			}
			if got := repo.RunGit("rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved: %s -> %s", head, got)
			}
		})
	}
}

// Diverged history is no failure: the base integration still runs.
func TestSyncSkipsSelfFFWhenDiverged(t *testing.T) {
	repo := setupSelfBehind(t)
	repo.WriteFile("local.txt", "local\n")
	repo.Commit("local")
	cmd, buf := buildSyncCmd(t, repo.Dir, "--base", "main")
	if err := cmd.Execute(); err != nil {
		t.Fatalf("sync: %v\n%s", err, buf)
	}
	if got, want := repo.RunGit("merge-base", "HEAD", "main"), repo.RunGit("rev-parse", "main"); got != want {
		t.Errorf("main is not integrated: merge base %s, want %s", got, want)
	}
	if got := repo.RunGit("log", "--format=%s", "main..HEAD"); got != "local" {
		t.Errorf("commits on top of main = %q, want only the local one", got)
	}
	if strings.Contains(buf.String(), "self-ff:") {
		t.Errorf("the summary reports a fast-forward of self:\n%s", buf)
	}
}

// The changes that --autostash put away come back when the sync stops.
func TestSyncSelfFFFailureRestoresAutostash(t *testing.T) {
	repo := setupSelfBehind(t)
	repo.WriteFile("remote.txt", "mine\n")
	repo.WriteFile("a.txt", "edited\n")
	cmd, buf := buildSyncCmd(t, repo.Dir, "--base", "main", "--autostash")
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "origin/feat/x") {
		t.Fatalf("err = %v, want a failed fast-forward to origin/feat/x\n%s", err, buf)
	}
	if got := repo.RunGit("status", "--porcelain"); got != " M a.txt\n?? remote.txt" {
		t.Errorf("status = %q, want the edit and the untracked file", got)
	}
	for file, want := range map[string]string{"a.txt": "edited\n", "remote.txt": "mine\n"} {
		if got, err := os.ReadFile(filepath.Join(repo.Dir, file)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", file, got, err, want)
		}
	}
	if got := repo.RunGit("stash", "list"); got != "" {
		t.Errorf("stash left: %s", got)
	}
}
