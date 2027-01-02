//go:build whatif

// Stress harness for BranchFF. The tests fail by design when WHATIF names a
// stress condition that breaks the contract, so the build tag keeps them out of
// the normal suite.
//
//	WHATIF=rebase go test -tags whatif -count=1 -run TestStressGuard ./internal/gitsafe/
package gitsafe

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

func stressOn(name string) bool {
	for _, s := range strings.Split(os.Getenv("WHATIF"), ",") {
		if s == name {
			return true
		}
	}
	return false
}

func isolate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"GIT_EDITOR": "true",
	} {
		t.Setenv(k, v)
	}
}

// hookRunner calls before ahead of every git call; a non-nil error replaces it.
type hookRunner struct {
	git.Runner
	before func(args []string) error
}

func (h hookRunner) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if err := h.before(args); err != nil {
		return nil, []byte(err.Error()), err
	}
	return h.Runner.Run(ctx, args...)
}

func isMove(args []string) bool {
	return args[0] == "update-ref" && args[1] == "-m"
}

func child(repo *testutil.Repo, parent, msg string) string {
	return repo.RunGit("commit-tree", parent+"^{tree}", "-p", parent, "-m", msg)
}

// rebasingRepo returns a repo whose linked worktree wt is stopped on a conflict
// while it rebases feature, and a commit that fast-forwards feature.
func rebasingRepo(t *testing.T) (repo *testutil.Repo, wt, next string) {
	repo = testutil.NewRepo(t)
	repo.WriteFile("f", "0\n")
	repo.Commit("base")
	repo.RunGit("branch", "feature")
	repo.WriteFile("f", "main\n")
	repo.Commit("main")
	wt = filepath.Join(t.TempDir(), "wt")
	repo.RunGit("worktree", "add", wt, "feature")
	w := testutil.Attach(t, wt)
	w.WriteFile("f", "feature\n")
	w.Commit("feature")
	if out, err := w.TryGit("rebase", "main"); err == nil {
		t.Fatalf("setup: rebase did not stop: %s", out)
	}
	return repo, wt, child(repo, "feature", "next")
}

// Conditions: rebase (the worktree holds feature through a stopped rebase, not
// a checkout) and listfail (git worktree list fails).
func TestStressGuard(t *testing.T) {
	isolate(t)
	repo, wt, next := rebasingRepo(t)
	w := testutil.Attach(t, wt)
	if !stressOn("rebase") {
		w.RunGit("rebase", "--abort")
	}
	if _, err := repo.TryGit("branch", "-f", "feature", next); err == nil {
		t.Fatal("setup: git branch -f did not refuse")
	}
	r := hookRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) error {
		if stressOn("listfail") && args[0] == "worktree" {
			return errors.New("injected worktree list failure")
		}
		return nil
	}}
	old := repo.RunGit("rev-parse", "feature")
	res, _ := BranchFF(context.Background(), r, time.Now, "merge", "feature", next)
	if now := repo.RunGit("rev-parse", "feature"); now != old {
		t.Errorf("GUARD_BYPASSED outcome=%d feature %s -> %s while %s holds it", res.Outcome, shortSHA(old), shortSHA(now), wt)
	}
}

// Condition: checkout (feature is checked out after the guard ran).
func TestStressLateCheckout(t *testing.T) {
	isolate(t)
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	repo.WriteFile("b", "2\n")
	next := repo.Commit("next")
	wt := filepath.Join(t.TempDir(), "wt")
	if !stressOn("checkout") {
		repo.RunGit("worktree", "add", wt, "feature")
	}
	taken := false
	r := hookRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) error {
		// BranchFF moves the branch a second time to undo the first move.
		if stressOn("checkout") && isMove(args) && !taken {
			taken = true
			repo.RunGit("worktree", "add", wt, "feature")
		}
		return nil
	}}
	res, _ := BranchFF(context.Background(), r, time.Now, "merge", "feature", next)
	if st := testutil.Attach(t, wt).RunGit("status", "--porcelain"); st != "" {
		t.Errorf("WORKTREE_DESYNCED outcome=%d status=%q", res.Outcome, st)
	}
}

// Conditions: concurrent (two callers reach the move together; without it they
// run one after the other) and samesecond (both read the same clock second).
func TestStressBackupRace(t *testing.T) {
	isolate(t)
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	old := repo.RunGit("rev-parse", "feature")
	var gate, done sync.WaitGroup
	gate.Add(2)
	results := make([]BranchFFResult, 2)
	errs := make([]error, 2)
	call := func(i int, next string) {
		at := int64(1700000000)
		if !stressOn("samesecond") {
			at += int64(i)
		}
		r := hookRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) error {
			if stressOn("concurrent") && isMove(args) {
				gate.Done()
				gate.Wait()
			}
			// Both callers write the backup one at a time so that a ref lock
			// conflict there cannot hide the outcome under test.
			if stressOn("concurrent") && i == 1 && args[0] == "update-ref" && strings.Contains(args[1], "-backup/") {
				time.Sleep(50 * time.Millisecond)
			}
			return nil
		}}
		results[i], errs[i] = BranchFF(context.Background(), r, func() time.Time { return time.Unix(at, 0) }, "merge", "feature", next)
	}
	for i := range results {
		next := child(repo, old, string(rune('a'+i)))
		if !stressOn("concurrent") {
			call(i, next)
			continue
		}
		done.Add(1)
		go func() { defer done.Done(); call(i, next) }()
	}
	done.Wait()
	wins := 0
	for _, res := range results {
		if res.Outcome != FFOk {
			continue
		}
		wins++
		if got, err := repo.TryGit("rev-parse", "--verify", res.BackupRef); err != nil || got != old {
			t.Errorf("BACKUP_LOST %s should hold %s, got %q", res.BackupRef, shortSHA(old), got)
		}
	}
	if wins != 1 {
		t.Fatalf("setup: %d winners, results %+v errs %v", wins, results, errs)
	}
}

