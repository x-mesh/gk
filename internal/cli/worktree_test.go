package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/branchparent"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
	"github.com/x-mesh/gk/internal/ui"
)

// TestParseWorktreePorcelain covers record splitting and field parsing.
func TestParseWorktreePorcelain(t *testing.T) {
	raw := strings.Join([]string{
		"worktree /repo",
		"HEAD 0123456789abcdef0123456789abcdef01234567",
		"branch refs/heads/main",
		"",
		"worktree /tmp/wt-detached",
		"HEAD abcdefabcdefabcdefabcdefabcdefabcdefabcd",
		"detached",
		"locked",
		"",
		"worktree /tmp/wt-bare",
		"bare",
		"",
	}, "\n")

	got := parseWorktreePorcelain(raw)
	if len(got) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(got))
	}
	if got[0].Path != "/repo" || got[0].Branch != "main" || got[0].Detached {
		t.Errorf("entry 0 = %+v", got[0])
	}
	if !got[1].Detached || !got[1].Locked {
		t.Errorf("entry 1 = %+v", got[1])
	}
	if !got[2].Bare {
		t.Errorf("entry 2 = %+v", got[2])
	}
}

// buildWorktreeCmd wires a minimal cobra root with worktree for tests.
func buildWorktreeCmd(t *testing.T, repoDir string, sub string, extraArgs ...string) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	restoreGlobalFlags(t)
	testRoot := &cobra.Command{Use: "gk", SilenceUsage: true, SilenceErrors: true}
	testRoot.PersistentFlags().StringVar(&flagRepo, "repo", repoDir, "")
	testRoot.PersistentFlags().BoolVar(&flagVerbose, "verbose", false, "")
	testRoot.PersistentFlags().BoolVar(&flagDryRun, "dry-run", false, "")
	testRoot.PersistentFlags().BoolVar(&flagJSON, "json", false, "")
	testRoot.PersistentFlags().BoolVar(&flagNoColor, "no-color", true, "")

	wt := &cobra.Command{Use: "worktree"}

	list := &cobra.Command{Use: "list", RunE: runWorktreeList}
	add := &cobra.Command{Use: "add", Args: cobra.RangeArgs(1, 2), RunE: runWorktreeAdd}
	add.Flags().BoolP("new", "b", false, "")
	add.Flags().String("from", "", "")
	add.Flags().Bool("detach", false, "")
	add.Flags().Bool("init", false, "")
	add.Flags().Bool("no-init", false, "")
	rm := &cobra.Command{Use: "remove", Args: cobra.ExactArgs(1), RunE: runWorktreeRemove}
	rm.Flags().BoolP("force", "f", false, "")
	rm.Flags().Bool("force-locked", false, "")
	rm.Flags().Bool("deinit-submodules", false, "")
	prune := &cobra.Command{Use: "prune", RunE: runWorktreePrune}
	initc := &cobra.Command{Use: "init", Args: cobra.RangeArgs(0, 1), RunE: runWorktreeInit}
	initc.Flags().Bool("save", false, "")

	wt.AddCommand(list, add, rm, prune, initc,
		newWorktreeAcquireCmd(),
		newWorktreeRunCmd(),
		newWorktreeFinishCmd(),
		newWorktreeCleanupCmd(),
	)
	testRoot.AddCommand(wt)

	buf := &bytes.Buffer{}
	testRoot.SetOut(buf)
	testRoot.SetErr(buf)
	args := append([]string{"--repo", repoDir, "worktree", sub}, extraArgs...)
	testRoot.SetArgs(args)
	return testRoot, buf
}

// TestWorktree_AddListRemove exercises the full round-trip against a real repo.
func TestWorktree_AddListRemove(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)

	// The new worktree must live OUTSIDE the repo dir.
	wtPath := filepath.Join(t.TempDir(), "feature-wt")

	// Add a worktree with a brand-new branch.
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "-b", wtPath, "feat/wt")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add failed: %v\nout: %s", err, buf.String())
	}

	// List should now include both entries.
	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "list")
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree list failed: %v", err)
	}
	// The PATH column compactPath-ellipsises long temp dirs but always
	// preserves the basename, so assert on that.
	if !strings.Contains(buf2.String(), filepath.Base(wtPath)) {
		t.Errorf("list missing worktree basename %q\n%s", filepath.Base(wtPath), buf2.String())
	}
	if !strings.Contains(buf2.String(), "feat/wt") {
		t.Errorf("list missing feat/wt branch\n%s", buf2.String())
	}

	// Remove it.
	root3, buf3 := buildWorktreeCmd(t, repo.Dir, "remove", wtPath)
	if err := root3.Execute(); err != nil {
		t.Fatalf("worktree remove failed: %v\nout: %s", err, buf3.String())
	}
}

// A squash-merged worktree branch is never an ancestor of the target, so the
// old isAncestor-only gate skipped it as "unmerged" forever. The content
// check must admit it as a candidate, and --delete-branches must delete the
// branch with -D (git's -d refuses non-ancestors).
func TestWorktreeCleanup_SquashMergedWorktree(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("base.txt", "base")
	repo.Commit("base")

	wtPath := filepath.Join(t.TempDir(), "sq-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "-b", wtPath, "feat/sq")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add failed: %v\nout: %s", err, buf.String())
	}

	// Two commits inside the worktree, then a GitHub-style squash merge on
	// main: the branch's work lands as ONE commit, so it never becomes an
	// ancestor.
	wt := &git.ExecRunner{Dir: wtPath}
	if err := os.WriteFile(filepath.Join(wtPath, "f1.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, wt, "add", "-A")
	mustRun(t, wt, "commit", "-m", "c1")
	if err := os.WriteFile(filepath.Join(wtPath, "f2.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, wt, "add", "-A")
	mustRun(t, wt, "commit", "-m", "c2")
	repo.RunGit("merge", "--squash", "feat/sq")
	repo.RunGit("commit", "-m", "feat: squashed")

	// Dry-run report: the worktree must be a candidate, reasoned as
	// squash-merged (not skipped as unmerged).
	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "cleanup", "--merged", "--json")
	t.Cleanup(func() { flagJSON = false })
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree cleanup --merged failed: %v\nout: %s", err, buf2.String())
	}
	var report worktreeCleanupJSON
	if err := json.Unmarshal(buf2.Bytes(), &report); err != nil {
		t.Fatalf("parse cleanup json: %v\nout: %s", err, buf2.String())
	}
	if len(report.Candidates) != 1 || report.Candidates[0].Branch != "feat/sq" {
		t.Fatalf("candidates = %+v (skipped %+v), want the squash-merged worktree", report.Candidates, report.Skipped)
	}
	found := false
	for _, r := range report.Candidates[0].Reasons {
		if r == "squash-merged" {
			found = true
		}
	}
	if !found {
		t.Errorf("reasons = %v, want squash-merged", report.Candidates[0].Reasons)
	}

	// Apply: worktree removed AND branch deleted (the -D path — -d would
	// refuse the non-ancestor).
	flagJSON = false
	root3, buf3 := buildWorktreeCmd(t, repo.Dir, "cleanup", "--merged", "--yes", "--delete-branches")
	if err := root3.Execute(); err != nil {
		t.Fatalf("worktree cleanup apply failed: %v\nout: %s", err, buf3.String())
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Errorf("worktree still exists at %s (stat err=%v)", wtPath, err)
	}
	if out := strings.TrimSpace(repo.RunGit("branch", "--list", "feat/sq")); out != "" {
		t.Errorf("feat/sq still exists after cleanup: %q", out)
	}
}

// --global must work from a directory that is not a repository, reclaim merged
// managed worktrees across projects (including names nested under "/"), keep
// unmerged ones, and report a worktree whose repository git cannot read
// instead of failing the whole run.
func TestWorktreeCleanup_Global(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	base := filepath.Join(t.TempDir(), "wtbase")
	t.Setenv("GK_WORKTREE_BASE", base)

	repoA := testutil.NewRepo(t)
	repoA.WriteFile("a.txt", "a")
	repoA.Commit("base a")
	repoB := testutil.NewRepo(t)
	repoB.WriteFile("b.txt", "b")
	repoB.Commit("base b")

	doneA := filepath.Join(base, "proj-a", "fix", "done-a")
	doneB := filepath.Join(base, "proj-b", "done-b")
	openB := filepath.Join(base, "proj-b", "open-b")
	repoA.RunGit("worktree", "add", "-b", "feat/done-a", doneA)
	repoB.RunGit("worktree", "add", "-b", "feat/done-b", doneB)
	startCleanupBranch(t, doneA)
	startCleanupBranch(t, doneB)
	repoB.RunGit("worktree", "add", "-b", "feat/open-b", openB)
	openRunner := &git.ExecRunner{Dir: openB}
	if err := os.WriteFile(filepath.Join(openB, "wip.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, openRunner, "add", "-A")
	mustRun(t, openRunner, "commit", "-m", "wip")
	// A worktree whose main repository is gone keeps a .git file that points
	// at a missing gitdir.
	junk := filepath.Join(base, "proj-junk", "not-a-worktree")
	if err := os.MkdirAll(junk, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(junk, ".git"), []byte("gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "proj-empty", "fix"), 0o755); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	root, buf := buildWorktreeCmd(t, outside, "cleanup", "--global", "--json")
	t.Cleanup(func() { flagJSON = false })
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree cleanup --global failed: %v\nout: %s", err, buf.String())
	}
	var report worktreeCleanupJSON
	if err := json.Unmarshal(buf.Bytes(), &report); err != nil {
		t.Fatalf("parse cleanup json: %v\nout: %s", err, buf.String())
	}
	candidates := map[string]string{}
	for _, c := range report.Candidates {
		candidates[c.Branch] = c.Project
	}
	if len(candidates) != 2 || candidates["feat/done-a"] != "proj-a" || candidates["feat/done-b"] != "proj-b" {
		t.Fatalf("candidates = %+v, want feat/done-a (proj-a) and feat/done-b (proj-b)", report.Candidates)
	}
	skipReasons := map[string]string{}
	for _, s := range report.Skipped {
		if len(s.Reasons) > 0 {
			skipReasons[filepath.Base(s.Path)] = s.Reasons[len(s.Reasons)-1]
		}
	}
	if skipReasons["open-b"] != "unmerged" {
		t.Errorf("open-b skip reason = %q, want unmerged (skipped %+v)", skipReasons["open-b"], report.Skipped)
	}
	if skipReasons["not-a-worktree"] != "repo-unreadable" {
		t.Errorf("junk dir skip reason = %q, want repo-unreadable (skipped %+v)", skipReasons["not-a-worktree"], report.Skipped)
	}
	for _, s := range report.Skipped {
		if sameDir(s.Path, repoA.Dir) || sameDir(s.Path, repoB.Dir) {
			t.Errorf("main worktree %s is outside worktree.base and must not be reported", s.Path)
		}
	}

	flagJSON = false
	root2, buf2 := buildWorktreeCmd(t, outside, "cleanup", "--global", "--yes", "--delete-branches")
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree cleanup --global apply failed: %v\nout: %s", err, buf2.String())
	}
	for _, p := range []string{doneA, doneB} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("worktree still exists at %s (stat err=%v)", p, err)
		}
	}
	if _, err := os.Stat(openB); err != nil {
		t.Errorf("unmerged worktree %s was removed: %v", openB, err)
	}
	if out := strings.TrimSpace(repoA.RunGit("branch", "--list", "feat/done-a")); out != "" {
		t.Errorf("feat/done-a still exists after cleanup: %q", out)
	}
}

// The global picker must find worktrees whose names nest under "/", keep a
// project's live worktrees when its first directory is an orphan, and list
// both repositories when two clones share one project slug.
func TestListGlobalWorktrees_NestedOrphanAndSharedSlug(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	base := filepath.Join(t.TempDir(), "wtbase")
	cfg := config.Defaults()
	cfg.Worktree.Base = base

	repoA := testutil.NewRepo(t)
	repoA.WriteFile("a.txt", "a")
	repoA.Commit("base a")
	repoB := testutil.NewRepo(t)
	repoB.WriteFile("b.txt", "b")
	repoB.Commit("base b")

	nestedA := filepath.Join(base, "proj", "tm", "xm", "a1")
	nestedB := filepath.Join(base, "proj", "fix", "b1")
	repoA.RunGit("worktree", "add", "-b", "tm/xm/a1", nestedA)
	repoB.RunGit("worktree", "add", "-b", "fix/b1", nestedB)
	orphan := filepath.Join(base, "proj", "aaa-orphan")
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, ".git"), []byte("gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := listGlobalWorktrees(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("listGlobalWorktrees: %v", err)
	}
	branches := map[string]string{}
	for _, g := range got {
		branches[g.Entry.Branch] = g.Project
	}
	if len(got) != 2 || branches["tm/xm/a1"] != "proj" || branches["fix/b1"] != "proj" {
		t.Fatalf("got %+v, want tm/xm/a1 and fix/b1 under proj only", got)
	}
}

// Every root of one repository lists the same worktrees, so the global scan
// lists each repository once, deduplicated by the common dir read from each
// root's .git before forking. Not parallel: gitCallCounter hooks a process
// global.
func TestListGlobalWorktrees_ListsEachRepositoryOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	base := filepath.Join(t.TempDir(), "wtbase")
	cfg := config.Defaults()
	cfg.Worktree.Base = base

	repoA := testutil.NewRepo(t)
	repoB := testutil.NewRepo(t)
	for _, name := range []string{"a1", "a2", "fix/a3"} {
		repoA.RunGit("worktree", "add", "-b", "wt/"+name, filepath.Join(base, "proj-a", name))
	}
	for _, name := range []string{"b1", "b2"} {
		repoB.RunGit("worktree", "add", "-b", "wt/"+name, filepath.Join(base, "proj-b", name))
	}

	counter := newGitCallCounter(t)
	got, err := listGlobalWorktrees(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("listGlobalWorktrees: %v", err)
	}
	if n := counter.get("worktree list"); n != 2 {
		t.Errorf("worktree list ran %d times, want 2 (one per repository)", n)
	}
	if len(got) != 5 {
		t.Fatalf("got %d rows, want 5: %+v", len(got), got)
	}
	for _, g := range got {
		wantProject, wantMain := "proj-a", repoA.Dir
		if strings.HasPrefix(g.Entry.Branch, "wt/b") {
			wantProject, wantMain = "proj-b", repoB.Dir
		}
		if g.Project != wantProject || !sameDir(g.Main, wantMain) {
			t.Errorf("%s: project %q main %q, want %q and %s", g.Entry.Branch, g.Project, g.Main, wantProject, wantMain)
		}
	}
}

