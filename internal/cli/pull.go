package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/gitstate"
	"github.com/x-mesh/gk/internal/ui"
)

const (
	pullStrategyRebase = "rebase"
	pullStrategyMerge  = "merge"
	pullStrategyFFOnly = "ff-only"
	pullStrategyAuto   = "auto"
)

var pullVerbose int

// pullResultJSON is the machine-readable outcome of `gk pull --json` — the
// per-result fields let agent tooling branch on `result` instead of parsing
// the human stderr stream (which stays intact; JSON goes to stdout only).
// Fields are append-only; breaking changes bump `schema`.
type pullResultJSON struct {
	Schema   int    `json:"schema"`
	Result   string `json:"result"` // updated | up-to-date | ahead-only | fetch-only | conflict
	Branch   string `json:"branch,omitempty"`
	Upstream string `json:"upstream,omitempty"`
	Strategy string `json:"strategy,omitempty"`
	Pre      string `json:"pre,omitempty"`
	Post     string `json:"post,omitempty"`
	Ahead    int    `json:"ahead,omitempty"`
	Behind   int    `json:"behind,omitempty"`
	// Base reports the --with-base outcomes (absent without the flag).
	Base []ffSyncOutcome `json:"base,omitempty"`
	// Autostash reports whether local changes were stashed and restored.
	Autostash *pullAutostashJSON `json:"autostash,omitempty"`
	// Conflict carries the exact files and the resume/abort commands when
	// result == "conflict" — the agent contract for the paused state.
	Conflict *pullConflictJSON `json:"conflict,omitempty"`
}

type pullAutostashJSON struct {
	Stashed          bool `json:"stashed"`
	StagingPreserved bool `json:"staging_preserved"`
}

// agentState marks a conflict outcome as the paused envelope state so an
// agent can tell "stopped, resume me" from "done" without reading the exit
// code. merge and rebase conflicts reuse this payload via emitPullConflictJSON,
// so all three integration conflicts report paused from here.
func (r pullResultJSON) agentState() string {
	if r.Result == "conflict" {
		return envStatePaused
	}
	return ""
}

type pullConflictJSON struct {
	Files  []string `json:"files"`
	Resume string   `json:"resume"`
	Abort  string   `json:"abort"`
}

func emitPullJSON(cmd *cobra.Command, res pullResultJSON) {
	if !JSONOut() {
		return
	}
	res.Schema = 1
	_ = emitAgentResult(cmd.OutOrStdout(), res)
}

func autostashJSON(stashed bool) *pullAutostashJSON {
	if !stashed {
		return nil
	}
	return &pullAutostashJSON{Stashed: true, StagingPreserved: true}
}

// ConflictError is returned by runPullCore when a rebase conflict is detected.
// The caller (runPull) should exit with Code instead of printing an error.
// Dir, when set, names the worktree the operation paused in (merge --into
// runs in the receiver's worktree) so the conflict contract reads files from
// where the conflict actually lives, not the invoking checkout.
type ConflictError struct {
	Code    int
	Stashed bool
	Dir     string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("rebase conflict (exit %d)", e.Code)
}

func init() {
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Fetch and integrate upstream changes",
		Long: `Fetches from the upstream and integrates it into the current branch.

Strategy resolution order (first match wins):
  1. --strategy flag
  2. pull.strategy in .gk.yaml
  3. git config pull.rebase  (true→rebase, false→merge)
  4. default: rebase

Upstream resolution:
  If the current branch tracks a remote branch (@{u}), that upstream is used.
  Otherwise gk falls back to <remote>/<base-branch>.

Fast-forward optimisation (D):
  When the strategy is rebase and HEAD is already an ancestor of the upstream,
  gk substitutes git merge --ff-only — identical result, no rebase overhead.

With-base sync:
  --with-base (or pull.with_base: true in .gk.yaml) additionally fast-forwards
  the local base branch (e.g. main) to its remote tip after the fetch — no
  checkout involved. Strictly FF-only: a diverged base, a base checked out in
  another worktree, or a missing local base is skipped with a NOTE instead of
  being resolved automatically. Skipped under --fetch-only.

Dirty working tree (autostash, default on):
  Uncommitted tracked changes are stashed before integration and popped after,
  so the common no-conflict case flows straight through with a "stashed N /
  restored N" status line instead of an interactive prompt — and a non-TTY
  (CI) run no longer refuses. The pop is the one place a real conflict with
  your local edits surfaces, and the one place pull still stops (non-zero, the
  stash preserved). Turn it off with --no-autostash (or pull.autostash: false /
  GK_PULL_AUTOSTASH=0) to restore the old gate: prompt on a TTY, refuse on a
  non-TTY. --autostash forces it on for one run even when config disabled it.`,
		RunE: runPull,
	}
	cmd.Flags().String("base", "", "base branch (auto-detect if empty)")
	cmd.Flags().Bool("with-base", false, "also fast-forward the local base branch from its remote (FF-only; skips when unsafe)")
	cmd.Flags().String("strategy", "", "pull strategy: rebase|merge|ff-only|auto")
	cmd.Flags().Bool("rebase", false, "shorthand for --strategy rebase (also acts as explicit consent on diverged history)")
	cmd.Flags().Bool("merge", false, "shorthand for --strategy merge (also acts as explicit consent on diverged history)")
	cmd.Flags().String("from", "", "pull from a specific remote instead of the upstream: <remote> (same-name branch) or <remote>/<branch>")
	cmd.Flags().Bool("fetch-only", false, "fetch only, do not integrate")
	cmd.Flags().Bool("no-rebase", false, "deprecated alias for --fetch-only")
	cmd.Flags().Bool("autostash", false, "force-stash a dirty tree even when pull.autostash is off (default: on — auto-stash, integrate, pop)")
	cmd.Flags().Bool("no-autostash", false, "do not auto-stash a dirty tree: prompt on a TTY, refuse on a non-TTY (restores the pre-autostash gate)")
	cmd.Flags().Bool("ai", false, "on conflict, resolve with AI and continue the integration (drives gk resolve --ai + gk continue)")
	cmd.Flags().CountVarP(&pullVerbose, "verbose", "v", "show upstream, strategy, and integration details; repeat for diagnostics")
	rootCmd.AddCommand(cmd)
}

func runPull(cmd *cobra.Command, args []string) error {
	err := runPullCore(cmd)
	var ce *ConflictError
	if errors.As(err, &ce) {
		// --ai: drive the existing AI resolver + continue flow to completion
		// instead of leaving the user paused at the conflict.
		if aiFlag, _ := cmd.Flags().GetBool("ai"); aiFlag {
			if rerr := resolvePullConflictWithAI(cmd, ce); rerr != nil {
				return rerr
			}
			return nil
		}
		// Paused-state contract for agents: which files conflict and the
		// exact commands that resume or abort. Emitted before the non-zero
		// exit so tooling reads structure, not stderr prose.
		emitPullConflictJSON(cmd, ce.Dir, ce.Stashed)
		os.Exit(ce.Code)
	}
	return err
}

// emitPullConflictJSON re-derives the paused state cheaply — the conflict
// already happened, so one extra status probe is noise-free. dir overrides
// where to probe (the receiver worktree for merge --into); empty means the
// invoking checkout.
func emitPullConflictJSON(cmd *cobra.Command, dir string, stashed bool) {
	if !JSONOut() {
		return
	}
	ctx := cmd.Context()
	if dir == "" {
		dir = RepoFlag()
	}
	runner := &git.ExecRunner{Dir: dir}
	files := []string{}
	if out, _, err := runner.Run(ctx, "diff", "--name-only", "--diff-filter=U"); err == nil {
		for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f != "" {
				files = append(files, f)
			}
		}
	}
	res := pullResultJSON{
		Result:    "conflict",
		Autostash: autostashJSON(stashed),
		Conflict:  &pullConflictJSON{Files: files, Resume: selfCmd("continue"), Abort: selfCmd("abort")},
	}
	if cur, err := git.NewClient(runner).CurrentBranch(ctx); err == nil {
		res.Branch = cur
	}
	emitPullJSON(cmd, res)
}

// resolvePullConflictWithAI handles `gk pull --ai` once integration has
// stopped on a conflict. It drives the existing, well-tested commands —
// `gk resolve --ai` then `gk continue` — by re-executing the gk binary
// (inheriting the terminal), looping until the rebase/merge finishes or it
// can make no further progress. On any failure it returns guidance and leaves
// the repo in the standard paused state the user can finish by hand.
func resolvePullConflictWithAI(cmd *cobra.Command, ce *ConflictError) error {
	ctx := cmd.Context()
	repo := RepoFlag()
	w := cmd.ErrOrStderr()

	gkPath, err := os.Executable()
	if err != nil {
		fmt.Fprintln(w, stylizeHintLine("pull --ai: could not locate gk — resolve manually with `gk resolve --ai`, then `gk continue`"))
		os.Exit(ce.Code)
	}

	runner := &git.ExecRunner{Dir: repo}
	fmt.Fprintln(w, stylizeHintLine("pull --ai: resolving conflicts with AI…"))

	const maxRounds = 20
	for round := 0; round < maxRounds; round++ {
		if st, derr := gitstate.Detect(ctx, repo); derr == nil && st.Kind == gitstate.StateNone {
			fmt.Fprintln(w, stylizeHintLine("pull --ai: integration complete"))
			return nil
		}
		if pullHasUnmergedPaths(ctx, runner) {
			// resolve drives its own continue loop to completion; the
			// next round's state check observes whatever it left behind.
			if err := runGkInherit(ctx, gkPath, repo, "resolve", "--ai"); err != nil {
				return fmt.Errorf("pull --ai: `gk resolve --ai` failed: %w\n  finish the remaining conflicts, then run `gk continue`", err)
			}
			continue
		}
		if err := runGkInherit(ctx, gkPath, repo, "continue", "--yes"); err != nil {
			return fmt.Errorf("pull --ai: `gk continue` failed: %w\n  inspect with `gk status`, then run `gk continue`", err)
		}
	}
	return fmt.Errorf("pull --ai: still unresolved after %d rounds — finish manually with `gk resolve --ai` + `gk continue`", maxRounds)
}

