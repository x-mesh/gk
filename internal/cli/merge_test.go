package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fatih/color"

	"github.com/x-mesh/gk/internal/ai/provider"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
)

func TestRunMergeCorePrechecksAndMerges(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"status --porcelain=v1 -uno":       {Stdout: ""},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"rev-parse HEAD":                        {Stdout: "old123456\n"},
		"log --oneline HEAD..main":              {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":               {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main":        {Stdout: "M\tfile.go\n"},
		"merge --no-edit main":                  {Stdout: "merged\n"},
		"rev-list --count old123456..new123456": {Stdout: "2\n"},
	}}
	runner.Responses["rev-parse HEAD"] = git.FakeResponse{Stdout: "old123456\n"}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner: &sequenceRunner{
			FakeRunner: runner,
			sequence: map[string][]git.FakeResponse{
				"rev-parse HEAD": {{Stdout: "old123456\n"}, {Stdout: "new123456\n"}},
			},
		},
		ErrOut: &errOut,
	}, "main", mergeFlags{})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}

	got := joinedShipCalls(runner.Calls)
	for _, want := range []string{
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main",
		"merge --no-edit main",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing call %q in:\n%s", want, got)
		}
	}
	if !strings.Contains(errOut.String(), "merged main") {
		t.Fatalf("expected merge summary, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "MERGE PLAN") {
		t.Fatalf("expected merge plan section, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "via local git") {
		t.Fatalf("expected local plan source in summary slot, got:\n%s", errOut.String())
	}
}

// TestBuildMergePlanPayloadUses3DotDiff guards the cry-wolf regression:
// on a diverged receiver the merge-plan diff must be computed with 3-dot
// (merge-base..target) so receiver-only commits are not misreported as
// deletions. A 2-dot `diff HEAD..target` inverts the receiver's unique
// commits into phantom deletions and scares users off a safe, additive
// merge (memory 3f39d299). The incoming-commit log stays 2-dot.
func TestBuildMergePlanPayloadUses3DotDiff(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
	}}

	payload, commits := buildMergePlanPayload(context.Background(), runner, "main", "develop", nil, false)

	if len(commits) != 1 {
		t.Fatalf("expected 1 incoming commit, got %d", len(commits))
	}
	if !strings.Contains(payload, "file.go") {
		t.Fatalf("expected diff stat in payload, got:\n%s", payload)
	}

	joined := joinedShipCalls(runner.Calls)
	for _, want := range []string{"diff --stat HEAD...main", "diff --name-status HEAD...main"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected 3-dot diff call %q in:\n%s", want, joined)
		}
	}
	// A diff call using 2-dot HEAD..main would reintroduce the cry-wolf bug.
	for _, call := range runner.Calls {
		if len(call.Args) == 0 || call.Args[0] != "diff" {
			continue
		}
		if strings.Contains(strings.Join(call.Args, " "), "HEAD..main") {
			t.Fatalf("merge-plan diff must not use 2-dot HEAD..main (cry-wolf regression): %v", call.Args)
		}
	}
}

func TestRunMergeCoreBlocksPrecheckConflicts(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"status --porcelain=v1 -uno":       {Stdout: ""},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {
			Stdout:   "0123456789abcdef0123456789abcdef01234567\nconflict.go\n",
			ExitCode: 1,
		},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " conflict.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tconflict.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{Runner: runner, ErrOut: &errOut}, "main", mergeFlags{})
	if err == nil {
		t.Fatal("expected precheck conflict error")
	}
	if !strings.Contains(err.Error(), "precheck found 1 conflict") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(joinedShipCalls(runner.Calls), "merge --no-edit main") {
		t.Fatal("merge should not run after precheck conflict")
	}
	if !strings.Contains(errOut.String(), "1 conflict(s)") {
		t.Fatalf("expected conflict count in plan summary, got:\n%s", errOut.String())
	}
	if !strings.Contains(err.Error(), "merge not started") {
		t.Fatalf("error must say the merge never started, got: %v", err)
	}
	var remedies []string
	for _, r := range RemediesFrom(err) {
		remedies = append(remedies, r.Command)
	}
	if got, want := strings.Join(remedies, " | "), "gk precheck main | gk merge main --skip-precheck"; got != want {
		t.Fatalf("remedies = %q, want %q", got, want)
	}
	if strings.Contains(errOut.String(), "<target>") || !strings.Contains(errOut.String(), "gk precheck main") {
		t.Fatalf("NEXT must name the real target, got:\n%s", errOut.String())
	}
}

func TestRunMergeCorePlanOnlyReportsConflicts(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {
			Stdout:   "0123456789abcdef0123456789abcdef01234567\nconflict.go\n",
			ExitCode: 1,
		},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " conflict.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tconflict.go\n"},
	}}
	var errOut bytes.Buffer
	var res mergeResultJSON

	err := runMergeCore(context.Background(), mergeDeps{Runner: runner, ErrOut: &errOut, Result: &res}, "main", mergeFlags{planOnly: true, noAI: true})
	if err != nil {
		t.Fatalf("plan-only must report conflicts as a result, got error: %v", err)
	}
	if res.Result != mergeResultPlanned || !res.PlanOnly {
		t.Fatalf("result = %q plan_only=%v, want planned/true", res.Result, res.PlanOnly)
	}
	if strings.Join(res.Conflicts, ",") != "conflict.go" {
		t.Fatalf("conflicts = %v, want [conflict.go]", res.Conflicts)
	}
	if strings.Contains(joinedShipCalls(runner.Calls), "merge --no-edit main") {
		t.Fatal("plan-only should not merge")
	}
}

func TestRunMergeCoreSkipPrecheckPlanSaysSkipped(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"log --oneline HEAD..main":         {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":          {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main":   {Stdout: "M\tfile.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{Runner: runner, ErrOut: &errOut}, "main", mergeFlags{planOnly: true, noAI: true, skipPrecheck: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	out := errOut.String()
	if strings.Contains(out, "clean") {
		t.Fatalf("a skipped precheck must not be reported as clean, got:\n%s", out)
	}
	if !strings.Contains(out, "Precheck: skipped") || !strings.Contains(out, "· precheck skipped ·") {
		t.Fatalf("expected the plan to say the precheck was skipped, got:\n%s", out)
	}
}

func TestBuildMergePlanPayloadKeepsDiffStatAlignment(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"diff --stat HEAD...main": {Stdout: " a.go | 2 +-\n b.go | 1 +\n 2 files changed\n"},
	}}
	payload, _ := buildMergePlanPayload(context.Background(), runner, "main", "feat", nil, false)
	if !strings.Contains(payload, "Diff stat:\n a.go | 2 +-\n b.go | 1 +\n") {
		t.Fatalf("diff stat lines must keep git's shared indentation, got:\n%s", payload)
	}
}

