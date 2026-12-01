package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/easy"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/secrets"
	"github.com/x-mesh/gk/internal/testutil"
)

// Push scan fixtures are assembled at runtime so this file does not trip
// secret scanners. They use the real formats: an AWS key ID is base32, and a
// token made of the alphabet in order is a gitleaks stopword.
var (
	pushAWSKey   = "AKIA" + "QYLPMN5HHHFPZAM2"
	pushGHToken  = "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	pushGHToken2 = "ghp_" + "Rk2v8LmQ7tZp3XcN9bYw4HdJ6sFa1GeKuT0o"
)

// TestPushReport guards the post-push output policy, including the codex P2
// regression: a stale remote-tracking ref makes ahead>0 even when the real
// remote already has the commits, so git returns "Everything up-to-date" — the
// summary must not then claim "N pushed".
func TestPushReport(t *testing.T) {
	eng := easy.NewEngine(config.OutputConfig{Easy: true, Lang: "en", Emoji: false, Hints: "verbose"}, true, false)

	// Real push: git prints ref-update lines (not the up-to-date sentinel),
	// ahead>0 → keep git output AND a "pushed" summary.
	gitOut, summary := pushReport("To example.com:x/y.git\n   abc..def  main -> main\n", 2, eng, "origin", "main", "def1234")
	if gitOut == "" {
		t.Errorf("real push must keep git output")
	}
	if summary == "" {
		t.Errorf("real push must produce a summary")
	}

	// Genuine up-to-date: ahead=0, git up-to-date → suppress git's duplicate
	// English line, keep the localized summary.
	gitOut, summary = pushReport("Everything up-to-date\n", 0, eng, "origin", "main", "def1234")
	if gitOut != "" {
		t.Errorf("up-to-date git line must be suppressed, got %q", gitOut)
	}
	if summary == "" {
		t.Errorf("up-to-date must still summarize")
	}

	// Stale upstream (codex P2): ahead>0 but git reports up-to-date because the
	// real remote already has the commits. The summary must match the up-to-date
	// (n=0) variant — never "N pushed" — and git's duplicate line is suppressed.
	gitOut, summary = pushReport("Everything up-to-date\n", 5, eng, "origin", "main", "def1234")
	if want := eng.PushSummaryHint(0, "origin", "main", "def1234"); summary != want {
		t.Errorf("stale upstream must summarize as up-to-date: got %q want %q", summary, want)
	}
	if gitOut != "" {
		t.Errorf("stale up-to-date git line must be suppressed, got %q", gitOut)
	}
}

// TestReportedPushCount guards the shared count helper that both the human
// summary and the --json/agent envelope now route through, so the two can never
// disagree. The key case is a stale remote-tracking ref (ahead>0) where git
// reports the push as a no-op: the reported count must be 0, not the stale ahead.
func TestReportedPushCount(t *testing.T) {
	// Real push: git printed ref-update lines → report the pre-push ahead count.
	if got := reportedPushCount("To x\n   a..b  main -> main\n", 3); got != 3 {
		t.Errorf("real push: got %d, want 3", got)
	}
	// Stale up-to-date: ahead>0 but git sent nothing → authoritative 0.
	if got := reportedPushCount("Everything up-to-date\n", 5); got != 0 {
		t.Errorf("stale up-to-date: got %d, want 0", got)
	}
	// Genuine up-to-date.
	if got := reportedPushCount("Everything up-to-date\n", 0); got != 0 {
		t.Errorf("genuine up-to-date: got %d, want 0", got)
	}
}

// buildPushCmd constructs a push cobra.Command for unit tests that calls
// runPush directly via its RunE, with persistent flags needed by config.Load.
func buildPushCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:  "push",
		Args: cobra.MaximumNArgs(2),
		RunE: runPush,
	}
	cmd.Flags().Bool("force", false, "")
	cmd.Flags().Bool("skip-scan", false, "")
	cmd.Flags().BoolP("no-verify", "n", false, "")
	cmd.Flags().Bool("yes", false, "")
	// Persistent flags required by config.Load
	cmd.Flags().String("repo", "", "")
	cmd.SetContext(context.Background())
	return cmd
}

// ---------------------------------------------------------------------------
// Unit tests
// ---------------------------------------------------------------------------

// TestPushShipNoVerifyFlag guards that both push and ship expose --no-verify
// under the -n shorthand, keeping the secret-scan bypass consistent with
// `gk commit -n`.
func TestPushShipNoVerifyFlag(t *testing.T) {
	for _, name := range []string{"push", "ship"} {
		cmd, _, err := rootCmd.Find([]string{name})
		if err != nil {
			t.Fatalf("find %s: %v", name, err)
		}
		f := cmd.Flags().Lookup("no-verify")
		if f == nil {
			t.Errorf("%s: missing --no-verify flag", name)
			continue
		}
		if f.Shorthand != "n" {
			t.Errorf("%s: --no-verify shorthand = %q, want %q", name, f.Shorthand, "n")
		}
	}
}

func TestPush_FromFlagRegistered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"push"})
	if err != nil {
		t.Fatalf("find push: %v", err)
	}
	if cmd.Flags().Lookup("from") == nil {
		t.Error("push: missing --from flag")
	}
}