// pullHasUnmergedPaths reports whether the index has conflict (unmerged)
// entries, so the loop only invokes the AI resolver when there is something
// to resolve.
func pullHasUnmergedPaths(ctx context.Context, runner git.Runner) bool {
	out, _, _ := runner.Run(ctx, "diff", "--name-only", "--diff-filter=U")
	return len(strings.TrimSpace(string(out))) > 0
}

// runGkInherit re-executes the gk binary with args, inheriting the terminal so
// prompts and colored output keep working. Dir scopes it to the target repo.
func runGkInherit(ctx context.Context, gkPath, repo string, args ...string) error {
	c := exec.CommandContext(ctx, gkPath, args...)
	if repo != "" {
		c.Dir = repo
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

// runPullCore contains the full pull logic and is separated for testability.
func runPullCore(cmd *cobra.Command) error {
	cfg, _ := config.Load(cmd.Flags())

	base, _ := cmd.Flags().GetString("base")
	if base == "" {
		base = cfg.BaseBranch
	}
	strategyFlag, _ := cmd.Flags().GetString("strategy")
	rebaseFlag, _ := cmd.Flags().GetBool("rebase")
	mergeFlag, _ := cmd.Flags().GetBool("merge")
	fetchOnly, _ := cmd.Flags().GetBool("fetch-only")
	noRebase, _ := cmd.Flags().GetBool("no-rebase")
	autostash := resolvePullAutostash(cmd, cfg)
	aiFlag, _ := cmd.Flags().GetBool("ai")

	// --with-base: config supplies the default, an explicit flag (either
	// polarity — `--with-base=false` opts out of pull.with_base for one
	// invocation) overrides it.
	withBase := cfg.Pull.WithBase
	if cmd.Flags().Changed("with-base") {
		withBase, _ = cmd.Flags().GetBool("with-base")
	}

	// --ai resolves integration conflicts; fetch-only never integrates, so the
	// combination has nothing to act on.
	if aiFlag && (fetchOnly || noRebase) {
		return errors.New("--ai has nothing to resolve: it conflicts with --fetch-only")
	}

	// Translate --rebase/--merge into --strategy and reject conflicting flags.
	// These shorthands also act as explicit consent for diverged-history pulls.
	if rebaseFlag && mergeFlag {
		return errors.New("--rebase and --merge are mutually exclusive")
	}
	if rebaseFlag && strategyFlag != "" && strategyFlag != pullStrategyRebase {
		return errors.New("--rebase conflicts with --strategy " + strategyFlag)
	}
	if mergeFlag && strategyFlag != "" && strategyFlag != pullStrategyMerge {
		return errors.New("--merge conflicts with --strategy " + strategyFlag)
	}
	if rebaseFlag {
		strategyFlag = pullStrategyRebase
	}
	if mergeFlag {
		strategyFlag = pullStrategyMerge
	}
	// --fetch-only is the preferred name; --no-rebase is its legacy alias.
	if fetchOnly {
		noRebase = true
	}

	repo := RepoFlag()
	runner := &git.ExecRunner{Dir: repo}
	client := git.NewClient(runner)
	ctx := cmd.Context()

	// DefaultBranch collapses any git failure into ErrNoDefaultBranch, so a
	// missing repo would otherwise surface as a misleading "no upstream / no
	// base branch" message. Guard up front and let FormatError render the
	// standard not-a-repo guidance.
	if err := ensureGitRepo(ctx, runner); err != nil {
		return err
	}

	remote := cfg.Remote
	if remote == "" {
		remote = "origin"
	}

	// 0) Refuse early when a previous rebase / merge / cherry-pick is
	//    still paused. Without this check `gk pull` proceeds to fetch
	//    and then tries to autostash, which git rejects with an opaque
	//    "could not write index" because the index is reserved by the
	//    paused operation. The user should resume or abort that first.
	if state, err := gitstate.Detect(ctx, repo); err == nil && state.Kind != gitstate.StateNone {
		printPullBlockedByState(cmd.ErrOrStderr(), ctx, client, runner, state.Kind)
		return fmt.Errorf("a %s is in progress — resolve it first", inProgressLabel(state.Kind))
	}

	// 1) Resolve upstream — prefer the current branch's tracking @{u}.
	//    Only fall back to <remote>/<base> when no upstream is configured,
	//    which is when base detection actually matters. This matches what
	//    `git pull` does and avoids spurious "could not determine default
	//    branch" failures in repos where origin/HEAD is unset but the
	//    branch tracks something perfectly fine.
	// Current branch is used for upstream-resolution fallbacks, the with-base
	// sync, and to label the result lines below — with-base prints status for
	// two branches, so an unlabeled "already up to date" would be ambiguous.
	current, currErr := client.CurrentBranch(ctx)
	if currErr != nil {
		current = ""
	}

	// --from short-circuits upstream resolution entirely: the user named
	// the source (a mirror, an org fork, a second remote whose work the
	// upstream chain would never fetch). Tracking config is left untouched
	// — this is a one-shot integration source, not a new upstream.
	var upstream, fetchRemote, fetchBranch string
	var hasTracking bool
	if fromFlag, _ := cmd.Flags().GetString("from"); fromFlag != "" {
		var ferr error
		upstream, fetchRemote, fetchBranch, ferr = resolvePullFrom(ctx, runner, fromFlag, current)
		if ferr != nil {
			return ferr
		}
		hasTracking = true
		printNote(cmd.ErrOrStderr(),
			fmt.Sprintf("pulling from %s (--from override; upstream tracking unchanged)", upstream))
	} else {
		_, fetchRemote, fetchBranch, hasTracking = tryTrackingUpstream(ctx, runner)
	}
	if !hasTracking {
		// @{u} resolution fails in two distinct states: tracking genuinely
		// unconfigured, or tracking configured but the remote-tracking ref
		// (refs/remotes/<remote>/<branch>) missing locally — pruned, or a
		// clone that never fetched this branch. Tell them apart first: when
		// only the cached ref is gone, the configured upstream stays
		// authoritative (the fetch below recreates the ref), so reporting
		// "no upstream" and falling back to base would pull the wrong branch.
		// Only when tracking is truly unconfigured do we fall back — first to
		// <remote>/<currentBranch> when that ref exists (matches user intent
		// far better than the base), then to the repo's base branch.
		if cfgRemote, cfgBranch, hasCfg := trackingFromConfig(ctx, runner, current); hasCfg {
			upstream = cfgRemote + "/" + cfgBranch
			fetchRemote = cfgRemote
			fetchBranch = cfgBranch
			printNote(cmd.ErrOrStderr(), appendEasyLine([]string{
				fmt.Sprintf("'%s' tracks %s but its remote-tracking ref is missing locally — fetching %s %s to restore it",
					current, upstream, cfgRemote, cfgBranch),
			}, "pull.note.tracking_cache_missing", upstream)...)
			Dbg("pull: @{u} unresolved but tracking config intact; using %s", upstream)
		} else if current != "" && git.RefExists(ctx, runner, "refs/remotes/"+remote+"/"+current) {
			upstream = remote + "/" + current
			fetchRemote = remote
			fetchBranch = current
			printNote(cmd.ErrOrStderr(), appendEasyLine([]string{
				fmt.Sprintf("'%s' has no upstream configured — using %s", current, upstream),
				fmt.Sprintf("set tracking with: git branch --set-upstream-to=%s %s", upstream, current),
			}, "pull.note.no_upstream_same_name", current, upstream)...)
			Dbg("pull: no @{u}; using same-name remote ref %s", upstream)
		} else {
			if base == "" {
				detected, err := client.DefaultBranch(ctx, remote)
				if err != nil {
					cur := current
					if cur == "" {
						cur = "<branch>"
					}
					return fmt.Errorf(
						"could not determine what to pull: '%s' has no upstream and no default branch could be detected.\n"+
							"  fix: set tracking — git branch --set-upstream-to=%s/%s %s\n"+
							"       or pass an explicit base — gk pull --base <branch>\n"+
							"  note: if you just rewrote history (e.g. gk forget), your branch likely diverged from the remote;\n"+
							"        publish it with `gk push --force` instead of pulling",
						cur, remote, cur, cur)
				}
				base = detected
				Dbg("pull: auto-detected base=%s via remote=%s", base, remote)
			} else {
				Dbg("pull: base=%s (explicit)", base)
			}
			if err := client.CheckRefFormat(ctx, base); err != nil {
				return fmt.Errorf("invalid base branch %q: %w", base, err)
			}
			upstream = remote + "/" + base
			fetchRemote = remote
			fetchBranch = base
			if current != "" && current != base {
				printNote(cmd.ErrOrStderr(), appendEasyLine([]string{
					fmt.Sprintf("'%s' has no upstream and no cached '%s/%s' — falling back to base branch %s",
						current, remote, current, upstream),
					fmt.Sprintf("if '%s/%s' exists on the remote, run: git fetch %s %s && git branch --set-upstream-to=%s/%s",
						remote, current, remote, current, remote, current),
				}, "pull.note.no_upstream_base_fallback", current, upstream)...)
			}
		}
	}
	// upstream is the name to show. git gets the ref that the fetch writes: it
	// resolves the short name to a local branch or a tag first.
	upstream = fetchRemote + "/" + fetchBranch
	upstreamRef := "refs/remotes/" + upstream
	Dbg("pull: upstream=%s fetchRemote=%s fetchBranch=%s tracking=%v", upstream, fetchRemote, fetchBranch, hasTracking)

	// 4) dirty check — refuse outright when unmerged paths remain.
	// `git stash push` silently fails (empty stderr, exit 1) on git
	// 2.43 if we let the autostash path try, so surface the real
	// cause before the user gets prompted.
	if err := guardWorkingTreeReady(ctx, runner, "pull"); err != nil {
		return err
	}
	dirty, err := client.IsDirty(ctx)
	if err != nil {
		return err
	}
	Dbg("pull: dirty=%v autostash=%v", dirty, autostash)

	var stashed bool
	// stashedFiles records how many tracked changes the default auto-stash
	// pocketed, and doubles as the gate for the "stashed/restored N change"
	// status lines: it stays 0 on the --no-autostash prompt path, which is
	// already interactive and needs no extra narration.
	var stashedFiles int
	if dirty {
		if autostash {
			stashedFiles = countTrackedDirty(ctx, runner)
			created, sErr := stashIfChanged(ctx, runner, "push", "-m", "gk pull autostash")
			if sErr != nil {
				return WithHint(
					fmt.Errorf("stash failed: %w", sErr),
					diagnoseStashFailure(ctx, runner),
				)
			}
			if !created {
				// Dirty-but-not-stashable (mode bits, submodule pointer): git
				// reported a diff stash silently skips, so nothing was pocketed.
				hint := describeDirtyButNotStashed(ctx, runner)
				if hint == "" {
					hint = "stash push reported success but produced no entry"
				}
				Dbg("pull: autostash created no stash entry — %s", hint)
				stashedFiles = 0
			}
			stashed = created
			if stashed {
				lbl := branchLabeler(stashBranchLabel(current))
				fmt.Fprintf(cmd.ErrOrStderr(), "%s%s\n",
					lbl(stashBranchLabel(current)),
					color.New(color.Faint).Sprintf("stashed %d local change%s — restoring after integration",
						stashedFiles, plural(stashedFiles)))
			}
			Dbg("pull: autostashed working tree (default) stashed=%v files=%d", stashed, stashedFiles)
		} else {
			// --no-autostash / pull.autostash:false — keep the explicit gate:
			// prompt on a TTY, refuse on a non-TTY.
			switch {
			case promptAllowed():
				ok, perr := promptStashDirty(ctx, runner, "gk pull autostash")
				if perr != nil {
					if errors.Is(perr, errSkipDirty) {
						return WithHint(
							errors.New("working tree has uncommitted changes"),
							hintCommand("gk pull --autostash"),
						)
					}
					return perr
				}
				stashed = ok
				Dbg("pull: autostashed working tree (interactive prompt)")
			default:
				return WithHint(
					errors.New("working tree has uncommitted changes"),
					hintCommand("gk pull --autostash"),
				)
			}
		}
	}

	// 5) fetch — when --verbose, stream git's progress into a viewport
	// so the user sees objects/deltas in real time. Default path keeps
	// the quieter spinner-based fetch via client.Fetch.
	var fetchErr error
	if Verbose() && ui.IsTerminal() {
		args := []string{"-C", RepoFlag()}
		if RepoFlag() == "" {
			args = []string{}
		}
		args = append(args, "fetch", fetchRemote)
		if fetchBranch != "" {
			args = append(args, remoteTrackingFetchSpec(fetchRemote, fetchBranch))
		}
		fetchErr = ui.RunCommandStreamTUI(ctx, "fetching "+upstream, "git", args...)
	} else {
		stopFetch := ui.StartBubbleSpinner(fmt.Sprintf("fetching %s", upstream))
		fetchErr = fetchRemoteTrackingBranch(ctx, runner, fetchRemote, fetchBranch)
		stopFetch()
	}
	if fetchErr != nil {
		if stashed {
			popStashBestEffort(ctx, runner)
		}
		return WithHint(
			fmt.Errorf("fetch failed: %w", fetchErr),
			pullFetchFailureHint(ctx, runner, fetchRemote, fetchBranch, fetchErr),
		)
	}

	// Per-branch result lines below carry a branch-name column: with
	// --with-base the output reports two branches, and an unlabeled
	// "already up to date" reads as whichever one the user has in mind.
	branchLabel := current
	if branchLabel == "" {
		branchLabel = "HEAD"
	}
	labeler := branchLabeler(branchLabel)

	// 5b) --with-base: bring the base branch along (FF-only, no checkout)
	//     right after the fetch — deliberately before integration so a
	//     conflict on the current branch cannot strand the base update.
	//     --fetch-only skips it: that mode promises no local ref moves.
	//     The returned labeler is widened to cover the base name so both
	//     branches' lines align on one column.
	var baseOutcomes []ffSyncOutcome
	if withBase && !noRebase {
		baseOutcomes, labeler = syncPullBase(ctx, client, runner, cmd.ErrOrStderr(), remote, base, current, fetchBranch)
	}

	if noRebase {
		if stashed {
			popStashBestEffort(ctx, runner)
		}
		if pullVerbose > 0 {
			renderPullVerbosePlan(cmd.ErrOrStderr(), pullPlan{
				Repo:        repoDisplayPath(),
				Upstream:    upstream,
				FetchRemote: fetchRemote,
				FetchBranch: fetchBranch,
				Dirty:       dirty,
				Autostash:   autostash,
				Stashed:     stashed,
				NoRebase:    true,
				PreHEAD:     headRev(ctx, runner),
			})
		}
		renderFetchOnlySummary(cmd, runner, upstreamRef)
		announceStashRestored(cmd.ErrOrStderr(), labeler, branchLabel, stashedFiles)
		emitPullJSON(cmd, pullResultJSON{Result: "fetch-only", Branch: current, Upstream: upstream, Base: baseOutcomes, Autostash: autostashJSON(stashed)})
		return nil
	}

	// 6) ahead/behind dispatch — decide whether integration is needed at
	//    all, and refuse on diverged history unless the user has expressed
	//    explicit consent (flag, .gk.yaml, or git config).
	preHEAD := headRev(ctx, runner)
	ahead, behind, abErr := computeAheadBehind(ctx, runner, upstreamRef)
	if abErr != nil {
		// Detection failed — preserve legacy behaviour rather than block.
		Dbg("pull: ahead/behind detection failed: %v (falling through)", abErr)
	}
	Dbg("pull: ahead=%d behind=%d", ahead, behind)

	// 6a) Already up to date.
	if abErr == nil && ahead == 0 && behind == 0 {
		if stashed {
			if err := popStash(ctx, runner); err != nil {
				return fmt.Errorf("stash pop failed: %w", err)
			}
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "%sAlready up to date  %s\n", labeler(branchLabel), tipSuffix(ctx, runner, preHEAD))
		announceStashRestored(cmd.ErrOrStderr(), labeler, branchLabel, stashedFiles)
		emitPullJSON(cmd, pullResultJSON{Result: "up-to-date", Branch: current, Upstream: upstream, Pre: preHEAD, Post: preHEAD, Base: baseOutcomes, Autostash: autostashJSON(stashed)})
		return nil
	}

	// 6b) Local has commits not on upstream, upstream has nothing new.
	//     Nothing to integrate.
	if abErr == nil && ahead > 0 && behind == 0 {
		if stashed {
			if err := popStash(ctx, runner); err != nil {
				return fmt.Errorf("stash pop failed: %w", err)
			}
		}
		fmt.Fprintf(cmd.ErrOrStderr(),
			"%sno upstream changes — ahead by %d commit%s, nothing to pull\n",
			labeler(branchLabel), ahead, plural(ahead))
		announceStashRestored(cmd.ErrOrStderr(), labeler, branchLabel, stashedFiles)
		emitPullJSON(cmd, pullResultJSON{Result: "ahead-only", Branch: current, Upstream: upstream, Pre: preHEAD, Post: preHEAD, Ahead: ahead, Base: baseOutcomes, Autostash: autostashJSON(stashed)})
		return nil
	}

	// 7) Resolve strategy.
	strategy, strategySource := resolveStrategyWithSource(ctx, strategyFlag, cfg, runner)
	Dbg("pull: strategy=%s source=%s (flag=%q cfg=%q)", strategy, strategySource, strategyFlag, cfg.Pull.Strategy)

	// 7a) Diverged — refuse unless the user gave explicit consent.
	//     "default" source means we'd be rebasing on autopilot, which
	//     silently rewrites SHAs of any unpushed local commits.
	diverged := abErr == nil && ahead > 0 && behind > 0
	if diverged && strategySource == "default" {
		if stashed {
			popStashBestEffort(ctx, runner)
		}
		printDivergenceRefusal(cmd.ErrOrStderr(), runner, ctx, upstreamRef, ahead, behind)
		return errors.New("histories diverged: choose --rebase, --merge, or --fetch-only")
	}

	// 7a') Detection failure with no explicit consent — apply the same
	//      safety net via a legacy ancestry probe so a transient rev-list
	//      error can't bypass the refusal. If HEAD is provably an ancestor
	//      of upstream, ff is safe; otherwise we cannot rule out a real
	//      divergence and must refuse.
	if abErr != nil && strategySource == "default" {
		if !isFastForwardPossible(ctx, runner, upstreamRef) {
			if stashed {
				popStashBestEffort(ctx, runner)
			}
			fmt.Fprintf(cmd.ErrOrStderr(),
				"\n%s could not verify ahead/behind state (%v).\n",
				color.YellowString("⚠"), abErr)
			fmt.Fprintln(cmd.ErrOrStderr(),
				"  refusing to auto-rebase without confirmation. choose:")
			fmt.Fprintln(cmd.ErrOrStderr(),
				"    gk pull --rebase | --merge | --fetch-only")
			return errors.New("ahead/behind detection failed and no explicit strategy chosen")
		}
	}

	// 7b) Pure fast-forward — pick ff-only regardless of resolved strategy.
	//     `merge` would auto-FF anyway and `rebase` reduces to FF, so we
	//     normalise here for a clear summary line.
	requestedStrategy := strategy
	ffOptimized := false
	if abErr == nil && ahead == 0 && behind > 0 && strategy != pullStrategyFFOnly {
		strategy = pullStrategyFFOnly
		ffOptimized = true
		Dbg("pull: ff-possible — substituting merge --ff-only")
	} else if abErr != nil && strategy == pullStrategyRebase && isFastForwardPossible(ctx, runner, upstreamRef) {
		// Detection failed; fall back to legacy ff probe.
		strategy = pullStrategyFFOnly
		ffOptimized = true
	}

	// 7c) Backup ref before any history-rewriting integration. Diverged
	//     rebase rewrites local SHAs; merge creates a merge commit but
	//     also changes the branch tip, so a backup is cheap insurance.
	//     ff-only never rewrites anything, so skip it there.
	if diverged && (strategy == pullStrategyRebase || strategy == pullStrategyMerge) && preHEAD != "" {
		if currentBranch, cerr := client.CurrentBranch(ctx); cerr == nil && currentBranch != "" {
			if ref, berr := client.CreateBackup(ctx, currentBranch, preHEAD); berr == nil {
				Dbg("pull: backup ref created: %s", ref)
				_ = client.PruneBackups(ctx, currentBranch, 30*24*time.Hour, 5)
			} else {
				Dbg("pull: backup creation failed: %v", berr)
			}
		}
	}

	if pullVerbose > 0 {
		renderPullVerbosePlan(cmd.ErrOrStderr(), pullPlan{
			Repo:              repoDisplayPath(),
			Upstream:          upstream,
			FetchRemote:       fetchRemote,
			FetchBranch:       fetchBranch,
			Dirty:             dirty,
			Autostash:         autostash,
			Stashed:           stashed,
			RequestedStrategy: requestedStrategy,
			Strategy:          strategy,
			StrategySource:    strategySource,
			FFOptimized:       ffOptimized,
			PreHEAD:           preHEAD,
			NoRebase:          noRebase,
		})
	}

	// 8) integrate
	fmt.Fprintf(os.Stderr, "%sintegrating %s (%s)...\n", labeler(branchLabel), upstream, strategy)
	if err := executePullStrategy(ctx, client, runner, upstreamRef, strategy, stashed); err != nil {
		return err
	}

	// Summary block: what came in, diffstat, one-line commit list.
	postHEAD := headRev(ctx, runner)
	renderPullSummary(cmd, runner, preHEAD, postHEAD, upstreamRef, strategy, labeler(branchLabel))

	// 9) pop stash — BEFORE the success JSON: a pop conflict means the
	// session is not cleanly updated, and a script that already read
	// result:"updated" would never notice the non-zero exit that follows.
	// This is the one place a dirty-tree pull still stops: the integrated
	// commits touch the same lines as the stashed local edits. The stash
	// stays on the stack so nothing is lost.
	if stashed {
		if err := popStash(ctx, runner); err != nil {
			return WithHint(
				fmt.Errorf("stash pop conflict: local changes clash with the pulled commits: %w", err),
				"resolve the conflict markers, then `git stash drop` (the stash is preserved — list it with `gk stash`)",
			)
		}
	}
	announceStashRestored(cmd.ErrOrStderr(), labeler, branchLabel, stashedFiles)
	emitPullJSON(cmd, pullResultJSON{
		Result: "updated", Branch: current, Upstream: upstream, Strategy: strategy,
		Pre: preHEAD, Post: postHEAD, Ahead: ahead, Behind: behind, Base: baseOutcomes, Autostash: autostashJSON(stashed),
	})
	return nil
}

// resolvePullAutostash decides whether a dirty tree is auto-stashed.
// Precedence: --no-autostash (force off) > --autostash (force on) >
// pull.autostash config (default true, env GK_PULL_AUTOSTASH). The default
// flips the old gate around: rather than ask before integrating, pull
// stashes, integrates, and pops — stopping only if the pop conflicts.
func resolvePullAutostash(cmd *cobra.Command, cfg *config.Config) bool {
	if cmd.Flags().Changed("no-autostash") {
		if no, _ := cmd.Flags().GetBool("no-autostash"); no {
			return false
		}
	}
	if cmd.Flags().Changed("autostash") {
		v, _ := cmd.Flags().GetBool("autostash")
		return v
	}
	return cfg.Pull.Autostash
}

// stashBranchLabel returns the branch name to head the auto-stash status
// line with, falling back to "HEAD" on a detached checkout — matching the
// branchLabel the post-fetch summary lines use.
func stashBranchLabel(current string) string {
	if current == "" {
		return "HEAD"
	}
	return current
}

// countTrackedDirty counts the tracked files that `git stash push` (without
// --include-untracked) will pocket — the same -uno scope IsDirty uses, so
// the "stashed N change" line matches what actually goes into the stash.
func countTrackedDirty(ctx context.Context, r git.Runner) int {
	out, _, err := r.Run(ctx, "status", "--porcelain=v1", "-uno")
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// announceStashRestored prints the "restored N local change" line after a
// clean auto-stash pop. n is 0 on the --no-autostash prompt path (already
// interactive) and on the dirty-but-not-stashable case, so the line is
// emitted only when the default auto-stash actually pocketed something.
func announceStashRestored(w io.Writer, label func(string) string, branchLabel string, n int) {
	if n <= 0 {
		return
	}
	fmt.Fprintf(w, "%s%s\n", label(branchLabel),
		color.New(color.Faint).Sprintf("restored %d local change%s", n, plural(n)))
}

// headRev returns the current HEAD SHA or empty when it cannot be read
// (fresh repo with no commits, detached HEAD parse error, etc.).
func headRev(ctx context.Context, runner git.Runner) string {
	out, _, err := runner.Run(ctx, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// tipSuffix renders the trailing "<sha>  <time>  <subject>" segment of an
// "Already up to date" status line. The short SHA comes from ref as the
// caller already resolved it; a single `git show -s` then appends the tip
// commit's local time (faint; "MM/DD HH:MM", "YY/"-prefixed off-year so a
// stale branch tip is not mistaken for a recent one) and its full subject
// line. Cost is one cheap object read beyond naming the commit — no
// history walk — and the suffix degrades to just the SHA on any error.
func tipSuffix(ctx context.Context, r git.Runner, ref string) string {
	s := color.New(color.Bold).Sprint(shortSHA(ref))
	out, _, err := r.Run(ctx, "show", "-s", "--pretty=format:%ct\x1f%s", ref)
	if err != nil {
		return s
	}
	parts := strings.SplitN(strings.TrimRight(string(out), "\n"), "\x1f", 2)
	if len(parts) != 2 {
		return s
	}
	if ts, perr := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64); perr == nil {
		layout := "01/02 15:04"
		t := time.Unix(ts, 0)
		if t.Year() != time.Now().Year() {
			layout = "06/01/02 15:04"
		}
		s += "  " + color.New(color.Faint).Sprint(t.Format(layout))
	}
	if subj := parts[1]; subj != "" {
		s += "  " + subj
	}
	return s
}

// resolvePullFrom turns the --from argument into (upstream, fetchRemote,
// fetchBranch). Accepts "<remote>" — integrating the branch named like the
// current one — or "<remote>/<branch>". The remote must already be
// registered: silently fetching an arbitrary URL would turn a typo into a
// network probe.
func resolvePullFrom(ctx context.Context, runner git.Runner, from, current string) (string, string, string, error) {
	remotes := listRemotes(ctx, runner)
	name, branch := from, ""
	// Remote names cannot contain '/', so the first slash splits
	// remote/branch unambiguously.
	if i := strings.IndexByte(from, '/'); i > 0 {
		name, branch = from[:i], from[i+1:]
	}
	known := false
	for _, r := range remotes {
		if r == name {
			known = true
			break
		}
	}
	if !known {
		hint := "register it first: git remote add " + name + " <url>"
		if len(remotes) > 0 {
			hint = "registered remotes: " + strings.Join(remotes, ", ") + " — or add one with `git remote add <name> <url>`"
		}
		return "", "", "", WithHint(fmt.Errorf("pull: unknown remote %q in --from", name), hint)
	}
	if branch == "" {
		if current == "" {
			return "", "", "", WithHint(
				fmt.Errorf("pull: --from %s cannot infer a branch on a detached HEAD", name),
				"name it explicitly: --from "+name+"/<branch>",
			)
		}
		branch = current
	}
	if err := guardRef(branch); err != nil {
		return "", "", "", fmt.Errorf("pull: invalid --from branch: %w", err)
	}
	return name + "/" + branch, name, branch, nil
}

// listRemotes returns the registered remote names, in git's order.
func listRemotes(ctx context.Context, r git.Runner) []string {
	out, _, err := r.Run(ctx, "remote")
	if err != nil {
		return nil
	}
	var remotes []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			remotes = append(remotes, l)
		}
	}
	return remotes
}

// tryTrackingUpstream reads the current branch's @{u} and parses it into
// (upstreamRef, fetchRemote, fetchBranch). Returns ok=false when no upstream
// is configured (detached HEAD, branch without tracking, etc.) — in that
// case the caller is responsible for falling back to a base branch.
//
// upstreamRef is a name that git resolves to the remote-tracking ref. It is
// longer than origin/main when a local branch or a tag is also called that.
func tryTrackingUpstream(ctx context.Context, runner git.Runner) (upstream, fetchRemote, fetchBranch string, ok bool) {
	out, _, err := runner.Run(ctx, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	if err != nil {
		return "", "", "", false
	}
	tracking := strings.TrimSpace(string(out))
	name := tracking
	if tracking == "" || strings.HasPrefix(tracking, "remotes/") || strings.HasPrefix(tracking, "refs/") {
		// git prints a longer name, or nothing, when local refs hide the short
		// one. A remote can also be called "remotes" or "refs".
		full := currentUpstreamRef(ctx, runner)
		if !strings.HasPrefix(full, "refs/remotes/") {
			return "", "", "", false
		}
		name = strings.TrimPrefix(full, "refs/remotes/")
		if tracking == "" {
			tracking = full
		}
	}
	if tracking == "@{u}" || !strings.Contains(tracking, "/") {
		return "", "", "", false
	}
	// tracking = "origin/feat/foo" → fetchRemote="origin", fetchBranch="feat/foo"
	// Reject malformed inputs where either side is empty ("origin/" or "/foo")
	// — those values would propagate as empty refs and silently bypass the
	// ahead/behind detection.
	remote, branch, _ := strings.Cut(name, "/")
	if remote == "" || branch == "" {
		return "", "", "", false
	}
	return tracking, remote, branch, true
}

// trackingFromConfig reads branch.<name>.remote / branch.<name>.merge straight
// from git config. `@{u}` resolution (tryTrackingUpstream) fails both when no
// tracking is configured and when it is configured but the remote-tracking ref
// is missing locally; this tells those two states apart so callers can give a
// precise diagnosis instead of "no upstream". ok is true only for a
// named-remote + refs/heads/* pair — local tracking (remote ".") and URL
// remotes have no remote-tracking ref a fetch could restore, so they fall
// through to the legacy fallbacks.
func trackingFromConfig(ctx context.Context, runner git.Runner, branch string) (cfgRemote, cfgBranch string, ok bool) {
	if branch == "" {
		return "", "", false
	}
	remoteOut, _, remoteErr := runner.Run(ctx, "config", "--get", "branch."+branch+".remote")
	if remoteErr != nil {
		return "", "", false
	}
	mergeOut, _, mergeErr := runner.Run(ctx, "config", "--get", "branch."+branch+".merge")
	if mergeErr != nil {
		return "", "", false
	}
	cfgRemote = strings.TrimSpace(string(remoteOut))
	merge := strings.TrimSpace(string(mergeOut))
	if cfgRemote == "" || cfgRemote == "." || strings.ContainsAny(cfgRemote, ":/") {
		return "", "", false
	}
	cfgBranch = strings.TrimPrefix(merge, "refs/heads/")
	if cfgBranch == merge || cfgBranch == "" {
		return "", "", false
	}
	return cfgRemote, cfgBranch, true
}

// computeAheadBehind reports how many commits HEAD has that upstream lacks
// (ahead) and vice versa (behind). It runs a single `git rev-list
// --left-right --count HEAD...upstream` invocation, so the cost is O(merge
// distance), not O(history). Errors propagate so the caller can decide
// whether to abort or fall through to legacy heuristics.
func computeAheadBehind(ctx context.Context, runner git.Runner, upstream string) (ahead, behind int, err error) {
	out, _, runErr := runner.Run(ctx, "rev-list", "--left-right", "--count", "HEAD..."+upstream)
	if runErr != nil {
		return 0, 0, runErr
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("rev-list output malformed: %q", out)
	}
	a, aerr := strconv.Atoi(fields[0])
	if aerr != nil {
		return 0, 0, fmt.Errorf("ahead parse: %w", aerr)
	}
	b, berr := strconv.Atoi(fields[1])
	if berr != nil {
		return 0, 0, fmt.Errorf("behind parse: %w", berr)
	}
	return a, b, nil
}

func pullFetchFailureHint(ctx context.Context, runner git.Runner, remote, branch string, err error) string {
	if remote == "" {
		remote = "origin"
	}
	msg := strings.ToLower(errorWithGitStderr(err))
	remoteLower := strings.ToLower(remote)
	remotes, remotesKnown := configuredRemotes(ctx, runner)

	switch {
	case strings.Contains(msg, "'"+remoteLower+"' does not appear to be a git repository") ||
		(strings.Contains(msg, "does not appear to be a git repository") && strings.Contains(msg, remoteLower)):
		if remotesKnown && len(remotes) == 0 {
			return fmt.Sprintf("no git remote is configured; add one with `git remote add %s <url>`, then retry `gk pull`", remote)
		}
		if remotesKnown && !hasRemote(remotes, remote) {
			return fmt.Sprintf("remote %q is not configured (available: %s); add it with `git remote add %s <url>` or set `.gk.yaml` remote to an existing remote", remote, strings.Join(remotes, ", "), remote)
		}
		if url := remoteURL(ctx, runner, remote); url != "" {
			return fmt.Sprintf("remote %s points to %s but fetch failed; check access, or update it with `git remote set-url %s <url>`", remote, url, remote)
		}
		return fmt.Sprintf("check `git remote -v`; if %s is missing, run `git remote add %s <url>`; if it is wrong, run `git remote set-url %s <url>`", remote, remote, remote)
	case strings.Contains(msg, "couldn't find remote ref") ||
		strings.Contains(msg, "could not find remote ref"):
		if branch != "" {
			return fmt.Sprintf("`%s/%s` was not found; run `git fetch %s` and check the branch name, or choose another base with `gk pull --base <branch>`", remote, branch, remote)
		}
		return fmt.Sprintf("the remote ref was not found; run `git fetch %s` and check the branch name", remote)
	case strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "authentication failed") ||
		strings.Contains(msg, "could not read username") ||
		strings.Contains(msg, "repository not found"):
		return fmt.Sprintf("check access to %s with `git remote -v`; fix credentials or update the URL with `git remote set-url %s <url>`", remote, remote)
	case strings.Contains(msg, "could not resolve hostname") ||
		strings.Contains(msg, "couldn't resolve host") ||
		strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "operation timed out") ||
		strings.Contains(msg, "tls handshake timeout"):
		return fmt.Sprintf("check network/VPN/DNS, then retry `gk pull`; raw check: `%s`", gitFetchCommand(remote, branch))
	case strings.Contains(msg, "could not read from remote repository"):
		return fmt.Sprintf("check that %s exists and you have access: `git remote -v`; then retry `gk pull`", remote)
	default:
		return fmt.Sprintf("run `%s` to inspect the raw git error, then fix the remote or credentials and retry `gk pull`", gitFetchCommand(remote, branch))
	}
}

func errorWithGitStderr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	var exitErr *git.ExitError
	if errors.As(err, &exitErr) && strings.TrimSpace(exitErr.Stderr) != "" {
		msg += "\n" + exitErr.Stderr
	}
	return msg
}