func TestRunMergeCorePlanOnlyDoesNotMerge(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"symbolic-ref --short HEAD":        {Stdout: "feature/ship\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner: runner,
		ErrOut: &errOut,
	}, "main", mergeFlags{planOnly: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if strings.Contains(joinedShipCalls(runner.Calls), "merge --no-edit main") {
		t.Fatal("plan-only should not merge")
	}
	if !strings.Contains(errOut.String(), "MERGE PLAN") {
		t.Fatalf("expected merge plan section, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "main → feature/ship") {
		t.Fatalf("expected explicit merge direction, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "it does NOT merge feature/ship into main") {
		t.Fatalf("expected reverse-direction warning, got:\n%s", errOut.String())
	}
}

func TestRunMergeCorePlanOnlyAllowsDirtyTree(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
		"status --porcelain=v1 -uno":     {Stdout: " M local.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner: runner,
		ErrOut: &errOut,
	}, "main", mergeFlags{planOnly: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	calls := joinedShipCalls(runner.Calls)
	if strings.Contains(calls, "status --porcelain=v1 -uno") {
		t.Fatalf("plan-only should not check dirty state, calls:\n%s", calls)
	}
	if strings.Contains(calls, "merge --no-edit main") {
		t.Fatal("plan-only should not merge")
	}
}

func TestRunMergeCorePlanOnlyNoAIUsesLocalPlan(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner: runner,
		ErrOut: &errOut,
	}, "main", mergeFlags{planOnly: true, noAI: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if strings.Contains(joinedShipCalls(runner.Calls), "merge --no-edit main") {
		t.Fatal("plan-only should not merge")
	}
	if !strings.Contains(errOut.String(), "MERGE PLAN (LOCAL)") {
		t.Fatalf("expected local merge plan, got:\n%s", errOut.String())
	}
}

func TestRunMergeCoreFastForwardSkipsAIPlan(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "def456\n"},
		"symbolic-ref --short HEAD":        {Stdout: "feature\n"},
		"merge-base HEAD main":             {Stdout: "abc123\n"},
		"rev-parse HEAD":                   {Stdout: "abc123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base abc123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":        {Stdout: "def456 fix: incoming\n"},
		"diff --stat HEAD...main":         {Stdout: " file.go | 1 +\n"},
		"diff --name-status HEAD...main":  {Stdout: "M\tfile.go\n"},
		"status --porcelain=v1 -uno":      {Stdout: ""},
		"merge --no-edit main":            {Stdout: "Updating abc123..def456\nFast-forward\n"},
		"rev-list --count abc123..def456": {Stdout: "1\n"},
	}}
	seq := &sequenceRunner{FakeRunner: runner, sequence: map[string][]git.FakeResponse{
		"rev-parse HEAD": {{Stdout: "abc123\n"}, {Stdout: "def456\n"}},
	}}
	var errOut bytes.Buffer
	err := runMergeCore(context.Background(), mergeDeps{
		Runner: seq, Config: testShipConfig(), Provider: fakeChatProvider{name: "must-not-run"}, ErrOut: &errOut, Out: &bytes.Buffer{},
	}, "main", mergeFlags{})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if !strings.Contains(errOut.String(), "MERGE PLAN (LOCAL)") || !strings.Contains(errOut.String(), "deterministic fast-forward") {
		t.Fatalf("expected deterministic local plan, got:\n%s", errOut.String())
	}
}

func TestRunMergeIntoMergesCurrentBranchInReceiverWorktree(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD": {Stdout: "ship\n"},
		"worktree list --porcelain": {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n\nworktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		// ship is NOT an ancestor of main → a real merge is expected.
		"merge-base --is-ancestor ship main": {ExitCode: 1},
	}}
	targetFake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":        {Stdout: "main\n"},
		"rev-parse --verify ship^{commit}": {Stdout: "def456\n"},
		"merge-base HEAD ship":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD ship": {Stdout: "tree123\n"},
		"log --oneline HEAD..ship":              {Stdout: "def456 feat: ship\n"},
		"diff --stat HEAD...ship":               {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...ship":        {Stdout: "M\tfile.go\n"},
		"status --porcelain=v1 -uno":            {Stdout: ""},
		"merge --no-edit ship":                  {Stdout: "merged\n"},
		"rev-list --count old123456..new123456": {Stdout: "2\n"},
	}}
	targetRunner := &sequenceRunner{
		FakeRunner: targetFake,
		sequence: map[string][]git.FakeResponse{
			"rev-parse HEAD": {{Stdout: "old123456\n"}, {Stdout: "new123456\n"}},
		},
	}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{
		Runner: sourceRunner,
		ErrOut: &errOut,
	}, nil, mergeFlags{into: "main", noAI: true}, func(path string) git.Runner {
		if path != "/repo/main" {
			t.Fatalf("runner path = %q, want /repo/main", path)
		}
		return targetRunner
	})
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	if !strings.Contains(joinedShipCalls(targetFake.Calls), "merge --no-edit ship") {
		t.Fatalf("target worktree did not merge source branch, calls:\n%s", joinedShipCalls(targetFake.Calls))
	}
	if !strings.Contains(errOut.String(), "merged ship into main") {
		t.Fatalf("expected direction-aware summary, got:\n%s", errOut.String())
	}
}

