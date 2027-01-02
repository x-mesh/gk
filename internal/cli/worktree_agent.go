package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/x-mesh/gk/internal/branchclean"
	"github.com/x-mesh/gk/internal/branchparent"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
	"github.com/x-mesh/gk/internal/gitstate"
	"github.com/x-mesh/gk/internal/ui"
)

type worktreeAcquireJSON struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Parent  string `json:"parent,omitempty"`
	Created bool   `json:"created"`
	Reused  bool   `json:"reused"`
	Init    string `json:"init,omitempty"`
}

type worktreeFinishJSON struct {
	Mode          string                  `json:"mode"`
	Branch        string                  `json:"branch"`
	To            string                  `json:"to"`
	Path          string                  `json:"path"`
	Cleanup       bool                    `json:"cleanup"`
	Removed       bool                    `json:"removed"`
	DeleteBranch  bool                    `json:"delete_branch,omitempty"`
	BranchDeleted bool                    `json:"branch_deleted,omitempty"`
	DryRun        bool                    `json:"dry_run,omitempty"`
	Gate          *worktreeGateResultJSON `json:"gate,omitempty"`
}

// agentState surfaces the envelope state "paused" when the after gate failed:
// the merge succeeded but the finish is suspended awaiting an accept/revert
// decision, so a parent agent branches on state and reads Gate.recover for the
// resume/abort pair. Any other outcome stays "ok" (before-gate failure and a
// live lock take the error path via WithBlocked instead).
func (r worktreeFinishJSON) agentState() string {
	if r.Gate != nil && r.Gate.Paused {
		return envStatePaused
	}
	return ""
}

type worktreeCleanupJSON struct {
	DryRun bool `json:"dry_run"`
	// GlobalFallback marks a report that covers every project because the
	// command ran outside a repository without -g.
	GlobalFallback bool                   `json:"global_fallback,omitempty"`
	Candidates     []worktreeCleanupEntry `json:"candidates"`
	Removed        []worktreeCleanupEntry `json:"removed,omitempty"`
	Skipped        []worktreeCleanupEntry `json:"skipped,omitempty"`
	Failed         []worktreeCleanupEntry `json:"failed,omitempty"`
}

// cleanupAction is what applying a cleanup row does. Only
// cleanupActionRemoveDeleteBranch deletes the branch.
type cleanupAction string

const (
	cleanupActionRemove             cleanupAction = "remove-worktree"
	cleanupActionRemoveDeleteBranch cleanupAction = "remove-worktree-delete-branch"
	cleanupActionPruneRecord        cleanupAction = "prune-record"
)

// cleanupReason is one entry of worktreeCleanupEntry.Reasons. A kept row
// also records its skip reason as the verdict.
type cleanupReason string

const (
	reasonCurrent             cleanupReason = "current"
	reasonBare                cleanupReason = "bare"
	reasonDetached            cleanupReason = "detached"
	reasonDetachedReachable   cleanupReason = "detached-reachable"
	reasonDetachedUnreachable cleanupReason = "detached-unreachable"
	reasonInProgress          cleanupReason = "in-progress"
	reasonNoBranch            cleanupReason = "no-branch"
	reasonProtected           cleanupReason = "protected"
	reasonLockedLive          cleanupReason = "locked-live"
	reasonLockedStale         cleanupReason = "locked-stale"
	reasonPrunable            cleanupReason = "prunable"
	reasonDirtyDiscard        cleanupReason = "dirty-discard"
	reasonDisposableUntracked cleanupReason = "disposable-untracked"
	reasonDirty               cleanupReason = "dirty"
	reasonStatusUnreadable    cleanupReason = "status-unreadable"
	reasonClean               cleanupReason = "clean"
	reasonUnstarted           cleanupReason = "unstarted"
	reasonStale               cleanupReason = "stale"
	reasonFresh               cleanupReason = "fresh"
	reasonAgeUnknown          cleanupReason = "age-unknown"
	reasonNoMergeTarget       cleanupReason = "no-merge-target"
	reasonTargetIsSelf        cleanupReason = "target-is-self"
	reasonMerged              cleanupReason = "merged"
	reasonSquashMerged        cleanupReason = "squash-merged"
	reasonUnmerged            cleanupReason = "unmerged"
	reasonPRBase              cleanupReason = "pr-base"
	reasonPRUnchecked         cleanupReason = "pr-unchecked"
	reasonPRUnverified        cleanupReason = "pr-unverified"
	reasonRepoUnreadable      cleanupReason = "repo-unreadable"
)

// worktreeCleanupOpts carries cleanup's classification flags so callers
// without those flags (gk worktree list) classify with the same rules.
type worktreeCleanupOpts struct {
	merged         bool
	deleteBranches bool
	// deleteBranchesFromConfig makes each repository's
	// worktree.cleanup.delete_branches decide deleteBranches. gk worktree
	// cleanup sets it when neither --delete-branches nor --keep-branches
	// was given.
	deleteBranchesFromConfig bool
	forceStaleLocks          bool
	discardDirty             bool
	// detached lets a detached worktree become a candidate when a branch,
	// tag, or remote-tracking ref holds its HEAD commit.
	detached bool
	stale    time.Duration
	// scanned holds the per-path status gk worktree list already ran, so a
	// list classifies without a second git status per worktree.
	scanned map[string]worktreeListStatus
	// prSource opens a merged-PR lookup for one repository. Only gk worktree
	// cleanup sets it, so gk worktree list never calls GitHub.
	prSource prSourceFunc
	// prBases, prErr and prRemote are prSource's result for the repository
	// being classified, filled in by collectWorktreeCleanup.
	prBases  prBaseLookup
	prErr    error
	prRemote string
}

// prBaseLookup returns the base branches of branch's merged pull requests.
type prBaseLookup func(ctx context.Context, branch string) ([]string, error)

type prSourceFunc func(ctx context.Context, runner git.Runner, cfg *config.Config) (prBaseLookup, error)

// githubPRSource reads merged pull requests from GitHub. The token is
// resolved once per run; the owner/repo slug once per repository.
func githubPRSource() prSourceFunc {
	ctx, cancel := context.WithTimeout(context.Background(), prLookupTimeout)
	defer cancel()
	token, tokenErr := ghapi.ResolveToken(ctx)
	client := &ghapi.Client{Token: token}
	return func(ctx context.Context, runner git.Runner, cfg *config.Config) (prBaseLookup, error) {
		var c config.Config
		if cfg != nil {
			c = *cfg
		}
		owner, repo, err := currentRepoSlug(ctx, c, runner)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, branch string) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, prLookupTimeout)
			defer cancel()
			bases, err := client.MergedPRBases(ctx, owner, repo, owner+":"+branch)
			if err != nil && tokenErr != nil {
				return bases, fmt.Errorf("%w (%v)", err, tokenErr)
			}
			return bases, err
		}, nil
	}
}

// prLookupTimeout bounds one merged-PR request so an unreachable GitHub
// cannot stall cleanup; a timeout keeps the worktree as unmerged.
const prLookupTimeout = 10 * time.Second