func gitFetchCommand(remote, branch string) string {
	remote = strings.TrimSpace(remote)
	branch = strings.TrimSpace(branch)
	if remote == "" {
		remote = "origin"
	}
	if branch == "" {
		return "git fetch " + remote
	}
	return "git fetch " + remote + " " + branch
}

// printDivergenceRefusal renders a multi-line explanation when gk pull
// declines to integrate a diverged history without explicit consent. It
// shows the local commits at risk (their SHA will be rewritten on rebase)
// plus an upstream count, then enumerates the three resolution paths:
// rebase, merge, or fetch-only.
func printDivergenceRefusal(w io.Writer, runner git.Runner, ctx context.Context, upstreamRef string, ahead, behind int) {
	upstream := strings.TrimPrefix(upstreamRef, "refs/remotes/")
	bold := color.New(color.Bold).SprintFunc()
	yellow := color.YellowString
	faint := color.New(color.Faint).SprintFunc()

	// Section 1 — DIVERGED. Headline summary uses the same ↑/↓ shape
	// as `gk status` / `gk doctor` so users recognise it instantly,
	// and the chrome violet matches ui.SectionDiverged across the CLI.
	body := []string{
		fmt.Sprintf("local has %s unpushed commit%s, upstream %s has %s new commit%s.",
			bold(strconv.Itoa(ahead)), plural(ahead),
			bold(upstream),
			bold(strconv.Itoa(behind)), plural(behind)),
	}

	// At-risk local commits (capped). Rendered as a sub-block inside
	// the same DIVERGED section — splitting them into a separate
	// section would over-fragment what is conceptually one warning.
	if commits, _, err := runner.Run(ctx, "log",
		fmt.Sprintf("--max-count=%d", pullCommitLimit),
		"--topo-order",
		"--pretty=format:%h %s",
		upstreamRef+"..HEAD",
	); err == nil {
		lines := strings.Split(strings.TrimRight(string(commits), "\n"), "\n")
		if len(lines) > 0 && lines[0] != "" {
			body = append(body, "", "at-risk SHAs (rewritten on rebase):")
			for _, line := range lines {
				if line == "" {
					continue
				}
				parts := strings.SplitN(line, " ", 2)
				if len(parts) == 2 {
					body = append(body, fmt.Sprintf("  %s  %s", yellow(parts[0]), parts[1]))
				}
			}
			if ahead > pullCommitLimit {
				body = append(body, fmt.Sprintf("  %s", faint(fmt.Sprintf("… +%d more", ahead-pullCommitLimit))))
			}
		}
	}

	divSummary := fmt.Sprintf("↑%d you · ↓%d %s", ahead, behind, upstream)
	fmt.Fprint(w, ui.RenderSection("diverged", divSummary, body, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionColor("diverged"),
	}))

	// Section 2 — PICK ONE. Orange chrome (SectionAction) signals
	// "this is the call to action"; consistent with NEXT in `gk
	// status`. Manual padding so labels line up — fmt's %-Ns padding
	// would mis-count after ANSI escapes.
	formatOpt := func(cmd, desc string) string {
		const labelWidth = 22
		pad := labelWidth - len(cmd)
		if pad < 1 {
			pad = 1
		}
		return bold(cmd) + strings.Repeat(" ", pad) + faint(desc)
	}
	options := []string{
		formatOpt("gk pull --rebase", "replay local on top of upstream (rewrites SHA)"),
		formatOpt("gk pull --merge", "create a merge commit (preserves SHA)"),
		formatOpt("gk pull --fetch-only", "just fetch, decide later"),
		"",
		faint("a backup ref is created automatically before --rebase or --merge."),
	}
	fmt.Fprint(w, ui.RenderSection("pick one", "", options, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionAction,
	}))
}