// TestRunMergeIntoWorktreeAlreadyMergedNoOp: when the source is already an
// ancestor of the receiver, `--into` must report a no-op and NEVER route into
// the receiver's worktree — otherwise that worktree's unrelated dirty state
// (which a no-op never touches) would wrongly block the merge. This is the
// bug `gk promote` hit when the parent checkout was dirty.
func TestRunMergeIntoWorktreeAlreadyMergedNoOp(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD": {Stdout: "ship\n"},
		// receiver `main` is checked out in a worktree, so we take the
		// worktree path (not the bare path).
		"worktree list --porcelain": {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n"},
		// source worktree is clean, so no WIP commit advances it.
		"status --porcelain=v1 -uno": {Stdout: ""},
		// ship is already an ancestor of main → already merged.
		"merge-base --is-ancestor ship main": {Stdout: ""},
	}}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{
		Runner: sourceRunner,
		ErrOut: &errOut,
	}, nil, mergeFlags{into: "main", noAI: true}, func(path string) git.Runner {
		t.Fatalf("must not route into receiver worktree %q on an already-merged no-op", path)
		return nil
	})
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	if !strings.Contains(errOut.String(), "main already contains ship") {
		t.Fatalf("expected already-up-to-date no-op summary, got:\n%s", errOut.String())
	}
}

func TestRunMergeIntoUsesExplicitSource(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"worktree list --porcelain": {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n"},
	}}
	targetRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":             {Stdout: "main\n"},
		"rev-parse --verify feature/x^{commit}": {Stdout: "def456\n"},
		"merge-base HEAD feature/x":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD feature/x": {Stdout: "tree123\n"},
		"log --oneline HEAD..feature/x":       {Stdout: ""},
		"diff --stat HEAD...feature/x":        {Stdout: ""},
		"diff --name-status HEAD...feature/x": {Stdout: ""},
	}}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{
		Runner: sourceRunner,
		ErrOut: &errOut,
	}, []string{"feature/x"}, mergeFlags{into: "main", planOnly: true, noAI: true}, func(string) git.Runner {
		return targetRunner
	})
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	if !strings.Contains(errOut.String(), "feature/x -> main") {
		t.Fatalf("expected explicit source direction, got:\n%s", errOut.String())
	}
}

func TestRunMergeIntoBarePrintsNextStepHint(t *testing.T) {
	// EasyEngine() returns nil in unit tests since rootCmd PersistentPreRun
	// never runs — so this test verifies that absence of EasyEngine is
	// nil-safe (no panic, no hint). The presence-and-content check is
	// covered by TestHintGenerator_MergeIntoNextHint at the easy layer.
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                         {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                        {Stdout: ""},
		"worktree list --porcelain":                         {Stdout: "worktree /repo/ship\nHEAD def\nbranch refs/heads/ship\n"},
		"rev-parse --path-format=absolute --git-common-dir": {Stdout: "/repo/main/.git\n"},
		"rev-parse --verify refs/heads/main^{commit}":       {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":                  {Stdout: "bbb2222\n"},
		"merge-base main ship":                              {Stdout: "aaa1111\n"},
		"update-ref refs/heads/main bbb2222 aaa1111":        {Stdout: ""},
		"rev-list --count aaa1111..bbb2222":                 {Stdout: "3\n"},
	}}
	var errOut bytes.Buffer
	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &errOut}, nil, mergeFlags{into: "main", noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	// Without EasyEngine wired up, no hint is printed (nil-safe).
	// Hint content is exercised at the easy layer.
	if !strings.Contains(errOut.String(), "merged ship into main") {
		t.Fatalf("expected merge summary, got:\n%s", errOut.String())
	}
}