type worktreeCleanupEntry struct {
	Path          string            `json:"path"`
	Project       string            `json:"project,omitempty"`
	Branch        string            `json:"branch,omitempty"`
	Head          string            `json:"head,omitempty"`
	Target        string            `json:"target,omitempty"`
	Action        cleanupAction     `json:"action,omitempty"`
	Reasons       []string          `json:"reasons,omitempty"`
	Age           string            `json:"age,omitempty"`
	Dirty         *contextDirtyJSON `json:"dirty,omitempty"`
	Untracked     []string          `json:"untracked,omitempty"`
	Disposable    []string          `json:"disposable,omitempty"`
	Locked        bool              `json:"locked,omitempty"`
	BranchDeleted bool              `json:"branch_deleted,omitempty"`
	Error         string            `json:"error,omitempty"`

	// verdict is the reason a kept row was skipped. The JSON keeps reporting
	// it as the last entry of Reasons.
	verdict cleanupReason
}

func (e *worktreeCleanupEntry) note(r cleanupReason) {
	e.Reasons = append(e.Reasons, string(r))
}

func newWorktreeAcquireCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "acquire <branch>",
		Short: "Create or reuse an initialized worktree and print its path",
		Long: `Create or reuse a managed worktree for <branch> and return the path.

This is the agent-friendly setup command: if the branch already has a
worktree, gk reuses it; otherwise gk creates one under the managed worktree
base, records gk-parent metadata for newly created branches, and runs
worktree.init by default. Pass --no-init to skip bootstrap.`,
		Args: cobra.ExactArgs(1),
		RunE: runWorktreeAcquire,
	}
	c.Flags().String("from", "", "base ref when creating a new branch (default: HEAD)")
	c.Flags().Bool("init", true, "run worktree init after create/reuse")
	c.Flags().Bool("no-init", false, "skip worktree init")
	return c
}

func runWorktreeAcquire(cmd *cobra.Command, args []string) error {
	ref := args[0]
	runner := &git.ExecRunner{Dir: RepoFlag()}
	ctx := cmd.Context()
	cfg, _ := config.Load(cmd.Flags())
	jsonMode := JSONOut()
	w := cmd.OutOrStdout()

	path, created, createdBranch, initStatus, err := ensureRunWorktree(ctx, cmd, runner, cfg, ref, jsonMode, w)
	if err != nil {
		return err
	}
	res := worktreeAcquireJSON{
		Path: path, Branch: ref, Created: created, Reused: !created, Init: initStatus,
	}
	if createdBranch {
		from, _ := cmd.Flags().GetString("from")
		res.Parent = predictWorktreeParent(ctx, runner, from)
	}
	if jsonMode {
		return emitAgentResult(w, res)
	}
	fmt.Fprintf(w, "worktree ready: %s (%s", path, ref)
	if created {
		fmt.Fprint(w, ", created")
	} else {
		fmt.Fprint(w, ", reused")
	}
	if initStatus != "" {
		fmt.Fprintf(w, ", init %s", initStatus)
	}
	fmt.Fprintln(w, ")")
	return nil
}

func newWorktreeFinishCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "finish",
		Short: "Commit and merge this worktree's branch into its parent/base",
		Long: `Finish the current worktree branch.

By default this runs the local path: gk promote (commit, then merge one hop
into the branch's gk-parent or base) without pushing. Pass --push to use
gk land --to <target> instead. With --cleanup, the linked worktree is removed
after a successful finish; --delete-branch also deletes the finished branch
after the worktree is removed.`,
		Args: cobra.NoArgs,
		RunE: runWorktreeFinish,
	}
	c.Flags().String("to", "parent", "integration target: parent, base, or a branch")
	c.Flags().Bool("push", false, "use gk land --to <target> instead of local gk promote")
	c.Flags().Bool("cleanup", false, "remove the current linked worktree after a successful finish")
	c.Flags().Bool("delete-branch", false, "after --cleanup, delete the finished branch with git branch -d")
	c.Flags().Bool("autostash", false, "pass --autostash to promote/land for dirty receiver worktrees")
	c.Flags().String("gate", "", "quality-gate command template run against the merge patch (e.g. \"xm panel {patch} --json\"); whitespace-tokenized, no shell")
	c.Flags().StringArray("gate-arg", nil, "gate command as explicit argv tokens (repeatable); the canonical alternative to --gate for precise quoting")
	c.Flags().Bool("panel-review", false, "alias for --gate \"xm panel {patch} --json\"")
	c.Flags().String("gate-phase", "before", "when to run the gate: before, after, or both")
	c.Flags().Duration("gate-timeout", 0, "kill the gate command after this duration (e.g. 10m); 0 = no timeout")
	c.Flags().Bool("gate-keep-patch", false, "keep the temporary gate patch file instead of deleting it after the gate")
	c.Flags().Bool("resume-accept", false, "accept a prior after-gate pause: skip merge/gate and run cleanup only")
	return c
}