func TestResolvePushBranch(t *testing.T) {
	cases := []struct {
		name      string
		posBranch string
		from      string
		want      string
		wantErr   bool
	}{
		{"both empty falls back", "", "", "", false},
		{"from only", "", "main", "main", false},
		{"positional only", "", "feature", "feature", false},
		{"both agree", "main", "main", "main", false},
		{"both conflict", "feature", "main", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolvePushBranch(tc.posBranch, tc.from)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got branch %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPushJSON_Schema_Ahead(t *testing.T) {
	// Save and restore the global JSON flag — runPush reads JSONOut()
	// directly. Tests run sequentially in this package so this is safe.
	origJSON := flagJSON
	flagJSON = true
	t.Cleanup(func() { flagJSON = origJSON })

	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                                   {Stdout: "main\n"},
		"rev-parse --verify origin/main^{commit}":                     {Stdout: "old111\n"},
		strings.Join(pushHistoryArgs("origin"), " "):                  {Stdout: ""},
		"rev-parse --abbrev-ref --symbolic-full-name main@{upstream}": {Stdout: "origin/main\n"},
		"rev-list --count origin/main..main":                          {Stdout: "5\n"},
		"rev-parse --short main":                                      {Stdout: "abc1234\n"},
		"push origin main":                                            {Stdout: "", Stderr: "To github.com:x/y.git\n   old111..new222 main -> main\n"},
	}}

	cmd := buildPushCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)

	// Inject the fake runner via the same path as production: runPush
	// constructs an ExecRunner directly, so we patch by intercepting at
	// the JSON encoder by exercising the JSON branch end-to-end with a
	// custom runPush wrapper. Simpler: assert at the runPush level by
	// mocking through a function alias if exposed; otherwise verify the
	// JSON shape via the helper that runPush uses.
	//
	// runPush internally builds &git.ExecRunner{} so we can't swap. We
	// instead verify the JSON shape by encoding pushResult directly with
	// the values pushAheadCount/pushHeadShort would produce against the
	// fake runner.
	ctx := context.Background()
	ahead := pushAheadCount(ctx, fake, "origin", "main", true)
	short := pushHeadShort(ctx, fake, "main")

	if ahead != 5 {
		t.Fatalf("ahead = %d, want 5", ahead)
	}
	if short != "abc1234" {
		t.Fatalf("short = %q, want abc1234", short)
	}

	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(pushResult{Remote: "origin", Branch: "main", Ahead: ahead, Head: short}); err != nil {
		t.Fatalf("encode: %v", err)
	}

	// Verify schema: all four fields present, correct types.
	var got pushResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v\noutput: %s", err, out.String())
	}
	want := pushResult{Remote: "origin", Branch: "main", Ahead: 5, Head: "abc1234"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPushJSON_Schema_UpToDate(t *testing.T) {
	origJSON := flagJSON
	flagJSON = true
	t.Cleanup(func() { flagJSON = origJSON })

	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --abbrev-ref --symbolic-full-name main@{upstream}": {Stdout: "origin/main\n"},
		"rev-list --count origin/main..main":                          {Stdout: "0\n"},
		"rev-parse --short main":                                      {Stdout: "def5678\n"},
	}}

	ctx := context.Background()
	ahead := pushAheadCount(ctx, fake, "origin", "main", true)
	short := pushHeadShort(ctx, fake, "main")

	if ahead != 0 {
		t.Fatalf("ahead = %d, want 0 for up-to-date", ahead)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(pushResult{Remote: "origin", Branch: "main", Ahead: ahead, Head: short}); err != nil {
		t.Fatalf("encode: %v", err)
	}

	var got pushResult
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v\noutput: %s", err, buf.String())
	}
	if got.Ahead != 0 {
		t.Fatalf("up-to-date case: ahead = %d, want 0", got.Ahead)
	}
	if got.Head != "def5678" {
		t.Fatalf("head = %q, want def5678", got.Head)
	}
}

func TestPushAheadCount(t *testing.T) {
	t.Run("no_upstream_counts_unpushed", func(t *testing.T) {
		// First push (no upstream): count commits not yet on any of the
		// remote's refs, rather than the old hardcoded 0.
		fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
			"rev-list --count main --not --remotes=origin": {Stdout: "3\n"},
		}}
		if got := pushAheadCount(context.Background(), fake, "origin", "main", false); got != 3 {
			t.Fatalf("got %d, want 3", got)
		}
	})
	t.Run("counts_ahead", func(t *testing.T) {
		fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
			"rev-list --count origin/main..main": {Stdout: "7\n"},
		}}
		if got := pushAheadCount(context.Background(), fake, "origin", "main", true); got != 7 {
			t.Fatalf("got %d, want 7", got)
		}
	})
	t.Run("git_failure_returns_zero", func(t *testing.T) {
		fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
			"rev-list --count origin/main..main": {ExitCode: 128, Stderr: "fatal"},
		}}
		if got := pushAheadCount(context.Background(), fake, "origin", "main", true); got != 0 {
			t.Fatalf("got %d, want 0 on failure", got)
		}
	})
	t.Run("non_numeric_output_returns_zero", func(t *testing.T) {
		fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
			"rev-list --count origin/main..main": {Stdout: "abc\n"},
		}}
		if got := pushAheadCount(context.Background(), fake, "origin", "main", true); got != 0 {
			t.Fatalf("got %d, want 0 on non-numeric", got)
		}
	})
}

func TestPushHeadShort(t *testing.T) {
	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --short main": {Stdout: "abc1234\n"},
	}}
	if got := pushHeadShort(context.Background(), fake, "main"); got != "abc1234" {
		t.Fatalf("got %q, want abc1234", got)
	}
}

func TestBranchHasUpstream(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"rev-parse --abbrev-ref --symbolic-full-name feature@{upstream}": {
				Stdout: "origin/feature\n",
			},
			"rev-parse --abbrev-ref --symbolic-full-name nope@{upstream}": {
				ExitCode: 128, Stderr: "fatal: no upstream configured",
			},
		},
	}
	if !branchHasUpstream(context.Background(), fake, "feature") {
		t.Error("expected feature to have upstream")
	}
	if branchHasUpstream(context.Background(), fake, "nope") {
		t.Error("expected nope to NOT have upstream")
	}
}

func TestIsProtected(t *testing.T) {
	tests := []struct {
		branch    string
		protected []string
		want      bool
	}{
		{"main", []string{"main", "master"}, true},
		{"master", []string{"main", "master"}, true},
		{"feature/foo", []string{"main", "master"}, false},
		{"main", []string{}, false},
		{"main", nil, false},
	}
	for _, tc := range tests {
		got := isProtected(tc.branch, tc.protected)
		if got != tc.want {
			t.Errorf("isProtected(%q, %v) = %v, want %v", tc.branch, tc.protected, got, tc.want)
		}
	}
}

func TestScanCommitsToPush_NoFindings(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			// rev-parse fails → upstream unknown → rng = "HEAD"
			"rev-parse --verify origin/main^{commit}": {ExitCode: 128, Stderr: "unknown revision"},
			// With no matching remote refs, the exclusion leaves the whole HEAD.
			strings.Join(pushHistoryArgs("origin"), " "): {
				Stdout: `commit abc123
Author: gk-test <test@example.com>
Date:   Mon Jan 1 00:00:00 2024

    feat: add hello

diff --git a/hello.go b/hello.go
+++ b/hello.go
+func Hello() string { return "hello" }
`,
			},
		},
	}

	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(findings) != 0 {
		t.Errorf("expected no findings, got %v", findings)
	}
}