// A global-mode row can belong to another repository. Removing it with the
// cwd repository's runner measures nothing against the parent and runs
// worktree remove/prune/branch -D in the wrong repository, so the action must
// run in the owning repository's main worktree with that repository's
// protected list.
func TestWorktreeTUIActionTarget_GlobalEntryRunsInOwningRepo(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	ctx := context.Background()
	base := filepath.Join(t.TempDir(), "wtbase")
	cfg := config.Defaults()
	cfg.Worktree.Base = base

	repoA := testutil.NewRepo(t)
	repoB := testutil.NewRepo(t)
	repoB.RunGit("branch", "develop")
	wt := filepath.Join(base, "proj-b", "feat-b")
	repoB.RunGit("worktree", "add", "-b", "feat/b", wt, "develop")
	repoB.RunGit("config", "branch.feat/b.gk-parent", "develop")
	repoB.WriteFile(".gk.yaml", "branch:\n  protected: [feat/b]\n")

	cwdRunner := &git.ExecRunner{Dir: repoA.Dir}
	cwdProtected := cfgProtected(&cfg)
	entry := WorktreeEntry{Path: wt, Branch: "feat/b"}
	listsWorktree := func(r *git.ExecRunner) bool {
		out, _, err := r.Run(ctx, "worktree", "list", "--porcelain")
		if err != nil {
			t.Fatalf("worktree list in %s: %v", r.Dir, err)
		}
		for _, e := range parseWorktreePorcelain(string(out)) {
			if sameDir(e.Path, wt) {
				return true
			}
		}
		return false
	}
	removeOutput := func(r *git.ExecRunner, protected []string) string {
		var buf bytes.Buffer
		if err := worktreeTUIRemove(ctx, r, &buf, entry, protected); err != nil {
			t.Fatalf("worktreeTUIRemove in %s: %v", r.Dir, err)
		}
		return stripANSIForWidth(buf.String())
	}

	if listsWorktree(cwdRunner) {
		t.Fatalf("premise: the cwd repository must not know %s", wt)
	}
	if got := removeOutput(cwdRunner, cwdProtected); strings.Contains(got, "develop") {
		t.Fatalf("premise: the cwd repository cannot measure feat/b against develop, got %q", got)
	}

	gws, err := listGlobalWorktrees(ctx, &cfg)
	if err != nil {
		t.Fatalf("listGlobalWorktrees: %v", err)
	}
	rs := globalWorktreeRowSource(gws)
	var picked *WorktreeEntry
	for i := range rs.entries {
		if rs.entries[i].Branch == "feat/b" {
			picked = &rs.entries[i]
		}
	}
	if picked == nil {
		t.Fatalf("global rows %+v have no feat/b entry", rs.entries)
	}

	runner, protected := worktreeTUIActionTarget(rs, *picked, cwdRunner, cwdProtected)
	if !sameDir(runner.Dir, repoB.Dir) {
		t.Errorf("runner dir = %s, want repoB main worktree %s", runner.Dir, repoB.Dir)
	}
	if !isProtectedBranchName("feat/b", protected) {
		t.Errorf("protected = %v, want repoB's .gk.yaml list containing feat/b", protected)
	}
	if !listsWorktree(runner) {
		t.Errorf("owning repository runner does not list %s", wt)
	}
	if got := removeOutput(runner, protected); !strings.Contains(got, "feat/b holds nothing develop lacks") {
		t.Errorf("remove output = %q, want the standing against develop", got)
	}
}

// The 'g' toggle commits the new mode and rows only through Apply, which the
// picker runs once the rows are on screen. A failed load commits nothing, so
// the screen and the next loop iteration stay in the old mode.
func TestWorktreeTUIToggle_CommitsOnlyThroughApply(t *testing.T) {
	loaded := worktreeRowSource{entries: []WorktreeEntry{{Path: "/wt/a", Branch: "feat/a"}}}
	build := func(global bool, rs worktreeRowSource) ([]ui.PickerItem, []string) {
		return []ui.PickerItem{{Key: rs.entries[0].Path}}, []string{fmt.Sprintf("global=%v", global)}
	}
	commits := 0
	var committedMode bool
	var committedRows worktreeRowSource
	commit := func(global bool, rs worktreeRowSource) {
		commits++
		committedMode, committedRows = global, rs
	}

	failing := func(bool) (worktreeRowSource, error) { return worktreeRowSource{}, errors.New("scan failed") }
	if _, err := worktreeTUIToggle(false, failing, build, commit); err == nil {
		t.Error("a failed load should return its error")
	}
	if commits != 0 {
		t.Fatalf("a failed load committed %d time(s)", commits)
	}

	var loadedMode bool
	load := func(global bool) (worktreeRowSource, error) {
		loadedMode = global
		return loaded, nil
	}
	reload, err := worktreeTUIToggle(false, load, build, commit)
	if err != nil {
		t.Fatalf("toggle: %v", err)
	}
	if !loadedMode {
		t.Error("toggling from local mode should load global rows")
	}
	if commits != 0 {
		t.Fatal("the toggle committed before Apply")
	}
	if len(reload.Items) != 1 || reload.Items[0].Key != "/wt/a" || strings.Join(reload.Headers, ",") != "global=true" {
		t.Errorf("reload = %+v, want build's items and headers for global mode", reload)
	}
	reload.Apply()
	if commits != 1 || !committedMode || len(committedRows.entries) != 1 || committedRows.entries[0].Path != "/wt/a" {
		t.Errorf("after Apply: %d commit(s) with mode %v rows %+v, want one commit(true, loaded rows)",
			commits, committedMode, committedRows)
	}
}

// A local-mode row has no owning-repository entry, so the action keeps the
// caller's runner and protected list unchanged.
func TestWorktreeTUIActionTarget_LocalEntryKeepsCaller(t *testing.T) {
	runner := &git.ExecRunner{Dir: t.TempDir()}
	protected := []string{"main", "release"}
	entry := WorktreeEntry{Path: filepath.Join(runner.Dir, "wt"), Branch: "feat/x"}
	rs := worktreeRowSource{entries: []WorktreeEntry{entry}}

	gotRunner, gotProtected := worktreeTUIActionTarget(rs, entry, runner, protected)
	if gotRunner != runner {
		t.Errorf("runner = %+v, want the caller's runner", gotRunner)
	}
	if strings.Join(gotProtected, ",") != "main,release" {
		t.Errorf("protected = %v, want the caller's list", gotProtected)
	}
}

func mustRun(t *testing.T, r *git.ExecRunner, args ...string) {
	t.Helper()
	if _, stderr, err := r.Run(context.Background(), args...); err != nil {
		t.Fatalf("git %v: %s: %v", args, stderr, err)
	}
}

// TestWorktreeAdd_DryRunNoSideEffect guards the fixed bug: --dry-run must
// describe the plan without creating a worktree or branch.
func TestWorktreeAdd_DryRunNoSideEffect(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wtPath := filepath.Join(t.TempDir(), "dry-wt")

	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--dry-run", "-b", wtPath, "feat/dry")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add --dry-run failed: %v\nout: %s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "would add worktree") {
		t.Errorf("dry-run output missing plan line:\n%s", buf.String())
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run created the worktree at %s (stat err=%v)", wtPath, err)
	}
	if branchExists(context.Background(), &git.ExecRunner{Dir: repo.Dir}, "feat/dry") {
		t.Errorf("dry-run created branch feat/dry")
	}
}

// Review F2: `gk worktree remove --dry-run` used to pass the (root-child
// keyed) guard and delete the worktree for real. The preview must report and
// leave the worktree — and any lock on it — untouched.
func TestWorktreeRemove_DryRunNoSideEffect(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wtPath := filepath.Join(t.TempDir(), "keep-wt")

	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "-b", wtPath, "feat/keep")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add failed: %v\nout: %s", err, buf.String())
	}

	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "remove", "--dry-run", wtPath)
	t.Cleanup(func() { flagDryRun = false })
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree remove --dry-run failed: %v\nout: %s", err, buf2.String())
	}
	if !strings.Contains(buf2.String(), "would remove worktree") {
		t.Errorf("dry-run output missing plan line:\n%s", buf2.String())
	}
	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("dry-run removed the worktree at %s: %v", wtPath, err)
	}
}

func TestWorktreeRemove_DeinitSubmodules(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	sub := testutil.NewRepo(t)
	repo := testutil.NewRepo(t)
	repo.RunGit("-c", "protocol.file.allow=always", "submodule", "add", sub.Dir, "vendor/sub")
	repo.Commit("add submodule")

	wtPath := filepath.Join(t.TempDir(), "submodule-wt")
	add, abuf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", "-b", wtPath, "feat/submodule-wt")
	if err := add.Execute(); err != nil {
		t.Fatalf("add worktree: %v\n%s", err, abuf.String())
	}
	wt := testutil.Attach(t, wtPath)
	wt.RunGit("-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive")

	rm, rbuf := buildWorktreeCmd(t, repo.Dir, "remove", "--deinit-submodules", wtPath)
	if err := rm.Execute(); err != nil {
		t.Fatalf("remove submodule worktree: %v\n%s", err, rbuf.String())
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists: %v", err)
	}
}

