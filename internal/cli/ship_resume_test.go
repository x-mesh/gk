package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// shipResumeFixture is a develop branch with one commit since v0.1.0, a main
// that can fast-forward to it, and a bare remote that can refuse a ref.
type shipResumeFixture struct {
	t      *testing.T
	repo   *testutil.Repo
	remote string
	checks string // one line for each preflight run
	cfg    *config.Config
}

func newShipResumeFixture(t *testing.T) *shipResumeFixture {
	t.Helper()
	repo := testutil.NewRepo(t)
	f := &shipResumeFixture{t: t, repo: repo, remote: filepath.Join(t.TempDir(), "remote.git"), checks: filepath.Join(t.TempDir(), "checks")}
	repo.WriteFile("CHANGELOG.md", "# Changelog\n\n## [Unreleased]\n\n## [0.1.0] - 2026-01-01\n")
	repo.WriteFile(".gitignore", ".gk.yaml\n")
	repo.Commit("chore: init")
	repo.RunGit("branch", "-M", "main")
	repo.RunGit("tag", "-a", "v0.1.0", "-m", "v0.1.0")
	repo.RunGit("init", "-q", "--bare", f.remote)
	repo.RunGit("remote", "add", "origin", f.remote)
	repo.RunGit("push", "-q", "origin", "main", "v0.1.0")
	repo.RunGit("checkout", "-q", "-b", "develop")
	repo.WriteFile("CHANGELOG.md", "# Changelog\n\n## [Unreleased]\n\n### Fixed\n\n- A bug.\n\n## [0.1.0] - 2026-01-01\n")
	repo.Commit("fix: a bug")
	repo.RunGit("push", "-q", "-u", "origin", "develop")

	d := config.Defaults()
	f.cfg = &d
	f.cfg.BaseBranch, f.cfg.Remote = "main", "origin"
	f.cfg.Preflight.Steps = []config.PreflightStep{{Name: "check", Command: "echo run >> '" + f.checks + "'"}}
	return f
}

// refuse makes the remote reject pushes to the refs that match pattern.
func (f *shipResumeFixture) refuse(pattern string) {
	f.t.Helper()
	hook := "#!/bin/sh\ncase \"$1\" in " + pattern + ") echo 'connection lost' >&2; exit 1;; esac\n"
	if err := os.WriteFile(filepath.Join(f.remote, "hooks", "update"), []byte(hook), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *shipResumeFixture) accept() {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.remote, "hooks", "update")); err != nil {
		f.t.Fatal(err)
	}
}

func (f *shipResumeFixture) ship(flags shipFlags) (string, error) {
	f.t.Helper()
	flags.yes, flags.push = true, true
	var out bytes.Buffer
	err := runShipCore(context.Background(), shipDeps{
		Runner: &git.ExecRunner{Dir: f.repo.Dir}, Config: f.cfg, Out: &out, ErrOut: &out,
	}, flags)
	return out.String(), err
}

func (f *shipResumeFixture) preflightRuns() int {
	raw, _ := os.ReadFile(f.checks)
	return strings.Count(string(raw), "run")
}

func (f *shipResumeFixture) remoteRef(ref string) string {
	out, _, _ := (&git.ExecRunner{Dir: f.remote}).Run(context.Background(), "rev-parse", "--verify", "--quiet", ref)
	return strings.TrimSpace(string(out))
}

func (f *shipResumeFixture) assertReleased(tag, head string) {
	f.t.Helper()
	for _, ref := range []string{"refs/heads/develop", "refs/heads/main", "refs/tags/" + tag + "^{commit}"} {
		if got := f.remoteRef(ref); got != head {
			f.t.Errorf("remote %s = %q, want %s", ref, got, head)
		}
	}
	log := readTestFile(f.t, filepath.Join(f.repo.Dir, "CHANGELOG.md"))
	if n := strings.Count(log, "## ["+strings.TrimPrefix(tag, "v")+"]"); n != 1 {
		f.t.Errorf("CHANGELOG has %d sections for %s, want 1:\n%s", n, tag, log)
	}
}