// Condition: samename (two branches whose sanitized names are equal).
func TestStressBackupCollision(t *testing.T) {
	isolate(t)
	repo := testutil.NewRepo(t)
	second := "feat-b"
	if stressOn("samename") {
		second = "feat-a"
	}
	r := &git.ExecRunner{Dir: repo.Dir}
	at := fixedTime()
	type move struct {
		old string
		res BranchFFResult
	}
	var moves []move
	for _, b := range []string{"feat/a", second} {
		tip := child(repo, "main", "tip of "+b)
		repo.RunGit("branch", b, tip)
		res, err := BranchFF(context.Background(), r, at, "merge", b, child(repo, tip, "next"))
		if err != nil || res.Outcome != FFOk {
			t.Fatalf("setup: %s: %+v %v", b, res, err)
		}
		moves = append(moves, move{tip, res})
	}
	for _, m := range moves {
		if got := repo.RunGit("rev-parse", m.res.BackupRef); got != m.old {
			t.Errorf("BACKUP_OVERWRITTEN %s of %s holds %s, want %s", m.res.BackupRef, m.res.Branch, shortSHA(got), shortSHA(m.old))
		}
	}
}

// Condition: fail-<step> (the git call of that step fails). A failed call must
// give FFError and leave the branch where it was; only the prune after the move
// may fail without an effect.
func TestStressStepFailure(t *testing.T) {
	isolate(t)
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	old := repo.RunGit("rev-parse", "feature")
	next := child(repo, old, "next")
	step := func(args []string) string {
		switch {
		case isMove(args):
			return "move"
		case args[0] == "update-ref" && args[1] != "-d":
			return "backup"
		case args[0] == "for-each-ref":
			return "prune"
		}
		return args[0]
	}
	hit := ""
	r := hookRunner{&git.ExecRunner{Dir: repo.Dir}, func(args []string) error {
		if s := step(args); stressOn("fail-" + s) {
			hit = s
			return &git.ExitError{Code: 128, Args: args, Stderr: "injected"}
		}
		return nil
	}}
	res, err := BranchFF(context.Background(), r, fixedTime(), "merge", "feature", next)
	if os.Getenv("WHATIF") != "" && hit == "" {
		t.Fatal("setup: the injected step was never called")
	}
	want, tip := FFError, old
	if hit == "" || hit == "prune" {
		want, tip = FFOk, next
	}
	if got := repo.RunGit("rev-parse", "feature"); got != tip || res.Outcome != want || (want == FFError) != (err != nil) {
		t.Errorf("STEP_CONTRACT step=%s outcome=%d want=%d err=%v tip=%s reason=%q", hit, res.Outcome, want, err, shortSHA(got), res.Reason)
	}
}

func gk(t *testing.T, dir string, args ...string) (string, error) {
	bin := os.Getenv("GK_BIN")
	if bin == "" {
		t.Fatal("setup: GK_BIN is not set")
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Condition: rebase (the merge targets the branch under rebase; without it, an
// unrelated branch at the same commit). Runs the real CLI with no injection.
func TestStressCLIRebase(t *testing.T) {
	isolate(t)
	repo, wt, next := rebasingRepo(t)
	repo.RunGit("branch", "source", next)
	repo.RunGit("branch", "other", "feature")
	into := "other"
	if stressOn("rebase") {
		into = "feature"
	}
	out, err := gk(t, repo.Dir, "merge", "source", "--into", into)
	if moved := repo.RunGit("rev-parse", into) == next; err == nil && !moved {
		t.Fatalf("setup: merge reported success without a move: %s", out)
	} else if into == "other" && !moved {
		t.Fatalf("setup: control merge failed: %v %s", err, out)
	} else if into == "feature" && !moved && !strings.Contains(out, "unfinished rebase") {
		t.Fatalf("setup: merge failed for another reason: %v %s", err, out)
	}
	w := testutil.Attach(t, wt)
	w.WriteFile("f", "resolved\n")
	w.RunGit("add", "f")
	if out, err := w.TryGit("rebase", "--continue"); err != nil {
		t.Errorf("REBASE_BROKEN %v: %s", err, strings.ReplaceAll(out, "\n", " | "))
	}
}

// Condition: concurrent. Two real CLI processes, real clock, no injection.
func TestStressCLIRace(t *testing.T) {
	isolate(t)
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feature")
	old := repo.RunGit("rev-parse", "feature")
	var wg sync.WaitGroup
	ok := make([]bool, 2)
	outs := make([]string, 2)
	run := func(i int, src string) {
		out, err := gk(t, repo.Dir, "merge", src, "--into", "feature", "--ff-only")
		ok[i], outs[i] = err == nil, out
	}
	for i, src := range []string{"a", "b"} {
		repo.RunGit("branch", src, child(repo, old, src))
		if !stressOn("concurrent") {
			run(i, src)
			continue
		}
		wg.Add(1)
		go func() { defer wg.Done(); run(i, src) }()
	}
	wg.Wait()
	if !ok[0] && !ok[1] {
		t.Fatalf("setup: both merges failed: %q", outs)
	}
	if refs := repo.RunGit("for-each-ref", "--format=%(refname) %(objectname)", "refs/gk/merge-backup/"); !strings.Contains(refs, old) {
		t.Errorf("CLI_BACKUP_LOST ok=%v feature=%s refs=%q", ok, shortSHA(repo.RunGit("rev-parse", "feature")), refs)
	}
}