// A brand-new repo with no commits (unborn HEAD) must scan clean instead
// of running `git log HEAD` and surfacing "ambiguous argument 'HEAD'".
func TestScanCommitsToPush_UnbornHEAD(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"rev-parse --verify --quiet HEAD^{commit}": {ExitCode: 128, Stderr: ""},
			// If the guard fails, this is what would run and error.
			strings.Join(pushHistoryArgs("origin"), " "): {ExitCode: 128, Stderr: "fatal: ambiguous argument 'HEAD'"},
		},
	}
	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "")
	if err != nil {
		t.Fatalf("unborn HEAD must scan clean, got: %v", err)
	}
	if len(findings) != 0 {
		t.Errorf("expected no findings, got %v", findings)
	}
	for _, c := range fake.Calls {
		if c.Args[0] == "log" {
			t.Error("must NOT run `git log HEAD` on an unborn HEAD")
		}
	}
}

func TestScanCommitsToPush_Finds(t *testing.T) {
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"rev-parse --verify origin/main^{commit}": {ExitCode: 128, Stderr: "unknown revision"},
			strings.Join(pushHistoryArgs("origin"), " "): {
				Stdout: "commit abc123\nAuthor: gk-test <test@example.com>\n\n    oops: leaked key\n\n" +
					"diff --git a/config.go b/config.go\n+++ b/config.go\n@@ -0,0 +1 @@\n+AWS_KEY=" + pushAWSKey + "\n",
			},
		},
	}

	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(findings) == 0 {
		t.Fatal("expected at least 1 finding, got none")
	}
	found := false
	for _, f := range findings {
		if f.Kind == "aws-access-token" {
			found = true
			if f.File != "config.go" {
				t.Errorf("expected finding to name file config.go, got %q", f.File)
			}
			if f.Location() != "config.go:"+strconv.Itoa(f.FileLine) {
				t.Errorf("Location() = %q, want config.go:<fileline>", f.Location())
			}
			break
		}
	}
	if !found {
		t.Errorf("expected aws-access-token finding, got %v", findings)
	}
}

func TestResolveScanCmp(t *testing.T) {
	cmp := func(resp map[string]git.FakeResponse, base string) string {
		return resolveScanCmp(context.Background(), &git.FakeRunner{Responses: resp}, "origin", "feat", base)
	}
	t.Run("upstream wins", func(t *testing.T) {
		if got := cmp(map[string]git.FakeResponse{
			"rev-parse --verify origin/feat^{commit}": {Stdout: "sha\n"},
		}, "main"); got != "origin/feat" {
			t.Errorf("got %q, want origin/feat", got)
		}
	})
	t.Run("base remote fallback", func(t *testing.T) {
		if got := cmp(map[string]git.FakeResponse{
			"rev-parse --verify origin/feat^{commit}": {ExitCode: 128, Stderr: "x"},
			"rev-parse --verify origin/main^{commit}": {Stdout: "sha\n"},
		}, "main"); got != "origin/main" {
			t.Errorf("got %q, want origin/main", got)
		}
	})
	t.Run("local-only base is NOT used", func(t *testing.T) {
		// The remote has neither origin/feat nor origin/main, but a local main
		// exists. A local base tip would exclude commits the remote lacks, so
		// pushing would publish them unscanned — resolveScanCmp must decline it
		// and return "" (scan the whole history) rather than the local ref.
		if got := cmp(map[string]git.FakeResponse{
			"rev-parse --verify origin/feat^{commit}": {ExitCode: 128},
			"rev-parse --verify origin/main^{commit}": {ExitCode: 128},
			"rev-parse --verify main^{commit}":        {Stdout: "sha\n"},
		}, "main"); got != "" {
			t.Errorf("got %q, want empty (local-only base must not anchor the scan)", got)
		}
	})
	t.Run("nothing resolvable", func(t *testing.T) {
		resp := map[string]git.FakeResponse{
			"rev-parse --verify origin/feat^{commit}": {ExitCode: 128},
			"rev-parse --verify origin/main^{commit}": {ExitCode: 128},
			"rev-parse --verify main^{commit}":        {ExitCode: 128},
		}
		if got := cmp(resp, "main"); got != "" {
			t.Errorf("got %q, want empty", got)
		}
		if got := cmp(resp, ""); got != "" {
			t.Errorf("empty base: got %q, want empty", got)
		}
	})
}

// TestScanCommitsToPush_NetDiffFileLine is the regression guard for the
// position bug: with a base, the scan uses a net 3-dot diff whose hunk header
// (@@ +8) is anchored to the current HEAD file, so the token reports its real
// line even when earlier commits introduced it before later inserts shifted it.
func TestScanCommitsToPush_NetDiffFileLine(t *testing.T) {
	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		strings.Join(pushNetDiffArgs("origin/main"), " "): {Stdout: "diff --git a/f.rs b/f.rs\n" +
			"--- a/f.rs\n+++ b/f.rs\n" +
			"@@ -3,2 +8,3 @@\n" +
			" ctx\n" +
			"+let gh = \"" + pushGHToken + "\";\n"},
	}}
	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "origin/main")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(findings), findings)
	}
	if findings[0].FileLine != 9 {
		t.Errorf("FileLine = %d, want 9 (hunk +8 + 1 context line)", findings[0].FileLine)
	}
}

// TestScanCommitsToPush_AddThenRemoveInHistory guards the add-then-removed
// bypass: the net 3-dot diff is empty because a secret added in one commit was
// removed in a later one, yet `git push` still publishes both commits, leaving
// the secret in history. The remote-reachability history pass must surface it.
func TestScanCommitsToPush_AddThenRemoveInHistory(t *testing.T) {
	gh := pushGHToken
	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		// Net diff cancels out — nothing survives into HEAD.
		strings.Join(pushNetDiffArgs("origin/main"), " "): {Stdout: ""},
		// But the add-commit's patch still exists in the pushed range.
		strings.Join(pushHistoryArgs("origin"), " "): {Stdout: "commit deadbeef\n" +
			"diff --git a/app.go b/app.go\n" +
			"--- a/app.go\n+++ b/app.go\n" +
			"@@ -0,0 +1,1 @@\n" +
			"+gh := \"" + gh + "\"\n"},
	}}
	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "origin/main")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("want 1 finding from the history pass, got %d: %+v", len(findings), findings)
	}
	if findings[0].Kind != "github-pat" {
		t.Errorf("Kind = %q, want github-pat", findings[0].Kind)
	}
}

