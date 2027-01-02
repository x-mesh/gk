package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// shadowRemoteRef creates a local branch or a tag with the short name of a
// remote-tracking ref, one commit on top of local main. git resolves the short
// name to it before the remote-tracking ref.
func shadowRemoteRef(t *testing.T, repo *testutil.Repo, kind, name string) {
	t.Helper()
	decoy := repo.RunGit("commit-tree", "main^{tree}", "-p", "main", "-m", "decoy")
	repo.RunGit(kind, name, decoy)
}

func TestPull_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	onMain := func(r *testutil.Repo) { r.Checkout("main") }
	diverge := func(r *testutil.Repo) {
		r.Checkout("main")
		r.WriteFile("local.txt", "local\n")
		r.Commit("local")
	}
	cases := []struct {
		name  string
		setup func(*testutil.Repo)
		flags map[string]string
		check string // the rev that must be the remote main
	}{
		{"tracked", onMain, nil, "HEAD"},
		{"tracking ref missing", func(r *testutil.Repo) {
			r.Checkout("main")
			r.RunGit("update-ref", "-d", "refs/remotes/origin/main")
		}, nil, "HEAD"},
		{"from", onMain, map[string]string{"from": "origin"}, "HEAD"},
		{"same name", func(r *testutil.Repo) {
			r.Checkout("main")
			r.RunGit("branch", "--unset-upstream")
		}, nil, "HEAD"},
		{"base fallback", func(*testutil.Repo) {}, nil, "HEAD"},
		{"diverged merge", diverge, map[string]string{"merge": "true"}, "HEAD^2"},
		{"diverged rebase", diverge, map[string]string{"rebase": "true"}, "HEAD~1"},
		{"with base", func(*testutil.Repo) {}, map[string]string{"with-base": "true"}, "refs/heads/main"},
	}
	for _, kind := range []string{"branch", "tag"} {
		for _, tc := range cases {
			t.Run(kind+" "+tc.name, func(t *testing.T) {
				upstream, downstream := setupFeatureFromMain(t)
				remoteTip := advanceRemoteMain(t, upstream, downstream)
				shadowRemoteRef(t, downstream, kind, "origin/main")
				tc.setup(downstream)

				cmd := pullCoreCmd(t, downstream.Dir)
				for k, v := range tc.flags {
					if err := cmd.Flags().Set(k, v); err != nil {
						t.Fatal(err)
					}
				}
				buf := &bytes.Buffer{}
				cmd.SetOut(buf)
				cmd.SetErr(buf)
				if err := cmd.Execute(); err != nil {
					t.Fatalf("pull: %v\n%s", err, buf)
				}
				if got := downstream.RunGit("rev-parse", tc.check); got != remoteTip {
					t.Errorf("%s = %s, want the remote main %s\n%s", tc.check, got, remoteTip, buf)
				}
				// The subject of a merge commit has the name that git resolves.
				out := strings.ReplaceAll(buf.String(), "branch 'remotes/origin/main'", "")
				if strings.Contains(out, "remotes/") {
					t.Errorf("output shows a long ref name:\n%s", buf)
				}
			})
		}
	}
}

func TestPullFetchOnly_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	upstream, downstream := setupFeatureFromMain(t)
	advanceRemoteMain(t, upstream, downstream)
	upstream.WriteFile("new2.txt", "new\n")
	upstream.Commit("feat: new 2")
	shadowRemoteRef(t, downstream, "branch", "origin/main")
	downstream.Checkout("main")

	cmd := pullCoreCmd(t, downstream.Dir)
	if err := cmd.Flags().Set("fetch-only", "true"); err != nil {
		t.Fatal(err)
	}
	buf := &bytes.Buffer{}
	cmd.SetErr(buf)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("pull: %v\n%s", err, buf)
	}
	if out := stripped(buf.String()); !strings.Contains(out, "fetched origin/main: +2 commits") {
		t.Errorf("want the two remote commits:\n%s", out)
	}
}