func TestRunMergeIntoBareFastForwardUpdatesRef(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                         {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                        {Stdout: ""},
		"worktree list --porcelain":                         {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		"rev-parse --path-format=absolute --git-common-dir": {Stdout: "/repo/main/.git\n"},
		"rev-parse --verify refs/heads/main^{commit}":       {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":                  {Stdout: "bbb2222\n"},
		"merge-base main ship":                              {Stdout: "aaa1111\n"},
		"merge-base --is-ancestor aaa1111 bbb2222":          {Stdout: ""},
		"update-ref -m gk merge: fast-forward to bbb2222 refs/heads/main bbb2222 aaa1111": {Stdout: ""},
		"rev-list --count aaa1111..bbb2222":                                               {Stdout: "3\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &errOut}, nil, mergeFlags{into: "main", noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	calls := joinedShipCalls(sourceRunner.Calls)
	// BranchFF advances main via a CAS update-ref (<ref> <new> <old>) after
	// writing a backup ref at the prior tip.
	if !strings.Contains(calls, "refs/heads/main bbb2222 aaa1111") {
		t.Fatalf("expected fast-forward CAS update-ref, calls:\n%s", calls)
	}
	if !strings.Contains(calls, "update-ref refs/gk/merge-backup/main/") {
		t.Fatalf("expected a backup ref before the move, calls:\n%s", calls)
	}
	if strings.Contains(calls, "commit-tree") {
		t.Fatalf("FF path must not run commit-tree, calls:\n%s", calls)
	}
	if !strings.Contains(errOut.String(), "merged ship into main") {
		t.Fatalf("expected summary, got:\n%s", errOut.String())
	}
}

func TestRunMergeIntoBareNonFFCleanCreatesMergeCommit(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                         {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                        {Stdout: ""},
		"worktree list --porcelain":                         {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		"rev-parse --path-format=absolute --git-common-dir": {Stdout: "/repo/main/.git\n"},
		"rev-parse --verify refs/heads/main^{commit}":       {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":                  {Stdout: "bbb2222\n"},
		"merge-base main ship":                              {Stdout: "ccc3333\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base ccc3333 main ship": {
			Stdout: "0123456789abcdef0123456789abcdef01234567\n",
		},
		"commit-tree 0123456789abcdef0123456789abcdef01234567 -p aaa1111 -p bbb2222 -m Merge branch 'ship' into main": {
			Stdout: "ddd4444\n",
		},
		"merge-base --is-ancestor aaa1111 ddd4444":                                        {Stdout: ""},
		"update-ref -m gk merge: fast-forward to ddd4444 refs/heads/main ddd4444 aaa1111": {Stdout: ""},
		"rev-list --count aaa1111..ddd4444":                                               {Stdout: "4\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &errOut}, nil, mergeFlags{into: "main", noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	calls := joinedShipCalls(sourceRunner.Calls)
	for _, want := range []string{
		"merge-tree --write-tree --no-messages --name-only --merge-base ccc3333 main ship",
		"commit-tree 0123456789abcdef0123456789abcdef01234567 -p aaa1111 -p bbb2222 -m Merge branch 'ship' into main",
		// The merge commit ref-move now goes through BranchFF: a backup ref
		// first, then a CAS update-ref (<ref> <new> <old>).
		"update-ref refs/gk/merge-backup/main/",
		"refs/heads/main ddd4444 aaa1111",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing call %q in:\n%s", want, calls)
		}
	}
}

func TestRunMergeIntoBareConflictRefusesWithHint(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                   {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                  {Stdout: ""},
		"worktree list --porcelain":                   {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		"rev-parse --verify refs/heads/main^{commit}": {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":            {Stdout: "bbb2222\n"},
		"merge-base main ship":                        {Stdout: "ccc3333\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base ccc3333 main ship": {
			Stdout:   "0123456789abcdef0123456789abcdef01234567\nfile.go\n",
			ExitCode: 1,
		},
	}}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &errOut}, nil, mergeFlags{into: "main", noAI: true}, nil)
	if err == nil {
		t.Fatal("expected conflict refusal")
	}
	if !strings.Contains(err.Error(), "precheck found 1 conflict") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(HintFrom(err), "gk worktree add") {
		t.Fatalf("expected worktree hint, got: %q", HintFrom(err))
	}
	if strings.Contains(joinedShipCalls(sourceRunner.Calls), "commit-tree") {
		t.Fatalf("commit-tree must not run on conflict")
	}
	if strings.Contains(joinedShipCalls(sourceRunner.Calls), "update-ref") {
		t.Fatalf("update-ref must not run on conflict")
	}
}

func TestRunMergeIntoBarePlanOnlyReportsConflicts(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                   {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                  {Stdout: ""},
		"worktree list --porcelain":                   {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		"rev-parse --verify refs/heads/main^{commit}": {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":            {Stdout: "bbb2222\n"},
		"merge-base main ship":                        {Stdout: "ccc3333\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base ccc3333 main ship": {
			Stdout:   "0123456789abcdef0123456789abcdef01234567\nfile.go\n",
			ExitCode: 1,
		},
	}}
	var errOut bytes.Buffer
	var res mergeResultJSON

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &errOut, Result: &res}, nil, mergeFlags{into: "main", noAI: true, planOnly: true}, nil)
	if err != nil {
		t.Fatalf("plan-only must report conflicts as a result, got error: %v", err)
	}
	if res.Result != mergeResultPlanned || !res.PlanOnly || strings.Join(res.Conflicts, ",") != "file.go" {
		t.Fatalf("result = %+v, want planned with conflicts [file.go]", res)
	}
	calls := joinedShipCalls(sourceRunner.Calls)
	if strings.Contains(calls, "commit-tree") || strings.Contains(calls, "update-ref") {
		t.Fatalf("plan-only must not write refs:\n%s", calls)
	}
}

func TestRunMergeIntoBareAlreadyMergedNoOp(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                   {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                  {Stdout: ""},
		"worktree list --porcelain":                   {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		"rev-parse --verify refs/heads/main^{commit}": {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":            {Stdout: "bbb2222\n"},
		"merge-base main ship":                        {Stdout: "bbb2222\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &errOut}, nil, mergeFlags{into: "main", noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	if !strings.Contains(errOut.String(), "main already contains ship") {
		t.Fatalf("expected already-contains summary, got:\n%s", errOut.String())
	}
	if strings.Contains(joinedShipCalls(sourceRunner.Calls), "update-ref") {
		t.Fatalf("update-ref must not run when already merged")
	}
}

func TestRunMergeIntoBareFFOnlyRejectsNonFF(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":                   {Stdout: "ship\n"},
		"status --porcelain=v1 -uno":                  {Stdout: ""},
		"worktree list --porcelain":                   {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
		"rev-parse --verify refs/heads/main^{commit}": {Stdout: "aaa1111\n"},
		"rev-parse --verify ship^{commit}":            {Stdout: "bbb2222\n"},
		"merge-base main ship":                        {Stdout: "ccc3333\n"},
	}}

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner, ErrOut: &bytes.Buffer{}}, nil, mergeFlags{into: "main", noAI: true, ffOnly: true}, nil)
	if err == nil {
		t.Fatal("expected non-FF refusal under --ff-only")
	}
	if !strings.Contains(err.Error(), "not a fast-forward") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunMergeIntoBareSquashRefused(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":  {Stdout: "ship\n"},
		"status --porcelain=v1 -uno": {Stdout: ""},
		"worktree list --porcelain":  {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
	}}

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner}, nil, mergeFlags{into: "main", squash: true, noAI: true}, nil)
	if err == nil {
		t.Fatal("expected squash refusal")
	}
	if !strings.Contains(err.Error(), "--squash with --into requires a worktree") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunMergeIntoDefaultSourceRejectsDirtySource(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":  {Stdout: "ship\n"},
		"status --porcelain=v1 -uno": {Stdout: " M local.go\n"},
	}}

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner}, nil, mergeFlags{into: "main"}, nil)
	if err == nil {
		t.Fatal("expected dirty source error")
	}
	if !strings.Contains(err.Error(), "source worktree has tracked changes") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(HintFrom(err), "commit or stash") {
		t.Fatalf("expected source dirty hint, got: %q", HintFrom(err))
	}
}

func TestRunMergeIntoDirtySourceCanCreateWipCommit(t *testing.T) {
	withAgentMode(t, false)
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":  {Stdout: "ship\n"},
		"status --porcelain=v1 -uno": {Stdout: " M local.go\n"},
		"add -A":                     {Stdout: ""},
		"diff --cached --name-only":  {Stdout: "local.go\n"},
		"commit --no-verify --no-gpg-sign -m --wip-- [skip ci]": {Stdout: "[ship abc123] --wip-- [skip ci]\n"},
		"worktree list --porcelain":                             {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n"},
	}}
	targetFake := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":        {Stdout: "main\n"},
		"rev-parse --verify ship^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD ship":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD ship": {Stdout: "tree123\n"},
		"log --oneline HEAD..ship":              {Stdout: ""},
		"diff --stat HEAD...ship":               {Stdout: ""},
		"diff --name-status HEAD...ship":        {Stdout: ""},
		"status --porcelain=v1 -uno":            {Stdout: ""},
		"merge --no-edit ship":                  {Stdout: "merged\n"},
		"rev-list --count old123456..new123456": {Stdout: "1\n"},
	}}
	targetRunner := &sequenceRunner{
		FakeRunner: targetFake,
		sequence: map[string][]git.FakeResponse{
			"rev-parse HEAD": {{Stdout: "old123456\n"}, {Stdout: "new123456\n"}},
		},
	}
	var out bytes.Buffer

	err := runMergeInto(context.Background(), mergeDeps{
		Runner:  sourceRunner,
		Out:     &out,
		ErrOut:  &bytes.Buffer{},
		Confirm: func(string, bool) (bool, error) { return true, nil },
	}, nil, mergeFlags{into: "main", noAI: true}, func(string) git.Runner {
		return targetRunner
	})
	if err != nil {
		t.Fatalf("runMergeInto: %v", err)
	}
	sourceCalls := joinedShipCalls(sourceRunner.Calls)
	if !strings.Contains(sourceCalls, "commit --no-verify --no-gpg-sign -m --wip-- [skip ci]") {
		t.Fatalf("expected source wip commit, calls:\n%s", sourceCalls)
	}
	if !strings.Contains(out.String(), "wip commit created") {
		t.Fatalf("expected wip output, got:\n%s", out.String())
	}
}