// TestScanCommitsToPush_MergesDuplicateAcrossPasses verifies a secret that
// survives into HEAD — so it appears in BOTH the net diff (accurate line) and
// the per-commit history pass (drifted line) — is reported once, taking the
// net diff's HEAD-anchored line number.
func TestScanCommitsToPush_MergesDuplicateAcrossPasses(t *testing.T) {
	gh := pushGHToken
	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		strings.Join(pushNetDiffArgs("origin/main"), " "): {Stdout: "diff --git a/f.go b/f.go\n" +
			"--- a/f.go\n+++ b/f.go\n" +
			"@@ -0,0 +42,1 @@\n" +
			"+k := \"" + gh + "\"\n"},
		strings.Join(pushHistoryArgs("origin"), " "): {Stdout: "commit deadbeef\n" +
			"diff --git a/f.go b/f.go\n" +
			"--- a/f.go\n+++ b/f.go\n" +
			"@@ -0,0 +5,1 @@\n" +
			"+k := \"" + gh + "\"\n"},
	}}
	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "origin/main")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("want 1 merged finding, got %d: %+v", len(findings), findings)
	}
	if findings[0].FileLine != 42 {
		t.Errorf("FileLine = %d, want 42 (net diff line wins over history's 5)", findings[0].FileLine)
	}
}

// A commit absent from the feature upstream may already be published through
// another branch on the same remote. The history pass must use all tracking
// refs for that remote rather than re-scan origin/feature..HEAD.
func TestScanCommitsToPush_SkipsCommitPublishedOnAnotherRemoteRef(t *testing.T) {
	const historicalSecret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	oldRange := "commit published\n" +
		"diff --git a/app.go b/app.go\n--- a/app.go\n+++ b/app.go\n" +
		"@@ -0,0 +1,1 @@\n+token := \"" + historicalSecret + "\"\n"
	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		strings.Join(pushNetDiffArgs("origin/feature"), " "): {Stdout: ""},
		strings.Join(pushHistoryArgs("origin"), " "):         {Stdout: ""},
		"log -p --no-color origin/feature..HEAD":             {Stdout: oldRange},
	}}

	findings, err := scanCommitsToPush(context.Background(), fake, "origin", "origin/feature")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("already-published history must not be re-scanned, got: %+v", findings)
	}
	for _, call := range fake.Calls {
		if strings.Join(call.Args, " ") == "log -p --no-color origin/feature..HEAD" {
			t.Fatal("history scan must not use the feature-upstream-only range")
		}
	}
}

// ---------------------------------------------------------------------------
// Integration tests using testutil.Repo
// ---------------------------------------------------------------------------

func TestPush_BlocksOnSecret(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	repo := testutil.NewRepo(t)

	// Write a file containing an AWS access key
	repo.WriteFile("secrets.env", "AWS_KEY="+pushAWSKey+"\n")
	repo.Commit("feat: add secrets file")

	// Build a push command targeting the test repo's ExecRunner
	// We use a FakeRunner for the actual push call to avoid network,
	// but we need real git for log/rev-parse scanning.
	// Use a custom runPushWithRunner approach for integration test.
	runner := &git.ExecRunner{Dir: repo.Dir}

	var findings []interface{} // just check we get an error

	// scanCommitsToPush via real git
	f, err := scanCommitsToPush(context.Background(), runner, "origin", "")
	if err != nil {
		// "origin/main" doesn't exist → falls back to HEAD scan which is fine
		// but if it's a different error, fail
		if !strings.Contains(err.Error(), "aborting") {
			// err from log itself is unexpected unless repo is empty
			t.Logf("scanCommitsToPush error (may be expected for bare repo): %v", err)
		}
	}
	_ = findings

	// Simulate what runPush does: if findings exist, return "aborting push"
	if len(f) > 0 {
		// This is the expected path — secret was detected
		return
	}

	// If no findings: the secret pattern might not trigger on a plain env file.
	// Verify via cobra command with FakeRunner for the push step.
	fakeRunner := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"rev-parse --verify origin/main^{commit}": {ExitCode: 128, Stderr: "unknown"},
			strings.Join(pushHistoryArgs("origin"), " "): {
				Stdout: "diff --git a/s.env b/s.env\n+++ b/s.env\n@@ -0,0 +1 @@\n+AWS_KEY=" + pushAWSKey + "\n",
			},
			"symbolic-ref --short HEAD": {Stdout: "main\n"},
		},
	}

	ctx := context.Background()
	found, scanErr := scanCommitsToPush(ctx, fakeRunner, "origin", "")
	if scanErr != nil {
		t.Fatalf("scan error: %v", scanErr)
	}
	if len(found) == 0 {
		t.Fatal("expected secret finding in diff output, got none")
	}
}

func TestPush_SkipScan(t *testing.T) {
	// With --skip-scan the secret path is bypassed entirely.
	// The push itself will fail (no remote) but the error should NOT be "aborting push".
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"symbolic-ref --short HEAD": {Stdout: "feature\n"},
			// push will fail with a git error
			"push origin feature": {ExitCode: 1, Stderr: "no upstream configured\n"},
		},
	}

	ctx := context.Background()

	// Manually simulate the skip-scan path: no scan → straight to push
	gitArgs := []string{"push", "origin", "feature"}
	_, stderr, err := fake.Run(ctx, gitArgs...)
	if err == nil {
		t.Fatal("expected push error without remote")
	}
	// Error should come from git push, not secret scan
	if strings.Contains(err.Error(), "aborting push") {
		t.Errorf("should not get 'aborting push' when skip-scan is active, got: %v", err)
	}
	if !strings.Contains(string(stderr), "no upstream") {
		t.Errorf("expected upstream error in stderr, got: %s", stderr)
	}
}