// TestShipResume_ContinuesAfterAFailedPush covers a push cut off at each of its
// three steps. The second run must publish the release commit that is there, and
// not run preflight again.
func TestShipResume_ContinuesAfterAFailedPush(t *testing.T) {
	for _, tc := range []struct{ name, refuse string }{
		{"branch", "refs/heads/*"},
		{"base", "refs/heads/main"},
		{"tag", "refs/tags/*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newShipResumeFixture(t)
			f.refuse(tc.refuse)
			if out, err := f.ship(shipFlags{}); err == nil {
				t.Fatalf("the push must fail:\n%s", out)
			} else if hint := HintFrom(err); !strings.Contains(hint, "ship") {
				t.Errorf("hint = %q, want how to continue", hint)
			}
			head := strings.TrimSpace(f.repo.RunGit("rev-parse", "HEAD"))
			if f.remoteRef("refs/tags/v0.1.1") != "" {
				t.Fatal("the tag reached the remote")
			}

			// The plan shows the resume and changes nothing.
			f.accept()
			plan, err := f.ship(shipFlags{dryRun: true})
			if err != nil || !strings.Contains(plan, "v0.1.1") || !strings.Contains(plan, "Resume:") {
				t.Fatalf("dry run: %v\n%s", err, plan)
			}
			out, err := f.ship(shipFlags{})
			if err != nil {
				t.Fatalf("second run: %v\n%s", err, out)
			}
			if n := f.preflightRuns(); n != 1 {
				t.Errorf("preflight ran %d times, want 1", n)
			}
			if now := strings.TrimSpace(f.repo.RunGit("rev-parse", "HEAD")); now != head {
				t.Errorf("the second run made a new commit: %s, want %s", now, head)
			}
			f.assertReleased("v0.1.1", head)

			// The release is out, so the next run has nothing to continue.
			if _, err := f.ship(shipFlags{}); err == nil || !strings.Contains(err.Error(), "no commits since v0.1.1") {
				t.Errorf("third run = %v, want no commits", err)
			}
		})
	}
}

func TestShipResume_JSONPlan(t *testing.T) {
	f := newShipResumeFixture(t)
	f.refuse("refs/heads/*")
	_, _ = f.ship(shipFlags{})
	out, err := f.ship(shipFlags{dryRun: true, jsonOut: true})
	if err != nil {
		t.Fatal(err)
	}
	var plan shipPlanJSON
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !plan.Resume || plan.NextTag != "v0.1.1" || plan.LatestTag != "v0.1.0" || len(plan.Preflight) != 0 || plan.ChangelogDraft != "" {
		t.Errorf("plan = %+v", plan)
	}
}

// Another version or branch than the prepared one must not publish it, and must
// not start a second release on top of it.
func TestShipResume_BlocksAnotherRelease(t *testing.T) {
	f := newShipResumeFixture(t)
	f.refuse("refs/heads/*")
	_, _ = f.ship(shipFlags{})
	f.accept()
	for name, flags := range map[string]shipFlags{
		"version": {version: "0.3.0"},
		"bump":    {bump: "minor"},
	} {
		if out, err := f.ship(flags); err == nil || !strings.Contains(err.Error(), "v0.1.1") {
			t.Errorf("%s: err = %v\n%s", name, err, out)
		}
	}
	f.repo.RunGit("checkout", "-q", "main")
	if _, err := f.ship(shipFlags{}); err == nil || !strings.Contains(err.Error(), "it is on branch develop, and the current branch is main") {
		t.Errorf("other branch: err = %v", err)
	}
	if f.remoteRef("refs/tags/v0.1.1") != "" {
		t.Error("a blocked run published the release")
	}
	f.repo.RunGit("checkout", "-q", "develop")
	if out, err := f.ship(shipFlags{bump: "patch"}); err != nil {
		t.Errorf("the same bump must continue: %v\n%s", err, out)
	}
}

// When the remote moved, the release commit gets new commits on top of it, or a
// rebase rewrites it. That code was not checked, so preflight runs again, and the
// version section that is there must not be written a second time. The tag of the
// failed run stays unless fetch.prune is set, and must not count as a release.
func TestShipResume_NewCommitsRunPreflightAgain(t *testing.T) {
	for _, prune := range []string{"false", "true"} {
		for _, tc := range []struct {
			name, log string
			change    func(*testutil.Repo)
		}{
			{"added", "fix: more\nrelease: v0.1.1\nfix: a bug", func(r *testutil.Repo) { r.Commit("fix: more") }},
			{"rewritten", "release: v0.1.1\nfix: a bug", func(r *testutil.Repo) {
				r.RunGit("branch", "-f", "main", "origin/main")
				r.RunGit("add", "-A")
				r.RunGit("commit", "-q", "--amend", "--no-edit")
			}},
		} {
			t.Run(tc.name+"/prune="+prune, func(t *testing.T) {
				f := newShipResumeFixture(t)
				f.repo.RunGit("config", "fetch.prune", prune)
				f.cfg.Preflight.Steps = append(f.cfg.Preflight.Steps, config.PreflightStep{Name: "commit-lint", Command: "commit-lint"})
				f.refuse("refs/heads/*")
				_, _ = f.ship(shipFlags{})
				f.accept()
				f.repo.WriteFile("more.txt", "more\n")
				tc.change(f.repo)
				if out, err := f.ship(shipFlags{}); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				if n := f.preflightRuns(); n != 2 {
					t.Errorf("preflight ran %d times, want 2", n)
				}
				f.assertReleased("v0.1.1", strings.TrimSpace(f.repo.RunGit("rev-parse", "HEAD")))
				if log := f.repo.RunGit("log", "--format=%s", "v0.1.0..HEAD"); log != tc.log {
					t.Errorf("the commits were rewritten:\n%s", log)
				}
			})
		}
	}
}