func runWorktreeFinish(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	runner := &git.ExecRunner{Dir: RepoFlag()}
	if err := ensureGitRepo(ctx, runner); err != nil {
		return err
	}
	cfg, _ := config.Load(cmd.Flags())
	jsonMode := JSONOut()

	branch, err := git.NewClient(runner).CurrentBranch(ctx)
	if err != nil {
		return fmt.Errorf("worktree finish: determine current branch: %w", err)
	}
	path := currentWorktreePath(ctx, runner)
	if path == "" {
		return fmt.Errorf("worktree finish: cannot determine current worktree path")
	}
	to, _ := cmd.Flags().GetString("to")
	push, _ := cmd.Flags().GetBool("push")
	cleanup, _ := cmd.Flags().GetBool("cleanup")
	deleteBranch, _ := cmd.Flags().GetBool("delete-branch")
	autostash, _ := cmd.Flags().GetBool("autostash")
	resumeAccept, _ := cmd.Flags().GetBool("resume-accept")
	if deleteBranch && !cleanup {
		return fmt.Errorf("worktree finish: --delete-branch requires --cleanup")
	}

	gateStr, _ := cmd.Flags().GetString("gate")
	gateArgs, _ := cmd.Flags().GetStringArray("gate-arg")
	panelReview, _ := cmd.Flags().GetBool("panel-review")
	gatePhase, _ := cmd.Flags().GetString("gate-phase")
	gateTimeout, _ := cmd.Flags().GetDuration("gate-timeout")
	gateKeepPatch, _ := cmd.Flags().GetBool("gate-keep-patch")
	gate, gerr := parseGateSpec(gateStr, gateArgs, panelReview, gatePhase, gateTimeout, gateKeepPatch)
	if gerr != nil {
		return gerr
	}
	// An after gate reviews the integration AFTER it lands, but --push (land)
	// publishes the target before the gate runs — a failing after gate could
	// then only be undone with a force-push, which the paused abort does not do.
	// Reject the combination so the gate is not silently defeated.
	if gate != nil && push && gate.runsAfter() {
		return fmt.Errorf("worktree finish: --gate-phase %s cannot combine with --push (the after gate reviews an integration that --push already published; gate before push, or drop --push)", gate.phase)
	}

	mode, childArgs, effectiveTo, err := finishChildArgs(ctx, runner, cfg, to, push, autostash)
	if err != nil {
		return err
	}
	res := worktreeFinishJSON{
		Mode: mode, Branch: branch, To: effectiveTo, Path: path,
		Cleanup: cleanup, DeleteBranch: deleteBranch,
	}

	// --resume-accept resumes a prior run whose after gate merged then paused:
	// accepting skips the merge/gate entirely and performs only the held-back
	// cleanup, so the operator moves forward without re-merging.
	if resumeAccept {
		res.Mode = "resume-accept"
		if cleanup {
			// Data-loss guard: cleanup removes the worktree (and optionally deletes
			// the branch), which is only safe if a prior run already merged the
			// branch into its target. Without a completed merge there is nothing to
			// accept — refuse rather than silently discard unmerged work.
			acceptTarget, terr := resolveGateTarget(ctx, runner, cfg, effectiveTo, branch)
			if terr != nil {
				return terr
			}
			if !isAncestor(ctx, runner, branch, acceptTarget) {
				return WithBlocked(
					fmt.Errorf("worktree finish: --resume-accept but %q is not merged into %q", branch, acceptTarget),
					"worktree_resume_not_merged",
					"nothing to accept — run the gated finish first, or drop --resume-accept",
				)
			}
			res.To = acceptTarget
			if cerr := finishCleanup(ctx, runner, cfg, &res, path, branch, deleteBranch); cerr != nil {
				return cerr
			}
		}
		return finishEmitOK(cmd, res)
	}

	if DryRun() {
		res.DryRun = true
		if jsonMode {
			return emitAgentResult(cmd.OutOrStdout(), res)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "would run: gk %s\n", strings.Join(childArgs, " "))
		if gate != nil {
			fmt.Fprintf(cmd.OutOrStdout(), "would run gate (%s): %s\n", gate.phase, gate.commandTemplate())
		}
		if cleanup {
			fmt.Fprintf(cmd.OutOrStdout(), "would remove worktree %s\n", path)
		}
		return nil
	}

	gkPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("worktree finish: locate gk binary: %w", err)
	}

	if gate == nil {
		// Unchanged (gate-free) path: byte-identical to pre-gate behavior.
		if err := landRunChild(ctx, gkPath, path, jsonMode, childArgs...); err != nil {
			return fmt.Errorf("worktree finish: %s failed: %w", mode, err)
		}
	} else {
		gateTarget, terr := resolveGateTarget(ctx, runner, cfg, effectiveTo, branch)
		if terr != nil {
			return terr
		}
		res.To = gateTarget
		gateRes, eerr := executeGatedFinish(ctx, runner, gate, gkPath, path, branch, gateTarget, mode, jsonMode, cleanup, deleteBranch, childArgs)
		if gateRes != nil {
			res.Gate = gateRes
		}
		if eerr != nil {
			return eerr
		}
		if gateRes != nil && gateRes.Paused {
			// After gate failed: the merge stands, cleanup is held. Emit the
			// paused contract (result carries gate.recover[]) and exit 3.
			if jsonMode {
				_ = emitAgentResult(cmd.OutOrStdout(), res)
			} else {
				renderFinishPaused(cmd, res)
			}
			return pausedExitIf(res)
		}
	}

	if cleanup {
		if cerr := finishCleanup(ctx, runner, cfg, &res, path, branch, deleteBranch); cerr != nil {
			return cerr
		}
	}
	return finishEmitOK(cmd, res)
}

func finishChildArgs(ctx context.Context, runner git.Runner, cfg *config.Config, to string, push, autostash bool) (mode string, args []string, effectiveTo string, err error) {
	to = strings.TrimSpace(to)
	if to == "" {
		to = "parent"
	}
	if push {
		args = []string{"land", "--to", to}
		if autostash {
			args = append(args, "--autostash")
		}
		// Report the resolved branch name for "base" so result.to matches the
		// local promote path (which resolves it too); land still resolves the
		// keyword itself.
		effectiveTo = to
		if to == "base" {
			base := finishBaseBranch(ctx, runner, cfg)
			if base == "" {
				return "", nil, "", fmt.Errorf("worktree finish: cannot determine base branch")
			}
			effectiveTo = base
		}
		return "land", args, effectiveTo, nil
	}

	args = []string{"promote"}
	effectiveTo = to
	switch to {
	case "parent":
		// Bare promote means one hop to gk-parent, falling back to base.
	case "base":
		base := finishBaseBranch(ctx, runner, cfg)
		if base == "" {
			return "", nil, "", fmt.Errorf("worktree finish: cannot determine base branch")
		}
		effectiveTo = base
		args = append(args, base)
	default:
		args = append(args, to)
	}
	if autostash {
		args = append(args, "--autostash")
	}
	return "promote", args, effectiveTo, nil
}

func finishBaseBranch(ctx context.Context, runner git.Runner, cfg *config.Config) string {
	if cfg != nil && cfg.BaseBranch != "" {
		return cfg.BaseBranch
	}
	remote := "origin"
	if cfg != nil && cfg.Remote != "" {
		remote = cfg.Remote
	}
	if base, err := git.NewClient(runner).DefaultBranch(ctx, remote); err == nil && base != "" {
		return base
	}
	if r, ok := runner.(*git.ExecRunner); ok {
		return resolveDefaultBranchForWorktree(ctx, r)
	}
	return ""
}

func cleanupFinishedWorktree(ctx context.Context, runner *git.ExecRunner, cfg *config.Config, path, branch string, deleteBranch bool) (removed, branchDeleted bool, err error) {
	mainPath, mainErr := mainWorktreePath(ctx, runner)
	if mainErr != nil {
		return false, false, fmt.Errorf("worktree finish cleanup: locate main worktree: %w", mainErr)
	}
	if sameDir(mainPath, path) {
		return false, false, fmt.Errorf("worktree finish cleanup: refusing to remove the main worktree")
	}
	mainRunner := &git.ExecRunner{Dir: mainPath}
	if _, stderr, rerr := mainRunner.Run(ctx, "worktree", "remove", path); rerr != nil {
		return false, false, fmt.Errorf("worktree finish cleanup: remove %s: %s: %w", path, strings.TrimSpace(string(stderr)), rerr)
	}
	removed = true
	if deleteBranch {
		// -d, not -D: an unmerged branch must survive a finish. The
		// protected check is redundant with the caller's own skip list,
		// and deliberately so — this is the last gate before the delete.
		if derr := deleteBranchGuarded(ctx, mainRunner, cfg, branch, branchDeleteOpts{}); derr != nil {
			return removed, false, fmt.Errorf("worktree finish cleanup: %w", derr)
		}
		branchDeleted = true
	}
	return removed, branchDeleted, nil
}

func newWorktreeCleanupCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "cleanup",
		Short: "Remove safe, finished worktrees in bulk",
		Long: `Find gk worktrees that are safe to reclaim.

By default cleanup is a dry-run report. Pass -y to remove candidates. The
safe default skips the current worktree, dirty trees, live locks, protected
branches, detached/bare worktrees, and branches that are not merged into their
gk-parent or base. The report names the reason for every kept worktree.

Pass --detached to also remove a detached worktree when a branch, tag, or
remote-tracking ref holds its HEAD commit, so no commit is lost. A detached
HEAD that no ref holds is kept as detached-unreachable, and one with a git
operation in progress, such as a paused gk bisect, as in-progress. The dirty
and lock checks still apply, --merged does not, and with --stale the age is the last
time HEAD moved in that worktree.

A branch that never moved since it was created is kept as unstarted, even
though it counts as merged: its worktree is often a workspace that an agent
opened a moment ago. With --stale, cleanup removes an unstarted worktree
whose branch was created longer ago than the given age.

Pass -i to choose in a checkbox list instead of -y. The list shows every
worktree except the current and main ones. Each row shows the branch, the
size, the age of the last commit, and a state: the verdict of cleanup with
its numbers (unmerged ↑3), uncommitted changes, and whether the branch is
pushed. The box under the list describes the row under the cursor: its path,
the last commit message, when the branch was created, and the distance to its
parent or base. s changes the order: safe first, oldest commit, largest, and
name. The candidates are already checked. You can also check a
worktree that cleanup keeps. If it holds uncommitted changes, or a detached
HEAD that no branch or tag contains, cleanup shows what is lost and asks
again. The branch of a worktree that you check yourself is never deleted.
In gk worktree without a subcommand, x opens the same list.

A tree whose only change is untracked, regenerable files (package-lock.json,
yarn.lock, pnpm-lock.yaml, bun.lock, bun.lockb, .DS_Store) is not dirty:
cleanup deletes those files and removes the worktree. Any other untracked file,
or any tracked change, keeps the worktree.

If the directory of a worktree is already gone ([prunable] in gk worktree
list), only its registration in .git/worktrees is left. Cleanup removes that
registration even if the branch is not merged or not old enough, because no
file and no commit is lost. It never deletes the branch of such a worktree,
even with --delete-branches. The current worktree, detached worktrees (without
--detached), and protected branches stay excluded.

--delete-branches also deletes the local branch of each removed worktree.
Cleanup checks again that the work is in the branch's merge target before
it deletes the branch. Set worktree.cleanup.delete_branches: true to make
this the default. Then --keep-branches keeps the branches for one run. With
-g, the setting of each repository applies.

Outside a repository, cleanup works on every project under worktree.base, as
with -g, and a note says so. This applies to the report and to -y. -i needs a
repository.`,
		Args: cobra.NoArgs,
		RunE: runWorktreeCleanup,
	}
	c.Flags().Bool("merged", true, "only remove worktrees whose branch is merged into its parent/base (not applied to [prunable] registrations)")
	c.Flags().String("stale", "", "only remove worktrees whose branch tip is older than this age, e.g. 7d, 12h (not applied to [prunable] registrations)")
	c.Flags().Bool("detached", false, "also remove detached worktrees whose HEAD commit a branch, tag, or remote-tracking ref holds")
	c.Flags().Bool("delete-branches", false, "delete the local branch after removing its worktree (never for [prunable] registrations); default from worktree.cleanup.delete_branches")
	c.Flags().Bool("keep-branches", false, "keep the local branch of each removed worktree, even when worktree.cleanup.delete_branches is true")
	c.MarkFlagsMutuallyExclusive("delete-branches", "keep-branches")
	c.Flags().BoolP("yes", "y", false, "perform removals; without this, cleanup only reports candidates")
	c.Flags().BoolP("interactive", "i", false, "choose the worktrees to remove in a checkbox list that shows each one's size (needs a terminal)")
	c.Flags().Bool("force-stale-locks", false, "unlock and remove worktrees whose lock holder is no longer running")
	c.Flags().Bool("discard-dirty", false, "allow removal of dirty worktrees with git worktree remove --force (destructive)")
	c.Flags().BoolP("global", "g", false, "clean gk-managed worktrees of every project under worktree.base; runs outside a repository")
	return c
}

func runWorktreeCleanup(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	runner := &git.ExecRunner{Dir: RepoFlag()}
	global, _ := cmd.Flags().GetBool("global")
	yes, _ := cmd.Flags().GetBool("yes")
	dryRun := DryRun() || !yes
	interactive, _ := cmd.Flags().GetBool("interactive")
	globalFallback := false
	if !global {
		if err := ensureGitRepo(ctx, runner); err != nil {
			if interactive || !cleanupOutsideAnyRepo(cmd, err) {
				return err
			}
			// Outside a repository the global scope is the only meaning the
			// command can have, and -y removes only rows that pass the same
			// per-worktree gates as inside one, so both modes fall back.
			global = true
			globalFallback = true
		}
	}
	cfg, _ := config.Load(cmd.Flags())
	staleRaw, _ := cmd.Flags().GetString("stale")
	stale, err := parseWorktreeStale(staleRaw)
	if err != nil {
		return err
	}
	opts := worktreeCleanupOpts{stale: stale}
	opts.merged, _ = cmd.Flags().GetBool("merged")
	opts.deleteBranches, _ = cmd.Flags().GetBool("delete-branches")
	opts.detached, _ = cmd.Flags().GetBool("detached")
	keepBranches, _ := cmd.Flags().GetBool("keep-branches")
	opts.deleteBranchesFromConfig = !cmd.Flags().Changed("delete-branches") && !keepBranches
	opts.forceStaleLocks, _ = cmd.Flags().GetBool("force-stale-locks")
	opts.discardDirty, _ = cmd.Flags().GetBool("discard-dirty")
	if opts.merged {
		opts.prSource = githubPRSource()
	}

	if interactive {
		switch {
		case global:
			return fmt.Errorf("worktree cleanup: -i works on one repository; run it without --global inside that repository")
		case yes:
			return fmt.Errorf("worktree cleanup: -i and -y cannot be combined; -i asks which worktrees to remove, -y removes every candidate")
		case !promptAllowed():
			return fmt.Errorf("worktree cleanup: -i needs an interactive terminal; run gk worktree cleanup --json for a machine-readable report")
		}
		return runWorktreeCleanupSelect(ctx, cmd.OutOrStdout(), runner, cfg, opts, currentWorktreePath(ctx, runner))
	}

	// Printed before the scan so that, with -y, the scope is on screen before
	// the first removal.
	if globalFallback && !JSONOut() {
		verb := "reporting"
		if !dryRun {
			verb = "cleaning"
		}
		printNote(cmd.ErrOrStderr(), "not inside a git repository — "+verb+" gk-managed worktrees of every project (same as -g)")
	}

	var report worktreeCleanupJSON
	if global {
		report, err = runGlobalWorktreeCleanup(ctx, cmd, cfg, currentWorktreePath(ctx, runner), opts, dryRun)
		if err != nil {
			return err
		}
	} else {
		stop := startCleanupSpinner(func() string { return "checking worktrees" })
		report, err = collectWorktreeCleanup(ctx, runner, cfg, opts, "", currentWorktreePath(ctx, runner))
		stop()
		if err != nil {
			return err
		}
		if !dryRun {
			report.Removed, report.Failed = applyWorktreeCleanup(ctx, cleanupProgress(cmd), runner, report.Candidates, opts)
		}
	}
	report.DryRun = dryRun
	report.GlobalFallback = globalFallback
	if JSONOut() {
		return emitAgentResult(cmd.OutOrStdout(), report)
	}
	renderWorktreeCleanup(cmd.OutOrStdout(), report)
	return nil
}