func TestRunMergeIntoExplicitCurrentSourceRejectsDirtySource(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":  {Stdout: "ship\n"},
		"status --porcelain=v1 -uno": {Stdout: " M local.go\n"},
	}}

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner}, []string{"ship"}, mergeFlags{into: "main"}, nil)
	if err == nil {
		t.Fatal("expected dirty source error")
	}
	if !strings.Contains(err.Error(), "source worktree has tracked changes") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunMergeIntoReceiverDirtyHintMentionsWorktree(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"worktree list --porcelain":          {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n"},
		"merge-base --is-ancestor ship main": {ExitCode: 1},
	}}
	targetRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":        {Stdout: "main\n"},
		"rev-parse --verify ship^{commit}": {Stdout: "def456\n"},
		"merge-base HEAD ship":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD ship": {Stdout: "tree123\n"},
		"status --porcelain=v1 -uno": {Stdout: " M receiver.go\n"},
	}}

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner}, []string{"ship"}, mergeFlags{into: "main", noAI: true}, func(string) git.Runner {
		return targetRunner
	})
	if err == nil {
		t.Fatal("expected receiver dirty error")
	}
	if !strings.Contains(err.Error(), "working tree has tracked changes") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(HintFrom(err), "/repo/main") {
		t.Fatalf("expected receiver worktree hint, got: %q", HintFrom(err))
	}
}

func TestRunMergeIntoConflictHintMentionsReceiverWorktree(t *testing.T) {
	sourceRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":          {Stdout: "other\n"},
		"worktree list --porcelain":          {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n"},
		"merge-base --is-ancestor ship main": {ExitCode: 1},
	}}
	targetRunner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"symbolic-ref --short HEAD":        {Stdout: "main\n"},
		"rev-parse --verify ship^{commit}": {Stdout: "def456\n"},
		"status --porcelain=v1 -uno":       {Stdout: ""},
		"rev-parse HEAD":                   {Stdout: "old123456\n"},
		"merge --no-edit ship": {
			Stdout:   "CONFLICT (content): Merge conflict in file.go\n",
			ExitCode: 1,
		},
	}}

	err := runMergeInto(context.Background(), mergeDeps{Runner: sourceRunner}, []string{"ship"}, mergeFlags{into: "main", noAI: true, skipPrecheck: true}, func(string) git.Runner {
		return targetRunner
	})
	if err == nil {
		t.Fatal("expected conflict error")
	}
	var ce *ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected ConflictError, got %T: %v", err, err)
	}
	if !strings.Contains(HintFrom(err), "/repo/main") {
		t.Fatalf("expected receiver worktree hint, got: %q", HintFrom(err))
	}
}

func TestRunMergeCorePlanLabelsNonSummarizerProvider(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner:   runner,
		Provider: mergeNonSummarizer{name: "gemini"},
		ErrOut:   &errOut,
	}, "main", mergeFlags{planOnly: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if !strings.Contains(errOut.String(), `provider "gemini" does not support merge-plan summaries`) {
		t.Fatalf("expected provider capability reason, got:\n%s", errOut.String())
	}
}

func TestRunMergeCorePlanLabelsProviderInitError(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
	}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner:      runner,
		ProviderErr: errors.New("no AI providers available"),
		ErrOut:      &errOut,
	}, "main", mergeFlags{planOnly: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if !strings.Contains(errOut.String(), "no AI providers available") {
		t.Fatalf("expected provider init reason, got:\n%s", errOut.String())
	}
}