// resolveStrategyFromRunner is the testable core of the strategy
// resolution chain (--strategy → pull.strategy → git config pull.rebase
// → rebase default); it accepts a git.Runner and the raw config string.
func resolveStrategyFromRunner(ctx context.Context, flag, cfgStrategy string, runner git.Runner) string {
	if flag != "" && flag != pullStrategyAuto {
		return flag
	}
	if cfgStrategy != "" && cfgStrategy != pullStrategyAuto {
		return cfgStrategy
	}
	// git config pull.rebase: "true"/"1" → rebase, "false"/"0" → merge
	if out, _, err := runner.Run(ctx, "config", "--get", "pull.rebase"); err == nil {
		switch strings.TrimSpace(string(out)) {
		case "true", "1", "yes":
			return pullStrategyRebase
		case "false", "0", "no":
			return pullStrategyMerge
		}
	}
	return pullStrategyRebase
}

func resolveStrategyWithSource(ctx context.Context, flag string, cfg *config.Config, runner git.Runner) (string, string) {
	return resolveIntegrationStrategy(ctx, flag, cfg.Pull.Strategy, ".gk.yaml pull.strategy", runner)
}

// isFastForwardPossible reports whether HEAD is an ancestor of upstream,
// meaning a fast-forward integration is possible without any divergence.
func isFastForwardPossible(ctx context.Context, runner git.Runner, upstream string) bool {
	_, _, err := runner.Run(ctx, "merge-base", "--is-ancestor", "HEAD", upstream)
	return err == nil
}