// A local branch called origin/feat/x is not a remote branch to pull from.
func TestPull_LocalBranchIsNotTheSameNameRemoteBranch(t *testing.T) {
	upstream, downstream := setupFeatureFromMain(t)
	remoteTip := advanceRemoteMain(t, upstream, downstream)
	shadowRemoteRef(t, downstream, "branch", "origin/feat/x")

	cmd := pullCoreCmd(t, downstream.Dir)
	buf := &bytes.Buffer{}
	cmd.SetErr(buf)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("pull: %v\n%s", err, buf)
	}
	if got := downstream.RunGit("rev-parse", "HEAD"); got != remoteTip {
		t.Errorf("HEAD = %s, want the remote main %s\n%s", got, remoteTip, buf)
	}
}

func TestPull_RemoteCalledRemotes(t *testing.T) {
	upstream, downstream := setupFeatureFromMain(t)
	remoteTip := advanceRemoteMain(t, upstream, downstream)
	downstream.RunGit("remote", "rename", "origin", "remotes")
	downstream.Checkout("main")

	cmd := pullCoreCmd(t, downstream.Dir)
	buf := &bytes.Buffer{}
	cmd.SetErr(buf)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("pull: %v\n%s", err, buf)
	}
	if got := downstream.RunGit("rev-parse", "HEAD"); got != remoteTip {
		t.Errorf("HEAD = %s, want the remote main %s\n%s", got, remoteTip, buf)
	}
}

// git copies the ref name that it gets into the subject of the merge commit.
func TestMergeSubjectKeepsShortRemoteName(t *testing.T) {
	const want = "Merge remote-tracking branch 'origin/main'"
	t.Run("pull", func(t *testing.T) {
		upstream, downstream := setupFeatureFromMain(t)
		advanceRemoteMain(t, upstream, downstream)
		downstream.Checkout("main")
		downstream.WriteFile("local.txt", "local\n")
		downstream.Commit("local")
		cmd := pullCoreCmd(t, downstream.Dir)
		if err := cmd.Flags().Set("merge", "true"); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Execute(); err != nil {
			t.Fatalf("pull: %v", err)
		}
		if got := downstream.RunGit("log", "-1", "--format=%s"); got != want {
			t.Errorf("subject = %q, want %q", got, want)
		}
	})
	t.Run("sync with the base in use", func(t *testing.T) {
		upstream, downstream := setupFeatureFromMain(t)
		holdBase(t, downstream, "checkout")
		advanceRemoteMain(t, upstream, downstream)
		downstream.WriteFile("local.txt", "local\n")
		downstream.Commit("local")
		root, buf := buildSyncCmd(t, downstream.Dir, "--base", "main", "--fetch", "--strategy", "merge")
		if err := root.Execute(); err != nil {
			t.Fatalf("sync: %v\n%s", err, buf)
		}
		if got := downstream.RunGit("log", "-1", "--format=%s"); got != want+" into feat/x" {
			t.Errorf("subject = %q, want %q", got, want+" into feat/x")
		}
	})
}

func TestRefresh_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	for _, kind := range []string{"branch", "tag"} {
		for _, current := range []string{"main", "feat/x"} {
			t.Run(kind+" on "+current, func(t *testing.T) {
				upstream, downstream := setupFeatureFromMain(t)
				remoteTip := advanceRemoteMain(t, upstream, downstream)
				shadowRemoteRef(t, downstream, kind, "origin/main")
				downstream.Checkout(current)

				root, buf := buildRefreshCmd(t, downstream.Dir, "main")
				if err := root.Execute(); err != nil {
					t.Fatalf("refresh: %v\n%s", err, buf)
				}
				if got := downstream.RunGit("rev-parse", "refs/heads/main"); got != remoteTip {
					t.Errorf("main = %s, want the remote main %s\n%s", got, remoteTip, buf)
				}
				if got := downstream.RunGit("status", "--porcelain"); got != "" {
					t.Errorf("status = %q", got)
				}
			})
		}
	}
}