// runGlobalWorktreeCleanup runs the per-repository cleanup for every
// repository that owns a directory under worktree.base. Repositories are keyed
// by their main worktree because two clones with the same basename share one
// project directory. Only worktrees under base are considered.
func runGlobalWorktreeCleanup(ctx context.Context, cmd *cobra.Command, cfg *config.Config, current string, opts worktreeCleanupOpts, dryRun bool) (worktreeCleanupJSON, error) {
	report := worktreeCleanupJSON{
		Candidates: []worktreeCleanupEntry{},
		Skipped:    []worktreeCleanupEntry{},
	}
	base := ""
	if cfg != nil {
		base = expandHome(cfg.Worktree.Base)
	}
	if base == "" {
		base = expandHome("~/.gk/worktree")
	}
	roots, err := managedWorktreeRoots(base)
	if err != nil {
		return report, fmt.Errorf("worktree cleanup: scan worktree base %q: %w", base, err)
	}
	base = resolvePath(base)
	tag := func(rows []worktreeCleanupEntry) []worktreeCleanupEntry {
		for i := range rows {
			rows[i].Project = managedProjectOf(base, rows[i].Path)
		}
		return rows
	}

	// Collection runs to completion before any removal: the spinner owns
	// stderr while it runs, and removal progress must not interleave with it.
	type repoPlan struct {
		runner     *git.ExecRunner
		candidates []worktreeCleanupEntry
	}
	var plans []repoPlan
	var checked atomic.Int32
	var checking atomic.Value
	checking.Store("")
	stop := startCleanupSpinner(func() string {
		return fmt.Sprintf("checking worktrees %d/%d %s", checked.Load(), len(roots), checking.Load())
	})
	defer stop()

	seen := map[string]bool{}
	for _, root := range roots {
		checking.Store(root.Project)
		checked.Add(1)
		main, err := mainWorktreePath(ctx, &git.ExecRunner{Dir: root.Path})
		if err != nil {
			report.Skipped = append(report.Skipped, worktreeCleanupEntry{
				Path: root.Path, Project: root.Project, Reasons: []string{string(reasonRepoUnreadable)}, verdict: reasonRepoUnreadable, Error: err.Error(),
			})
			continue
		}
		main = resolvePath(main)
		if seen[main] {
			continue
		}
		seen[main] = true

		runner := &git.ExecRunner{Dir: main}
		// Load the repository's own .gk.yaml so its protected branches and
		// base branch decide what is safe, not the caller's cwd config.
		repoFlags := pflag.NewFlagSet("worktree-cleanup-global", pflag.ContinueOnError)
		repoFlags.String("repo", main, "")
		repoCfg, _ := config.Load(repoFlags)
		sub, err := collectWorktreeCleanup(ctx, runner, repoCfg, opts, base, current)
		if err != nil {
			report.Skipped = append(report.Skipped, worktreeCleanupEntry{
				Path: main, Project: root.Project, Reasons: []string{string(reasonRepoUnreadable)}, verdict: reasonRepoUnreadable, Error: err.Error(),
			})
			continue
		}
		report.Candidates = append(report.Candidates, tag(sub.Candidates)...)
		report.Skipped = append(report.Skipped, tag(sub.Skipped)...)
		plans = append(plans, repoPlan{runner: runner, candidates: sub.Candidates})
	}
	stop()
	if !dryRun {
		for _, p := range plans {
			removed, failed := applyWorktreeCleanup(ctx, cleanupProgress(cmd), p.runner, p.candidates, opts)
			report.Removed = append(report.Removed, removed...)
			report.Failed = append(report.Failed, failed...)
		}
	}
	return report, nil
}