func TestRunMergeCorePlanUsesAISummary(t *testing.T) {
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
	}}
	fake := provider.NewFake()
	fake.NameVal = "nvidia"
	fake.SummarizeResponses = []provider.SummarizeResult{{Text: "AI says merge is low risk."}}
	var errOut bytes.Buffer

	err := runMergeCore(context.Background(), mergeDeps{
		Runner:   runner,
		Provider: fake,
		ErrOut:   &errOut,
	}, "main", mergeFlags{planOnly: true})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if !strings.Contains(errOut.String(), "MERGE PLAN (AI)") {
		t.Fatalf("expected AI plan section banner, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "main → HEAD") {
		t.Fatalf("expected target → current in summary slot, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "AI says merge is low risk.") {
		t.Fatalf("expected AI summary, got:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "VERDICT") {
		t.Fatalf("expected VERDICT footer section, got:\n%s", errOut.String())
	}
}

func TestRunMergeCoreAIPlanGates(t *testing.T) {
	cases := []struct {
		name        string
		agent       bool
		aiEnabled   bool
		fastForward bool
		flags       mergeFlags
		wantAI      bool
		wantWhy     string
	}{
		{name: "human default", aiEnabled: true, flags: mergeFlags{planOnly: true}, wantAI: true},
		{name: "fast-forward skips", aiEnabled: true, fastForward: true, flags: mergeFlags{planOnly: true}, wantWhy: "deterministic fast-forward"},
		{name: "fast-forward --ai forces", aiEnabled: true, fastForward: true, flags: mergeFlags{planOnly: true, forceAI: true}, wantAI: true},
		{name: "ai.enabled=false wins over --ai", aiEnabled: false, flags: mergeFlags{planOnly: true, forceAI: true}, wantWhy: "ai.enabled=false"},
		{name: "agent mode skips by default", agent: true, aiEnabled: true, flags: mergeFlags{planOnly: true}, wantWhy: "agent mode"},
		{name: "agent mode --ai opts in", agent: true, aiEnabled: true, flags: mergeFlags{planOnly: true, forceAI: true}, wantAI: true},
		{name: "--no-ai names itself", aiEnabled: true, flags: mergeFlags{planOnly: true, noAI: true}, wantWhy: "--no-ai"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withAgentMode(t, tc.agent)
			runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
				"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
				"merge-base HEAD main":             {Stdout: "base123\n"},
				"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
				"log --oneline HEAD..main":       {Stdout: "abc123 feat: incoming\n"},
				"diff --stat HEAD...main":        {Stdout: " file.go | 2 ++\n"},
				"diff --name-status HEAD...main": {Stdout: "M\tfile.go\n"},
			}}
			if tc.fastForward {
				runner.Responses["rev-parse HEAD"] = git.FakeResponse{Stdout: "base123\n"}
			}
			fake := provider.NewFake()
			fake.NameVal = "nvidia"
			fake.SummarizeResponses = []provider.SummarizeResult{{Text: "AI says merge is low risk."}}
			cfg := config.Defaults()
			cfg.AI.Enabled = tc.aiEnabled
			var errOut bytes.Buffer

			err := runMergeCore(context.Background(), mergeDeps{
				Runner:   runner,
				Config:   &cfg,
				Provider: fake,
				ErrOut:   &errOut,
			}, "main", tc.flags)
			if err != nil {
				t.Fatalf("runMergeCore: %v", err)
			}
			if got := strings.Contains(errOut.String(), "MERGE PLAN (AI)"); got != tc.wantAI {
				t.Fatalf("AI plan = %v, want %v; output:\n%s", got, tc.wantAI, errOut.String())
			}
			if tc.wantAI {
				return
			}
			if len(fake.Calls) != 0 {
				t.Errorf("provider must not be called, calls=%v", fake.Calls)
			}
			if !strings.Contains(errOut.String(), tc.wantWhy) {
				t.Errorf("local plan should name the reason %q; output:\n%s", tc.wantWhy, errOut.String())
			}
		})
	}
}

func TestRunMergeCoreAgentModeMergesWithoutAI(t *testing.T) {
	withAgentMode(t, true)
	runner := &git.FakeRunner{Responses: map[string]git.FakeResponse{
		"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
		"status --porcelain=v1 -uno":       {Stdout: ""},
		"merge-base HEAD main":             {Stdout: "base123\n"},
		"merge-tree --write-tree --no-messages --name-only --merge-base base123 HEAD main": {Stdout: "tree123\n"},
		"log --oneline HEAD..main":              {Stdout: "abc123 feat: incoming\n"},
		"diff --stat HEAD...main":               {Stdout: " file.go | 2 ++\n"},
		"diff --name-status HEAD...main":        {Stdout: "M\tfile.go\n"},
		"merge --no-edit main":                  {Stdout: "merged\n"},
		"rev-list --count old123456..new123456": {Stdout: "2\n"},
	}}
	fake := provider.NewFake()
	fake.SummarizeResponses = []provider.SummarizeResult{{Text: "AI says merge is low risk."}}
	var errOut bytes.Buffer
	var res mergeResultJSON

	err := runMergeCore(context.Background(), mergeDeps{
		Runner: &sequenceRunner{
			FakeRunner: runner,
			sequence: map[string][]git.FakeResponse{
				"rev-parse HEAD": {{Stdout: "old123456\n"}, {Stdout: "new123456\n"}},
			},
		},
		Provider: fake,
		ErrOut:   &errOut,
		Result:   &res,
	}, "main", mergeFlags{})
	if err != nil {
		t.Fatalf("runMergeCore: %v", err)
	}
	if res.Result != mergeResultMerged {
		t.Fatalf("result = %q, want %q", res.Result, mergeResultMerged)
	}
	if len(fake.Calls) != 0 {
		t.Errorf("provider must not be called in agent mode, calls=%v", fake.Calls)
	}
	if !strings.Contains(errOut.String(), "MERGE PLAN (LOCAL)") {
		t.Errorf("expected the local plan, got:\n%s", errOut.String())
	}
}

func TestRenderAIMergePlanHeaderNoColor(t *testing.T) {
	prev := color.NoColor
	color.NoColor = true
	t.Cleanup(func() { color.NoColor = prev })

	got := renderAIMergePlanHeader("main", "feature", "gemini", "clean", false)
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("header should not contain ANSI escapes: %q", got)
	}
	// New bar-section format: title is uppercased, target → current
	// + clean state + provider live in the inline summary slot.
	for _, want := range []string{
		"MERGE PLAN (AI)",
		"main → feature",
		"clean",
		"via gemini",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("header missing %q; full output:\n%s", want, got)
		}
	}
}

func TestRenderMergeSummaryNoCommitHeadUnchanged(t *testing.T) {
	runner := &git.FakeRunner{}
	var out bytes.Buffer

	renderMergeSummary(context.Background(), &out, runner, "abc123456", "abc123456", "main", "feature", mergeFlags{noCommit: true})

	if strings.Contains(out.String(), "already contains") {
		t.Fatalf("no-commit merge should not report already contains: %q", out.String())
	}
	if !strings.Contains(out.String(), "merged main into feature index/worktree") {
		t.Fatalf("expected index/worktree summary, got: %q", out.String())
	}
}