// remoteNameShadows are the sets of local branches that hide refs/remotes/origin/main.
var remoteNameShadows = map[string][]string{
	"none":  nil,
	"short": {"origin/main"},
	"both":  {"origin/main", "remotes/origin/main"},
}

func TestPull_IgnoresBothShortRemoteNames(t *testing.T) {
	for _, flag := range []string{"", "merge"} {
		t.Run("flag="+flag, func(t *testing.T) {
			upstream, downstream := setupFeatureFromMain(t)
			remoteTip := advanceRemoteMain(t, upstream, downstream)
			for _, name := range remoteNameShadows["both"] {
				shadowRemoteRef(t, downstream, "branch", name)
			}
			downstream.Checkout("main")
			cmd := pullCoreCmd(t, downstream.Dir)
			check := "HEAD"
			if flag != "" {
				downstream.WriteFile("local.txt", "local\n")
				downstream.Commit("local")
				if err := cmd.Flags().Set(flag, "true"); err != nil {
					t.Fatal(err)
				}
				check = "HEAD^2"
			}
			buf := &bytes.Buffer{}
			cmd.SetErr(buf)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("pull: %v\n%s", err, buf)
			}
			if got := downstream.RunGit("rev-parse", check); got != remoteTip {
				t.Errorf("%s = %s, want the remote main %s\n%s", check, got, remoteTip, buf)
			}
			if strings.Contains(buf.String(), "missing locally") {
				t.Errorf("the remote-tracking ref is not missing:\n%s", buf)
			}
		})
	}
}

func TestSync_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	t.Setenv(deprecationEnvVar, "1")
	for shadow, names := range remoteNameShadows {
		setup := func(t *testing.T) (*testutil.Repo, string) {
			upstream, downstream := setupFeatureFromMain(t)
			remoteTip := advanceRemoteMain(t, upstream, downstream)
			for _, name := range names {
				shadowRemoteRef(t, downstream, "branch", name)
			}
			downstream.RunGit("fetch", "-q", "origin")
			return downstream, remoteTip
		}
		run := func(t *testing.T, repo *testutil.Repo, args ...string) string {
			root, buf := buildSyncCmd(t, repo.Dir, args...)
			if err := root.Execute(); err != nil {
				t.Fatalf("sync: %v\n%s", err, buf)
			}
			return stripped(buf.String())
		}

		t.Run(shadow+" self fast-forward", func(t *testing.T) {
			repo, remoteTip := setup(t)
			repo.RunGit("config", "branch.feat/x.remote", "origin")
			repo.RunGit("config", "branch.feat/x.merge", "refs/heads/main")
			out := run(t, repo, "--base", "main")
			if got := repo.RunGit("rev-parse", "HEAD"); got != remoteTip {
				t.Errorf("HEAD = %s, want the remote main %s\n%s", got, remoteTip, out)
			}
		})
		t.Run(shadow+" upstream only", func(t *testing.T) {
			repo, remoteTip := setup(t)
			repo.Checkout("main")
			out := run(t, repo, "--upstream-only")
			if got := repo.RunGit("rev-parse", "refs/heads/main"); got != remoteTip {
				t.Errorf("main = %s, want the remote main %s\n%s", got, remoteTip, out)
			}
			if !strings.Contains(out, "(origin/main)") {
				t.Errorf("want the short upstream name:\n%s", out)
			}
		})
		t.Run(shadow+" stale base", func(t *testing.T) {
			repo, _ := setup(t)
			// main equals the decoys, and differs from the remote main.
			repo.Checkout("main")
			repo.WriteFile("local.txt", "local\n")
			repo.Commit("local")
			for _, name := range names {
				repo.RunGit("branch", "-f", name, "main")
			}
			repo.Checkout("feat/x")
			if out := run(t, repo, "--base", "main"); !strings.Contains(out, "↑1 local · ↓1 origin") {
				t.Errorf("want the distance to the remote main:\n%s", out)
			}
		})
	}
}

