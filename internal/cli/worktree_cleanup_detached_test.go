package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

func cleanupRowAt(t *testing.T, rep worktreeCleanupJSON, path string) (worktreeCleanupEntry, bool) {
	t.Helper()
	// The parent resolves also for a worktree whose directory is gone, where
	// the macOS /var -> /private/var link would not resolve on the path itself.
	norm := func(p string) string { return filepath.Join(resolvePath(filepath.Dir(p)), filepath.Base(p)) }
	path = norm(path)
	for _, c := range rep.Candidates {
		if norm(c.Path) == path {
			return c, true
		}
	}
	for _, s := range rep.Skipped {
		if norm(s.Path) == path {
			return s, false
		}
	}
	t.Fatalf("no row for %s in %+v", path, rep)
	return worktreeCleanupEntry{}, false
}

func addDetachedWorktree(t *testing.T, repo *testutil.Repo, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	repo.RunGit("worktree", "add", "--detach", path)
	return path
}

// TestWorktreeCleanup_Detached covers --detached: a detached worktree is a
// candidate only when some ref holds its HEAD commit, and the dirty gate and
// the default exclusion still apply.
func TestWorktreeCleanup_Detached(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	cfg := &config.Config{BaseBranch: "main"}
	for _, msg := range []string{"two", "three", "four"} {
		repo.RunGit("commit", "--allow-empty", "-m", msg)
	}

	// A paused manual gk bisect: clean, unlocked, and on a commit of main.
	bisecting := addDetachedWorktree(t, repo, "bisecting")
	testutil.Attach(t, bisecting).RunGit("bisect", "start", "HEAD", "HEAD~3")

	onBranch := addDetachedWorktree(t, repo, "on-branch")
	offRef := addDetachedWorktree(t, repo, "off-ref")
	testutil.Attach(t, offRef).RunGit("commit", "--allow-empty", "-m", "only here")
	onRemote := addDetachedWorktree(t, repo, "on-remote")
	remoteOnly := testutil.Attach(t, onRemote)
	remoteOnly.RunGit("commit", "--allow-empty", "-m", "fetched deploy")
	repo.RunGit("update-ref", "refs/remotes/origin/deploy", remoteOnly.RunGit("rev-parse", "HEAD"))
	dirty := addDetachedWorktree(t, repo, "dirty")
	if err := os.WriteFile(filepath.Join(dirty, "note.md"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := addDetachedWorktree(t, repo, "gone")
	testutil.Attach(t, gone).RunGit("commit", "--allow-empty", "-m", "only in the gone worktree")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	collect := func(opts worktreeCleanupOpts) worktreeCleanupJSON {
		t.Helper()
		opts.merged = true
		rep, err := collectWorktreeCleanup(context.Background(), runner, cfg, opts, "", repo.Dir)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	t.Run("without --detached every detached worktree is kept", func(t *testing.T) {
		rep := collect(worktreeCleanupOpts{})
		for _, p := range []string{onBranch, offRef, onRemote, dirty, gone, bisecting} {
			row, cand := cleanupRowAt(t, rep, p)
			if cand || cleanupPrimaryReason(row) != reasonDetached {
				t.Fatalf("%s: candidate=%v reasons=%v, want kept as detached", p, cand, row.Reasons)
			}
			if row.Head == "" {
				t.Fatalf("%s: a detached row must carry its HEAD", p)
			}
		}
	})

	rep := collect(worktreeCleanupOpts{detached: true})
	cases := []struct {
		name      string
		path      string
		candidate bool
		reason    cleanupReason
	}{
		{"HEAD on a branch", onBranch, true, reasonDetachedReachable},
		{"HEAD only on a remote-tracking ref", onRemote, true, reasonDetachedReachable},
		{"HEAD on no ref", offRef, false, reasonDetachedUnreachable},
		{"uncommitted changes", dirty, false, reasonDirty},
		{"directory gone, HEAD on no ref", gone, false, reasonDetachedUnreachable},
		{"bisect in progress", bisecting, false, reasonInProgress},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row, cand := cleanupRowAt(t, rep, tc.path)
			if cand != tc.candidate {
				t.Fatalf("candidate = %v, want %v (reasons %v)", cand, tc.candidate, row.Reasons)
			}
			if !cleanupHasReason(row, tc.reason) {
				t.Fatalf("reasons = %v, want %s", row.Reasons, tc.reason)
			}
			if cand && row.Action != cleanupActionRemove {
				t.Fatalf("action = %q, want %q", row.Action, cleanupActionRemove)
			}
		})
	}

	t.Run("delete-branches never applies to a detached row", func(t *testing.T) {
		rep := collect(worktreeCleanupOpts{detached: true, deleteBranches: true})
		row, cand := cleanupRowAt(t, rep, onBranch)
		if !cand || row.Action != cleanupActionRemove {
			t.Fatalf("candidate=%v action=%q, want %q", cand, row.Action, cleanupActionRemove)
		}
	})

	t.Run("-y removes the reachable candidates only", func(t *testing.T) {
		var progress bytes.Buffer
		removed, failed := applyWorktreeCleanup(context.Background(), &progress, runner, rep.Candidates, worktreeCleanupOpts{detached: true})
		if len(failed) != 0 || len(removed) != 2 {
			t.Fatalf("removed %d, failed %+v", len(removed), failed)
		}
		for _, p := range []string{onBranch, onRemote} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("%s still exists (err %v)", p, err)
			}
		}
		for _, p := range []string{offRef, bisecting} {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("%s must stay: %v", p, err)
			}
		}
	})
}

