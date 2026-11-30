package cli

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/branchclean"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
	"github.com/x-mesh/gk/internal/ui"
)

// divergedSquashRepo checks out feat, three commits ahead of main, where main
// moved on and squash-merged the first `squashed` of them. main stands in for
// the upstream.
func divergedSquashRepo(t *testing.T, squashed int) (*testutil.Repo, *git.ExecRunner) {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("base.txt", "base")
	repo.Commit("base")
	repo.CreateBranch("feat")
	for _, f := range []string{"f1.txt", "f2.txt", "f3.txt"} {
		repo.WriteFile(f, f)
		repo.Commit(f)
	}
	repo.Checkout("main")
	repo.WriteFile("other.txt", "other")
	repo.Commit("other")
	if squashed > 0 {
		repo.RunGit("merge", "--squash", fmt.Sprintf("feat~%d", 3-squashed))
		repo.RunGit("commit", "-m", "squash")
	}
	repo.Checkout("feat")
	return repo, &git.ExecRunner{Dir: repo.Dir}
}

func TestRenderDivergenceMerged(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		squashed int
		want     string
	}{
		{0, "↑3 none in main by content"},
		{2, "↑3: oldest 2 in main by content, 1 not  → gk log --ahead"},
		{3, "↑3 all in main by content  → gk reset"},
	} {
		_, runner := divergedSquashRepo(t, tc.squashed)
		behind := 1
		if tc.squashed > 0 {
			behind = 2
		}
		if got := strings.TrimSpace(renderDivergenceMerged(ctx, runner, "main", 3, behind)); got != tc.want {
			t.Errorf("squashed %d: got %q, want %q", tc.squashed, got, tc.want)
		}
	}

	_, runner := divergedSquashRepo(t, 3)
	if got := renderDivergenceMerged(ctx, runner, "main", 3, 0); got != "" {
		t.Errorf("ahead only: want no line, got %q", got)
	}
}

// The squash on the upstream is of commits that edit one line, and local
// commits follow it. A merge of the first commit alone conflicts with what
// the squash left, so the count is not found by asking about each commit.
func TestRenderDivergenceMerged_OverlappingSquash(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("v.txt", "v=0\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	for _, v := range []string{"v=1\n", "v=2\n", "v=3\n"} {
		repo.WriteFile("v.txt", v)
		repo.Commit("set " + strings.TrimSpace(v))
	}
	for _, f := range []string{"f4.txt", "f5.txt"} {
		repo.WriteFile(f, f)
		repo.Commit(f)
	}
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat~2")
	repo.RunGit("commit", "-m", "squash the three edits")
	repo.Checkout("feat")
	runner := &git.ExecRunner{Dir: repo.Dir}

	want := "↑5: oldest 3 in main by content, 2 not  → gk log --ahead"
	if got := strings.TrimSpace(renderDivergenceMerged(context.Background(), runner, "main", 5, 1)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// With more local commits than the checks of one call and none of the newest
// held, the line says what was checked. "none" would be a guess about the
// commits it did not look at.
func TestRenderDivergenceMerged_NotAllChecked(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("base.txt", "base")
	repo.Commit("base")
	repo.CreateBranch("feat")
	n := branchclean.MergedPrefixMaxChecks + 1
	for i := 0; i < n; i++ {
		repo.WriteFile("f.txt", fmt.Sprintf("%d\n", i))
		repo.Commit(fmt.Sprintf("c%d", i))
	}
	repo.Checkout("main")
	repo.WriteFile("other.txt", "other")
	repo.Commit("other")
	repo.Checkout("feat")
	runner := &git.ExecRunner{Dir: repo.Dir}

	want := fmt.Sprintf("↑%d: newest %d not in main by content, older not checked", n, branchclean.MergedPrefixMaxChecks)
	if got := strings.TrimSpace(renderDivergenceMerged(context.Background(), runner, "main", n, 1)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// status.density=rich routes a plain gk status through flushRichStatus, so
// the line must come from -v and not from the rich layout.
func TestFlushRichStatus_MergedLineOnlyWithVerbose(t *testing.T) {
	color.NoColor = true
	prev := statusVerbose
	t.Cleanup(func() { statusVerbose = prev })
	_, runner := divergedSquashRepo(t, 3)
	st := &git.Status{Branch: "feat", Upstream: "main", Ahead: 3, Behind: 2}

	run := func(verbose int) string {
		statusVerbose = verbose
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		var buf bytes.Buffer
		flushRichStatus(cmd, &buf, "", groupedEntries{}, st, runner, ui.SectionLayoutBar, "feat", "main", "main")
		return buf.String()
	}
	if out := run(0); strings.Contains(out, "by content") {
		t.Errorf("plain status must not run the content check:\n%s", out)
	}
	if out := run(1); !strings.Contains(out, "↑3 all in main by content") {
		t.Errorf("-v must show the content check:\n%s", out)
	}
}

// The upstream squashed the whole branch and then changed the same line
// again, as a release commit does to a changelog. A merge of the local
// commits conflicts now, and the upstream holds all of them: the line must
// not say "none".
func TestRenderDivergenceMerged_UpstreamMovedAfterTheSquash(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n")
	repo.Commit("base")
	repo.CreateBranch("feat")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n- one\n- two\n")
	repo.Commit("c1")
	repo.WriteFile("f.txt", "f\n")
	repo.Commit("c2")
	repo.Checkout("main")
	repo.RunGit("merge", "--squash", "feat")
	repo.RunGit("commit", "-m", "feat: squashed")
	repo.WriteFile("CHANGELOG.md", "# Changes\n\n## 1.0\n\n- one\n- two, released\n")
	repo.Commit("release")
	repo.Checkout("feat")
	runner := &git.ExecRunner{Dir: repo.Dir}

	want := "↑2 all in main by content  → gk reset"
	if got := strings.TrimSpace(renderDivergenceMerged(context.Background(), runner, "main", 2, 2)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