func TestSyncUpstreamOnly_MissingTrackingRef(t *testing.T) {
	_, downstream := setupFeatureFromMain(t)
	downstream.Checkout("main")
	downstream.RunGit("update-ref", "-d", "refs/remotes/origin/main")
	root, buf := buildSyncCmd(t, downstream.Dir, "--upstream-only", "--no-fetch")
	if err := root.Execute(); err != nil {
		t.Fatalf("sync: %v\n%s", err, buf)
	}
	if !strings.Contains(buf.String(), "no upstream") {
		t.Errorf("want the no-upstream report:\n%s", buf)
	}
}

// git resolves main to a tag of that name before the branch.
func TestSync_IgnoresTagNamedLikeBase(t *testing.T) {
	setup := func(t *testing.T) (*testutil.Repo, string) {
		_, repo := setupFeatureFromMain(t)
		repo.RunGit("tag", "main")
		tip := repo.RunGit("commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "new main")
		repo.RunGit("update-ref", "refs/heads/main", tip)
		return repo, tip
	}
	t.Run("integrate", func(t *testing.T) {
		repo, tip := setup(t)
		root, buf := buildSyncCmd(t, repo.Dir, "--base", "main")
		if err := root.Execute(); err != nil {
			t.Fatalf("sync: %v\n%s", err, buf)
		}
		if got := repo.RunGit("rev-parse", "HEAD"); got != tip {
			t.Errorf("HEAD = %s, want the branch main %s\n%s", got, tip, buf)
		}
		if strings.Contains(buf.String(), "refs/") {
			t.Errorf("output shows a full ref name:\n%s", buf)
		}
	})
	t.Run("fetch only", func(t *testing.T) {
		repo, _ := setup(t)
		root, buf := buildSyncCmd(t, repo.Dir, "--base", "main", "--fetch-only")
		if err := root.Execute(); err != nil {
			t.Fatalf("sync: %v\n%s", err, buf)
		}
		if out := stripped(buf.String()); !strings.Contains(out, "fetched main: +1 commit") {
			t.Errorf("want one commit of the branch main:\n%s", out)
		}
	})
}

func TestSyncMergeSubjectKeepsShortBaseName(t *testing.T) {
	_, repo := setupFeatureFromMain(t)
	repo.RunGit("update-ref", "refs/heads/main", repo.RunGit("commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "new main"))
	repo.WriteFile("local.txt", "local\n")
	repo.Commit("local")
	root, buf := buildSyncCmd(t, repo.Dir, "--base", "main", "--strategy", "merge")
	if err := root.Execute(); err != nil {
		t.Fatalf("sync: %v\n%s", err, buf)
	}
	if got := repo.RunGit("log", "-1", "--format=%s"); got != "Merge branch 'main' into feat/x" {
		t.Errorf("subject = %q", got)
	}
}

func TestWorktreeDefaultBranch_IgnoresLocalRefNamedLikeRemote(t *testing.T) {
	for shadow, names := range remoteNameShadows {
		t.Run(shadow, func(t *testing.T) {
			_, downstream := setupFeatureFromMain(t)
			downstream.RunGit("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			for _, name := range names {
				shadowRemoteRef(t, downstream, "branch", name)
			}
			got, ok := probeDefaultBranchForWorktree(context.Background(), &git.ExecRunner{Dir: downstream.Dir})
			if got != "main" || !ok {
				t.Errorf("default branch = %q, %v, want main, true", got, ok)
			}
		})
	}
}

func TestWorktreeDefaultBranch_RemoteHeadOnLocalBranch(t *testing.T) {
	for _, branch := range []string{"main", "release/1.x"} {
		t.Run(branch, func(t *testing.T) {
			repo := testutil.NewRepo(t)
			if branch != "main" {
				repo.RunGit("branch", branch)
			}
			repo.RunGit("symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/"+branch)
			got, ok := probeDefaultBranchForWorktree(context.Background(), &git.ExecRunner{Dir: repo.Dir})
			if got != branch || !ok {
				t.Errorf("default branch = %q, %v, want %s, true", got, ok, branch)
			}
		})
	}
}