func resolvePath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// collectWorktreeCleanup classifies the runner repository's worktrees. A
// non-empty within limits the scan to worktrees under that directory; current
// is the worktree the caller runs in, which is never removed.
func collectWorktreeCleanup(ctx context.Context, runner *git.ExecRunner, cfg *config.Config, opts worktreeCleanupOpts, within, current string) (worktreeCleanupJSON, error) {
	out, stderr, err := runner.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return worktreeCleanupJSON{}, fmt.Errorf("worktree cleanup: list: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	entries := parseWorktreePorcelain(string(out))
	meta := loadWorktreeBranchMeta(ctx, runner, nil)
	if opts.deleteBranchesFromConfig && cfg != nil {
		opts.deleteBranches = cfg.Worktree.Cleanup.DeleteBranches
	}

	protected := map[string]bool{}
	if cfg != nil {
		for _, p := range cfg.Branch.Protected {
			protected[p] = true
		}
		if cfg.BaseBranch != "" {
			protected[cfg.BaseBranch] = true
		}
	}

	// finishBaseBranch is loop-invariant (it depends only on cfg/runner), so
	// resolve it once here rather than per worktree inside cleanupMergeTarget.
	var mergeBase string
	if opts.merged {
		mergeBase = finishBaseBranch(ctx, runner, cfg)
		if opts.prSource != nil {
			opts.prBases, opts.prErr = opts.prSource(ctx, runner, cfg)
			opts.prRemote = "origin"
			if cfg != nil && cfg.Remote != "" {
				opts.prRemote = cfg.Remote
			}
		}
	}

	// Each verdict costs several sequential git calls (parent config, merge
	// base, squash check, git status), so classify statusScanWorkers
	// worktrees at a time like the list's status scan; the report keeps the
	// porcelain order.
	var scope []WorktreeEntry
	for _, e := range entries {
		if within != "" && !strings.HasPrefix(resolvePath(e.Path), within+string(filepath.Separator)) {
			continue
		}
		scope = append(scope, e)
	}
	rows := make([]worktreeCleanupEntry, len(scope))
	isCandidate := make([]bool, len(scope))
	sem := make(chan struct{}, min(runtime.NumCPU(), statusScanWorkers))
	var wg sync.WaitGroup
	for i, e := range scope {
		wg.Add(1)
		go func(i int, e WorktreeEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rows[i], isCandidate[i] = classifyCleanupEntry(ctx, runner, e, opts, protected, meta, mergeBase, current)
		}(i, e)
	}
	wg.Wait()

	report := worktreeCleanupJSON{
		Candidates: []worktreeCleanupEntry{},
		Skipped:    []worktreeCleanupEntry{},
	}
	for i, row := range rows {
		if isCandidate[i] {
			report.Candidates = append(report.Candidates, row)
		} else {
			report.Skipped = append(report.Skipped, row)
		}
	}
	return report, nil
}

// classifyCleanupEntry returns the report row for one worktree and whether
// cleanup removes it.
func classifyCleanupEntry(ctx context.Context, runner *git.ExecRunner, e WorktreeEntry, opts worktreeCleanupOpts, protected map[string]bool, meta map[string]worktreeBranchMeta, mergeBase, current string) (worktreeCleanupEntry, bool) {
	row := worktreeCleanupEntry{Path: e.Path, Branch: e.Branch, Locked: e.Locked}
	if e.Detached {
		row.Head = e.Head
	}
	skip := func(reason cleanupReason) (worktreeCleanupEntry, bool) {
		row.note(reason)
		row.verdict = reason
		return row, false
	}
	switch {
	case current != "" && sameDir(current, e.Path):
		return skip(reasonCurrent)
	case e.Bare:
		return skip(reasonBare)
	case e.Detached && !opts.detached:
		return skip(reasonDetached)
	case e.Detached:
	case e.Branch == "":
		return skip(reasonNoBranch)
	case protected[e.Branch] || isProtectedBranchName(e.Branch, nil):
		return skip(reasonProtected)
	}

	// The porcelain entry already says whether the worktree is locked; the
	// re-read only finds the lock holder, and running it for every entry
	// cost one git call per worktree on each gk worktree list.
	var lock worktreeLock
	if e.Locked {
		lock = worktreeLockInfo(ctx, runner, e.Path)
	}
	row.Locked = lock.Locked
	if lock.Locked {
		switch {
		case lock.Alive:
			return skip(reasonLockedLive)
		case !opts.forceStaleLocks:
			return skip(reasonLockedStale)
		}
		row.note(reasonLockedStale)
	}

	// Checked before the prunable shortcut: dropping the registration of a
	// detached worktree also drops the only ref to a commit that no branch,
	// tag, or remote ref holds.
	if e.Detached {
		// A paused gk bisect keeps its detached worktree clean, unlocked,
		// and on a ref between two gk invocations, as does a rebase stopped
		// at an edit; removing it would end that operation.
		if !e.Prunable {
			st, err := gitstate.Detect(ctx, e.Path)
			if err != nil {
				row.Error = err.Error()
				return skip(reasonStatusUnreadable)
			}
			if st.Kind != gitstate.StateNone {
				row.note(cleanupReason(st.Kind.String()))
				return skip(reasonInProgress)
			}
		}
		onRef, err := commitOnAnyRef(ctx, runner, e.Head)
		if err != nil {
			row.Error = err.Error()
			return skip(reasonStatusUnreadable)
		}
		if !onRef {
			return skip(reasonDetachedUnreachable)
		}
		row.note(reasonDetachedReachable)
	}

	// git also marks a worktree on an unmounted volume prunable. Only when
	// the parent directory still exists is the worktree directory known to
	// be gone; otherwise the entry goes through the usual gates.
	if e.Prunable && isDirPath(filepath.Dir(e.Path)) {
		// Only the registration is left, so removing it loses no file and
		// no commit: the merge and age gates do not apply. The branch is
		// kept because its merge was never checked.
		row.note(reasonPrunable)
		row.Action = cleanupActionPruneRecord
		return row, true
	}

	st, err := cleanupWorktreeStatus(ctx, e.Path, opts.scanned)
	if err != nil {
		// Nothing is known about the work in the worktree, so it is kept,
		// also under --discard-dirty.
		row.Error = err.Error()
		return skip(reasonStatusUnreadable)
	}
	dirty, untracked, onlyUntracked := st.dirty, st.untracked, st.onlyUntracked
	row.Dirty = dirty
	if dirty != nil {
		disposable := disposableUntrackedOnly(untracked, onlyUntracked)
		switch {
		case opts.discardDirty:
			row.note(reasonDirtyDiscard)
		case disposable != nil:
			row.Disposable = disposable
			row.note(reasonDisposableUntracked)
		default:
			row.Untracked = untracked
			return skip(reasonDirty)
		}
	} else {
		row.note(reasonClean)
	}

	if e.Detached {
		// No branch means no merge target and nothing to delete: the ref
		// check above already proved that no commit is lost.
		moved, ok := worktreeHeadMovedAt(ctx, e.Path)
		if ok {
			row.Age = shortAge(moved)
		}
		if opts.stale > 0 {
			if !ok {
				return skip(reasonAgeUnknown)
			}
			if time.Since(moved) < opts.stale {
				return skip(reasonFresh)
			}
			row.note(reasonStale)
		}
		row.Action = cleanupActionRemove
		return row, true
	}

	// A branch that never moved since it was created has no work of its
	// own, so the merge gate would call it merged, but its worktree is
	// often a workspace an agent opened moments ago. Only --stale reclaims
	// it, judged by when the branch was created.
	if created, ok := branchUnstartedSince(ctx, runner, e.Branch); ok {
		if opts.stale == 0 || time.Since(created) < opts.stale {
			return skip(reasonUnstarted)
		}
		row.note(reasonUnstarted)
	}

	if bm, ok := meta[e.Branch]; ok && !bm.LastCommit.IsZero() {
		age := time.Since(bm.LastCommit)
		row.Age = shortAge(bm.LastCommit)
		if opts.stale > 0 {
			if age < opts.stale {
				return skip(reasonFresh)
			}
			row.note(reasonStale)
		}
	} else if opts.stale > 0 {
		return skip(reasonAgeUnknown)
	}

	if opts.merged {
		target := cleanupMergeTarget(ctx, runner, mergeBase, e.Branch)
		row.Target = target
		if target == "" {
			return skip(reasonNoMergeTarget)
		}
		if target == e.Branch {
			return skip(reasonTargetIsSelf)
		}
		how, ok := cleanupMergedInto(ctx, runner, e.Branch, target)
		if !ok {
			prTarget, prHow, prNote := cleanupMergedViaPR(ctx, runner, opts, e.Branch, target)
			if prTarget == "" {
				if prNote != "" {
					row.note(prNote)
				}
				return skip(reasonUnmerged)
			}
			row.Target = prTarget
			row.note(reasonPRBase)
			how = prHow
		}
		row.note(how)
	}

	row.Action = cleanupActionRemove
	if opts.deleteBranches {
		row.Action = cleanupActionRemoveDeleteBranch
	}
	return row, true
}

type reflogEntry struct {
	at      time.Time
	subject string
}

// branchReflog reads the reflog of branch, newest entry first. ok is false
// when git cannot read it.
func branchReflog(ctx context.Context, runner git.Runner, branch string) ([]reflogEntry, bool) {
	return readReflog(ctx, runner, "refs/heads/"+branch)
}

// readReflog reads the reflog of ref, newest entry first. ok is false when
// git cannot read it.
func readReflog(ctx context.Context, runner git.Runner, ref string) ([]reflogEntry, bool) {
	out, _, err := runner.Run(ctx, "reflog", "show", "--date=unix", "--format=%gd%x00%gs", ref)
	if err != nil {
		return nil, false
	}
	var entries []reflogEntry
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		selector, subject, ok := strings.Cut(line, "\x00")
		open := strings.LastIndex(selector, "@{")
		if !ok || open < 0 || !strings.HasSuffix(selector, "}") {
			continue
		}
		secs, err := strconv.ParseInt(selector[open+2:len(selector)-1], 10, 64)
		if err != nil {
			continue
		}
		entries = append(entries, reflogEntry{at: time.Unix(secs, 0), subject: subject})
	}
	return entries, true
}