// TestStylizeHintLine — the next:/also:/hint: nudge lines printed by
// any gk command get re-painted (label dim, command cyan, parenthetical
// meta dim). The test is color-agnostic on purpose: it asserts the
// textual substrings survive, since downstream tests scan for
// "gk push --from" / "gk branch delete" without caring about ANSI.
func TestStylizeHintLine(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		wantIn []string
	}{
		{
			name:   "next-line keeps the gk command verbatim",
			in:     "next: gk push --from main",
			wantIn: []string{"next:", "gk push --from main"},
		},
		{
			name:   "also-line keeps command and the parenthetical meta",
			in:     "also: gk branch delete develop (fully merged)",
			wantIn: []string{"also:", "gk branch delete develop", "(fully merged)"},
		},
		{
			name:   "hint-line gets the same treatment",
			in:     "hint: run gk commit --abort to undo",
			wantIn: []string{"hint:", "run gk commit --abort to undo"},
		},
		{
			name:   "easy-mode line falls through unchanged",
			in:     "↑ next: upload to the server with gk push --from main",
			wantIn: []string{"↑ next:", "gk push --from main"},
		},
		{
			name:   "unrelated line falls through unchanged",
			in:     "some other hint line",
			wantIn: []string{"some other hint line"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stylizeHintLine(tc.in)
			for _, want := range tc.wantIn {
				if !strings.Contains(got, want) {
					t.Errorf("stylizeHintLine(%q) = %q; missing %q", tc.in, got, want)
				}
			}
		})
	}
}

func TestCleanMergePlanSummaryRemovesMarkdownArtifacts(t *testing.T) {
	got := cleanMergePlanSummary(">\n\n# Merge Plan\n\n## Risk\n```bash\nmake test\n```\nNEXT\n")
	if strings.Contains(got, ">") {
		t.Fatalf("summary still contains prompt marker: %q", got)
	}
	if strings.Contains(got, "```") {
		t.Fatalf("summary still contains code fences: %q", got)
	}
	if !strings.Contains(got, "Merge Plan") || !strings.Contains(got, "Risk") {
		t.Fatalf("summary lost headings: %q", got)
	}
}

func TestMergeArgs(t *testing.T) {
	tests := []struct {
		name  string
		flags mergeFlags
		want  string
	}{
		{name: "default", want: "merge --no-edit main"},
		{name: "ff only", flags: mergeFlags{ffOnly: true}, want: "merge --ff-only --no-edit main"},
		{name: "no commit", flags: mergeFlags{noCommit: true}, want: "merge --no-commit main"},
		{name: "squash", flags: mergeFlags{squash: true}, want: "merge --squash main"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(mergeArgs("main", tc.flags), " "); got != tc.want {
				t.Fatalf("mergeArgs = %q, want %q", got, tc.want)
			}
		})
	}
}

type mergeNonSummarizer struct {
	name string
}

func (m mergeNonSummarizer) Name() string                { return m.name }
func (m mergeNonSummarizer) Locality() provider.Locality { return provider.LocalityLocal }
func (m mergeNonSummarizer) Available(_ context.Context) error {
	return nil
}
func (m mergeNonSummarizer) Classify(_ context.Context, _ provider.ClassifyInput) (provider.ClassifyResult, error) {
	return provider.ClassifyResult{}, nil
}
func (m mergeNonSummarizer) Compose(_ context.Context, _ provider.ComposeInput) (provider.ComposeResult, error) {
	return provider.ComposeResult{}, nil
}

type sequenceRunner struct {
	*git.FakeRunner
	sequence map[string][]git.FakeResponse
}

func (s *sequenceRunner) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	key := strings.Join(args, " ")
	if seq := s.sequence[key]; len(seq) > 0 {
		resp := seq[0]
		s.sequence[key] = seq[1:]
		s.Calls = append(s.Calls, git.FakeCall{Args: append([]string(nil), args...)})
		if resp.ExitCode != 0 {
			return []byte(resp.Stdout), []byte(resp.Stderr), &git.ExitError{Code: resp.ExitCode, Args: args, Stderr: resp.Stderr}
		}
		return []byte(resp.Stdout), []byte(resp.Stderr), resp.Err
	}
	return s.FakeRunner.Run(ctx, args...)
}

// The cleanup nudge used to fire on "fully merged" alone, so promoting
// develop into main suggested deleting develop — a branch the user had
// listed as protected. Being merged is necessary, not sufficient.
func TestMergeSourceCleanable_SkipsProtectedSource(t *testing.T) {
	cfg := &config.Config{BaseBranch: "main"}
	cfg.Branch.Protected = []string{"main", "develop"}

	cases := []struct {
		name             string
		source, receiver string
		want             bool
	}{
		{"ordinary feature branch", "feat/x", "main", true},
		{"protected source", "develop", "main", false},
		{"base branch as source", "main", "release", false},
		{"source equals receiver", "main", "main", false},
		{"empty source", "", "main", false},
	}
	for _, c := range cases {
		if got := mergeSourceCleanable(cfg, c.source, c.receiver); got != c.want {
			t.Errorf("%s: mergeSourceCleanable(%q → %q) = %v, want %v",
				c.name, c.source, c.receiver, got, c.want)
		}
	}
}

// A repo with no configured policy still gets the nudge for ordinary
// branches — the filter must not fail closed on a nil config.
func TestMergeSourceCleanable_NilConfigStillOffers(t *testing.T) {
	if !mergeSourceCleanable(nil, "feat/x", "main") {
		t.Error("nil cfg should not suppress the cleanup hint")
	}
}

type mergeEnvelopeForTest struct {
	State  string          `json:"state"`
	OK     bool            `json:"ok"`
	Result mergeResultJSON `json:"result"`
}

func decodeMergeEnvelope(t *testing.T, out []byte) mergeEnvelopeForTest {
	t.Helper()
	var env mergeEnvelopeForTest
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatalf("stdout is not an agent envelope (%v):\n%q", err, out)
	}
	if env.State != envStateOK || !env.OK {
		t.Fatalf("want state=ok ok=true, got %+v", env)
	}
	return env
}

func mergeCoreRunner(preHEAD, postHEAD string) git.Runner {
	return &sequenceRunner{
		FakeRunner: &git.FakeRunner{Responses: map[string]git.FakeResponse{
			"rev-parse --verify main^{commit}": {Stdout: "abc123\n"},
			"symbolic-ref --short HEAD":        {Stdout: "work\n"},
			"merge-base HEAD main":             {Stdout: "abc123\n"},
			"merge-tree --write-tree --no-messages --name-only --merge-base abc123 HEAD main": {Stdout: "tree123\n"},
			"merge --no-edit main": {Stdout: "Already up to date.\n"},
		}},
		sequence: map[string][]git.FakeResponse{
			"rev-parse HEAD": {{Stdout: preHEAD + "\n"}, {Stdout: postHEAD + "\n"}},
		},
	}
}