// executePullStrategy runs the chosen integration strategy and maps conflicts
// to ConflictError so the caller can os.Exit with the right code.
func executePullStrategy(ctx context.Context, client *git.Client, runner *git.ExecRunner, upstream, strategy string, stashed bool) error {
	// git copies the name into merge commits and conflict markers, so give it
	// the shortest one that still resolves to this ref.
	if strings.HasPrefix(upstream, "refs/") {
		if out, _, err := runner.Run(ctx, "rev-parse", "--abbrev-ref", upstream); err == nil {
			upstream = strings.TrimSpace(string(out))
		}
	}
	switch strategy {
	case pullStrategyFFOnly:
		stdout, stderr, err := runner.Run(ctx, "merge", "--ff-only", upstream)
		if err != nil {
			combined := string(stdout) + string(stderr)
			if strings.Contains(combined, "Not possible to fast-forward") ||
				strings.Contains(combined, "fatal: Not possible") {
				return fmt.Errorf("fast-forward not possible — histories have diverged; try --strategy rebase or --strategy merge")
			}
			return fmt.Errorf("merge --ff-only: %w", err)
		}
		_ = stdout
		_ = stderr

	case pullStrategyMerge:
		stdout, stderr, err := runner.Run(ctx, "merge", "--no-edit", upstream)
		if err != nil {
			combined := string(stdout) + string(stderr)
			if strings.Contains(combined, "CONFLICT") || strings.Contains(combined, "Merge conflict") {
				printIntegrationConflict(os.Stderr, ctx, client, runner, "merge", stashed)
				return &ConflictError{Code: 3, Stashed: stashed}
			}
			return fmt.Errorf("merge: %w\n%s", err, strings.TrimSpace(combined))
		}
		_ = stdout
		_ = stderr

	default: // rebase
		res, err := client.RebaseOnto(ctx, upstream)
		if err != nil {
			return err
		}
		if res.Conflict {
			printIntegrationConflict(os.Stderr, ctx, client, runner, "rebase", stashed)
			return &ConflictError{Code: 3, Stashed: stashed}
		}
		_ = res
	}
	return nil
}

