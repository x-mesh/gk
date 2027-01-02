package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/testutil"
)

// holdBase makes a linked worktree of repo use main in the given way.
func holdBase(t *testing.T, repo *testutil.Repo, how string) *testutil.Repo {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main-wt")
	repo.RunGit("branch", "side", "main")
	repo.RunGit("worktree", "add", "-q", path, "side")
	wt := testutil.Attach(t, path)
	wt.WriteFile("a.txt", "side\n")
	wt.Commit("side")
	wt.RunGit("checkout", "-q", "main")
	switch how {
	case "checkout":
	case "rebase":
		wt.WriteFile("a.txt", "main\n")
		wt.Commit("local main")
		if out, err := wt.TryGit("rebase", "side"); err == nil {
			t.Fatalf("rebase did not stop: %s", out)
		}
	case "bisect":
		wt.RunGit("bisect", "start")
		wt.RunGit("checkout", "-q", "--detach")
	default:
		t.Fatalf("unknown hold %q", how)
	}
	return wt
}

// advanceRemoteMain puts a commit that adds new.txt on top of local main and
// makes it the remote's main.
func advanceRemoteMain(t *testing.T, upstream, downstream *testutil.Repo) string {
	t.Helper()
	upstream.RunGit("checkout", "-q", "--detach")
	downstream.RunGit("push", "-q", "-f", "origin", "main:refs/heads/main")
	upstream.RunGit("checkout", "-q", "main")
	upstream.WriteFile("new.txt", "new\n")
	return upstream.Commit("feat: new")
}

func TestSyncFetch_BaseInUse(t *testing.T) {
	t.Setenv("GIT_EDITOR", "true")
	for _, how := range []string{"checkout", "rebase", "bisect"} {
		for _, flag := range []string{"--fetch", "--fetch-only"} {
			t.Run(how+" "+flag, func(t *testing.T) {
				upstream, downstream := setupFeatureFromMain(t)
				wt := holdBase(t, downstream, how)
				remoteTip := advanceRemoteMain(t, upstream, downstream)
				main := downstream.RunGit("rev-parse", "main")
				feature := downstream.RunGit("rev-parse", "HEAD")
				status := wt.RunGit("status", "--porcelain")

				root, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", flag)
				if err := root.Execute(); err != nil {
					t.Fatalf("sync: %v\n%s", err, buf)
				}

				if got := downstream.RunGit("rev-parse", "main"); got != main {
					t.Errorf("main moved: %s -> %s", main, got)
				}
				if got := wt.RunGit("status", "--porcelain"); got != status {
					t.Errorf("worktree status = %q, want %q", got, status)
				}
				want := remoteTip
				if flag == "--fetch-only" {
					want = feature
				}
				if got := downstream.RunGit("rev-parse", "HEAD"); got != want {
					t.Errorf("HEAD = %s, want %s", got, want)
				}
				if out := buf.String(); !strings.Contains(out, "main-wt") || strings.Contains(out, "STALE BASE") {
					t.Errorf("output must name the worktree and not call the base stale:\n%s", out)
				}
				if how == "rebase" {
					wt.WriteFile("a.txt", "resolved\n")
					wt.RunGit("add", "a.txt")
					if out, err := wt.TryGit("rebase", "--continue"); err != nil {
						t.Errorf("rebase --continue: %v\n%s", err, out)
					}
				}
			})
		}
	}
}

// A base in use does not change which commits sync integrates when the remote
// has nothing to fast-forward to.
func TestSyncFetch_BaseInUseAndAheadUsesLocalBase(t *testing.T) {
	_, downstream := setupFeatureFromMain(t)
	wt := holdBase(t, downstream, "checkout")
	wt.WriteFile("local.txt", "local\n")
	tip := wt.Commit("local only")

	root, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", "--fetch")
	if err := root.Execute(); err != nil {
		t.Fatalf("sync: %v\n%s", err, buf)
	}
	if got := downstream.RunGit("rev-parse", "HEAD"); got != tip {
		t.Errorf("HEAD = %s, want the local main %s\n%s", got, tip, buf)
	}
}

func TestSyncFetch_FreeBaseStillMoves(t *testing.T) {
	upstream, downstream := setupFeatureFromMain(t)
	remoteTip := advanceRemoteMain(t, upstream, downstream)
	root, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", "--fetch")
	if err := root.Execute(); err != nil {
		t.Fatalf("sync: %v\n%s", err, buf)
	}
	for _, ref := range []string{"main", "HEAD"} {
		if got := downstream.RunGit("rev-parse", ref); got != remoteTip {
			t.Errorf("%s = %s, want %s", ref, got, remoteTip)
		}
	}
}

func TestPullWithBase_BaseInUse(t *testing.T) {
	t.Setenv("GIT_EDITOR", "true")
	for _, how := range []string{"rebase", "bisect"} {
		t.Run(how, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			downstream.RunGit("push", "-q", "-u", "origin", "feat/x")
			holdBase(t, downstream, how)
			advanceRemoteMain(t, upstream, downstream)
			main := downstream.RunGit("rev-parse", "main")

			cmd := pullCoreCmd(t, downstream.Dir)
			if err := cmd.Flags().Set("with-base", "true"); err != nil {
				t.Fatal(err)
			}
			stderr := &bytes.Buffer{}
			cmd.SetErr(stderr)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("pull: %v\n%s", err, stderr)
			}
			if got := downstream.RunGit("rev-parse", "main"); got != main {
				t.Errorf("main moved: %s -> %s", main, got)
			}
			if out := stderr.String(); !strings.Contains(out, "unfinished "+how) || !strings.Contains(out, "main-wt") {
				t.Errorf("want a note with the operation and the worktree:\n%s", out)
			}
		})
	}
}