// An integrator merging a base the branch already contains must still get a
// parseable result on stdout — an empty stdout reads as a protocol failure.
func TestRunMergeAndEmit_AlreadyUpToDateEmitsEnvelope(t *testing.T) {
	withAgentMode(t, true)
	var out, errOut bytes.Buffer

	err := runMergeAndEmit(context.Background(), mergeDeps{
		Runner: mergeCoreRunner("abc123", "abc123"),
		Out:    &out,
		ErrOut: &errOut,
	}, []string{"main"}, mergeFlags{noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeAndEmit: %v", err)
	}
	env := decodeMergeEnvelope(t, out.Bytes())
	want := mergeResultJSON{Schema: 1, Result: mergeResultUpToDate, Noop: true, Receiver: "work", Source: "main", Pre: "abc123", Post: "abc123", HeadOID: "abc123"}
	if !reflect.DeepEqual(env.Result, want) {
		t.Fatalf("result = %+v, want %+v", env.Result, want)
	}
	if !strings.Contains(errOut.String(), "work already contains main") {
		t.Fatalf("human summary must stay on stderr, got:\n%s", errOut.String())
	}
}

func TestRunMergeAndEmit_RealMergeIsNotNoop(t *testing.T) {
	withAgentMode(t, true)
	var out bytes.Buffer

	err := runMergeAndEmit(context.Background(), mergeDeps{
		Runner: mergeCoreRunner("old1234", "new5678"),
		Out:    &out,
		ErrOut: &bytes.Buffer{},
	}, []string{"main"}, mergeFlags{noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeAndEmit: %v", err)
	}
	env := decodeMergeEnvelope(t, out.Bytes())
	if env.Result.Noop || env.Result.Result != mergeResultMerged || env.Result.HeadOID != "new5678" {
		t.Fatalf("want merged non-noop at new5678, got %+v", env.Result)
	}
}

// --no-commit leaves HEAD in place but stages the merge; that is work done,
// not a no-op.
func TestRunMergeAndEmit_NoCommitIsStagedNotNoop(t *testing.T) {
	withAgentMode(t, true)
	var out bytes.Buffer
	runner := mergeCoreRunner("abc123", "abc123").(*sequenceRunner)
	runner.Responses["merge --no-commit main"] = git.FakeResponse{Stdout: "Automatic merge went well\n"}

	err := runMergeAndEmit(context.Background(), mergeDeps{
		Runner: runner,
		Out:    &out,
		ErrOut: &bytes.Buffer{},
	}, []string{"main"}, mergeFlags{noAI: true, noCommit: true}, nil)
	if err != nil {
		t.Fatalf("runMergeAndEmit: %v", err)
	}
	env := decodeMergeEnvelope(t, out.Bytes())
	if env.Result.Noop || env.Result.Result != mergeResultStaged {
		t.Fatalf("want staged non-noop, got %+v", env.Result)
	}
}

func TestRunMergeAndEmit_IntoNoopsEmitEnvelope(t *testing.T) {
	withAgentMode(t, true)
	cases := map[string]map[string]git.FakeResponse{
		"worktree": {
			"symbolic-ref --short HEAD":                   {Stdout: "ship\n"},
			"worktree list --porcelain":                   {Stdout: "worktree /repo/main\nHEAD abc123\nbranch refs/heads/main\n"},
			"merge-base --is-ancestor ship main":          {Stdout: ""},
			"rev-parse --verify refs/heads/main^{commit}": {Stdout: "aaa1111\n"},
		},
		"bare": {
			"symbolic-ref --short HEAD":                   {Stdout: "ship\n"},
			"worktree list --porcelain":                   {Stdout: "worktree /repo/ship\nHEAD def456\nbranch refs/heads/ship\n"},
			"rev-parse --verify refs/heads/main^{commit}": {Stdout: "aaa1111\n"},
			"rev-parse --verify ship^{commit}":            {Stdout: "bbb2222\n"},
			"merge-base main ship":                        {Stdout: "bbb2222\n"},
		},
	}
	for name, responses := range cases {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := runMergeAndEmit(context.Background(), mergeDeps{
				Runner: &git.FakeRunner{Responses: responses},
				Out:    &out,
				ErrOut: &bytes.Buffer{},
			}, nil, mergeFlags{into: "main", noAI: true}, func(path string) git.Runner {
				t.Fatalf("no-op must not route into receiver worktree %q", path)
				return nil
			})
			if err != nil {
				t.Fatalf("runMergeAndEmit: %v", err)
			}
			env := decodeMergeEnvelope(t, out.Bytes())
			if !env.Result.Noop || env.Result.Receiver != "main" || env.Result.Source != "ship" || env.Result.HeadOID != "aaa1111" {
				t.Fatalf("want noop main<-ship at aaa1111, got %+v", env.Result)
			}
		})
	}
}

func TestRunMergeAndEmit_NoJSONLeavesStdoutEmpty(t *testing.T) {
	withAgentMode(t, false)
	var out bytes.Buffer

	err := runMergeAndEmit(context.Background(), mergeDeps{
		Runner: mergeCoreRunner("abc123", "abc123"),
		Out:    &out,
		ErrOut: &bytes.Buffer{},
	}, []string{"main"}, mergeFlags{noAI: true}, nil)
	if err != nil {
		t.Fatalf("runMergeAndEmit: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("human mode must not write to stdout, got:\n%s", out.String())
	}
}

// Before the merge starts there are no conflict markers, so `gk resolve` has
// nothing to work on; the verdict must point at the step that starts the merge.
func TestMergeVerdictConflictPointsAtSkipPrecheck(t *testing.T) {
	for name, got := range map[string]string{
		"plain": plainVerdict("", 2),
		"color": colorVerdict("", 2),
	} {
		if strings.Contains(got, "gk resolve") || !strings.Contains(got, "--skip-precheck") {
			t.Errorf("%s verdict = %q, want the --skip-precheck step", name, got)
		}
	}
}