// TestWorktreeAdd_DryRunJSONEnvelope checks the agent envelope shape and the
// no-side-effect contract together.
func TestWorktreeAdd_DryRunJSONEnvelope(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wtPath := filepath.Join(t.TempDir(), "dry-json-wt")

	flagAgent = true
	t.Cleanup(func() { flagAgent = false })

	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--json", "--dry-run", "-b", wtPath, "feat/dj")
	if err := root.Execute(); err != nil {
		t.Fatalf("add --json --dry-run failed: %v\nout: %s", err, buf.String())
	}

	var env struct {
		OK     bool            `json:"ok"`
		Result worktreeAddJSON `json:"result"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("envelope unmarshal: %v\nraw: %s", err, buf.String())
	}
	if !env.OK {
		t.Errorf("envelope ok=false:\n%s", buf.String())
	}
	if !env.Result.DryRun || !env.Result.Created || env.Result.Branch != "feat/dj" {
		t.Errorf("unexpected dry-run result: %+v", env.Result)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run --json created the worktree at %s", wtPath)
	}
}

// TestWorktreeAdd_JSON verifies the bare result payload for a real add,
// including the init outcome field.
func TestWorktreeAdd_JSON(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wtPath := filepath.Join(t.TempDir(), "json-wt")

	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--json", "--no-init", "-b", wtPath, "feat/js")
	if err := root.Execute(); err != nil {
		t.Fatalf("add --json failed: %v\nout: %s", err, buf.String())
	}
	var res worktreeAddJSON
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("result unmarshal: %v\nraw: %s", err, buf.String())
	}
	if filepath.Base(res.Path) != "json-wt" || res.Branch != "feat/js" || !res.Created || res.Init != "skipped" {
		t.Errorf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("add did not create worktree at %s: %v", wtPath, err)
	}
	// Remove it so the temp repo tears down cleanly.
	rm, rbuf := buildWorktreeCmd(t, repo.Dir, "remove", wtPath)
	if err := rm.Execute(); err != nil {
		t.Fatalf("remove failed: %v\nout: %s", err, rbuf.String())
	}
}

func TestWorktreeAdd_DetachedHonorsRequestedRef(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	want := strings.TrimSpace(repo.RunGit("rev-parse", "HEAD"))
	repo.RunGit("tag", "v1.2.3", want)
	repo.WriteFile("later.txt", "later\n")
	repo.Commit("later")
	if got := strings.TrimSpace(repo.RunGit("rev-parse", "HEAD")); got == want {
		t.Fatal("test setup did not advance HEAD")
	}

	wtPath := filepath.Join(t.TempDir(), "detached-tag")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--json", "--no-init", "--detach", wtPath, "v1.2.3")
	if err := root.Execute(); err != nil {
		t.Fatalf("detached add failed: %v\nout: %s", err, buf.String())
	}
	var res worktreeAddJSON
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("result unmarshal: %v\nraw: %s", err, buf.String())
	}
	if !res.Detached || res.RequestedRef != "v1.2.3" || res.ResolvedHead != want || res.Reused {
		t.Fatalf("unexpected detached result: %+v", res)
	}
	if got := strings.TrimSpace(testutil.Attach(t, wtPath).RunGit("rev-parse", "HEAD")); got != want {
		t.Fatalf("worktree HEAD = %s, want %s", got, want)
	}
}

// A branch that exists only as a remote-tracking ref is checked out as a new
// local branch that tracks it, as `git worktree add <path> <branch>` does.
func TestWorktreeAdd_RemoteOnlyBranchTracksIt(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.AddRemote("origin", t.TempDir())
	repo.WriteFile("r.txt", "r\n")
	want := repo.Commit("on the remote")
	repo.RunGit("update-ref", "refs/remotes/origin/fix/r", want)
	repo.RunGit("reset", "--hard", "HEAD~1")

	wtPath := filepath.Join(t.TempDir(), "remote-only")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--json", "--no-init", wtPath, "fix/r")
	if err := root.Execute(); err != nil {
		t.Fatalf("add failed: %v\nout: %s", err, buf.String())
	}
	var res worktreeAddJSON
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("result unmarshal: %v\nraw: %s", err, buf.String())
	}
	if res.Branch != "fix/r" || !res.Created || res.From != "origin/fix/r" || res.ResolvedHead != want {
		t.Errorf("unexpected result: %+v", res)
	}
	wt := testutil.Attach(t, wtPath)
	if got := strings.TrimSpace(wt.RunGit("rev-parse", "--abbrev-ref", "HEAD")); got != "fix/r" {
		t.Errorf("worktree branch = %s, want fix/r", got)
	}
	if got := strings.TrimSpace(wt.RunGit("rev-parse", "--abbrev-ref", "@{upstream}")); got != "origin/fix/r" {
		t.Errorf("upstream = %s, want origin/fix/r", got)
	}
}

// With the branch on two remotes and no checkout.defaultRemote, the add stops
// instead of picking one; checkout.defaultRemote picks it, as git does.
func TestWorktreeAdd_RemoteBranchOnTwoRemotes(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.AddRemote("origin", t.TempDir())
	repo.AddRemote("fork", t.TempDir())
	repo.WriteFile("r.txt", "r\n")
	want := repo.Commit("on the remotes")
	repo.RunGit("update-ref", "refs/remotes/origin/fix/r", want)
	repo.RunGit("update-ref", "refs/remotes/fork/fix/r", "HEAD~1")
	repo.RunGit("reset", "--hard", "HEAD~1")

	wtPath := filepath.Join(t.TempDir(), "two-remotes")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", wtPath, "fix/r")
	err := root.Execute()
	if err == nil || codeFrom(err) != "worktree-ref-not-found" || !strings.Contains(err.Error(), "fork/fix/r") {
		t.Fatalf("err = %v (code %q), want a blocked add naming both remotes\nout: %s", err, codeFrom(err), buf.String())
	}
	if _, serr := os.Stat(wtPath); !os.IsNotExist(serr) {
		t.Fatalf("blocked add created the worktree at %s", wtPath)
	}

	repo.RunGit("config", "checkout.defaultRemote", "origin")
	root, buf = buildWorktreeCmd(t, repo.Dir, "add", "--json", "--no-init", wtPath, "fix/r")
	if err := root.Execute(); err != nil {
		t.Fatalf("add with checkout.defaultRemote failed: %v\nout: %s", err, buf.String())
	}
	var res worktreeAddJSON
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("result unmarshal: %v\nraw: %s", err, buf.String())
	}
	if res.From != "origin/fix/r" || res.ResolvedHead != want {
		t.Errorf("unexpected result: %+v", res)
	}
}

// TestDirtyPtrIfAny covers the clean→nil / dirty→non-nil contract that drives
// the omitempty dirty field on context and list entries.
func TestDirtyPtrIfAny(t *testing.T) {
	if dirtyPtrIfAny(contextDirtyJSON{}) != nil {
		t.Error("clean tree should yield nil")
	}
	if got := dirtyPtrIfAny(contextDirtyJSON{Untracked: 1}); got == nil || got.Untracked != 1 {
		t.Errorf("dirty tree should yield non-nil, got %+v", got)
	}
}

// TestWorktreeList_JSONEnriched verifies the list --json payload carries the
// current mark and a dirty block for a worktree with uncommitted work.
func TestWorktreeList_JSONEnriched(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	if err := os.WriteFile(filepath.Join(repo.Dir, "scratch.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root, buf := buildWorktreeCmd(t, repo.Dir, "list", "--json")
	if err := root.Execute(); err != nil {
		t.Fatalf("list --json: %v\nout: %s", err, buf.String())
	}
	var entries []worktreeListEntryJSON
	if err := json.Unmarshal(buf.Bytes(), &entries); err != nil {
		t.Fatalf("unmarshal: %v\nraw: %s", err, buf.String())
	}
	var cur *worktreeListEntryJSON
	for i := range entries {
		if entries[i].Current {
			cur = &entries[i]
		}
	}
	if cur == nil {
		t.Fatalf("no current worktree marked in %d entries", len(entries))
	}
	if cur.Dirty == nil || cur.Dirty.Untracked < 1 {
		t.Errorf("expected untracked dirty on current worktree, got %+v", cur.Dirty)
	}
	if len(cur.Untracked) != cur.Dirty.Untracked || !strings.Contains(strings.Join(cur.Untracked, ","), "scratch.txt") {
		t.Errorf("expected untracked paths incl. scratch.txt, got %v", cur.Untracked)
	}
}

func TestFormatDirtyCounts(t *testing.T) {
	cases := []struct {
		name      string
		dirty     contextDirtyJSON
		untracked []string
		want      string
	}{
		{"untracked only", contextDirtyJSON{Untracked: 2}, nil, "2 untracked"},
		{"modified and untracked", contextDirtyJSON{Unstaged: 4, Untracked: 1}, nil, "4 modified, 1 untracked"},
		{"every kind", contextDirtyJSON{Conflicts: 1, Staged: 2, Unstaged: 3, Untracked: 4}, nil, "1 conflicted, 2 staged, 3 modified, 4 untracked"},
		{"preview truncates", contextDirtyJSON{Untracked: 5}, []string{"a", "b", "c", "d", "e"}, "5 untracked [a, b, c, +2 more]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatDirtyCounts(tc.dirty, tc.untracked); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorktreeList_TextExplainsDirty(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	if err := os.WriteFile(filepath.Join(repo.Dir, "scratch.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, buf := buildWorktreeCmd(t, repo.Dir, "list")
	if err := root.Execute(); err != nil {
		t.Fatalf("list: %v\nout: %s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "[dirty: 1 untracked]") {
		t.Errorf("list should say why the tree is dirty, got:\n%s", buf.String())
	}
}

// The list reads each worktree's dirty tally and untracked names from one
// status scan, and must report exactly what the separate per-kind scans
// (worktreeDirtyAt, worktreeUntrackedAt) did. Not parallel: gitCallCounter
// hooks a process global.
func TestWorktreeList_OneStatusScanPerWorktree(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	repo.RunGit("worktree", "add", "-b", "feat/dirty", wt)
	wtRunner := &git.ExecRunner{Dir: wt}
	for name, body := range map[string]string{
		"staged.txt":     "s\n",
		".gkkeep/README": "changed\n",
		"new-file.txt":   "u\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(wt, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wt, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustRun(t, wtRunner, "add", "staged.txt")

	ctx := context.Background()
	wantDirty := worktreeDirtyAt(ctx, wt)
	wantUntracked, _ := worktreeUntrackedAt(ctx, wt)
	if wantDirty == nil || *wantDirty != (contextDirtyJSON{Staged: 1, Unstaged: 1, Untracked: 1}) {
		t.Fatalf("fixture dirty = %+v, want 1 staged, 1 modified, 1 untracked", wantDirty)
	}

	counter := newGitCallCounter(t)
	root, buf := buildWorktreeCmd(t, repo.Dir, "list", "--json")
	if err := root.Execute(); err != nil {
		t.Fatalf("list --json: %v\nout: %s", err, buf.String())
	}
	if n := counter.get("status --porcelain"); n != 2 {
		t.Errorf("list --json ran status --porcelain %d times, want 2 (one per worktree)", n)
	}
	var entries []worktreeListEntryJSON
	if err := json.Unmarshal(buf.Bytes(), &entries); err != nil {
		t.Fatalf("unmarshal: %v\nraw: %s", err, buf.String())
	}
	for _, e := range entries {
		if !sameDir(e.Path, wt) {
			if e.Dirty != nil || len(e.Untracked) != 0 {
				t.Errorf("clean main worktree reported dirty %+v untracked %v", e.Dirty, e.Untracked)
			}
			continue
		}
		if e.Dirty == nil || *e.Dirty != *wantDirty {
			t.Errorf("linked worktree dirty = %+v, want %+v", e.Dirty, *wantDirty)
		}
		if strings.Join(e.Untracked, ",") != strings.Join(wantUntracked, ",") || strings.Join(e.Untracked, ",") != "new-file.txt" {
			t.Errorf("linked worktree untracked = %v, want %v", e.Untracked, wantUntracked)
		}
	}

	flagJSON = false
	counter.reset()
	root, buf = buildWorktreeCmd(t, repo.Dir, "list")
	if err := root.Execute(); err != nil {
		t.Fatalf("list: %v\nout: %s", err, buf.String())
	}
	if n := counter.get("status --porcelain"); n != 2 {
		t.Errorf("list ran status --porcelain %d times, want 2 (one per worktree)", n)
	}
	if n := counter.get("core.preloadIndex=false status"); n != 2 {
		t.Errorf("a multi-worktree scan ran %d of 2 statuses with preload off", n)
	}
	wantMark := fmt.Sprintf("[dirty: %s]", formatDirtyCounts(*wantDirty, nil))
	if out := buf.String(); strings.Count(out, "[dirty:") != 1 || !strings.Contains(out, wantMark) {
		t.Errorf("table should mark only the linked worktree with %q, got:\n%s", wantMark, out)
	}
}

// TestRunInWorktree_ExitCode covers exit-code reporting and the
// could-not-start error path.
func TestRunInWorktree_ExitCode(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	if code, err := runInWorktree(ctx, dir, []string{"true"}, true); err != nil || code != 0 {
		t.Errorf("true: code=%d err=%v", code, err)
	}
	if code, err := runInWorktree(ctx, dir, []string{"false"}, true); err != nil || code != 1 {
		t.Errorf("false: code=%d err=%v", code, err)
	}
	if _, err := runInWorktree(ctx, dir, []string{"gk-no-such-binary-zzz"}, true); err == nil {
		t.Error("expected error for a command that cannot start")
	}
}

// TestWorktreeRun_CreatesRunsCleansUp exercises the full isolated-task
// transaction: create a worktree, run a command in it, reclaim on success.
func TestWorktreeRun_CreatesRunsCleansUp(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	// Keep the managed worktree base inside the test sandbox.
	t.Setenv("GK_WORKTREE_BASE", filepath.Join(t.TempDir(), "wtbase"))

	root, buf := buildWorktreeCmd(t, repo.Dir, "run", "--json", "iso-task", "--cleanup", "--no-init", "--", "true")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree run: %v\nout: %s", err, buf.String())
	}
	var res worktreeRunJSON
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v\nraw: %s", err, buf.String())
	}
	if !res.Created || res.ExitCode != 0 || !res.Removed || res.Branch != "iso-task" || res.Init != "skipped" {
		t.Errorf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Errorf("cleanup left the worktree at %s (stat err=%v)", res.Path, err)
	}
	if branchExists(context.Background(), &git.ExecRunner{Dir: repo.Dir}, "iso-task") {
		t.Error("cleanup left the created branch iso-task behind")
	}
}

func TestWorktreeAcquire_CreatesInitializesAndReuses(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	t.Setenv("GK_WORKTREE_BASE", filepath.Join(t.TempDir(), "wtbase"))
	repo.WriteFile(".gk.yaml", "worktree:\n  init:\n    run:\n      - touch INIT_RAN\n")

	root, buf := buildWorktreeCmd(t, repo.Dir, "acquire", "--json", "agent-task")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree acquire: %v\nout: %s", err, buf.String())
	}
	var first worktreeAcquireJSON
	if err := json.Unmarshal(buf.Bytes(), &first); err != nil {
		t.Fatalf("unmarshal first acquire: %v\nraw: %s", err, buf.String())
	}
	if !first.Created || first.Reused || first.Branch != "agent-task" || first.Init != "done" {
		t.Fatalf("unexpected first acquire result: %+v", first)
	}
	if _, err := os.Stat(filepath.Join(first.Path, "INIT_RAN")); err != nil {
		t.Fatalf("acquire did not run worktree.init in %s: %v", first.Path, err)
	}

	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "acquire", "--json", "agent-task")
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree acquire reuse: %v\nout: %s", err, buf2.String())
	}
	var second worktreeAcquireJSON
	if err := json.Unmarshal(buf2.Bytes(), &second); err != nil {
		t.Fatalf("unmarshal second acquire: %v\nraw: %s", err, buf2.String())
	}
	if second.Created || !second.Reused || !sameDir(second.Path, first.Path) || second.Init != "done" {
		t.Fatalf("unexpected second acquire result: %+v", second)
	}
}

func TestWorktreeCleanup_DryRunAndApply(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wtPath := filepath.Join(t.TempDir(), "done-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", "-b", wtPath, "done")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add: %v\nout: %s", err, buf.String())
	}
	startCleanupBranch(t, wtPath)

	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "cleanup", "--json", "--delete-branches")
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree cleanup dry-run: %v\nout: %s", err, buf2.String())
	}
	var dry worktreeCleanupJSON
	if err := json.Unmarshal(buf2.Bytes(), &dry); err != nil {
		t.Fatalf("unmarshal cleanup dry-run: %v\nraw: %s", err, buf2.String())
	}
	if !dry.DryRun || len(dry.Candidates) != 1 || dry.Candidates[0].Branch != "done" {
		t.Fatalf("unexpected cleanup dry-run: %+v", dry)
	}
	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("dry-run removed worktree: %v", err)
	}

	root3, buf3 := buildWorktreeCmd(t, repo.Dir, "cleanup", "--json", "--delete-branches", "-y")
	if err := root3.Execute(); err != nil {
		t.Fatalf("worktree cleanup apply: %v\nout: %s", err, buf3.String())
	}
	var applied worktreeCleanupJSON
	if err := json.Unmarshal(buf3.Bytes(), &applied); err != nil {
		t.Fatalf("unmarshal cleanup apply: %v\nraw: %s", err, buf3.String())
	}
	if applied.DryRun || len(applied.Removed) != 1 || !applied.Removed[0].BranchDeleted {
		t.Fatalf("unexpected cleanup apply: %+v", applied)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("cleanup left worktree at %s (stat err=%v)", wtPath, err)
	}
	if branchExists(context.Background(), &git.ExecRunner{Dir: repo.Dir}, "done") {
		t.Fatal("cleanup left deleted branch behind")
	}
}

func TestWorktreeFinishChildArgs(t *testing.T) {
	r := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short refs/remotes/origin/HEAD": {Stdout: "origin/main\n"},
	}}
	cfg := &config.Config{Remote: "origin"}

	mode, args, to, err := finishChildArgs(context.Background(), r, cfg, "parent", false, true)
	if err != nil {
		t.Fatalf("finishChildArgs parent: %v", err)
	}
	if mode != "promote" || strings.Join(args, " ") != "promote --autostash" || to != "parent" {
		t.Fatalf("unexpected parent args: mode=%s args=%v to=%s", mode, args, to)
	}

	mode, args, to, err = finishChildArgs(context.Background(), r, cfg, "base", false, false)
	if err != nil {
		t.Fatalf("finishChildArgs base: %v", err)
	}
	if mode != "promote" || strings.Join(args, " ") != "promote main" || to != "main" {
		t.Fatalf("unexpected base args: mode=%s args=%v to=%s", mode, args, to)
	}

	mode, args, to, err = finishChildArgs(context.Background(), r, cfg, "parent", true, false)
	if err != nil {
		t.Fatalf("finishChildArgs push: %v", err)
	}
	if mode != "land" || strings.Join(args, " ") != "land --to parent" || to != "parent" {
		t.Fatalf("unexpected push args: mode=%s args=%v to=%s", mode, args, to)
	}
}

func TestParseWorktreeStale(t *testing.T) {
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"7d", 7 * 24 * time.Hour, false},
		{"12h", 12 * time.Hour, false},
		{"", 0, false}, // not provided → filter disabled, no error
		{"bad", 0, true},
		{"7x", 0, true},
		{"0d", 0, true},  // non-positive must error, not silently disable
		{"-3d", 0, true}, // negative must error
	}
	for _, c := range cases {
		got, err := parseWorktreeStale(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseWorktreeStale(%q): expected error, got %v", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseWorktreeStale(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("parseWorktreeStale(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// cleanupSkippedFor reports whether the report skipped <branch> for <reason>.
func cleanupSkippedFor(rep worktreeCleanupJSON, branch, reason string) bool {
	for _, s := range rep.Skipped {
		if s.Branch != branch {
			continue
		}
		for _, r := range s.Reasons {
			if r == reason {
				return true
			}
		}
	}
	return false
}

// TestCleanupFinishedWorktree_RemovesLinkedAndRefusesMain covers the
// destructive finish-cleanup helper directly: it must refuse the main worktree
// and remove a linked worktree (and its branch with --delete-branch).
func TestCleanupFinishedWorktree_RemovesLinkedAndRefusesMain(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	ctx := context.Background()
	runner := &git.ExecRunner{Dir: repo.Dir}

	mainPath, err := mainWorktreePath(ctx, runner)
	if err != nil {
		t.Fatalf("main worktree path: %v", err)
	}
	if _, _, err := cleanupFinishedWorktree(ctx, runner, nil, mainPath, "main", false); err == nil {
		t.Fatal("expected refusal to remove the main worktree")
	}
	if _, statErr := os.Stat(mainPath); statErr != nil {
		t.Fatalf("main worktree disappeared after refusal: %v", statErr)
	}

	wtPath := filepath.Join(t.TempDir(), "finish-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", "-b", wtPath, "feat-finish")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add: %v\nout: %s", err, buf.String())
	}
	removed, branchDeleted, err := cleanupFinishedWorktree(ctx, runner, nil, wtPath, "feat-finish", true)
	if err != nil {
		t.Fatalf("cleanupFinishedWorktree: %v", err)
	}
	if !removed || !branchDeleted {
		t.Fatalf("removed=%v branchDeleted=%v, want both true", removed, branchDeleted)
	}
	if _, statErr := os.Stat(wtPath); !os.IsNotExist(statErr) {
		t.Fatalf("linked worktree not removed (stat err=%v)", statErr)
	}
	if branchExists(ctx, runner, "feat-finish") {
		t.Fatal("branch feat-finish not deleted")
	}
}

// TestWorktreeCleanup_SkipsDirtyAndUnmerged proves the two safety guards that
// keep cleanup from reclaiming uncommitted or un-integrated work.
func TestWorktreeCleanup_SkipsDirtyAndUnmerged(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)

	// Dirty: a modified tracked file must keep the worktree out of candidates.
	dirtyPath := filepath.Join(t.TempDir(), "dirty-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", "-b", dirtyPath, "dirty-wt")
	if err := root.Execute(); err != nil {
		t.Fatalf("add dirty worktree: %v\nout: %s", err, buf.String())
	}
	if err := os.WriteFile(filepath.Join(dirtyPath, ".gkkeep", "README"), []byte("changed\n"), 0o644); err != nil {
		t.Fatalf("dirty the worktree: %v", err)
	}

	// Unmerged: a branch whose tip is ahead of base must be skipped under --merged.
	repo.CreateBranch("ahead")
	repo.WriteFile("ahead.txt", "x\n")
	repo.Commit("ahead commit")
	repo.Checkout("main")
	aheadPath := filepath.Join(t.TempDir(), "ahead-wt")
	rootA, bufA := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", aheadPath, "ahead")
	if err := rootA.Execute(); err != nil {
		t.Fatalf("add ahead worktree: %v\nout: %s", err, bufA.String())
	}

	rootC, bufC := buildWorktreeCmd(t, repo.Dir, "cleanup", "--json")
	if err := rootC.Execute(); err != nil {
		t.Fatalf("cleanup: %v\nout: %s", err, bufC.String())
	}
	var rep worktreeCleanupJSON
	if err := json.Unmarshal(bufC.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal cleanup: %v\nraw: %s", err, bufC.String())
	}
	if len(rep.Candidates) != 0 {
		t.Fatalf("expected no candidates, got %+v", rep.Candidates)
	}
	if !cleanupSkippedFor(rep, "dirty-wt", "dirty") {
		t.Errorf("dirty worktree not skipped for dirty: %+v", rep.Skipped)
	}
	if !cleanupSkippedFor(rep, "ahead", "unmerged") {
		t.Errorf("ahead worktree not skipped for unmerged: %+v", rep.Skipped)
	}
}

// TestWorktreeCleanup_PrunesGoneDirectoryKeepsBranch covers a worktree whose
// directory was deleted by hand: the leftover registration still reserves an
// unmerged branch (gk switch fails on it), so cleanup must remove the
// registration past the merge gate while keeping the branch, even with
// --delete-branches.
func TestWorktreeCleanup_PrunesGoneDirectoryKeepsBranch(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("gone")
	repo.WriteFile("gone.txt", "x\n")
	repo.Commit("unmerged commit")
	repo.Checkout("main")
	gonePath := filepath.Join(t.TempDir(), "gone-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", gonePath, "gone")
	if err := root.Execute(); err != nil {
		t.Fatalf("add worktree: %v\nout: %s", err, buf.String())
	}
	if err := os.RemoveAll(gonePath); err != nil {
		t.Fatalf("delete worktree directory: %v", err)
	}

	dry := runCleanupJSON(t, repo.Dir, "--delete-branches")
	if len(dry.Candidates) != 1 || dry.Candidates[0].Branch != "gone" || dry.Candidates[0].Action != cleanupActionPruneRecord {
		t.Fatalf("expected one prune-record candidate for gone, got %+v (skipped %+v)", dry.Candidates, dry.Skipped)
	}

	applied := runCleanupJSON(t, repo.Dir, "--delete-branches", "-y")
	if len(applied.Removed) != 1 || applied.Removed[0].BranchDeleted {
		t.Fatalf("expected the record removed and the branch kept, got removed=%+v failed=%+v", applied.Removed, applied.Failed)
	}
	if out := repo.RunGit("worktree", "list", "--porcelain"); strings.Contains(out, "gone-wt") {
		t.Fatalf("registration still listed:\n%s", out)
	}
	if !branchExists(context.Background(), &git.ExecRunner{Dir: repo.Dir}, "gone") {
		t.Fatal("cleanup deleted the branch of a pruned registration")
	}
}

// TestWorktreeList_SingleScanKeepsPreload keeps git's preload threads for a
// lone worktree: they only cause contention when several statuses run at
// once, and they are what makes one large worktree fast.
func TestWorktreeList_SingleScanKeepsPreload(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	counter := newGitCallCounter(t)
	root, buf := buildWorktreeCmd(t, repo.Dir, "list")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree list: %v\nout: %s", err, buf.String())
	}
	if n := counter.get("status --porcelain"); n != 1 {
		t.Fatalf("list ran status --porcelain %d times, want 1", n)
	}
	if n := counter.get("core.preloadIndex=false"); n != 0 {
		t.Errorf("single-worktree scan turned preload off %d times", n)
	}
}

// TestWorktreeCleanup_KeepsPorcelainOrder pins the report order to git's
// worktree order: cleanup classifies worktrees concurrently, and the report
// must not depend on which classification finishes first.
func TestWorktreeCleanup_KeepsPorcelainOrder(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	for _, name := range []string{"wt-a", "wt-b", "wt-c", "wt-d"} {
		addCleanupWorktree(t, repo.Dir, name)
	}
	var want []string
	for _, e := range parseWorktreePorcelain(repo.RunGit("worktree", "list", "--porcelain")) {
		if e.Branch != "main" {
			want = append(want, e.Branch)
		}
	}
	rep := runCleanupJSON(t, repo.Dir)
	var got []string
	for _, c := range rep.Candidates {
		got = append(got, c.Branch)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("candidate order = %v, want porcelain order %v", got, want)
	}
}

// worktreeListLine returns the gk worktree list row whose BRANCH field is
// branch, or "" when no row matches.
func worktreeListLine(out, branch string) string {
	for _, line := range strings.Split(out, "\n") {
		for _, f := range strings.Fields(line) {
			if f == branch {
				return line
			}
		}
	}
	return ""
}

// TestWorktreeList_MarksRemovableAndRepeatsSummary pins list to cleanup's
// verdict: [removable] marks exactly the rows cleanup -y would remove, the
// header count equals cleanup's candidate count, and the summary is repeated
// at the bottom beside the cleanup commands.
func TestWorktreeList_MarksRemovableAndRepeatsSummary(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	addCleanupWorktree(t, repo.Dir, "merged-wt")
	dirtyPath := addCleanupWorktree(t, repo.Dir, "dirty-wt")
	if err := os.WriteFile(filepath.Join(dirtyPath, "note.md"), []byte("keep\n"), 0o644); err != nil {
		t.Fatalf("dirty the worktree: %v", err)
	}
	gonePath := addCleanupWorktree(t, repo.Dir, "gone-wt")
	if err := os.RemoveAll(gonePath); err != nil {
		t.Fatalf("delete worktree directory: %v", err)
	}
	repo.CreateBranch("ahead")
	repo.WriteFile("ahead.txt", "x\n")
	repo.Commit("ahead commit")
	repo.Checkout("main")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", filepath.Join(t.TempDir(), "ahead-wt"), "ahead")
	if err := root.Execute(); err != nil {
		t.Fatalf("add ahead worktree: %v\nout: %s", err, buf.String())
	}

	rootL, bufL := buildWorktreeCmd(t, repo.Dir, "list")
	if err := rootL.Execute(); err != nil {
		t.Fatalf("worktree list: %v\nout: %s", err, bufL.String())
	}
	out := bufL.String()

	if line := worktreeListLine(out, "merged-wt"); !strings.Contains(line, "[removable]") {
		t.Errorf("merged clean worktree not marked removable: %q\n%s", line, out)
	}
	for _, branch := range []string{"dirty-wt", "ahead"} {
		if line := worktreeListLine(out, branch); line == "" || strings.Contains(line, "[removable]") {
			t.Errorf("%s must be listed without [removable]: %q\n%s", branch, line, out)
		}
	}
	if line := worktreeListLine(out, "gone-wt"); !strings.Contains(line, "[prunable]") || strings.Contains(line, "[removable]") {
		t.Errorf("gone worktree must read [prunable] only: %q\n%s", line, out)
	}

	cleanup := runCleanupJSON(t, repo.Dir)
	count := fmt.Sprintf("· %d removable", len(cleanup.Candidates))
	if got := strings.Count(out, count); got != 2 {
		t.Errorf("want %q in the header and the NEXT footer (2 times), got %d\n%s", count, got, out)
	}
	if !strings.Contains(out, "NEXT") || !strings.Contains(out, "gk wt cleanup -y") {
		t.Errorf("missing NEXT footer with the cleanup command\n%s", out)
	}
}

// TestWorktreeList_NoFooterWithoutRemovable keeps the footer off when there
// is nothing to clean, so an ordinary list does not grow by a section.
func TestWorktreeList_NoFooterWithoutRemovable(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("ahead")
	repo.WriteFile("ahead.txt", "x\n")
	repo.Commit("ahead commit")
	repo.Checkout("main")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", filepath.Join(t.TempDir(), "ahead-wt"), "ahead")
	if err := root.Execute(); err != nil {
		t.Fatalf("add ahead worktree: %v\nout: %s", err, buf.String())
	}

	rootL, bufL := buildWorktreeCmd(t, repo.Dir, "list")
	if err := rootL.Execute(); err != nil {
		t.Fatalf("worktree list: %v\nout: %s", err, bufL.String())
	}
	out := bufL.String()
	if strings.Contains(out, "removable") || strings.Contains(out, "NEXT") {
		t.Errorf("list with nothing to clean must not show removable or NEXT\n%s", out)
	}
}

// TestWorktreeCleanup_SkipsProtected proves a config-protected branch is never
// a removal candidate.
func TestWorktreeCleanup_SkipsProtected(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile(".gk.yaml", "branch:\n  protected:\n    - release\n")

	relPath := filepath.Join(t.TempDir(), "release-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", "-b", relPath, "release")
	if err := root.Execute(); err != nil {
		t.Fatalf("add release worktree: %v\nout: %s", err, buf.String())
	}
	rootC, bufC := buildWorktreeCmd(t, repo.Dir, "cleanup", "--json")
	if err := rootC.Execute(); err != nil {
		t.Fatalf("cleanup: %v\nout: %s", err, bufC.String())
	}
	var rep worktreeCleanupJSON
	if err := json.Unmarshal(bufC.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal: %v\nraw: %s", err, bufC.String())
	}
	if !cleanupSkippedFor(rep, "release", "protected") {
		t.Fatalf("protected branch not skipped: candidates=%+v skipped=%+v", rep.Candidates, rep.Skipped)
	}
}

// TestWorktreeFinish_FullFlowWithFakeChild exercises the whole finish path —
// child promote + linked-worktree removal + branch deletion — by faking the
// promote/land child process (no real gk binary needed).
func TestWorktreeFinish_FullFlowWithFakeChild(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	ctx := context.Background()
	runner := &git.ExecRunner{Dir: repo.Dir}

	wtPath := filepath.Join(t.TempDir(), "feat-wt")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "--no-init", "-b", wtPath, "feat-x")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add: %v\nout: %s", err, buf.String())
	}

	var childArgs [][]string
	prev := landRunChild
	landRunChild = func(_ context.Context, _, _ string, _ bool, args ...string) error {
		childArgs = append(childArgs, args)
		return nil
	}
	t.Cleanup(func() { landRunChild = prev })

	// finish operates on the CURRENT worktree, so point --repo at the linked tree.
	fin, finBuf := buildWorktreeCmd(t, wtPath, "finish", "--json", "--cleanup", "--delete-branch")
	if err := fin.Execute(); err != nil {
		t.Fatalf("worktree finish: %v\nout: %s", err, finBuf.String())
	}
	var res worktreeFinishJSON
	if err := json.Unmarshal(finBuf.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal finish: %v\nraw: %s", err, finBuf.String())
	}
	if res.Mode != "promote" || res.To != "parent" || res.Branch != "feat-x" {
		t.Fatalf("unexpected finish result: %+v", res)
	}
	if !res.Removed || !res.BranchDeleted {
		t.Fatalf("finish did not clean up: %+v", res)
	}
	if len(childArgs) != 1 || len(childArgs[0]) == 0 || childArgs[0][0] != "promote" {
		t.Fatalf("unexpected child invocations: %v", childArgs)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("finish left the worktree at %s (stat err=%v)", wtPath, err)
	}
	if branchExists(ctx, runner, "feat-x") {
		t.Fatal("finish left branch feat-x behind")
	}
}

// TestWorktreeCleanup_SkipsLockedLiveAndStale proves the lock guards: a
// live-locked worktree and a stale-locked one (without --force-stale-locks)
// are both kept out of the candidate set.
func TestWorktreeCleanup_SkipsLockedLiveAndStale(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)

	livePath := filepath.Join(t.TempDir(), "live-wt")
	repo.RunGit("worktree", "add", livePath, "-b", "live")
	repo.RunGit("worktree", "lock", "--reason", fmt.Sprintf("claude agent (pid %d)", os.Getpid()), livePath)

	stalePath := filepath.Join(t.TempDir(), "stale-wt")
	repo.RunGit("worktree", "add", stalePath, "-b", "stale")
	repo.RunGit("worktree", "lock", "--reason", "claude agent (pid 999999)", stalePath)

	root, buf := buildWorktreeCmd(t, repo.Dir, "cleanup", "--json")
	if err := root.Execute(); err != nil {
		t.Fatalf("cleanup: %v\nout: %s", err, buf.String())
	}
	var rep worktreeCleanupJSON
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal: %v\nraw: %s", err, buf.String())
	}
	if !cleanupSkippedFor(rep, "live", "locked-live") {
		t.Errorf("live-locked worktree not skipped: %+v", rep.Skipped)
	}
	if !cleanupSkippedFor(rep, "stale", "locked-stale") {
		t.Errorf("stale-locked worktree not skipped: %+v", rep.Skipped)
	}
}

// TestWorktreeFinish_ValidationAndDryRun covers the command-level guards that
// run before any promote/land child process.
func TestWorktreeFinish_ValidationAndDryRun(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)

	root, buf := buildWorktreeCmd(t, repo.Dir, "finish", "--delete-branch")
	if err := root.Execute(); err == nil {
		t.Fatalf("expected error for --delete-branch without --cleanup; out: %s", buf.String())
	}

	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "finish", "--json", "--dry-run")
	if err := root2.Execute(); err != nil {
		t.Fatalf("finish dry-run: %v\nout: %s", err, buf2.String())
	}
	var res worktreeFinishJSON
	if err := json.Unmarshal(buf2.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal finish dry-run: %v\nraw: %s", err, buf2.String())
	}
	if !res.DryRun || res.Mode != "promote" || res.To != "parent" || res.Branch != "main" {
		t.Fatalf("unexpected dry-run result: %+v", res)
	}
}

// TestWorktreeRun_InitDefaultAndExplicit pins the changed `run --init`
// semantics: no init by default, init on create with --init, and re-init on a
// reused worktree.
func TestWorktreeRun_InitDefaultAndExplicit(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	t.Setenv("GK_WORKTREE_BASE", filepath.Join(t.TempDir(), "wtbase"))
	repo.WriteFile(".gk.yaml", "worktree:\n  init:\n    run:\n      - touch INIT_RAN\n")

	root, buf := buildWorktreeCmd(t, repo.Dir, "run", "--json", "no-init-task", "--", "true")
	if err := root.Execute(); err != nil {
		t.Fatalf("run no-init: %v\nout: %s", err, buf.String())
	}
	var a worktreeRunJSON
	if err := json.Unmarshal(buf.Bytes(), &a); err != nil {
		t.Fatalf("unmarshal no-init: %v\nraw: %s", err, buf.String())
	}
	if a.Init != "skipped" {
		t.Fatalf("run without --init: Init=%q, want skipped", a.Init)
	}
	if _, err := os.Stat(filepath.Join(a.Path, "INIT_RAN")); !os.IsNotExist(err) {
		t.Fatalf("run without --init still bootstrapped (stat err=%v)", err)
	}

	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "run", "--json", "--init", "init-task", "--", "true")
	if err := root2.Execute(); err != nil {
		t.Fatalf("run --init: %v\nout: %s", err, buf2.String())
	}
	var b worktreeRunJSON
	if err := json.Unmarshal(buf2.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal --init: %v\nraw: %s", err, buf2.String())
	}
	if b.Init != "done" {
		t.Fatalf("run --init: Init=%q, want done", b.Init)
	}
	initFile := filepath.Join(b.Path, "INIT_RAN")
	if _, err := os.Stat(initFile); err != nil {
		t.Fatalf("run --init did not bootstrap: %v", err)
	}

	// Reuse: --init re-applies bootstrap to an existing worktree.
	if err := os.Remove(initFile); err != nil {
		t.Fatalf("remove init marker: %v", err)
	}
	root3, buf3 := buildWorktreeCmd(t, repo.Dir, "run", "--json", "--init", "init-task", "--", "true")
	if err := root3.Execute(); err != nil {
		t.Fatalf("run --init reuse: %v\nout: %s", err, buf3.String())
	}
	var c worktreeRunJSON
	if err := json.Unmarshal(buf3.Bytes(), &c); err != nil {
		t.Fatalf("unmarshal reuse: %v\nraw: %s", err, buf3.String())
	}
	if c.Created || c.Init != "done" {
		t.Fatalf("run --init reuse: %+v, want created=false init=done", c)
	}
	if _, err := os.Stat(initFile); err != nil {
		t.Fatalf("run --init did not re-bootstrap on reuse: %v", err)
	}
}

// TestWorktree_ListJSON exercises JSON output parsing.
func TestWorktree_ListJSON(t *testing.T) {
	restoreGlobalFlags(t)
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)

	testRoot := &cobra.Command{Use: "gk", SilenceUsage: true, SilenceErrors: true}
	testRoot.PersistentFlags().StringVar(&flagRepo, "repo", repo.Dir, "")
	testRoot.PersistentFlags().BoolVar(&flagVerbose, "verbose", false, "")
	testRoot.PersistentFlags().BoolVar(&flagDryRun, "dry-run", false, "")
	testRoot.PersistentFlags().BoolVar(&flagJSON, "json", false, "")
	testRoot.PersistentFlags().BoolVar(&flagNoColor, "no-color", true, "")

	wt := &cobra.Command{Use: "worktree"}
	list := &cobra.Command{Use: "list", RunE: runWorktreeList}
	wt.AddCommand(list)
	testRoot.AddCommand(wt)

	buf := &bytes.Buffer{}
	testRoot.SetOut(buf)
	testRoot.SetErr(buf)
	testRoot.SetArgs([]string{"--repo", repo.Dir, "--json", "worktree", "list"})

	if err := testRoot.Execute(); err != nil {
		t.Fatalf("list --json failed: %v\nout: %s", err, buf.String())
	}

	var entries []WorktreeEntry
	if err := json.Unmarshal(buf.Bytes(), &entries); err != nil {
		t.Fatalf("json unmarshal: %v\nraw: %s", err, buf.String())
	}
	if len(entries) == 0 {
		t.Fatal("expected at least 1 worktree entry")
	}
}

// TestWorktree_AddNewRequiresBranch catches --new without a name.
func TestWorktree_AddNewRequiresBranch(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	wtPath := filepath.Join(t.TempDir(), "wt")
	root, _ := buildWorktreeCmd(t, repo.Dir, "add", "-b", wtPath)
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error when -b given without branch name")
	}
	if !strings.Contains(err.Error(), "requires a branch name") {
		t.Errorf("unexpected err: %v", err)
	}
}

func TestResolveWorktreePath_AbsoluteWins(t *testing.T) {
	cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "/tmp/ignored", Project: "p"}}
	got, err := resolveWorktreePath(context.Background(), &git.FakeRunner{}, cfg, "/explicit/abs")
	if err != nil {
		t.Fatal(err)
	}
	if got != "/explicit/abs" {
		t.Errorf("absolute path should passthrough, got %q", got)
	}
}

func TestResolveWorktreePath_RelativeUsesManagedBase(t *testing.T) {
	home, _ := os.UserHomeDir()
	cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "~/.gk/worktree", Project: "myproj"}}
	got, err := resolveWorktreePath(context.Background(), &git.FakeRunner{}, cfg, "ai-commit")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".gk/worktree", "myproj", "ai-commit")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveWorktreePath_SubdirPreserved(t *testing.T) {
	cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "/tmp/base", Project: "p"}}
	got, err := resolveWorktreePath(context.Background(), &git.FakeRunner{}, cfg, "feat/api")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join("/tmp/base", "p", "feat/api")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveWorktreePath_AutoProjectSlug(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"rev-parse --show-toplevel": {Stdout: "/Users/me/work/agentic/gk\n"},
		},
	}
	cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "/tmp/base", Project: ""}}
	got, err := resolveWorktreePath(context.Background(), fake, cfg, "feat-x")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join("/tmp/base", "gk", "feat-x")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveWorktreePath_EmptyBaseFallsBack(t *testing.T) {
	cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "", Project: "p"}}
	got, err := resolveWorktreePath(context.Background(), &git.FakeRunner{}, cfg, "name")
	if err != nil {
		t.Fatal(err)
	}
	if got != "name" {
		t.Errorf("empty base should return raw input, got %q", got)
	}
}

func TestResolveWorktreePath_NoToplevelFallsBack(t *testing.T) {
	// rev-parse returns empty (or errors) — we must not crash; instead
	// fall through to the cwd-relative behavior.
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"rev-parse --show-toplevel": {Stdout: "", ExitCode: 128},
		},
	}
	cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "/tmp/base", Project: ""}}
	got, err := resolveWorktreePath(context.Background(), fake, cfg, "name")
	if err != nil {
		t.Fatal(err)
	}
	if got != "name" {
		t.Errorf("fallback expected, got %q", got)
	}
}

func TestBranchExists(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"show-ref --verify --quiet refs/heads/main":    {}, // exit 0 → exists
			"show-ref --verify --quiet refs/heads/missing": {ExitCode: 1},
		},
	}
	if !branchExists(context.Background(), fake, "main") {
		t.Error("branchExists(main) = false, want true")
	}
	if branchExists(context.Background(), fake, "missing") {
		t.Error("branchExists(missing) = true, want false")
	}
}

func TestBranchInUse(t *testing.T) {
	porcelain := "worktree /repo\nHEAD abc\nbranch refs/heads/main\n\nworktree /tmp/other\nHEAD def\nbranch refs/heads/feat\n"
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"worktree list --porcelain": {Stdout: porcelain},
		},
	}
	if !branchInUse(context.Background(), fake, "feat") {
		t.Error("branchInUse(feat) = false, want true")
	}
	if branchInUse(context.Background(), fake, "unused") {
		t.Error("branchInUse(unused) = true, want false")
	}
}

func TestNonEmptyDirExists(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	if got, err := nonEmptyDirExists(absent); err != nil || got {
		t.Errorf("absent: got=%v err=%v, want (false, nil)", got, err)
	}

	emptyDir := t.TempDir()
	if got, err := nonEmptyDirExists(emptyDir); err != nil || got {
		t.Errorf("empty dir: got=%v err=%v, want (false, nil)", got, err)
	}

	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := nonEmptyDirExists(nonEmpty); err != nil || !got {
		t.Errorf("non-empty dir: got=%v err=%v, want (true, nil)", got, err)
	}

	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := nonEmptyDirExists(file); err != nil || !got {
		t.Errorf("file path: got=%v err=%v, want (true, nil)", got, err)
	}
}

func TestFindWorktreeEntry(t *testing.T) {
	entries := []WorktreeEntry{
		{Path: "/a", Branch: "main"},
		{Path: "/b", Branch: "feat"},
	}
	if got := findWorktreeEntry(entries, "/b"); got == nil || got.Branch != "feat" {
		t.Errorf("hit: got %+v", got)
	}
	if got := findWorktreeEntry(entries, "/missing"); got != nil {
		t.Errorf("miss: got %+v, want nil", got)
	}
}

func TestOrphanBranchTip_Formats(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"log -1 --format=%h\x1f%s\x1f%ar refs/heads/feat": {
				Stdout: "abc1234\x1ffix: handle X\x1f2 hours ago\n",
			},
		},
	}
	got := orphanBranchTip(context.Background(), fake, "feat")
	for _, want := range []string{"abc1234", "fix: handle X", "2 hours ago"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
}

func TestOrphanBranchTip_EmptyOnError(t *testing.T) {
	fake := &git.FakeRunner{
		DefaultResp: git.FakeResponse{ExitCode: 128},
	}
	if got := orphanBranchTip(context.Background(), fake, "none"); got != "" {
		t.Errorf("expected empty on error, got %q", got)
	}
}

func TestPromptOrphanBranchResolution_NonTTYSurfacesError(t *testing.T) {
	// Tests run without a real TTY, so the interactive path short-
	// circuits with a helpful error pointing at `git branch -D`.
	_, err := promptOrphanBranchResolution("ai-commit", "tip: abc  feat: X  · 2h", false)
	if err == nil {
		t.Fatal("expected non-TTY error, got nil")
	}
	for _, want := range []string{"ai-commit", "git branch -D"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %q", want, err.Error())
		}
	}
}

func TestWorktreeTUIRemove_BareRefuses(t *testing.T) {
	// Bare worktrees must be refused up front — git would anyway,
	// but the message is clearer coming from gk.
	runner := &git.ExecRunner{Dir: t.TempDir()}
	buf := &bytes.Buffer{}
	err := worktreeTUIRemove(context.Background(), runner, buf, WorktreeEntry{Path: "/tmp/fake", Bare: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "bare") {
		t.Errorf("expected bare-refusal error, got %v", err)
	}
}

func TestWorktreeTUIRemove_MainRefusesBeforePrompt(t *testing.T) {
	// d lands on the picker's first row, the main worktree. gk must refuse
	// it before the confirm prompt, which git would only refuse after.
	main := t.TempDir()
	if err := os.Mkdir(filepath.Join(main, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &git.ExecRunner{Dir: main}
	buf := &bytes.Buffer{}
	err := worktreeTUIRemove(context.Background(), runner, buf, WorktreeEntry{Path: main, Branch: "main"}, nil)
	if err == nil || !strings.Contains(err.Error(), "main worktree") {
		t.Errorf("expected main-worktree refusal, got %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("expected no output before the refusal, got %q", buf.String())
	}
}

func TestWorktreeTUI_NonTTYFallsBackToHelp(t *testing.T) {
	// When stdin/stdout is not a TTY (as in `go test`), bare `gk wt`
	// must not attempt to draw an interactive UI. Instead it prints
	// the usage help and returns nil. We verify by executing the
	// TUI handler directly with a fresh cobra command and checking
	// that its output contains the Long description.
	cmd := &cobra.Command{Use: "worktree"}
	cmd.Long = "Worktree management helpers.\n\nWith no subcommand, gk opens an interactive TUI."
	buf := &bytes.Buffer{}
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetContext(context.Background())

	if err := runWorktreeTUI(cmd, nil); err != nil {
		t.Fatalf("runWorktreeTUI non-TTY: unexpected error %v", err)
	}
	if !strings.Contains(buf.String(), "interactive TUI") {
		t.Errorf("expected fallback help in output, got:\n%s", buf.String())
	}
}

func TestResolveWorktreePath_RejectsProjectWithSeparator(t *testing.T) {
	cases := []string{"ev/il", "..", "../../etc", "with\\back"}
	for _, bad := range cases {
		cfg := &config.Config{Worktree: config.WorktreeConfig{Base: "/tmp/base", Project: bad}}
		if _, err := resolveWorktreePath(context.Background(), &git.FakeRunner{}, cfg, "x"); err == nil {
			t.Errorf("project %q should be rejected", bad)
		}
	}
}

// --- worktree list helpers ---

// A new branch cut from a remote-tracking base must not track that base:
// with origin/develop as upstream, a plain push or pull targets develop.
// The same branch name on the remote is the one start point that keeps tracking.
func TestWorktreeAdd_NewBranchFromRemoteBaseHasNoUpstream(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.AddRemote("origin", t.TempDir())
	head := strings.TrimSpace(repo.RunGit("rev-parse", "HEAD"))
	repo.RunGit("update-ref", "refs/remotes/origin/develop", head)
	repo.RunGit("update-ref", "refs/remotes/origin/fix/same", head)
	repo.RunGit("update-ref", "refs/remotes/origin/feat/same", head)
	repo.RunGit("update-ref", "refs/remotes/origin/fix/short", head)

	feat := filepath.Join(t.TempDir(), "feat")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "-b", "--from", "origin/develop", "--no-init", feat, "feat/x")
	if err := root.Execute(); err != nil {
		t.Fatalf("add failed: %v\nout: %s", err, buf.String())
	}
	if got, err := testutil.Attach(t, feat).TryGit("rev-parse", "--abbrev-ref", "@{upstream}"); err == nil {
		t.Errorf("feat/x upstream = %s, want none", strings.TrimSpace(got))
	}

	same := filepath.Join(t.TempDir(), "same")
	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "add", "-b", "--from", "origin/fix/same", "--no-init", same, "fix/same")
	if err := root2.Execute(); err != nil {
		t.Fatalf("add same-name failed: %v\nout: %s", err, buf2.String())
	}
	if got := strings.TrimSpace(testutil.Attach(t, same).RunGit("rev-parse", "--abbrev-ref", "@{upstream}")); got != "origin/fix/same" {
		t.Errorf("fix/same upstream = %s, want origin/fix/same", got)
	}

	// `remotes/<remote>/<branch>` names the same ref as `<remote>/<branch>`.
	short := filepath.Join(t.TempDir(), "short")
	root5, buf5 := buildWorktreeCmd(t, repo.Dir, "add", "-b", "--from", "remotes/origin/fix/short", "--no-init", short, "fix/short")
	if err := root5.Execute(); err != nil {
		t.Fatalf("add remotes/ form failed: %v\nout: %s", err, buf5.String())
	}
	if got := strings.TrimSpace(testutil.Attach(t, short).RunGit("rev-parse", "--abbrev-ref", "@{upstream}")); got != "origin/fix/short" {
		t.Errorf("fix/short upstream = %s, want origin/fix/short", got)
	}

	// A base whose name only ends in the branch name is still a base.
	suffix := filepath.Join(t.TempDir(), "suffix")
	root3, buf3 := buildWorktreeCmd(t, repo.Dir, "add", "-b", "--from", "origin/feat/same", "--no-init", suffix, "same")
	if err := root3.Execute(); err != nil {
		t.Fatalf("add suffix failed: %v\nout: %s", err, buf3.String())
	}
	if got, err := testutil.Attach(t, suffix).TryGit("rev-parse", "--abbrev-ref", "@{upstream}"); err == nil {
		t.Errorf("same upstream = %s, want none", strings.TrimSpace(got))
	}

	t.Setenv("GK_WORKTREE_BASE", filepath.Join(t.TempDir(), "wtbase"))
	root4, buf4 := buildWorktreeCmd(t, repo.Dir, "run", "--json", "--from", "origin/develop", "--no-init", "run-task", "--", "true")
	if err := root4.Execute(); err != nil {
		t.Fatalf("worktree run failed: %v\nout: %s", err, buf4.String())
	}
	if got, err := repo.TryGit("rev-parse", "--abbrev-ref", "run-task@{upstream}"); err == nil {
		t.Errorf("run-task upstream = %s, want none", strings.TrimSpace(got))
	}
}

// Creating a branch via worktree add must record its fork parent so
// SOURCE / gk status / gk land --promote resolve against the real base.
func TestWorktreeAdd_RecordsParent(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop commit")
	// develop stays checked out → blank base records the current branch.

	// -b without --from → parent = current branch (develop).
	wiz := filepath.Join(t.TempDir(), "wiz")
	root, buf := buildWorktreeCmd(t, repo.Dir, "add", "-b", wiz, "feat/wiz")
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree add failed: %v\nout: %s", err, buf.String())
	}
	if got := strings.TrimSpace(repo.RunGit("config", "branch.feat/wiz.gk-parent")); got != "develop" {
		t.Errorf("gk-parent = %q, want develop", got)
	}

	// --from main → parent = main.
	fromMain := filepath.Join(t.TempDir(), "from-main")
	root2, buf2 := buildWorktreeCmd(t, repo.Dir, "add", "-b", "--from", "main", fromMain, "feat/from-main")
	if err := root2.Execute(); err != nil {
		t.Fatalf("worktree add --from failed: %v\nout: %s", err, buf2.String())
	}
	if got := strings.TrimSpace(repo.RunGit("config", "branch.feat/from-main.gk-parent")); got != "main" {
		t.Errorf("gk-parent = %q, want main", got)
	}

	// Auto-created branch (no -b, basename) → parent = current branch.
	auto := filepath.Join(t.TempDir(), "auto-br")
	root3, buf3 := buildWorktreeCmd(t, repo.Dir, "add", auto)
	if err := root3.Execute(); err != nil {
		t.Fatalf("worktree add auto failed: %v\nout: %s", err, buf3.String())
	}
	if got := strings.TrimSpace(repo.RunGit("config", "branch.auto-br.gk-parent")); got != "develop" {
		t.Errorf("gk-parent = %q, want develop", got)
	}

	// Checking out an existing branch creates nothing → records nothing.
	existing := filepath.Join(t.TempDir(), "existing")
	root4, buf4 := buildWorktreeCmd(t, repo.Dir, "add", existing, "main")
	if err := root4.Execute(); err != nil {
		t.Fatalf("worktree add existing failed: %v\nout: %s", err, buf4.String())
	}
	if out, err := repo.TryGit("config", "branch.main.gk-parent"); err == nil {
		t.Errorf("existing-branch checkout must not record a parent, got %q", out)
	}
}

// recordWorktreeParent only records local-branch bases; everything else
// (refs of unknown remotes, SHAs, detached HEAD) must silently record
// nothing. Remote-tracking bases are covered by
// TestRecordWorktreeParent_RemoteTrackingBase.
func TestRecordWorktreeParent_SkipsNonLocalBase(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("feat/x")
	repo.Checkout("main")
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()

	noRecord := func(label, from string) {
		t.Helper()
		recordWorktreeParent(ctx, runner, "feat/x", from)
		if out, err := repo.TryGit("config", "branch.feat/x.gk-parent"); err == nil {
			t.Fatalf("%s must not record, got %q", label, out)
		}
	}
	noRecord("remote-like base", "origin/main")
	noRecord("raw SHA base", strings.TrimSpace(repo.RunGit("rev-parse", "HEAD")))

	repo.RunGit("checkout", "--detach")
	noRecord("detached HEAD with blank base", "")
	repo.Checkout("main")

	// Local branch base records; refs/heads/ prefix is normalized.
	recordWorktreeParent(ctx, runner, "feat/x", "refs/heads/main")
	if got := strings.TrimSpace(repo.RunGit("config", "branch.feat/x.gk-parent")); got != "main" {
		t.Errorf("gk-parent = %q, want main", got)
	}
}

// A branch cut from a remote-tracking ref records the local branch of the
// same name, so cleanup judges it against develop instead of the trunk. A
// remote ref with no local counterpart still records nothing.
func TestRecordWorktreeParent_RemoteTrackingBase(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.AddRemote("origin", t.TempDir())
	head := strings.TrimSpace(repo.RunGit("rev-parse", "HEAD"))
	repo.RunGit("update-ref", "refs/remotes/origin/develop", head)
	repo.RunGit("update-ref", "refs/remotes/origin/release", head)
	repo.CreateBranch("develop")
	repo.Checkout("main")
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()

	cases := []struct {
		branch, from, want string
	}{
		{"feat/a", "origin/develop", "develop"},
		{"feat/b", "refs/remotes/origin/develop", "develop"},
		{"feat/c", "origin/release", ""},
	}
	for _, tc := range cases {
		repo.RunGit("branch", tc.branch, head)
		if got := predictWorktreeParent(ctx, runner, tc.from); tc.want != "" && got != tc.want {
			t.Errorf("predictWorktreeParent(%q) = %q, want %q", tc.from, got, tc.want)
		}
		recordWorktreeParent(ctx, runner, tc.branch, tc.from)
		out, err := repo.TryGit("config", "branch."+tc.branch+".gk-parent")
		got := strings.TrimSpace(out)
		if err != nil {
			got = ""
		}
		if got != tc.want {
			t.Errorf("from %q: gk-parent = %q, want %q", tc.from, got, tc.want)
		}
	}

	// --track checks out the remote branch under its own name; mapping it
	// to that same local branch must not record the branch as its own parent.
	repo.RunGit("update-ref", "refs/remotes/origin/feat/t", head)
	repo.RunGit("branch", "feat/t", head)
	recordWorktreeParent(ctx, runner, "feat/t", "origin/feat/t")
	if out, err := repo.TryGit("config", "branch.feat/t.gk-parent"); err == nil {
		t.Errorf("tracked branch must not be its own parent, got %q", out)
	}
}

// worktreeAddDetail decorates the success line with branch + base; every
// git failure must degrade to "" rather than block the message.
func TestWorktreeAddDetail(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	head := strings.TrimSpace(repo.RunGit("rev-parse", "--short", "HEAD"))
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()

	cases := []struct {
		name      string
		newBranch bool
		branch    string
		from      string
		detach    bool
		want      string
	}{
		{"new branch from HEAD", true, "feat/x", "", false,
			" (new branch feat/x from main@" + head + ")"},
		{"new branch from explicit ref", true, "feat/y", "main", false,
			" (new branch feat/y from main@" + head + ")"},
		{"existing branch", false, "main", "", false,
			" (main@" + head + ")"},
		{"detached", false, "", "", true,
			" (detached @" + head + ")"},
		{"unresolvable ref degrades to empty", false, "nope", "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := worktreeAddDetail(ctx, runner, tc.newBranch, tc.branch, tc.from, tc.detach)
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCompactPathPreservesBasename(t *testing.T) {
	long := "/Users/jinwoo/very/deeply/nested/path/that/exceeds/the/cap/feature-branch-with-long-name"
	got := compactPath(long, 60)
	if !strings.HasSuffix(got, "feature-branch-with-long-name") {
		t.Errorf("compactPath should preserve basename, got %q", got)
	}
	if runeLen(got) > 60 {
		t.Errorf("compactPath should respect cap, got len=%d (%q)", runeLen(got), got)
	}
}

func TestCompactPathShortStaysIntact(t *testing.T) {
	short := "/Users/jinwoo/work/gk"
	if got := compactPath(short, 60); got != short {
		t.Errorf("short path mutated: %q", got)
	}
}

func TestRenderWorktreeRowsHeaderAndCurrentMarker(t *testing.T) {
	rows := []worktreeRow{
		{Current: true, Branch: "main", Head: "abc1234", Parent: "-", Rel: "-", Path: "/repo"},
		{Branch: "feat/x", Head: "def5678", Parent: "main", Rel: "↑3", Age: "2h", Path: "/repo/wt"},
	}
	out := renderWorktreeRows(rows)
	if len(out) < 3 {
		t.Fatalf("expected header + 2 rows, got %d lines", len(out))
	}
	header := stripANSIForWidth(out[0])
	for _, want := range []string{"BRANCH", "HEAD", "PARENT", "VS PARENT", "AGE", "PATH"} {
		if !strings.Contains(header, want) {
			t.Errorf("header missing %q\n%s", want, header)
		}
	}
	if !strings.Contains(out[1], "★") {
		t.Errorf("current row should carry ★ marker\n%s", out[1])
	}
	if strings.Contains(out[2], "★") {
		t.Errorf("non-current row should not carry ★\n%s", out[2])
	}
}

// --- parent standing (VS PARENT column) ---

func TestWorktreeParentRelStateLabelAndSafety(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		rel       worktreeParentRel
		wantState string
		wantLabel string
		wantSafe  bool
	}{
		{
			name:      "unresolved parent says nothing",
			rel:       worktreeParentRel{},
			wantState: "", wantLabel: "", wantSafe: false,
		},
		{
			name:      "level with parent",
			rel:       worktreeParentRel{Parent: "develop", Resolved: true},
			wantState: "same", wantLabel: "● same", wantSafe: true,
		},
		{
			name:      "parent moved on, nothing unique here",
			rel:       worktreeParentRel{Parent: "develop", Behind: 66, Resolved: true},
			wantState: "merged", wantLabel: "● merged", wantSafe: true,
		},
		{
			name:      "unique commits only here",
			rel:       worktreeParentRel{Parent: "develop", Ahead: 3, Resolved: true},
			wantState: "ahead", wantLabel: "↑3", wantSafe: false,
		},
		{
			name:      "diverged both ways",
			rel:       worktreeParentRel{Parent: "develop", Ahead: 2, Behind: 66, Resolved: true},
			wantState: "diverged", wantLabel: "↑2 ↓66", wantSafe: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rel.State(); got != tc.wantState {
				t.Errorf("State() = %q, want %q", got, tc.wantState)
			}
			if got := worktreeParentLabel(tc.rel); got != tc.wantLabel {
				t.Errorf("label = %q, want %q", got, tc.wantLabel)
			}
			if got := tc.rel.Safe(); got != tc.wantSafe {
				t.Errorf("Safe() = %v, want %v", got, tc.wantSafe)
			}
		})
	}
}

func TestWorktreeBranchNamesSkipsBareDetachedAndDupes(t *testing.T) {
	t.Parallel()
	entries := []WorktreeEntry{
		{Path: "/repo", Branch: "main"},
		{Path: "/bare", Branch: "main", Bare: true}, // bare — no branch to measure
		{Path: "/det", Branch: "", Detached: true},  // detached — no branch
		{Path: "/wt/a", Branch: "feat/a"},           //
		{Path: "/wt/a2", Branch: "feat/a"},          // duplicate — one rev-list is enough
	}
	got := worktreeBranchNames(entries)
	want := []string{"main", "feat/a"}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("names[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestLoadWorktreeParentRels_MeasuresAgainstRecordedParent covers the four
// states against a real repo: the counts must come from the recorded
// gk-parent, not from the trunk, or a stacked branch would read as "ahead"
// of a base it never forked from.
func TestLoadWorktreeParentRels_MeasuresAgainstRecordedParent(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop base")
	setParent := func(branch string) {
		repo.RunGit("config", "branch."+branch+".gk-parent", "develop")
	}

	// Forked before develop advances, so it ends up behind as well as ahead.
	// Created first because every later case must see a develop that no
	// longer moves — otherwise one case's merge shifts the others' counts.
	repo.CreateBranch("feat/diverged")
	setParent("feat/diverged")

	// merged: absorbed into develop, which is then ahead by the merge commit
	// alone — the work itself already lives on this branch.
	repo.Checkout("develop")
	repo.CreateBranch("feat/merged")
	setParent("feat/merged")
	repo.WriteFile("m.txt", "m")
	repo.Commit("merged work")
	repo.Checkout("develop")
	repo.RunGit("merge", "--no-ff", "-m", "merge feat/merged", "feat/merged")

	// same: forked from the settled develop tip and left untouched.
	repo.CreateBranch("feat/same")
	setParent("feat/same")

	// ahead: two commits the parent lacks, none the other way.
	repo.Checkout("develop")
	repo.CreateBranch("feat/ahead")
	setParent("feat/ahead")
	repo.WriteFile("a.txt", "a")
	repo.Commit("ahead 1")
	repo.WriteFile("a2.txt", "a2")
	repo.Commit("ahead 2")

	repo.Checkout("feat/diverged")
	repo.WriteFile("v.txt", "v")
	repo.Commit("diverged work")

	runner := &git.ExecRunner{Dir: repo.Dir}
	rels := loadWorktreeParentRels(context.Background(),
		runner, []string{"feat/same", "feat/ahead", "feat/merged", "feat/diverged"}, nil)

	for _, tc := range []struct {
		branch     string
		wantState  string
		wantAhead  int
		wantBehind int
	}{
		{"feat/same", "same", 0, 0},
		{"feat/ahead", "ahead", 2, 0},
		{"feat/merged", "merged", 0, 1},
		{"feat/diverged", "diverged", 1, 2},
	} {
		rel, ok := rels[tc.branch]
		if !ok || !rel.Resolved {
			t.Errorf("%s: unresolved, want %s", tc.branch, tc.wantState)
			continue
		}
		if rel.Parent != "develop" {
			t.Errorf("%s: parent = %q, want develop", tc.branch, rel.Parent)
		}
		if rel.Source != branchparent.SourceExplicit {
			t.Errorf("%s: source = %q, want explicit", tc.branch, rel.Source)
		}
		if got := rel.State(); got != tc.wantState {
			t.Errorf("%s: state = %q, want %q (↑%d ↓%d)", tc.branch, got, tc.wantState, rel.Ahead, rel.Behind)
		}
		if rel.Ahead != tc.wantAhead || rel.Behind != tc.wantBehind {
			t.Errorf("%s: ↑%d ↓%d, want ↑%d ↓%d",
				tc.branch, rel.Ahead, rel.Behind, tc.wantAhead, tc.wantBehind)
		}
	}
}

// The TUI re-measures on every keystroke, so results are memoised by the
// commit pair they compare. A key that ignored the tips would keep serving
// "● same" for a branch that has since gained commits — the exact reading
// that invites deleting unfinished work.
func TestLoadWorktreeParentRels_CacheFollowsMovingTips(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop base")
	repo.CreateBranch("feat/moving")
	repo.RunGit("config", "branch.feat/moving.gk-parent", "develop")

	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	tipsNow := func() map[string]string {
		return worktreeBranchTips(loadWorktreeBranchMeta(ctx, runner, nil))
	}

	first := loadWorktreeParentRels(ctx, runner, []string{"feat/moving"}, tipsNow())
	if got := first["feat/moving"].State(); got != "same" {
		t.Fatalf("before the commit: state = %q, want same", got)
	}

	repo.WriteFile("w.txt", "w")
	repo.Commit("work that must not be hidden by a cache hit")

	second := loadWorktreeParentRels(ctx, runner, []string{"feat/moving"}, tipsNow())
	if got := second["feat/moving"].State(); got != "ahead" {
		t.Errorf("after the commit: state = %q, want ahead (stale cache hit?)", got)
	}
	if got := second["feat/moving"].Ahead; got != 1 {
		t.Errorf("after the commit: ahead = %d, want 1", got)
	}
}

// Inference walks a branch's reflog and asks which branches contain its
// branchpoint, so every TUI rebuild would repeat both per worktree without a
// gk-parent. The answer, found or ambiguous, is memoised by every local branch
// tip, and the trunk is never inferred. Not parallel: gitCallCounter hooks a
// process global.
func TestLoadWorktreeParentRels_InferenceMemoisedByAllTips(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.RunGit("branch", "feat/amb")
	repo.RunGit("branch", "idle")
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop work")
	repo.RunGit("branch", "feat/inf")
	repo.Checkout("main")

	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	branches := []string{"feat/inf", "feat/amb", "main"}
	tips := worktreeBranchTips(loadWorktreeBranchMeta(ctx, runner, nil))

	counter := newGitCallCounter(t)
	first := loadWorktreeParentRels(ctx, runner, branches, tips)
	if rel := first["feat/inf"]; !rel.Resolved || rel.Parent != "develop" || rel.Source != branchparent.SourceInferred {
		t.Fatalf("feat/inf = %+v, want inferred parent develop", rel)
	}
	if rel, ok := first["feat/amb"]; ok {
		t.Errorf("feat/amb is ambiguous, want no entry, got %+v", rel)
	}
	if rel, ok := first["main"]; ok {
		t.Errorf("main is the trunk, want no entry, got %+v", rel)
	}
	if counter.get("log -g") == 0 {
		t.Fatal("first call walked no reflog — the test no longer exercises inference")
	}
	if n := counter.get("log -g --format=%H refs/heads/main"); n != 0 {
		t.Errorf("the trunk's reflog was walked %d time(s), want 0", n)
	}

	counter.reset()
	second := loadWorktreeParentRels(ctx, runner, branches, tips)
	if second["feat/inf"] != first["feat/inf"] {
		t.Errorf("second feat/inf = %+v, want %+v", second["feat/inf"], first["feat/inf"])
	}
	for _, probe := range []string{"log -g", "--contains", "gk-parent", "rev-list"} {
		if n := counter.get(probe); n != 0 {
			t.Errorf("second call ran %q %d time(s); no branch tip moved", probe, n)
		}
	}

	repo.RunGit("branch", "-f", "idle", "develop")
	tips = worktreeBranchTips(loadWorktreeBranchMeta(ctx, runner, nil))
	counter.reset()
	loadWorktreeParentRels(ctx, runner, branches, tips)
	if counter.get("log -g") == 0 {
		t.Error("idle moved, yet the memoised inference was served without a reflog walk")
	}
}

// A resolution cut short by the timeout or the caller's cancellation says
// nothing about the branch, so it must not be memoised as "no parent".
func TestLoadWorktreeParentRels_CancelledResolveIsNotCached(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop work")
	repo.RunGit("branch", "feat/inf")

	runner := &git.ExecRunner{Dir: repo.Dir}
	tips := worktreeBranchTips(loadWorktreeBranchMeta(context.Background(), runner, nil))
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if rel := loadWorktreeParentRels(cancelled, runner, []string{"feat/inf"}, tips)["feat/inf"]; rel.Resolved {
		t.Fatalf("a cancelled call resolved feat/inf: %+v", rel)
	}
	rel := loadWorktreeParentRels(context.Background(), runner, []string{"feat/inf"}, tips)["feat/inf"]
	if !rel.Resolved || rel.Parent != "develop" {
		t.Errorf("after a cancelled call: feat/inf = %+v, want resolved against develop", rel)
	}
}

// Explicit and inferred parents share the measurement cache, so a hit must
// report how the parent is known now, not how it was first measured. Not
// parallel: gitCallCounter hooks a process global.
func TestLoadWorktreeParentRels_CachedMeasureTakesCurrentSource(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop work")
	repo.RunGit("branch", "feat/x")

	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	tips := worktreeBranchTips(loadWorktreeBranchMeta(ctx, runner, nil))
	first := loadWorktreeParentRels(ctx, runner, []string{"feat/x"}, tips)["feat/x"]
	if first.Parent != "develop" || first.Source != branchparent.SourceInferred {
		t.Fatalf("feat/x = %+v, want inferred parent develop", first)
	}

	repo.RunGit("config", "branch.feat/x.gk-parent", "develop")
	counter := newGitCallCounter(t)
	second := loadWorktreeParentRels(ctx, runner, []string{"feat/x"}, tips)["feat/x"]
	if second.Source != branchparent.SourceExplicit {
		t.Errorf("after recording gk-parent: Source = %q, want explicit", second.Source)
	}
	if n := counter.get("rev-list"); n != 0 {
		t.Errorf("second call ran rev-list %d time(s); the measurement cache hit was not exercised", n)
	}
}

// Fork points are read only for worktree rows, so a branch no worktree has
// checked out must cost no merge-base. The map still carries every local
// branch's tip, and the anchor's tip keeps the fork-point cache warm. Not
// parallel: gitCallCounter hooks a process global.
func TestLoadWorktreeBranchMeta_ForkPointsOnlyForWorktreeBranches(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	idle := []string{"idle/a", "idle/b", "idle/c", "idle/d", "idle/e"}
	for _, name := range idle {
		repo.RunGit("branch", name)
	}
	repo.RunGit("branch", "stack/p")
	wt := filepath.Join(t.TempDir(), "w")
	repo.RunGit("worktree", "add", "-b", "feat/w", wt, "stack/p")
	repo.RunGit("config", "branch.feat/w.gk-parent", "stack/p")

	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()
	entries, err := listWorktreeEntries(ctx, runner)
	if err != nil {
		t.Fatalf("listWorktreeEntries: %v", err)
	}
	forkFor := worktreeBranchNames(entries)

	counter := newGitCallCounter(t)
	if meta := loadWorktreeBranchMeta(ctx, runner, nil); len(meta) == 0 {
		t.Fatal("forkFor=nil returned no branches")
	}
	if n := counter.get("merge-base"); n != 0 {
		t.Errorf("forkFor=nil ran merge-base %d times, want 0", n)
	}

	counter.reset()
	meta := loadWorktreeBranchMeta(ctx, runner, forkFor)
	if forkPointRuns(counter) == 0 {
		t.Fatal("first call computed no fork point — the test no longer exercises it")
	}
	for _, name := range idle {
		counter.mu.Lock()
		for line, n := range counter.counts {
			if strings.Contains(line, "merge-base") && strings.Contains(line, name) {
				t.Errorf("%s is in no worktree but ran %q %d time(s)", name, line, n)
			}
		}
		counter.mu.Unlock()
		if got := meta[name].ForkBranch; got != "" {
			t.Errorf("%s ForkBranch = %q, want empty", name, got)
		}
	}
	if got := meta["feat/w"].ForkBranch; got != "stack/p" {
		t.Errorf("feat/w ForkBranch = %q, want its gk-parent stack/p", got)
	}
	for _, name := range append([]string{"main", "stack/p", "feat/w"}, idle...) {
		if meta[name].Hash == "" {
			t.Errorf("%s has no Hash in the meta map", name)
		}
	}

	counter.reset()
	loadWorktreeBranchMeta(ctx, runner, forkFor)
	if n := forkPointRuns(counter); n != 0 {
		t.Errorf("second call computed %d fork point(s); the tips did not move", n)
	}
}

// The removal prompt states the branch's parent standing before asking,
// because that prompt is the last point where "this holds commits nobody
// else has" can still stop the removal. Non-TTY makes ui.Confirm return
// ErrNonInteractive, so nothing is actually removed here — the warning is
// written before the prompt and is what we assert on.
func TestWorktreeTUIRemove_StatesParentStandingBeforeAsking(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("develop")
	repo.WriteFile("d.txt", "d")
	repo.Commit("develop base")

	repo.CreateBranch("feat/unique")
	repo.RunGit("config", "branch.feat/unique.gk-parent", "develop")
	repo.WriteFile("u.txt", "u")
	repo.Commit("work only here")

	repo.Checkout("develop")
	repo.CreateBranch("feat/level")
	repo.RunGit("config", "branch.feat/level.gk-parent", "develop")

	runner := &git.ExecRunner{Dir: repo.Dir}
	for _, tc := range []struct {
		branch string
		want   string
	}{
		{"feat/unique", "has 1 commit(s) develop doesn't have"},
		{"feat/level", "holds nothing develop lacks"},
	} {
		var buf bytes.Buffer
		entry := WorktreeEntry{Path: filepath.Join(repo.Dir, "wt"), Branch: tc.branch}
		if err := worktreeTUIRemove(context.Background(), runner, &buf, entry, nil); err != nil {
			t.Fatalf("%s: %v", tc.branch, err)
		}
		if got := stripANSIForWidth(buf.String()); !strings.Contains(got, tc.want) {
			t.Errorf("%s: prompt missing %q\ngot: %s", tc.branch, tc.want, got)
		}
	}
}

// A branch whose recorded parent ref no longer exists must degrade to an
// unresolved relationship — a blank VS PARENT cell — rather than being
// silently re-measured against the trunk and reported as "merged".
func TestLoadWorktreeParentRels_MissingParentRefStaysUnresolved(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.CreateBranch("feat/orphan")
	repo.RunGit("config", "branch.feat/orphan.gk-parent", "gone-branch")

	rels := loadWorktreeParentRels(context.Background(),
		&git.ExecRunner{Dir: repo.Dir}, []string{"feat/orphan"}, nil)
	if rel, ok := rels["feat/orphan"]; ok && rel.Resolved {
		t.Errorf("expected unresolved, got %+v", rel)
	}
}

// --- worktreeDiffsFromBranches ---

func TestWorktreeDiffsFromBranches(t *testing.T) {
	t.Parallel()
	branches := []branchInfo{
		{Name: "feat/a", Ahead: 3, Behind: 1},
		{Name: "feat/b", Ahead: 0, Behind: 0}, // synced — excluded
		{Name: "main", Ahead: 0, Behind: 0},
	}
	entries := []WorktreeEntry{
		{Path: "/wt/a", Branch: "feat/a"},
		{Path: "/wt/b", Branch: "feat/b"},                        // synced — excluded
		{Path: "/wt/c", Branch: "feat/missing"},                  // not in branches — excluded
		{Path: "/wt/d", Branch: "feat/detached", Detached: true}, // detached — excluded
		{Path: "/wt/e", Bare: true, Branch: "main"},              // bare — excluded
		{Path: "/wt/f", Branch: ""},                              // empty branch — excluded
	}
	got := worktreeDiffsFromBranches(entries, branches)
	if len(got) != 1 {
		t.Fatalf("expected 1 entry, got %d: %+v", len(got), got)
	}
	if got["feat/a"] != [2]int{3, 1} {
		t.Errorf("feat/a: want [3 1], got %+v", got["feat/a"])
	}
}

func TestWorktreeDiffsFromBranches_EmptyInputs(t *testing.T) {
	t.Parallel()
	if got := worktreeDiffsFromBranches(nil, nil); len(got) != 0 {
		t.Errorf("nil/nil should yield empty map, got %+v", got)
	}
	if got := worktreeDiffsFromBranches(
		[]WorktreeEntry{{Path: "/wt", Branch: "main"}}, nil); len(got) != 0 {
		t.Errorf("empty branches should yield empty map, got %+v", got)
	}
}

// TestWorktreeColumnPriority pins the responsive-drop intent for `gk wt`:
// BRANCH is the identity column (highest weight), AGE outranks HASH so a
// narrowing terminal sheds the bare SHA before the glanceable age, and HASH
// is the first to go. VS PARENT sits above AGE: age only hints that a
// worktree is abandoned, while the parent standing says whether removing it
// loses anything — the narrower the terminal, the more that matters.
func TestWorktreeColumnPriority(t *testing.T) {
	p := worktreeColumnPriority()
	if p["BRANCH"] <= p["AGE"] || p["AGE"] <= p["HASH"] {
		t.Fatalf("want BRANCH > AGE > HASH, got BRANCH=%d AGE=%d HASH=%d",
			p["BRANCH"], p["AGE"], p["HASH"])
	}
	if p["VS PARENT"] <= p["AGE"] {
		t.Errorf("VS PARENT (%d) should outrank AGE (%d)", p["VS PARENT"], p["AGE"])
	}
	if p["VS PARENT"] <= p["PARENT"] {
		t.Errorf("VS PARENT (%d) should outrank PARENT (%d) — the reading survives losing the yardstick's name",
			p["VS PARENT"], p["PARENT"])
	}
	// HASH must be the lowest of the data columns so it drops first.
	for _, k := range []string{"BRANCH", "PROJECT", "AGE", "PATH", "PARENT", "VS PARENT", "FLAGS"} {
		if p[k] <= p["HASH"] {
			t.Errorf("%s (%d) should outrank HASH (%d)", k, p[k], p["HASH"])
		}
	}
	// BRANCH is the survivor of last resort.
	for k, v := range p {
		if k != "BRANCH" && v >= p["BRANCH"] {
			t.Errorf("%s (%d) must rank below BRANCH (%d)", k, v, p["BRANCH"])
		}
	}
}

// TestResolveSubshell pins the shell gk wt launches when $SHELL is unset:
// bash fills SHELL without exporting it, so the passwd login shell must win
// over /bin/sh, but only when exec can start it.
func TestResolveSubshell(t *testing.T) {
	dir := t.TempDir()
	// The relative case names a file that exists from the working directory,
	// so only the absolute-path check can reject it.
	t.Chdir(dir)
	bash := filepath.Join(dir, "bash")
	zsh := filepath.Join(dir, "zsh")
	plain := filepath.Join(dir, "plain")
	for path, mode := range map[string]os.FileMode{bash: 0o755, zsh: 0o755, plain: 0o644} {
		if err := os.WriteFile(path, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	passwd := strings.Join([]string{
		"# comment",
		"broken:line",
		"root:x:0:0:root:/root:" + bash,
		"nosh:x:7:7::/home/nosh:",
		"dev:x:1000:1000:Dev,,,:/home/dev:" + zsh,
		"gone:x:1001:1001::/home/gone:" + filepath.Join(dir, "missing"),
		"noexec:x:1002:1002::/home/noexec:" + plain,
		"dir:x:1003:1003::/home/dir:" + dir,
		"rel:x:1004:1004::/home/rel:bash",
		"dup1:x:1005:1005::/home/dup1:" + plain,
		"dup2:x:1005:1005::/home/dup2:" + zsh,
	}, "\n")
	cases := []struct {
		name     string
		shellEnv string
		uid      int
		want     string
	}{
		{"env wins", "/usr/bin/fish", 0, "/usr/bin/fish"},
		{"passwd when env empty", "", 0, bash},
		{"uid matched exactly", "", 1000, zsh},
		{"empty shell field", "", 7, "/bin/sh"},
		{"no entry", "", 4242, "/bin/sh"},
		{"missing shell", "", 1001, "/bin/sh"},
		{"shell not executable", "", 1002, "/bin/sh"},
		{"shell is a directory", "", 1003, "/bin/sh"},
		{"relative shell", "", 1004, "/bin/sh"},
		{"first entry for uid decides, like getpwuid", "", 1005, "/bin/sh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveSubshell(tc.shellEnv, strings.NewReader(passwd), tc.uid)
			if got != tc.want {
				t.Fatalf("resolveSubshell(%q, uid=%d) = %q, want %q", tc.shellEnv, tc.uid, got, tc.want)
			}
		})
	}
}

// Outside a repository, cleanup without -g works on every project (the JSON
// report is marked global_fallback), and -y removes there with the same
// per-worktree gates: the merged worktree goes, the unmerged one stays.
func TestWorktreeCleanup_OutsideRepoFallsBackToGlobal(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	base := filepath.Join(t.TempDir(), "wtbase")
	t.Setenv("GK_WORKTREE_BASE", base)

	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "a")
	repo.Commit("base a")
	done := filepath.Join(base, "proj-a", "done")
	repo.RunGit("worktree", "add", "-b", "feat/done", done)
	startCleanupBranch(t, done)
	open := filepath.Join(base, "proj-a", "open")
	repo.RunGit("worktree", "add", "-b", "feat/open", open)
	openRunner := &git.ExecRunner{Dir: open}
	if err := os.WriteFile(filepath.Join(open, "wip.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, openRunner, "add", "-A")
	mustRun(t, openRunner, "commit", "-m", "wip")

	outside := t.TempDir()
	// The helper passes --repo, which names a repository; cwd-style runs
	// leave it unset, so drop it and let the flag default carry the dir.
	root, buf := buildWorktreeCmd(t, outside, "cleanup", "--json")
	root.SetArgs([]string{"worktree", "cleanup", "--json"})
	t.Cleanup(func() { flagJSON = false })
	if err := root.Execute(); err != nil {
		t.Fatalf("worktree cleanup outside a repo failed: %v\nout: %s", err, buf.String())
	}
	var report worktreeCleanupJSON
	if err := json.Unmarshal(buf.Bytes(), &report); err != nil {
		t.Fatalf("parse cleanup json: %v\nout: %s", err, buf.String())
	}
	if !report.GlobalFallback || !report.DryRun {
		t.Errorf("global_fallback=%v dry_run=%v, want both true", report.GlobalFallback, report.DryRun)
	}
	if len(report.Candidates) != 1 || report.Candidates[0].Branch != "feat/done" {
		t.Fatalf("candidates = %+v, want feat/done from the global scan", report.Candidates)
	}

	flagJSON = false
	root2, buf2 := buildWorktreeCmd(t, outside, "cleanup", "--yes")
	root2.SetArgs([]string{"worktree", "cleanup", "--yes"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("cleanup -y outside a repo failed: %v\nout: %s", err, buf2.String())
	}
	if _, statErr := os.Stat(done); !os.IsNotExist(statErr) {
		t.Errorf("merged worktree still exists at %s (stat err=%v)", done, statErr)
	}
	if _, statErr := os.Stat(open); statErr != nil {
		t.Errorf("unmerged worktree %s was removed: %v", open, statErr)
	}
	if out := strings.TrimSpace(repo.RunGit("branch", "--list", "feat/done")); out == "" {
		t.Error("feat/done was deleted; cleanup keeps branches without --delete-branches")
	}
	out := buf2.String()
	note := strings.Index(out, "cleaning gk-managed worktrees of every project")
	summary := strings.Index(out, "worktree cleanup: removed")
	if note < 0 || summary < 0 || note > summary {
		t.Errorf("-y must print the global-scope note before the result (note at %d, summary at %d)\nout: %s", note, summary, out)
	}
}

// A repository the user named with --repo or GIT_DIR that git cannot open
// reports the same "not a git repository" text as a directory outside any
// repository. That failure must stay an error: falling back would turn a
// mistyped path into a removal across every project.
func TestWorktreeCleanup_ExplicitBadRepoDoesNotFallBack(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	base := filepath.Join(t.TempDir(), "wtbase")
	t.Setenv("GK_WORKTREE_BASE", base)
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.txt", "a")
	repo.Commit("base a")
	done := filepath.Join(base, "proj-a", "done")
	repo.RunGit("worktree", "add", "-b", "feat/done", done)
	startCleanupBranch(t, done)

	outside := t.TempDir()
	root, buf := buildWorktreeCmd(t, outside, "cleanup", "--yes", "--repo", outside)
	if err := root.Execute(); err == nil || !isNotAGitRepoError(err) {
		t.Fatalf("cleanup --repo <not a repo> -y: err = %v, want the not-a-repository error\nout: %s", err, buf.String())
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatalf("explicit --repo failure removed %s: %v", done, err)
	}

	t.Setenv("GIT_DIR", filepath.Join(outside, "missing.git"))
	root2, buf2 := buildWorktreeCmd(t, outside, "cleanup", "--yes")
	root2.SetArgs([]string{"worktree", "cleanup", "--yes"})
	if err := root2.Execute(); err == nil || !isNotAGitRepoError(err) {
		t.Fatalf("cleanup -y with a bad GIT_DIR: err = %v, want the not-a-repository error\nout: %s", err, buf2.String())
	}
	if _, err := os.Stat(done); err != nil {
		t.Errorf("bad GIT_DIR removed %s: %v", done, err)
	}
}
