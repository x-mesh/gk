package cli

import (
	"bytes"
	"strings"
	"testing"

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
		root, buf := buildSyncCmd(downstream.Dir, "--base", "main", "--fetch", "--strategy", "merge")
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

				root, buf := buildRefreshCmd(downstream.Dir, "main")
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