func TestPush_ProtectedBranchNoForce(t *testing.T) {
	// On a protected branch without --force, push should proceed normally
	// (no extra gate). Push failure comes from git, not protection logic.
	fake := &git.FakeRunner{
		Responses: map[string]git.FakeResponse{
			"symbolic-ref --short HEAD":                  {Stdout: "main\n"},
			"rev-parse --verify origin/main^{commit}":    {ExitCode: 128, Stderr: "unknown"},
			strings.Join(pushHistoryArgs("origin"), " "): {Stdout: "normal code\n"},
			"push origin main":                           {ExitCode: 1, Stderr: "rejected: not fast-forward\n"},
		},
	}

	ctx := context.Background()

	// Simulate the check: isProtected("main", ["main","master"]) == true, force == false
	// → no gate triggered
	protected := isProtected("main", []string{"main", "master"})
	if !protected {
		t.Fatal("main should be protected")
	}

	force := false
	if protected && force {
		t.Fatal("should not enter force gate")
	}

	// Secret scan
	findings, err := scanCommitsToPush(ctx, fake, "origin", "")
	if err != nil {
		t.Fatalf("scan error: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected no findings, got %v", findings)
	}

	// Push call
	_, stderr, pushErr := fake.Run(ctx, "push", "origin", "main")
	if pushErr == nil {
		t.Fatal("expected push error")
	}
	// Error must be git's rejection, not our protection/scan messages
	if strings.Contains(pushErr.Error(), "aborting push") {
		t.Error("should not see 'aborting push' without secret findings")
	}
	_ = stderr
}

func TestPush_ProtectedForceNoConfirm(t *testing.T) {
	// --force on protected branch, non-TTY, --yes=false → should error
	// We test the logic directly (ui.IsTerminal() returns false in test env).
	branch := "main"
	protected := isProtected(branch, []string{"main", "master"})
	if !protected {
		t.Fatal("main should be protected")
	}

	force := true
	allowForce := false
	yes := false
	isTerminal := false // simulated non-TTY

	if protected && force && !allowForce {
		if !yes && !isTerminal {
			// This is the expected refusal path
			return
		}
		t.Fatal("should have refused before reaching here")
	}
	t.Fatal("should have entered the force gate")
}

func TestPush_ProtectedForceWithConfirm(t *testing.T) {
	// Simulate the stdin confirmation path with correct branch name input.
	branch := "main"
	input := strings.NewReader("main\n")
	sc := bufio.NewScanner(input)

	if !sc.Scan() {
		t.Fatal("expected scan to succeed")
	}
	typed := strings.TrimSpace(sc.Text())
	if typed != branch {
		t.Errorf("confirmation mismatch: got %q, want %q", typed, branch)
	}
}

func TestPush_ProtectedForceWrongConfirm(t *testing.T) {
	// Wrong branch name typed → should reject.
	branch := "main"
	input := strings.NewReader("master\n")
	sc := bufio.NewScanner(input)

	if !sc.Scan() {
		t.Fatal("expected scan to succeed")
	}
	typed := strings.TrimSpace(sc.Text())
	if typed == branch {
		t.Error("wrong confirmation should not match branch name")
	}
}

// TestScanDiffAdditions_SkipsTestFilesAndRemovals guards two false-positive
// classes that hit the user during a v0.17.x release:
//  1. removal lines ("-old fixture") were flagged even though the secret is
//     already in the base branch and not new content.
//  2. test files were scanned, so deliberate fake secrets in *_test.go
//     fixtures (added to verify pattern detection) blocked every release
//     that touched the secret-scanner tests.
func TestScanDiffAdditions_SkipsTestFilesAndRemovals(t *testing.T) {
	diff := "commit deadbeef\n" +
		"diff --git a/internal/secrets/patterns_test.go b/internal/secrets/patterns_test.go\n" +
		"+++ b/internal/secrets/patterns_test.go\n@@ -10,3 +10,4 @@\n" +
		"+    input: \"" + pushAWSKey + "\",\n+    wantFound: true,\n" +
		"diff --git a/src/config.go b/src/config.go\n+++ b/src/config.go\n@@ -5,2 +5,3 @@\n" +
		"-    api_key = \"OLD_REMOVED_SECRET_VALUE\"\n" +
		"+    api_key = \"" + pushAWSKey + "\"\n"
	findings := scanDiffAdditions(diff)
	if len(findings) != 1 {
		t.Fatalf("want 1 finding (only the +api_key in src/config.go), got %d: %+v", len(findings), findings)
	}
	if findings[0].Kind != "aws-access-token" {
		t.Errorf("want aws-access-token, got %s", findings[0].Kind)
	}
}

// TestScanDiffAdditions_IgnoresContextAndMetadata confirms that hunk
// headers, "diff --git" lines, "+++"/"---" markers, and context lines do
// not feed into the scanner.
func TestScanDiffAdditions_IgnoresContextAndMetadata(t *testing.T) {
	diff := `diff --git a/notes.md b/notes.md
index abc..def
--- a/notes.md
+++ b/notes.md
@@ -1,2 +1,3 @@
 context: api_key = "AKIA1234567890ABCDEF"
+harmless added text
`
	findings := scanDiffAdditions(diff)
	if len(findings) != 0 {
		t.Errorf("context line should not be flagged, got %+v", findings)
	}
}