// worktreeHeadMovedAt returns the last time HEAD moved in the worktree at
// path, from its own HEAD reflog. ok is false when the reflog is missing or
// empty.
func worktreeHeadMovedAt(ctx context.Context, path string) (time.Time, bool) {
	entries, ok := readReflog(ctx, &git.ExecRunner{Dir: path}, "HEAD")
	if !ok || len(entries) == 0 {
		return time.Time{}, false
	}
	return entries[0].at, true
}

// commitOnAnyRef reports whether a local branch, a tag, or a remote-tracking
// ref contains commit, so dropping a detached HEAD at it loses no commit.
func commitOnAnyRef(ctx context.Context, runner git.Runner, commit string) (bool, error) {
	if commit == "" {
		return false, fmt.Errorf("detached HEAD commit unknown")
	}
	out, stderr, err := runner.Run(ctx, "for-each-ref", "--contains", commit, "--count=1", "--format=%(refname)", "refs/heads", "refs/tags", "refs/remotes")
	if err != nil {
		return false, fmt.Errorf("check refs containing %s: %s: %w", shortWorktreeHead(commit), strings.TrimSpace(string(stderr)), err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func isBranchCreation(e reflogEntry) bool {
	return strings.HasPrefix(e.subject, "branch: Created from")
}

// branchUnstartedSince returns when branch was created if its reflog holds
// nothing but the creation entry. A missing or unreadable reflog reports
// false, which keeps the merge gate's verdict.
func branchUnstartedSince(ctx context.Context, runner git.Runner, branch string) (time.Time, bool) {
	entries, ok := branchReflog(ctx, runner, branch)
	if !ok || len(entries) != 1 || !isBranchCreation(entries[0]) {
		return time.Time{}, false
	}
	return entries[0].at, true
}

// branchCreatedAt returns when branch was created, read from the oldest
// reflog entry. ok is false once expiry has dropped the creation entry.
func branchCreatedAt(ctx context.Context, runner git.Runner, branch string) (time.Time, bool) {
	entries, ok := branchReflog(ctx, runner, branch)
	if !ok || len(entries) == 0 || !isBranchCreation(entries[len(entries)-1]) {
		return time.Time{}, false
	}
	return entries[len(entries)-1].at, true
}

func cleanupWorktreeStatus(ctx context.Context, path string, scanned map[string]worktreeListStatus) (worktreeListStatus, error) {
	st, ok := scanned[path]
	if !ok {
		st = readWorktreeListStatus(ctx, path)
	}
	return st, st.err
}

// cleanupMergedInto reports whether branch's work is in ref: as an ancestor,
// or by the content test for a squash merge, which never becomes one. Check
// errors count as unmerged — under-claiming keeps the worktree, never
// removes one.
func cleanupMergedInto(ctx context.Context, runner git.Runner, branch, ref string) (cleanupReason, bool) {
	if isAncestor(ctx, runner, branch, ref) {
		return reasonMerged, true
	}
	if ok, _ := branchclean.EffectivelyMerged(ctx, runner, ref, branch); ok {
		return reasonSquashMerged, true
	}
	return "", false
}

// cleanupMergedViaPR checks branch against the bases of its merged pull
// requests, for a branch whose gk-parent is missing or out of date (a stacked
// branch whose parent PR merged first gets retargeted to develop on GitHub).
// The PR only names candidate refs; the same ancestor and content tests are
// the proof, so a closed-unmerged PR never counts. Each base is read as
// <remote>/<base>, else the local branch, without fetching.
//
// When no ref proves the merge, note says why: reasonPRUnchecked when no
// lookup could run (the repository is not on GitHub, or the request failed),
// reasonPRUnverified when a merged PR exists but no local ref holds the work
// (the base is stale or missing until a fetch, or the branch moved after the
// merge). note is "" when the branch has no merged PR or the lookup is off.
func cleanupMergedViaPR(ctx context.Context, runner git.Runner, opts worktreeCleanupOpts, branch, target string) (ref string, how, note cleanupReason) {
	if opts.prSource == nil {
		return "", "", ""
	}
	if opts.prErr != nil || opts.prBases == nil {
		return "", "", reasonPRUnchecked
	}
	bases, err := opts.prBases(ctx, branch)
	if err != nil {
		return "", "", reasonPRUnchecked
	}
	for _, base := range bases {
		if base == branch {
			continue
		}
		note = reasonPRUnverified
		ref := prBaseRef(ctx, runner, opts.prRemote, base)
		if ref == "" || ref == target {
			continue
		}
		if how, ok := cleanupMergedInto(ctx, runner, branch, ref); ok {
			return ref, how, ""
		}
	}
	return "", "", note
}

// prBaseRef names the local ref for a PR base: the remote-tracking ref,
// which follows the merge more closely than a local branch nobody pulled,
// else the local branch. "" when neither exists.
func prBaseRef(ctx context.Context, runner git.Runner, remote, base string) string {
	if remote != "" && git.RefExists(ctx, runner, "refs/remotes/"+remote+"/"+base) {
		return remote + "/" + base
	}
	if git.RefExists(ctx, runner, "refs/heads/"+base) {
		return base
	}
	return ""
}

func cleanupMergeTarget(ctx context.Context, runner git.Runner, base, branch string) string {
	// ExplicitOnly: branch deletion is destructive, so the merge target must
	// come from an explicit gk-parent or the trunk fallback — never a heuristic
	// inference. Otherwise a branch forked off a single non-trunk sibling would
	// be judged "merged" into that guess and deleted despite never reaching the
	// real trunk (same guard land.go applies to its hop targets).
	return branchparent.NewResolver(git.NewClient(runner)).ExplicitOnly().ResolveBase(ctx, branch, base)
}

func applyWorktreeCleanup(ctx context.Context, progress io.Writer, runner *git.ExecRunner, candidates []worktreeCleanupEntry, opts worktreeCleanupOpts) (removed, failed []worktreeCleanupEntry) {
	for _, c := range candidates {
		if c.Action == cleanupActionPruneRecord {
			if _, stderr, err := runner.Run(ctx, "worktree", "remove", c.Path); err != nil {
				c.Error = fmt.Sprintf("prune record %s: %s: %v", c.Path, strings.TrimSpace(string(stderr)), err)
				failed = append(failed, c)
				continue
			}
			if c.Branch == "" {
				fmt.Fprintf(progress, "pruned record %s (directory was gone; %s)\n", c.Path, cleanupRowLabel(c))
			} else {
				fmt.Fprintf(progress, "pruned record %s (directory was gone; branch %s kept)\n", c.Path, c.Branch)
			}
			removed = append(removed, c)
			continue
		}
		if err := removeDisposableFiles(c.Path, c.Disposable); err != nil {
			c.Error = err.Error()
			failed = append(failed, c)
			continue
		}
		for _, f := range c.Disposable {
			fmt.Fprintf(progress, "deleted %s\n", filepath.Join(c.Path, f))
		}
		err := removeCleanupWorktree(ctx, runner, progress, c.Path, c.Locked && opts.forceStaleLocks, c.Dirty != nil && opts.discardDirty)
		if err != nil {
			c.Error = err.Error()
			failed = append(failed, c)
			continue
		}
		if c.Action == cleanupActionRemoveDeleteBranch && c.Branch != "" {
			// The candidate already passed the merged gate, but git's
			// `branch -d` checks merged-ness against this runner's HEAD (or
			// upstream), not target — so a branch merged into a non-HEAD target
			// would be wrongly refused. Re-confirm the merge into target and
			// force-delete only then; otherwise fall back to -d's own backstop.
			// The content re-check covers squash-merged candidates, which are
			// never ancestors and would fail -d despite their work having
			// landed in target.
			delFlag := "-d"
			if c.Target != "" && c.Target != c.Branch {
				if isAncestor(ctx, runner, c.Branch, c.Target) {
					delFlag = "-D"
				} else if ok, _ := branchclean.EffectivelyMerged(ctx, runner, c.Target, c.Branch); ok {
					delFlag = "-D"
				}
			}
			if _, stderr, derr := runner.Run(ctx, "branch", delFlag, c.Branch); derr != nil {
				c.Error = fmt.Sprintf("delete branch %s: %s: %v", c.Branch, strings.TrimSpace(string(stderr)), derr)
				failed = append(failed, c)
				continue
			}
			c.BranchDeleted = true
		}
		removed = append(removed, c)
	}
	return removed, failed
}

func removeCleanupWorktree(ctx context.Context, runner git.Runner, w io.Writer, path string, forceStaleLock, discardDirty bool) error {
	if forceStaleLock {
		// remove --force skips git's own clean check.
		if !discardDirty {
			if err := checkNoHiddenChanges(ctx, runner, path); err != nil {
				return err
			}
		}
		return forceRemoveWorktree(ctx, runner, w, path)
	}
	args := []string{"worktree", "remove"}
	if discardDirty {
		args = append(args, "--force")
	}
	args = append(args, path)
	if _, stderr, err := runner.Run(ctx, args...); err != nil {
		msg := strings.TrimSpace(string(stderr))
		if !isSubmoduleRemoveRefusal(msg) {
			return fmt.Errorf("remove %s: %s: %w", path, msg, err)
		}
		// Git refuses any worktree that ever checked out a submodule, even a
		// clean one, unless remove is forced twice after a deinit, and its
		// own clean check never ran.
		if !discardDirty {
			if err := checkNoHiddenChanges(ctx, runner, path); err != nil {
				return err
			}
		}
		if _, derr, err := runner.Run(ctx, "-C", path, "submodule", "deinit", "--all", "--force"); err != nil {
			return fmt.Errorf("remove %s: deinitialize submodules: %s: %w", path, strings.TrimSpace(string(derr)), err)
		}
		if _, ferr, err := runner.Run(ctx, "worktree", "remove", "--force", "--force", path); err != nil {
			return fmt.Errorf("remove %s: %s: %w", path, strings.TrimSpace(string(ferr)), err)
		}
	}
	fmt.Fprintf(w, "removed worktree %s\n", path)
	return nil
}

// checkNoHiddenChanges guards a forced removal. The caller's status scan
// honours submodule.<name>.ignore and status.showUntrackedFiles, which can
// hide unsaved work that the forced removal would delete.
func checkNoHiddenChanges(ctx context.Context, runner git.Runner, path string) error {
	changes, err := worktreeChangesAt(ctx, runner, path)
	if err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	if changes.dirty != nil {
		return fmt.Errorf("remove %s: %w", path, errHiddenChanges)
	}
	return nil
}

// errHiddenChanges marks uncommitted work found by worktreeChangesAt, as
// opposed to a git status that failed.
var errHiddenChanges = errors.New("the worktree or one of its submodules has uncommitted changes")

// worktreeChanges is what removing a worktree would lose.
type worktreeChanges struct {
	dirty         *contextDirtyJSON
	untracked     []string
	onlyUntracked bool
}

// worktreeChangesAt reads the uncommitted work in path. Unlike
// worktreeDirtyAt it also sees what submodule.<name>.ignore and
// status.showUntrackedFiles hide, and it returns a failed git status as an
// error instead of reporting the worktree clean.
func worktreeChangesAt(ctx context.Context, runner git.Runner, path string) (worktreeChanges, error) {
	out, serr, err := runner.Run(ctx, "-C", path, "status", "--porcelain", "-z", "--ignore-submodules=none", "--untracked-files=normal")
	if err != nil {
		msg := strings.TrimSpace(string(serr))
		if msg == "" {
			msg = err.Error()
		}
		return worktreeChanges{}, errors.New("git status: " + msg)
	}
	raw := string(out)
	c := worktreeChanges{dirty: dirtyPtrIfAny(parseWorktreeScan(raw, "").dirty)}
	c.untracked, c.onlyUntracked = parseUntrackedPorcelainZ(raw)
	return c, nil
}

func isSubmoduleRemoveRefusal(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "containing submodules cannot be moved or removed")
}

// cleanupProgress is where cleanup prints each removal: the command's
// output, or nowhere when --json carries the result instead.
// cleanupOutsideAnyRepo reports whether err means git searched the working
// directory and every parent without finding a repository. git ends that
// search at a filesystem boundary too, such as a tmpfs /tmp, and then names
// the mount point instead of "the parent directories". An explicit --repo
// or GIT_DIR names a repository the user meant, and git reports a bad one with
// the same "not a git repository" text; widening that failure to every project
// would turn a typo into a removal across all of them.
func cleanupOutsideAnyRepo(cmd *cobra.Command, err error) bool {
	if cmd.Flags().Changed("repo") || os.Getenv("GIT_DIR") != "" {
		return false
	}
	msg := err.Error()
	var exitErr *git.ExitError
	if errors.As(err, &exitErr) {
		msg += exitErr.Stderr
	}
	return strings.Contains(msg, "(or any of the parent directories)") ||
		strings.Contains(msg, "(or any parent up to mount point ")
}

// startCleanupSpinner covers the silent verdict pass, which takes seconds on a
// cold cache. --debug writes subprocess logs to stderr, where a spinner would
// redraw over them.
func startCleanupSpinner(label func() string) (stop func()) {
	if flagDebug {
		return func() {}
	}
	return ui.StartBubbleSpinnerLive(label)
}

func cleanupProgress(cmd *cobra.Command) io.Writer {
	if JSONOut() {
		return io.Discard
	}
	return cmd.OutOrStdout()
}

func parseWorktreeStale(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	var d time.Duration
	if n, ok := strings.CutSuffix(raw, "d"); ok {
		hours, err := time.ParseDuration(n + "h")
		if err != nil {
			return 0, fmt.Errorf("invalid --stale %q", raw)
		}
		d = hours * 24
	} else {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("invalid --stale %q", raw)
		}
		d = parsed
	}
	// A non-positive age would make the `stale > 0` gate silently drop the
	// filter — the opposite of what --stale intends. Reject it explicitly.
	if d <= 0 {
		return 0, fmt.Errorf("invalid --stale %q: must be positive", raw)
	}
	return d, nil
}