// Only the release commits that ship wrote skip commit-lint. One that a user
// wrote has to pass the configured types, also while a release is pending.
func TestShipResume_LintsAReleaseCommitOfTheUser(t *testing.T) {
	for _, pending := range []bool{false, true} {
		for _, subject := range []string{"release: v1.2.3", "release: v1.2.3custom"} {
			t.Run(fmt.Sprintf("%s/pending=%t", subject, pending), func(t *testing.T) {
				f := newShipResumeFixture(t)
				lint := func() error {
					return runShipCommitLint(context.Background(), &git.ExecRunner{Dir: f.repo.Dir}, f.cfg, shipPlan{LatestTag: "v0.1.0"})
				}
				if pending {
					f.refuse("refs/heads/*")
					_, _ = f.ship(shipFlags{})
				}
				if err := lint(); err != nil {
					t.Fatalf("before the user's commit: %v", err)
				}
				f.repo.WriteFile("more.txt", "more\n")
				f.repo.Commit(subject)
				if err := lint(); err == nil || !strings.Contains(err.Error(), "1 release commit message(s) failed") {
					t.Errorf("err = %v, want one lint failure", err)
				}
			})
		}
	}
}

// Each failed run can prepare another version. The release commits of all of
// them are ship's own, so none may fail the lint and get squashed.
func TestShipResume_AcceptsTheCommitsOfEachFailedRun(t *testing.T) {
	f := newShipResumeFixture(t)
	f.cfg.Preflight.Steps = append(f.cfg.Preflight.Steps, config.PreflightStep{Name: "commit-lint", Command: "commit-lint"})
	f.refuse("refs/heads/*")
	_, _ = f.ship(shipFlags{})
	f.repo.WriteFile("feat.txt", "feat\n")
	f.repo.Commit("feat: more")
	_, _ = f.ship(shipFlags{})
	f.accept()
	f.repo.WriteFile("fix.txt", "fix\n")
	f.repo.Commit("fix: last")
	if out, err := f.ship(shipFlags{}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f.assertReleased("v0.2.0", strings.TrimSpace(f.repo.RunGit("rev-parse", "HEAD")))
	want := "fix: last\nrelease: v0.2.0\nfeat: more\nrelease: v0.1.1\nfix: a bug"
	if log := f.repo.RunGit("log", "--format=%s", "v0.1.0..HEAD"); log != want {
		t.Errorf("the commits were rewritten:\n%s", log)
	}
}

// A tag that reached the remote by hand is a release, and ship must not move it.
func TestShipResume_KeepsAPublishedTag(t *testing.T) {
	f := newShipResumeFixture(t)
	f.refuse("refs/heads/*")
	_, _ = f.ship(shipFlags{})
	f.accept()
	f.repo.RunGit("push", "-q", "origin", "v0.1.1")
	published := f.remoteRef("refs/tags/v0.1.1")
	if published == "" {
		t.Fatal("the failed run left no tag to publish")
	}
	f.repo.WriteFile("more.txt", "more\n")
	f.repo.Commit("fix: more")
	if out, err := f.ship(shipFlags{}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f.assertReleased("v0.1.2", strings.TrimSpace(f.repo.RunGit("rev-parse", "HEAD")))
	if got := strings.TrimSpace(f.repo.RunGit("rev-parse", "refs/tags/v0.1.1")); got != published {
		t.Errorf("v0.1.1 moved to %s, want %s", got, published)
	}
}

// The first run was told to skip preflight, so the resumed one must say so and
// not claim that it passed.
func TestShipResume_KeepsASkippedPreflight(t *testing.T) {
	f := newShipResumeFixture(t)
	f.refuse("refs/heads/*")
	_, _ = f.ship(shipFlags{skipPreflight: true})
	f.accept()
	out, err := f.ship(shipFlags{})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "skipped in the first run") || strings.Contains(out, "passed in the first run") {
		t.Errorf("plan does not say that preflight was skipped:\n%s", out)
	}
}