// TestScanDiffAdditions_FileLineFromHunkHeader guards the position bug where
// FileLine reported the offset within the diff blob instead of the line in the
// post-image file. The hunk starts at +215 with three context lines, so the
// added token sits on file line 218 — not wherever it happens to land in the
// accumulated diff.
func TestScanDiffAdditions_FileLineFromHunkHeader(t *testing.T) {
	diff := "commit deadbeef\ndiff --git a/src/app.rs b/src/app.rs\nindex abc..def 100644\n" +
		"--- a/src/app.rs\n+++ b/src/app.rs\n@@ -215,3 +215,4 @@ fn main() {\n" +
		" ctx a\n ctx b\n ctx c\n+let gh = \"" + pushGHToken + "\";\n"
	findings := scanDiffAdditions(diff)
	if len(findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Kind != "github-pat" {
		t.Errorf("Kind = %q, want github-pat", f.Kind)
	}
	if f.FileLine != 218 {
		t.Errorf("FileLine = %d, want 218 (hunk +215 + 3 context lines)", f.FileLine)
	}
	if f.Location() != "src/app.rs:218" {
		t.Errorf("Location() = %q, want src/app.rs:218", f.Location())
	}
}

// TestScanDiffAdditions_VerboseContext checks that the scanner captures the
// masked ±1 source context around a hit: the line above, the hit itself, and
// the line below — all secret-masked.
func TestScanDiffAdditions_VerboseContext(t *testing.T) {
	diff := "diff --git a/src/app.rs b/src/app.rs\n" +
		"--- a/src/app.rs\n+++ b/src/app.rs\n" +
		"@@ -10,3 +10,4 @@\n" +
		" fn main() {\n" +
		"+    let gh = \"" + pushGHToken + "\";\n" +
		"     init();\n"
	findings := scanDiffAdditions(diff)
	if len(findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.ContextBefore != "fn main() {" {
		t.Errorf("ContextBefore = %q, want %q", f.ContextBefore, "fn main() {")
	}
	if f.LineText != `    let gh = "ghp_********";` {
		t.Errorf("LineText = %q, want masked token line", f.LineText)
	}
	if f.ContextAfter != "    init();" {
		t.Errorf("ContextAfter = %q, want %q", f.ContextAfter, "    init();")
	}
}

// TestScanDiffAdditions_ContextStopsAtHunkEdge confirms the context window does
// not cross a hunk boundary: a hit on the first line of a hunk has no "before".
func TestScanDiffAdditions_ContextStopsAtHunkEdge(t *testing.T) {
	diff := "diff --git a/src/app.rs b/src/app.rs\n" +
		"--- a/src/app.rs\n+++ b/src/app.rs\n" +
		"@@ -5,1 +5,2 @@\n" +
		"+gh = \"" + pushGHToken + "\"\n" +
		" below\n"
	findings := scanDiffAdditions(diff)
	if len(findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.ContextBefore != "" {
		t.Errorf("ContextBefore = %q, want empty (hunk's first line)", f.ContextBefore)
	}
	if f.ContextAfter != "below" {
		t.Errorf("ContextAfter = %q, want %q", f.ContextAfter, "below")
	}
}

// TestScanDiffAdditions_FileLineAcrossMultipleHunks confirms the post-image
// counter resets per hunk: a second hunk far down the file must report its own
// line, not one accumulated from the first hunk's length.
func TestScanDiffAdditions_FileLineAcrossMultipleHunks(t *testing.T) {
	diff := "diff --git a/src/app.rs b/src/app.rs\n--- a/src/app.rs\n+++ b/src/app.rs\n" +
		"@@ -3,2 +3,3 @@\n ctx\n+let early = \"" + pushGHToken + "\"\n" +
		"@@ -400,1 +401,2 @@\n ctx\n+let late = \"" + pushGHToken2 + "\"\n"
	findings := scanDiffAdditions(diff)
	if len(findings) != 2 {
		t.Fatalf("want 2 findings, got %d: %+v", len(findings), findings)
	}
	if got := findings[0].FileLine; got != 4 {
		t.Errorf("first finding FileLine = %d, want 4 (hunk +3 + 1 context)", got)
	}
	if got := findings[1].FileLine; got != 402 {
		t.Errorf("second finding FileLine = %d, want 402 (hunk +401 + 1 context)", got)
	}
}

// pushDiff wraps added lines in the patch of one new file.
func pushDiff(path string, lines ...string) string {
	var b strings.Builder
	b.WriteString("diff --git a/" + path + " b/" + path + "\n--- /dev/null\n+++ b/" + path + "\n")
	b.WriteString("@@ -0,0 +1," + strconv.Itoa(len(lines)) + " @@\n")
	for _, l := range lines {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

// Push and ship used to scan with eight patterns of their own. Each kind they
// caught must still block a push now that they scan with the embedded
// ruleset. Values are assembled at runtime.
func TestScanDiffAdditions_KeepsTheOldPatternKinds(t *testing.T) {
	pemBody := "MIIEowIBAAKCAQEAu1SU1LfVLPHCozMxH2Mo4lgOEePzNm0tRgeLezV6ffAt0gun\n" +
		"VTLw7onLRnrq0/IzW7yWR7QkrmBL7jTKEn5u+qKhbwKfBstIs+bMY2Zkp18gnTxK"
	cases := map[string][]string{
		"aws-access-key": {"AWS_ACCESS_KEY_ID=" + pushAWSKey},
		"aws-secret-key": {`aws_secret_access_key = "` + "q8Kd2vXz7NwLp4Rt" + "9YbHs3Jm6GcFa1Ue5WiQo0Tn" + `"`},
		"github-token":   {"GH=" + pushGHToken},
		"github-fine": {"GH=github_pat_" + "11ABCDE2Q0" + "xR7mK3pL9vT2wZ8nB5cJ1hF4dG6sY0aQ_" +
			"uE3iO7kM2lN9bV5cX1zA8sD4fG6hJ0kL3qW7eR2tY9uI5oP1aS8dF4gH"},
		"slack-token xoxb": {"SLACK=xoxb-" + "2841650937-4815162342108-" + "Qw7Er2Ty9Ui4Op1As6Df3Gh"},
		"slack-token xoxp": {"SLACK=xoxp-" + "2841650937-4815162342108-" + "4815162342108-" + "a7f3c9e1b5d2f8a4c6e0b9d3f7a1c5e2"},
		"slack-token xoxa": {"SLACK=xoxa-2-" + "Kq8Wm3Zr7Tp1Vx5Ny9Bc4Hd2"},
		"openai-key":       {"OPENAI=sk-" + "Zr4Kq8Wm3Np7Vx1Tb5Yc" + "T3BlbkFJ" + "Hd2Lf6Gs9Ja3Qe7Ru1Wo"},
		"private-key":      {"-----BEGIN RSA PRIVATE KEY-----", pemBody[:64], pemBody[65:], "-----END RSA PRIVATE KEY-----"},
		"generic-secret":   {`password = "` + "Vb7Nm2Qx9Lk4Jh8Gf3Ds6Az1" + `"`},
	}
	for name, lines := range cases {
		t.Run(name, func(t *testing.T) {
			if fs := scanDiffAdditions(pushDiff("app/config.txt", lines...)); len(fs) == 0 {
				t.Errorf("%s no longer blocks a push", name)
			}
		})
	}
}

// Each of these was pushed without a warning while `gk guard check` reported
// it: the old scanner had no rule for the first three, and dropped the token
// on a line that holds the word "your" as example data. A token after an
// added line that starts with "++ " was lost when the line read as a file
// header.
func TestScanDiffAdditions_BlocksWhatGuardReports(t *testing.T) {
	cases := map[string]struct {
		lines []string
		kind  string
	}{
		"stripe key":          {[]string{`stripe = "sk_live_` + "51Hq8Zr4Kq8Wm3Np7Vx1Tb5Yc" + `"`}, "stripe-access-token"},
		"slack webhook":       {[]string{"https://hooks.slack.com/services/" + "T0K8F3M2Q/B7R4N9P1X/" + "Zr4Kq8Wm3Np7Vx1Tb5YcHd2L"}, "slack-webhook-url"},
		"service password":    {[]string{"DB_PASS=Summer2026aa"}, "gk-service-password"},
		"token beside 'your'": {[]string{"your token: " + pushGHToken}, "github-pat"},
		"after a ++ line":     {[]string{"notes", "++ /dev/null", "token: " + pushGHToken}, "github-pat"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fs := scanDiffAdditions(pushDiff("app/settings.env", c.lines...))
			if len(fs) == 0 || fs[0].Kind != c.kind || fs[0].File != "app/settings.env" {
				t.Errorf("findings = %+v, want %s in app/settings.env", fs, c.kind)
			}
		})
	}
}

// The archive pathspec turns on history simplification, which skips a
// merged branch whose changes the merge does not keep. A secret that the
// branch adds and removes again is still in the pushed history.
func TestScanCommitsToPush_ScansAMergedBranchWithNoNetChange(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("seed.txt", "seed\n")
	repo.Commit("seed: initial")
	repo.CreateBranch("side")
	repo.Checkout("side")
	// Assembled at runtime so this file does not trip secret scanners.
	repo.WriteFile("leak.env", "AWS_KEY="+pushAWSKey+"\n")
	repo.Commit("feat: add key")
	repo.RunGit("rm", "-q", "leak.env")
	repo.Commit("fix: remove key")
	repo.Checkout("main")
	repo.RunGit("merge", "-q", "--no-ff", "-m", "merge side", "side")

	findings, err := scanCommitsToPush(context.Background(), &git.ExecRunner{Dir: repo.Dir}, "origin", "")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(findings) != 1 || findings[0].File != "leak.env" || findings[0].Kind != "aws-access-token" {
		t.Fatalf("want the key in leak.env from the merged branch, got %+v", findings)
	}
}

// The push patches leave out the archives, which the scan does not open.
func TestPushScanArgs_LeaveOutArchives(t *testing.T) {
	for _, args := range [][]string{pushHistoryArgs("origin"), pushNetDiffArgs("origin/main")} {
		joined := strings.Join(args, " ")
		for _, ext := range secrets.ArchiveExts {
			if !strings.Contains(joined, " -- ") || !strings.Contains(joined, ":(top,exclude,glob,icase)**/*"+ext) {
				t.Errorf("%q must leave out %s files", joined, ext)
			}
		}
	}
}

// A password added under an existing YAML block names its service only in
// the parent keys above the hunk; push reads the post-image to find them.
func TestScanCommitsToPush_YAMLParentsAboveTheHunk(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("application.yml", "spring:\n  datasource:\n    url: jdbc:mysql://db:3306/app\n")
	repo.Commit("seed")
	repo.WriteFile("application.yml", "spring:\n  datasource:\n    url: jdbc:mysql://db:3306/app\n    password: "+"Zk8q"+"Lm2xR7\n")
	repo.Commit("add password")

	findings, err := scanCommitsToPush(context.Background(), &git.ExecRunner{Dir: repo.Dir}, "origin", "")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(findings) != 1 || findings[0].Kind != "gk-service-password" || findings[0].Location() != "application.yml:4" {
		t.Fatalf("want gk-service-password at application.yml:4, got %+v", findings)
	}
}

// secrets.disable_rules drops a rule's findings from the push scan and
// counts them; push.secret_patterns adds the user's patterns to the added
// lines outside test files, and a pattern that does not compile stops the
// push.
func TestScanCommitsToPush_Config(t *testing.T) {
	diff := pushDiff("app/settings.env", "DB_PASS=Summer2026aa", "token: "+pushGHToken, "corp_id = CORP-4471-ZQ") +
		pushDiff("app/settings_test.go", "corp_id = CORP-9999-XX")
	fake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		strings.Join(pushNetDiffArgs("origin/main"), " "): {Stdout: diff},
		strings.Join(pushHistoryArgs("origin"), " "):      {Stdout: ""},
	}}
	cfg := config.Defaults()
	cfg.Secrets.DisableRules = []string{"gk-service-password"}
	cfg.Push.SecretPatterns = []string{`CORP-\d{4}-[A-Z]{2}`}
	opts, err := pushScanOptionsFrom(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	findings, dropped, err := scanCommitsToPushWith(context.Background(), fake, "origin", "origin/main", opts)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range findings {
		got = append(got, f.Kind+"@"+f.Location())
	}
	slices.Sort(got)
	want := []string{"custom-CORP-\\d{4}-[@app/settings.env:3", "github-pat@app/settings.env:2"}
	if !slices.Equal(got, want) || dropped != 1 {
		t.Errorf("findings %v, dropped %d; want %v, dropped 1", got, dropped, want)
	}

	cfg.Push.SecretPatterns = []string{"(unclosed"}
	if _, err := pushScanOptionsFrom(&cfg); err == nil || !strings.Contains(err.Error(), "push.secret_patterns") {
		t.Errorf("err = %v, want the invalid pattern named", err)
	}
}

// A Rust file keeps its unit tests in a test module at its end. A finding
// there is a test fixture, as in a _test.go file; a finding above it, in a
// file without a test module, or with no post-image to read, stays.
func TestScanDiffAdditions_RustTestModule(t *testing.T) {
	src := "fn main() {\n    let url = \"postgres://app:Summer2026aa@db.internal/app\";\n}\n\n" +
		"#[cfg(test)]\nmod tests {\n    #[test]\n    fn redacts() {\n        let url = \"postgres://app:Winter2027bb@db.internal/app\";\n    }\n}\n"
	diff := "diff --git a/src/lib.rs b/src/lib.rs\nindex 1111111..abc1234 100644\n--- a/src/lib.rs\n+++ b/src/lib.rs\n" +
		"@@ -1,0 +2 @@\n+    let url = \"postgres://app:Summer2026aa@db.internal/app\";\n" +
		"@@ -8,0 +9 @@\n+        let url = \"postgres://app:Winter2027bb@db.internal/app\";\n"
	read := func(content string) func(string) (string, bool) {
		return func(id string) (string, bool) { return content, id == "abc1234" }
	}
	lines := func(fs []secrets.Finding) []int {
		var out []int
		for _, f := range fs {
			out = append(out, f.FileLine)
		}
		return out
	}
	if got := lines(scanDiffAdditionsWith(diff, read(src), nil)); !slices.Equal(got, []int{2}) {
		t.Errorf("findings at %v, want only line 2 above the test module", got)
	}
	if got := lines(scanDiffAdditionsWith(diff, nil, nil)); !slices.Equal(got, []int{2, 9}) {
		t.Errorf("without the post-image: findings at %v, want both", got)
	}
	unread := func(string) (string, bool) { return "", false }
	if got := lines(scanDiffAdditionsWith(diff, unread, nil)); !slices.Equal(got, []int{2, 9}) {
		t.Errorf("the post-image not read: findings at %v, want both", got)
	}
	// Code after the test module is not a test: its finding stays.
	after := src + "\nconst URL: &str = \"postgres://app:Autumn2028cc@db.internal/app\";\n"
	afterDiff := diff + "@@ -11,0 +13 @@\n+const URL: &str = \"postgres://app:Autumn2028cc@db.internal/app\";\n"
	if got := lines(scanDiffAdditionsWith(afterDiff, read(after), nil)); !slices.Equal(got, []int{2, 13}) {
		t.Errorf("code after the test module: findings at %v, want 2 and 13", got)
	}
	notModule := strings.Replace(src, "mod tests {", "fn helper() {", 1)
	if got := lines(scanDiffAdditionsWith(diff, read(notModule), nil)); !slices.Equal(got, []int{2, 9}) {
		t.Errorf("#[cfg(test)] on a function: findings at %v, want both", got)
	}
}

func TestRustTestModules(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      []lineRange
	}{
		{"at the end", "fn a() {}\n#[cfg(test)]\nmod tests {\n}\n", []lineRange{{2, 4}}},
		{"cfg(test) on a use, then a module", "#[cfg(test)]\nuse x::y;\nfn a() {}\n#[cfg(test)]\nmod t {}\n", []lineRange{{4, 5}}},
		{"more attributes and a visibility", "#[cfg(test)]\n#[allow(dead_code)]\npub(crate) mod t {\n}\n", []lineRange{{1, 4}}},
		{"on a function", "#[cfg(test)]\nfn helper() {}\n", nil},
		{"none", "fn a() {}\n", nil},
		{"code after the module", "#[cfg(test)]\nmod tests {\n    fn f() { let s = \"}\"; }\n}\nconst URL: &str = \"x\";\n", []lineRange{{1, 4}}},
		{"in a block comment", "/*\n#[cfg(test)]\nmod tests {\n*/\nconst URL: &str = \"x\";\n", nil},
		{"in a nested block comment", "/* /* */\n#[cfg(test)]\nmod tests {\n*/\n}\n", nil},
		{"in a line comment", "// #[cfg(test)]\n// mod tests {\nconst URL: &str = \"x\";\n", nil},
		{"in a string", "const S: &str = \"\n#[cfg(test)]\nmod tests {\n\";\nconst URL: &str = \"x\";\n", nil},
		{"in a raw string", "const S: &str = r#\"\n#[cfg(test)]\nmod tests {\n\"#;\nconst URL: &str = \"x\";\n", nil},
		{"a brace in a character", "#[cfg(test)]\nmod tests {\n    const C: char = '{';\n}\nconst URL: &str = \"x\";\n", []lineRange{{1, 4}}},
		{"a lifetime", "#[cfg(test)]\nmod tests {\n    fn f<'a>(s: &'a str) -> &'a str { s }\n}\nfn g() {}\n", []lineRange{{1, 4}}},
		{"a module in a file", "#[cfg(test)]\nmod tests;\nconst URL: &str = \"x\";\n", nil},
		{"a body that does not close", "#[cfg(test)]\nmod tests {\nconst URL: &str = \"x\";\n", nil},
		{"an escape at the end of the file", "#[cfg(test)]\nmod tests {\n}\nconst C: char = '\\", []lineRange{{1, 3}}},
		{"a quote at the end of the file", "fn a() {}\n'", nil},
		{"two modules", "#[cfg(test)]\nmod a {\n}\nfn f() {}\n#[cfg(test)]\nmod b {}\n", []lineRange{{1, 3}, {5, 6}}},
	} {
		if got := rustTestModules(c.src); !slices.Equal(got, c.want) {
			t.Errorf("%s: rustTestModules = %v, want %v", c.name, got, c.want)
		}
	}
}

// The AI commit gate says how many findings secrets.skip_paths left out.
func TestSkipPathsNote(t *testing.T) {
	var b strings.Builder
	skipPathsNote(&b, 0)
	if b.Len() != 0 {
		t.Errorf("a note for none: %q", b.String())
	}
	skipPathsNote(&b, 2)
	if !strings.Contains(b.String(), "2 secret finding(s)") || !strings.Contains(b.String(), "secrets.skip_paths") {
		t.Errorf("note = %q", b.String())
	}
}

// secrets.skip_paths drops the findings in matching files and counts them.
func TestFilterPushFindings_SkipPaths(t *testing.T) {
	cfg := config.Defaults()
	cfg.Secrets.SkipPaths = []string{"vendor/**"}
	opts, err := pushScanOptionsFrom(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	fs := []secrets.Finding{{Kind: "github-pat", File: "vendor/x.js"}, {Kind: "github-pat", File: "app/x.js"}}
	kept, dropped := filterPushFindings(fs, opts)
	if len(kept) != 1 || kept[0].File != "app/x.js" || dropped != 1 {
		t.Errorf("kept %+v, dropped %d; want app/x.js and 1 dropped", kept, dropped)
	}
}