// inProgressLabel maps a gitstate StateKind to a human label suitable
// for the "a X is in progress" sentence. Kept narrow on purpose — only
// the operations that conflict with `gk pull`'s preconditions need a
// label here. Anything else falls through to "git operation".
func inProgressLabel(k gitstate.StateKind) string {
	switch k {
	case gitstate.StateRebaseMerge, gitstate.StateRebaseApply:
		return "rebase"
	case gitstate.StateMerge:
		return "merge"
	case gitstate.StateCherryPick:
		return "cherry-pick"
	case gitstate.StateRevert:
		return "revert"
	default:
		return "git operation"
	}
}

// printPullBlockedByState explains why `gk pull` refuses to proceed
// when a prior integration is still paused. Output is composed of
// three bar sections — BLOCKED (the diagnosis + conflict file lists),
// RESOLVE FIRST (the recovery commands), and an optional BACKUP — so
// the layout matches `gk pull --rebase` divergence and the rest of
// the gk visual family. Sub-renderers (renderConflictFileLists,
// renderInlineConflicts) emit into a buffer so their multi-line
// content lands inside the BLOCKED section's body indent rather than
// flowing flush-left between sections.
func printPullBlockedByState(w io.Writer, ctx context.Context, client *git.Client, runner git.Runner, kind gitstate.StateKind) {
	red := color.RedString
	green := color.GreenString
	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()

	label := inProgressLabel(kind)

	repoDir := ""
	if er, ok := runner.(*git.ExecRunner); ok {
		repoDir = er.Dir
	}

	// Capture sub-renderer output so the file lists + inline conflict
	// excerpts can be inlined as body lines under the BLOCKED bar.
	// Sub-renderers already include their own leading indent; the
	// section adds its own indent on top, which compounds — accept
	// the resulting deeper indent as a deliberate "this is detail
	// inside the diagnosis" cue.
	var detailBuf bytes.Buffer
	var info *git.RebaseConflictInfo
	switch kind {
	case gitstate.StateRebaseMerge, gitstate.StateRebaseApply:
		info, _ = client.RebaseConflictStatus(ctx)
		if info != nil {
			if info.StoppedSHA != "" {
				short := info.StoppedSHA
				if len(short) > 7 {
					short = short[:7]
				}
				if info.StoppedSubj != "" {
					fmt.Fprintf(&detailBuf, "paused on %s  %s\n", bold(short), info.StoppedSubj)
				} else {
					fmt.Fprintf(&detailBuf, "paused on %s\n", bold(short))
				}
			}
			if info.Total > 0 {
				fmt.Fprintf(&detailBuf, "progress %d/%d\n", info.Done, info.Total)
			}
			renderConflictFileLists(&detailBuf, info, red, green)
		} else {
			info = probeUnmergedFiles(ctx, runner)
			renderConflictFileLists(&detailBuf, info, red, green)
		}
	default:
		info = probeUnmergedFiles(ctx, runner)
		renderConflictFileLists(&detailBuf, info, red, green)
	}

	if info != nil && len(info.Unmerged) > 0 {
		renderInlineConflicts(&detailBuf, repoDir, info.Unmerged)
	}

	summary := fmt.Sprintf("cannot pull: a %s is already in progress", bold(label))
	bodyLines := splitTrailing(detailBuf.String())
	fmt.Fprint(w, ui.RenderSection("blocked", summary, bodyLines, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionAction,
	}))

	// RESOLVE FIRST — recovery commands. Manual padding so descriptions
	// align under coloured labels (fmt's %-Ns padding miscounts after
	// ANSI escapes). The section's inline summary slot is left empty
	// because the body itself is the call to action.
	resolveBody := []string{
		"1. fix conflict markers — pick one:",
		"     " + bold(selfRewrite("gk resolve")) + "             " + faint("AI-assisted (preview with --dry-run)"),
		"     " + bold(selfRewrite("gk resolve --strategy ours")) + "   " + faint("take HEAD across all conflicts"),
		"     " + bold(selfRewrite("gk resolve --strategy theirs")) + " " + faint("take incoming across all conflicts"),
		"     " + faint("manual:") + "            " + faint("edit each file, then "+bold("git add <file>")),
	}
	if kind == gitstate.StateRebaseMerge || kind == gitstate.StateRebaseApply {
		resolveBody = append(resolveBody,
			"2. "+bold(selfRewrite("gk continue"))+"         "+faint("(finish the paused rebase)"),
			"   "+bold(selfRewrite("gk abort"))+"            "+faint("(discard the rebase, return to pre-pull state)"),
		)
	} else {
		resolveBody = append(resolveBody,
			"2. "+bold(selfRewrite("gk continue"))+"         "+faint("(complete the paused operation)"),
			"   "+bold(selfRewrite("gk abort"))+"            "+faint("(discard it)"),
		)
	}
	resolveBody = append(resolveBody, "", faint("then re-run `gk pull`."))
	fmt.Fprint(w, ui.RenderSection("resolve first", "", resolveBody, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionAction,
	}))

	// Optional BACKUP — only when a backup ref exists for the current
	// branch. The ref itself is the headline; no body needed.
	if branch, err := client.CurrentBranch(ctx); err == nil && branch != "" {
		if ref := client.LatestBackupRef(ctx, branch); ref != "" {
			fmt.Fprint(w, ui.RenderSection("backup", ref, nil, ui.SectionOpts{
				Layout: ui.SectionLayoutBar,
				Color:  ui.SectionMuted,
			}))
		}
	}
}