func TestRefresh_BranchInUse(t *testing.T) {
	t.Setenv("GIT_EDITOR", "true")
	for _, how := range []string{"checkout", "rebase", "bisect"} {
		t.Run(how, func(t *testing.T) {
			upstream, downstream := setupMainDevelopClone(t)
			wt := holdBase(t, downstream, how)
			advanceRemoteMain(t, upstream, downstream)
			upstream.Checkout("develop")
			upstream.WriteFile("dev.txt", "dev\n")
			develop := upstream.Commit("develop")
			main := downstream.RunGit("rev-parse", "main")
			status := wt.RunGit("status", "--porcelain")

			root, buf := buildRefreshCmd(t, downstream.Dir, "main", "develop")
			if err := root.Execute(); err != nil {
				t.Fatalf("refresh: %v\n%s", err, buf)
			}
			if got := downstream.RunGit("rev-parse", "main"); got != main {
				t.Errorf("main moved: %s -> %s", main, got)
			}
			if got := wt.RunGit("status", "--porcelain"); got != status {
				t.Errorf("worktree status = %q, want %q", got, status)
			}
			if got := downstream.RunGit("rev-parse", "develop"); got != develop {
				t.Errorf("develop = %s, want %s: a branch in use must not stop the others", got, develop)
			}
			if out := buf.String(); !strings.Contains(out, "main-wt") || !strings.Contains(out, "1 skipped") {
				t.Errorf("want the worktree and one skipped branch:\n%s", out)
			}
		})
	}
}

func TestApplyBranchTrackingFix_BranchInUse(t *testing.T) {
	t.Setenv("GIT_EDITOR", "true")
	for _, how := range []string{"checkout", "rebase", "bisect"} {
		t.Run(how, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			wt := holdBase(t, downstream, how)
			advanceRemoteMain(t, upstream, downstream)
			downstream.RunGit("fetch", "-q", "origin")
			downstream.RunGit("branch", "--unset-upstream", "main")
			main := downstream.RunGit("rev-parse", "main")
			status := wt.RunGit("status", "--porcelain")

			o := untrackedDivergent{Branch: "main", Implicit: "origin/main", Behind: 1}
			err := applyBranchTrackingFix(context.Background(), execRunnerFor(downstream), "ff", o, false)
			if err == nil || !strings.Contains(err.Error(), "main-wt") {
				t.Errorf("err = %v, want one that names the worktree", err)
			}
			// The branch has an upstream now, so doctor does not offer it again.
			if err != nil && (!strings.Contains(err.Error(), "gk pull") || strings.Contains(err.Error(), "again")) {
				t.Errorf("err = %v, want gk pull as the next step", err)
			}
			if got := downstream.RunGit("rev-parse", "main"); got != main {
				t.Errorf("main moved: %s -> %s", main, got)
			}
			if got := wt.RunGit("status", "--porcelain"); got != status {
				t.Errorf("worktree status = %q, want %q", got, status)
			}
			if got := downstream.RunGit("rev-parse", "--abbrev-ref", "main@{upstream}"); got != "origin/main" {
				t.Errorf("upstream = %q, want origin/main", got)
			}
		})
	}
}

// git resolves the short name origin/main to a local branch or a tag of that
// name before the remote-tracking ref.
func TestSyncFetch_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	for _, kind := range []string{"branch", "tag"} {
		for _, held := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s held=%v", kind, held), func(t *testing.T) {
				upstream, downstream := setupFeatureFromMain(t)
				if held {
					holdBase(t, downstream, "checkout")
				}
				remoteTip := advanceRemoteMain(t, upstream, downstream)
				decoy := downstream.RunGit("commit-tree", "main^{tree}", "-p", "main", "-m", "decoy")
				downstream.RunGit(kind, "origin/main", decoy)

				root, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", "--fetch")
				if err := root.Execute(); err != nil {
					t.Fatalf("sync: %v\n%s", err, buf)
				}
				if got := downstream.RunGit("rev-parse", "HEAD"); got != remoteTip {
					t.Errorf("HEAD = %s, want the remote main %s (decoy %s)", got, remoteTip, decoy)
				}
				if strings.Contains(buf.String(), "refs/remotes/") {
					t.Errorf("output shows the full ref name:\n%s", buf)
				}
			})
		}
	}
}

// When gk cannot tell whether the base is free, sync must not report success
// without the commits that --fetch asked for.
func TestSyncFetch_FailsWhenWorktreesAreUnknown(t *testing.T) {
	for _, flag := range []string{"--fetch", "--fetch-only"} {
		t.Run(flag, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			advanceRemoteMain(t, upstream, downstream)
			head := downstream.RunGit("rev-parse", "HEAD")
			main := downstream.RunGit("rev-parse", "main")

			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			shim := "#!/bin/sh\ncase \"$*\" in *'worktree list'*) echo injected >&2; exit 128;; esac\nexec '" + realGit + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			root, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", flag)
			if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "injected") {
				t.Errorf("err = %v, want the worktree error\n%s", err, buf)
			}
			for ref, want := range map[string]string{"HEAD": head, "main": main} {
				if got := downstream.RunGit("rev-parse", ref); got != want {
					t.Errorf("%s moved: %s -> %s", ref, want, got)
				}
			}
		})
	}
}