// TestWorktreeCleanup_DetachedStale checks that --stale judges a detached
// worktree by the last move of its HEAD, not by the age of the commit: a
// worktree checked out today at an old commit is fresh.
func TestWorktreeCleanup_DetachedStale(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	old := time.Now().Add(-30 * 24 * time.Hour).UTC().Format(time.RFC3339)

	t.Setenv("GIT_COMMITTER_DATE", old)
	t.Setenv("GIT_AUTHOR_DATE", old)
	repo.RunGit("commit", "--allow-empty", "-m", "old deploy")
	aged := addDetachedWorktree(t, repo, "aged")
	os.Unsetenv("GIT_COMMITTER_DATE")
	os.Unsetenv("GIT_AUTHOR_DATE")
	fresh := addDetachedWorktree(t, repo, "fresh-at-old-commit")
	noReflog := addDetachedWorktree(t, repo, "no-reflog")
	reflog := testutil.Attach(t, noReflog).RunGit("rev-parse", "--path-format=absolute", "--git-path", "logs/HEAD")
	if err := os.Remove(reflog); err != nil {
		t.Fatal(err)
	}

	opts := worktreeCleanupOpts{detached: true, merged: true, stale: 7 * 24 * time.Hour}
	rep, err := collectWorktreeCleanup(context.Background(), runner, &config.Config{BaseBranch: "main"}, opts, "", repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if row, cand := cleanupRowAt(t, rep, aged); !cand || !cleanupHasReason(row, reasonStale) {
		t.Fatalf("aged: candidate=%v reasons=%v, want a stale candidate", cand, row.Reasons)
	}
	if row, cand := cleanupRowAt(t, rep, fresh); cand || cleanupPrimaryReason(row) != reasonFresh {
		t.Fatalf("fresh: candidate=%v reasons=%v, want kept as fresh", cand, row.Reasons)
	}
	if row, cand := cleanupRowAt(t, rep, noReflog); cand || cleanupPrimaryReason(row) != reasonAgeUnknown {
		t.Fatalf("no reflog: candidate=%v reasons=%v, want kept as age-unknown", cand, row.Reasons)
	}
}

func TestCleanupSkipNote_InProgress(t *testing.T) {
	row := worktreeCleanupEntry{Path: "/wt/bisect", Reasons: []string{"bisect", "in-progress"}, verdict: reasonInProgress}
	if got := cleanupSkipNote(row); !strings.Contains(got, "git bisect in progress") {
		t.Fatalf("note = %q, want it to name the bisect", got)
	}
}

func TestCleanupRowLabel_Detached(t *testing.T) {
	row := worktreeCleanupEntry{Path: "/wt/deploy", Head: "48f789d0123456789", Reasons: []string{"detached"}, verdict: reasonDetached}
	var out bytes.Buffer
	renderCleanupKept(&out, []worktreeCleanupEntry{row})
	if !strings.Contains(out.String(), "(detached 48f789d)") {
		t.Fatalf("kept line does not name the commit:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "--detached") {
		t.Fatalf("kept line does not point to --detached:\n%s", out.String())
	}
}

// TestClassifyCleanupEntry_DetachedRefCheckError keeps a detached worktree
// whose ref check fails as status-unreadable, not as a commit on no ref.
func TestClassifyCleanupEntry_DetachedRefCheckError(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	runner := &git.ExecRunner{Dir: repo.Dir}
	path := addDetachedWorktree(t, repo, "bad-head")
	e := WorktreeEntry{Path: path, Detached: true, Head: strings.Repeat("0", 40)}
	row, cand := classifyCleanupEntry(context.Background(), runner, e, worktreeCleanupOpts{detached: true}, nil, nil, "", repo.Dir)
	if cand || row.verdict != reasonStatusUnreadable || row.Error == "" {
		t.Fatalf("candidate=%v verdict=%s error=%q, want kept as status-unreadable with the error", cand, row.verdict, row.Error)
	}
}