// splitTrailing splits s on \n and drops a single trailing empty
// element produced by content that ends in \n. Empty input returns nil
// so callers can pass the result straight to ui.RenderSection without
// leaving a stray blank body row.
func splitTrailing(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// printIntegrationConflict renders a richer paused-integration banner
// than the previous one-liner: which commit stopped the rebase, how
// far through the plan we are, which files still carry markers, which
// auto-merged cleanly, and what to type next. mode is "rebase" or
// "merge"; the resolution commands differ slightly between them.
//
// Output is composed of bar sections — PAUSED (diagnosis + conflict
// detail captured from sub-renderers), RESOLVE (recovery commands),
// optional BACKUP (recovery ref), and optional AUTOSTASH (the
// "stash still applied" warning). Mirrors printPullBlockedByState so
// the user sees the same shape whether they collide on a fresh pull
// or run pull while one is already paused.
func printIntegrationConflict(w io.Writer, ctx context.Context, client *git.Client, runner git.Runner, mode string, stashed bool) {
	red := color.RedString
	green := color.GreenString
	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()

	repoDir := ""
	if er, ok := runner.(*git.ExecRunner); ok {
		repoDir = er.Dir
	}

	// Capture paused-state detail + conflict file lists + inline
	// conflict preview into a buffer so they sit inside the PAUSED
	// section's body indent.
	var detailBuf bytes.Buffer
	var info *git.RebaseConflictInfo
	if mode == "rebase" {
		info, _ = client.RebaseConflictStatus(ctx)
		if info != nil {
			if info.StoppedSHA != "" {
				short := info.StoppedSHA
				if len(short) > 7 {
					short = short[:7]
				}
				if info.StoppedSubj != "" {
					fmt.Fprintf(&detailBuf, "applying %s  %s\n", bold(short), info.StoppedSubj)
				} else {
					fmt.Fprintf(&detailBuf, "applying %s\n", bold(short))
				}
			}
			if info.Total > 0 {
				fmt.Fprintf(&detailBuf, "progress %d/%d  %s\n",
					info.Done, info.Total,
					faint(fmt.Sprintf("(%d remaining after this)", info.Remaining())))
			}
			renderConflictFileLists(&detailBuf, info, red, green)
		} else {
			info = probeUnmergedFiles(ctx, runner)
			renderConflictFileLists(&detailBuf, info, red, green)
		}
	} else {
		info = probeUnmergedFiles(ctx, runner)
		renderConflictFileLists(&detailBuf, info, red, green)
	}

	if info != nil && len(info.Unmerged) > 0 {
		renderInlineConflicts(&detailBuf, repoDir, info.Unmerged)
	}

	summary := fmt.Sprintf("%s paused on conflict", mode)
	bodyLines := splitTrailing(detailBuf.String())
	fmt.Fprint(w, ui.RenderSection("paused", summary, bodyLines, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionAction,
	}))

	// RESOLVE — recovery commands. Manual padding so descriptions
	// align under coloured labels (fmt's %-Ns padding miscounts after
	// ANSI escapes).
	resolveBody := []string{
		"1. fix conflict markers — pick one:",
		"     " + bold(selfRewrite("gk resolve")) + "             " + faint("AI-assisted (preview with --dry-run)"),
		"     " + bold(selfRewrite("gk resolve --strategy ours")) + "   " + faint("take HEAD across all conflicts"),
		"     " + bold(selfRewrite("gk resolve --strategy theirs")) + " " + faint("take incoming across all conflicts"),
		"     " + faint("manual:") + "            " + faint("edit each file, remove "+bold("<<<<<<<")+" / "+bold("=======")+" / "+bold(">>>>>>>")+" markers, then "+bold("git add <file>")),
	}
	if mode == "rebase" {
		resolveBody = append(resolveBody,
			"2. "+bold(selfRewrite("gk continue"))+"         "+faint("(finish this commit, proceed to next pick)"),
			"   "+bold(selfRewrite("gk abort"))+"            "+faint("(give up rebase, return to pre-pull state)"),
		)
	} else {
		resolveBody = append(resolveBody,
			"2. "+bold(selfRewrite("gk continue"))+"         "+faint("(create the merge commit)"),
			"   "+bold(selfRewrite("gk abort"))+"            "+faint("(discard the merge attempt)"),
		)
	}
	fmt.Fprint(w, ui.RenderSection("resolve", "", resolveBody, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionAction,
	}))

	// Optional BACKUP — ref headline + recover-hint body.
	if branch, err := client.CurrentBranch(ctx); err == nil && branch != "" {
		if ref := client.LatestBackupRef(ctx, branch); ref != "" {
			fmt.Fprint(w, ui.RenderSection("backup", ref, []string{
				faint("→ recover with `git reset --hard " + ref + "` if you need to bail"),
			}, ui.SectionOpts{
				Layout: ui.SectionLayoutBar,
				Color:  ui.SectionMuted,
			}))
		}
	}

	// Optional AUTOSTASH warning — only when the integration ran with
	// an autostash that's still applied. SectionCaution (mustard)
	// matches the doctor WARN tier.
	if stashed {
		fmt.Fprint(w, ui.RenderSection("autostash", "still applied — pop manually with `git stash pop` if you abort", nil, ui.SectionOpts{
			Layout: ui.SectionLayoutBar,
			Color:  ui.SectionCaution,
		}))
	}
}

// probeUnmergedFiles is a fallback for code paths where we don't have
// the full RebaseConflictInfo (merge conflict, rebase-apply legacy).
// It populates only the file lists from porcelain output.
func probeUnmergedFiles(ctx context.Context, runner git.Runner) *git.RebaseConflictInfo {
	info := &git.RebaseConflictInfo{}
	if out, _, err := runner.Run(ctx, "diff", "--name-only", "--diff-filter=U"); err == nil {
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			if line != "" {
				info.Unmerged = append(info.Unmerged, line)
			}
		}
	}
	if out, _, err := runner.Run(ctx, "diff", "--name-only", "--cached", "--diff-filter=ACMRT"); err == nil {
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			if line != "" {
				info.Staged = append(info.Staged, line)
			}
		}
	}
	return info
}

func renderConflictFileLists(w io.Writer, info *git.RebaseConflictInfo, red, green func(string, ...interface{}) string) {
	if info == nil {
		return
	}
	if len(info.Unmerged) > 0 {
		fmt.Fprintf(w, "\n  %s files with conflicts (need manual resolution):\n", red("✗"))
		for _, f := range info.Unmerged {
			fmt.Fprintf(w, "    %s\n", red(f))
		}
	}
	if len(info.Staged) > 0 {
		fmt.Fprintf(w, "\n  %s files already staged (auto-merged or resolved):\n", green("✓"))
		for _, f := range info.Staged {
			fmt.Fprintf(w, "    %s\n", green(f))
		}
	}
}

func popStash(ctx context.Context, r git.Runner) error {
	_, stderr, err := r.Run(ctx, "stash", "pop", "--index")
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

// pullCommitLimit caps the one-line commit listing in renderPullSummary.
// Ten entries is enough to recognise a sprint's worth of catch-up without
// overflowing a terminal; the `+N more` footer advertises the remainder.
const pullCommitLimit = 10

type pullPlan struct {
	Repo              string
	Upstream          string
	FetchRemote       string
	FetchBranch       string
	Dirty             bool
	Autostash         bool
	Stashed           bool
	RequestedStrategy string
	Strategy          string
	StrategySource    string
	FFOptimized       bool
	PreHEAD           string
	NoRebase          bool
}

func renderPullVerbosePlan(w io.Writer, plan pullPlan) {
	dirty := "clean"
	dirtyNote := ""
	if plan.Dirty {
		dirty = "dirty"
		if plan.Stashed {
			dirtyNote = "autostashed"
		} else if plan.Autostash {
			dirtyNote = "autostash requested"
		}
	}

	strategy := plan.Strategy
	strategyNote := plan.StrategySource
	if plan.FFOptimized {
		strategy = plan.RequestedStrategy + " → " + plan.Strategy
		strategyNote = "fast-forward possible"
	}
	if plan.NoRebase {
		strategy = "fetch-only"
		strategyNote = "--no-rebase"
	}

	rows := []ui.SummaryRow{
		{Key: "repo", Value: plan.Repo},
		{Key: "upstream", Value: plan.Upstream, Note: "fetch " + plan.FetchRemote + " " + plan.FetchBranch},
		{Key: "strategy", Value: strategy, Note: strategyNote},
		{Key: "dirty", Value: dirty, Note: dirtyNote},
	}
	if plan.PreHEAD != "" {
		rows = append(rows, ui.SummaryRow{Key: "head", Value: shortSHA(plan.PreHEAD)})
	}
	block := ui.SummaryTable(rows)
	if NoColorFlag() {
		block = ui.PlainSummaryTable(rows)
	}
	if block != "" {
		fmt.Fprintln(w, block)
	}
}

// renderPullSummary prints a compact block describing what the
// integration actually changed — range, commit count, one-line subject
// list, and diffstat. When pre == post nothing changed; we emit the
// single "already up to date at <sha>" line so the user still confirms
// what HEAD resolved to. All output goes to stderr to match the rest
// of gk pull's progress stream.
//
// label is the pre-rendered branch-column prefix for the headline lines
// ("" for none) — with --with-base the output mixes two branches, so each
// headline names whose status it is. Detail lines (commit list, diffstat)
// stay unprefixed; they indent under their headline.
//
// upstream is the post-fetch remote-tracking ref (e.g. "refs/remotes/origin/main").
// Rebase rewrites the SHAs of any local commits that were ahead, so pre
// (the local tip before integration) is no longer an ancestor of post —
// pre..post would then span both the newly-fetched upstream commits and
// the user's own rewritten commits. The commit count and one-line list use
// pre..upstream instead in that case, which only ever contains commits
// upstream actually contributed. ff-only/merge never rewrite pre, so
// pre..post already names exactly the incoming commits there and is left
// untouched. The headline and diffstat intentionally keep pre..post in all
// cases — they describe what HEAD became, not what came from upstream.
func renderPullSummary(cmd *cobra.Command, runner git.Runner, pre, post, upstream, strategy, label string) {
	ctx := cmd.Context()
	out := cmd.ErrOrStderr()
	faint := color.New(color.Faint).SprintFunc()
	bold := color.New(color.Bold).SprintFunc()

	if pre == "" || post == "" {
		// Can't diff without both refs. Stay silent rather than lie.
		return
	}
	if pre == post {
		fmt.Fprintf(out, "%sAlready up to date  %s\n", label, tipSuffix(ctx, runner, post))
		return
	}

	incomingRange := pre + ".." + post
	if strategy == pullStrategyRebase && upstream != "" {
		incomingRange = pre + ".." + upstream
	}

	// Commit count — cheap single-call roll-up.
	count := 0
	if n, _, err := runner.Run(ctx, "rev-list", "--count", incomingRange); err == nil {
		count, _ = strconv.Atoi(strings.TrimSpace(string(n)))
	}

	header := fmt.Sprintf("updated %s → %s", bold(shortSHA(pre)), bold(shortSHA(post)))
	meta := fmt.Sprintf("(+%d commit%s · %s)", count, plural(count), strategy)
	fmt.Fprintf(out, "%s%s  %s\n", label, header, faint(meta))

	// One-line commit list. Format fields with unit-separator (\x1f) so
	// subjects containing tabs/pipes do not split mid-row.
	commits, _, err := runner.Run(ctx, "log",
		fmt.Sprintf("--max-count=%d", pullCommitLimit),
		"--topo-order",
		"--pretty=format:%h\x1f%s\x1f%an\x1f%at",
		incomingRange,
	)
	if err == nil {
		lines := strings.Split(strings.TrimRight(string(commits), "\n"), "\n")
		for _, line := range lines {
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\x1f", 4)
			if len(parts) != 4 {
				continue
			}
			sha, subj, author, atStr := parts[0], parts[1], parts[2], parts[3]
			age := "now"
			if ts, err := strconv.ParseInt(strings.TrimSpace(atStr), 10, 64); err == nil {
				if a := formatAge(time.Since(time.Unix(ts, 0))); a != "" {
					age = a
				}
			}
			meta := fmt.Sprintf("<%s · %s>", author, age)
			fmt.Fprintf(out, "  %s  %s  %s\n", color.YellowString(sha), subj, faint(meta))
		}
		if count > pullCommitLimit {
			fmt.Fprintf(out, "  %s\n", faint(fmt.Sprintf("… +%d more", count-pullCommitLimit)))
		}
	}

	// Diffstat summary. `--shortstat` prints "N files changed, X insertions(+), Y deletions(-)".
	if stat, _, err := runner.Run(ctx, "diff", "--shortstat", pre+".."+post); err == nil {
		if s := strings.TrimSpace(string(stat)); s != "" {
			fmt.Fprintln(out, faint(s))
		}
	}
}

// renderFetchOnlySummary is the --no-rebase counterpart to
// renderPullSummary. After a fetch-only run we cannot describe "what
// integrated" (nothing did), so instead we surface how many upstream
// commits are now waiting locally and hint at the follow-up command.
func renderFetchOnlySummary(cmd *cobra.Command, runner git.Runner, upstreamRef string) {
	upstream := strings.TrimPrefix(upstreamRef, "refs/remotes/")
	ctx := cmd.Context()
	out := cmd.ErrOrStderr()
	faint := color.New(color.Faint).SprintFunc()

	// rev-list --left-right --count HEAD...upstream prints "ahead\tbehind".
	raw, _, err := runner.Run(ctx, "rev-list", "--left-right", "--count", "HEAD..."+upstreamRef)
	if err != nil {
		fmt.Fprintln(out, "fetched; integrate with `gk pull`")
		return
	}
	fields := strings.Fields(strings.TrimSpace(string(raw)))
	if len(fields) != 2 {
		fmt.Fprintln(out, "fetched; integrate with `gk pull`")
		return
	}
	ahead, _ := strconv.Atoi(fields[0])
	behind, _ := strconv.Atoi(fields[1])

	switch {
	case ahead == 0 && behind == 0:
		fmt.Fprintln(out, "Already up to date")
	case behind > 0 && ahead == 0:
		fmt.Fprintf(out, "fetched %s: %s %s waiting  %s\n",
			upstream,
			color.GreenString("+%d", behind),
			plural2(behind, "commit"),
			faint("(run `gk pull` to integrate)"))
	case behind > 0 && ahead > 0:
		fmt.Fprintf(out, "fetched %s: ↑%d local · ↓%d upstream  %s\n",
			upstream, ahead, behind,
			faint("(diverged — run `gk pull` to rebase/merge)"))
	case ahead > 0:
		fmt.Fprintf(out, "fetched %s: ↑%d local, upstream unchanged\n", upstream, ahead)
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func plural2(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

func popStashBestEffort(ctx context.Context, r git.Runner) {
	_, _, _ = r.Run(ctx, "stash", "pop", "--index")
}
