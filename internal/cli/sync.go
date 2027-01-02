package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/branchparent"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/gitsafe"
	"github.com/x-mesh/gk/internal/ui"
)

// DivergedError is returned when the legacy --upstream-only path detects
// a branch that cannot be fast-forwarded because it has local commits not
// present upstream. The caller should exit with Code.
type DivergedError struct {
	Code   int
	Branch string
}

func (e *DivergedError) Error() string {
	return fmt.Sprintf("branch %q has diverged from upstream — use `gk pull` to rebase", e.Branch)
}

const deprecationEnvVar = "GK_SUPPRESS_DEPRECATION"

func init() {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Rebase the current branch onto its (local) base",
		Long: `Integrates the local base branch into the current branch.
Operates entirely on local refs by default — no network. Fast-forwards
when the current branch is already an ancestor of <base>; otherwise
rebases (configurable).

This is the "trunk-relative rebase" half of the gk pull/sync split:

  gk pull   ←  network: fetch <remote>/<self> and integrate
  gk sync   ←  local:   rebase HEAD onto local <base>

To refresh local <base> from the remote first, either:
  gk checkout <base> && gk pull           (explicit two-step)
  gk sync --fetch                         (fetch + ff local <base> + sync)

Strategy resolution order (first match wins):
  1. --strategy flag
  2. sync.strategy in .gk.yaml
  3. git config pull.rebase  (true→rebase, false→merge)
  4. default: rebase

Self-FF: when ` + "`origin/<self>`" + ` is strictly ahead of the local branch
(e.g., another machine pushed earlier), gk fast-forwards before integrating
the base. Diverged self refs are skipped silently.

When local <base> differs from <remote>/<base>, gk sync prints a hint but
does not block — the user explicitly asked for "from local <base>".

Legacy: --upstream-only preserves the v0.6 sync semantics (fetch + FF to
` + "`origin/<self>`" + ` only, never integrate base) for one release. It is
removed in v0.8; ` + "`gk pull`" + ` covers the same ground.

Exit codes:
  0  integration succeeded or already up to date
  1  general error (missing local base, dirty tree without --autostash, etc.)
  3  rebase/merge conflict (resume with gk continue / gk abort)
  4  diverged but --strategy ff-only refused divergence`,
		RunE: runSync,
	}
	cmd.Flags().String("base", "", "base branch (auto-detect if empty)")
	cmd.Flags().String("strategy", "", "integration strategy: rebase|merge|ff-only|auto")
	cmd.Flags().Bool("fetch", false, "fetch <remote>/<base> and fast-forward local <base> before integrating")
	cmd.Flags().Bool("fetch-only", false, "fetch <remote>/<base> and ff local <base>; skip integration")
	cmd.Flags().Bool("no-fetch", false, "deprecated: default behaviour is now no-fetch; flag retained as a no-op alias")
	cmd.Flags().Bool("autostash", false, "stash dirty changes before integration, pop after")
	cmd.Flags().Bool("upstream-only", false, "legacy v0.6 behaviour: FF current branch to origin/<self> only (deprecated, removed in v0.8)")
	rootCmd.AddCommand(cmd)
}

func runSync(cmd *cobra.Command, _ []string) error {
	err := runSyncCore(cmd)
	var de *DivergedError
	if errors.As(err, &de) {
		os.Exit(de.Code)
	}
	var ce *ConflictError
	if errors.As(err, &ce) {
		os.Exit(ce.Code)
	}
	return err
}

// runSyncCore is the new "catch up to base" logic. The legacy upstream-FF
// behaviour is preserved behind --upstream-only and lives in runSyncLegacy.
func runSyncCore(cmd *cobra.Command) error {
	upstreamOnly, _ := cmd.Flags().GetBool("upstream-only")
	if upstreamOnly {
		return runSyncLegacy(cmd)
	}

	cfg, _ := config.Load(cmd.Flags())
	if cfg == nil {
		d := config.Defaults()
		cfg = &d
	}

	base, _ := cmd.Flags().GetString("base")
	// An explicitly empty --base ("") is treated as unset, not as an override:
	// it falls through to the config base below AND must not suppress the
	// gk-parent resolution — otherwise `--base ""` would silently pin to
	// config/origin, contradicting the empty-means-auto-detect intent.
	baseExplicit := cmd.Flags().Changed("base") && base != ""
	if base == "" {
		base = cfg.BaseBranch
	}
	strategyFlag, _ := cmd.Flags().GetString("strategy")
	fetchFlag, _ := cmd.Flags().GetBool("fetch")
	fetchOnly, _ := cmd.Flags().GetBool("fetch-only")
	autostash, _ := cmd.Flags().GetBool("autostash")
	// --no-fetch is now the default. Kept as an explicit opt-out so
	// existing scripts that pass it for clarity keep working — but if
	// the user combines it with --fetch / --fetch-only the intent is
	// contradictory and we must reject rather than silently letting
	// --fetch win (the previous code read --no-fetch and discarded it,
	// which made `gk sync --fetch --no-fetch` fetch anyway).
	noFetch, _ := cmd.Flags().GetBool("no-fetch")

	switch {
	case fetchOnly && fetchFlag:
		return errors.New("--fetch-only and --fetch are mutually exclusive")
	case noFetch && fetchFlag:
		return errors.New("--no-fetch and --fetch are mutually exclusive")
	case noFetch && fetchOnly:
		return errors.New("--no-fetch and --fetch-only are mutually exclusive")
	}

	repo := RepoFlag()
	runner := &git.ExecRunner{Dir: repo}
	client := git.NewClient(runner)
	ctx := cmd.Context()

	// DefaultBranch collapses any git failure into ErrNoDefaultBranch, so a
	// missing repo would otherwise surface as a misleading "could not determine
	// base branch" message. Guard up front and let FormatError render the
	// standard not-a-repo guidance.
	if err := ensureGitRepo(ctx, runner); err != nil {
		return err
	}

	remote := cfg.Remote
	if remote == "" {
		remote = "origin"
	}

	currentBranch, err := client.CurrentBranch(ctx)
	if err != nil {
		return fmt.Errorf("cannot determine current branch: %w", err)
	}

	// Base resolution priority: explicit --base > recorded gk-parent >
	// config base > origin/HEAD. The gk-parent (the branch this one forked
	// from) is a more specific base than the repo-wide default, so a worktree
	// cut from develop syncs onto develop rather than main — matching how
	// status picks its comparison base (status_branch.go). Resolving the
	// parent before the DefaultBranch lookup also lets a branch with a
	// recorded parent sync in a repo that has no remote configured.
	//
	// ExplicitOnly: sync rebases onto the base, so — like land's merge
	// destination — the target must come from an explicit gk-parent, never a
	// reflog heuristic. An unset parent falls through to origin/HEAD.
	if !baseExplicit {
		if parent, _, ok := branchparent.NewResolver(client).ExplicitOnly().ResolveParent(ctx, currentBranch); ok {
			base = parent
		}
	}
	if base == "" {
		detected, err := client.DefaultBranch(ctx, remote)
		if err != nil {
			// DefaultBranch only reads remote-tracking refs, but sync rebases
			// onto the local base, so a repo with no remote yet can still name
			// its trunk locally.
			detected = localTrunkBranch(ctx, runner)
			if detected == "" {
				return fmt.Errorf("could not determine base branch: %w (use --base)", err)
			}
		}
		base = detected
	}

	if err := client.CheckRefFormat(ctx, base); err != nil {
		return fmt.Errorf("invalid base branch %q: %w", base, err)
	}
	if currentBranch == base {
		return fmt.Errorf("current branch is the base branch (%s); nothing to sync", base)
	}

	// Local <base> is the integration source — without it there is
	// nothing to rebase onto. Direct the user to --fetch when no local
	// ref exists yet (fresh worktree, never checked out main).
	if !git.RefExists(ctx, runner, "refs/heads/"+base) {
		return WithHint(
			fmt.Errorf("local %s does not exist", base),
			hintCommand("gk sync --fetch"),
		)
	}

	// Integration source is the *local* base ref, never
	// refs/remotes/origin/main. The full name keeps git from picking a tag
	// called main; integrationName is the name to show.
	integrationRef, integrationName := "refs/heads/"+base, base

	// --fetch / --fetch-only: refresh <remote>/<base> and fast-forward
	// the local base ref. Fast-forward only — if local base has diverged
	// from the remote we leave it alone and let the stale-base hint
	// surface that.
	if fetchFlag || fetchOnly {
		stopFetch := ui.StartBubbleSpinner(fmt.Sprintf("fetching %s/%s", remote, base))
		err := client.Fetch(ctx, remote, base, false)
		stopFetch()
		if err != nil {
			return fmt.Errorf("fetch failed: %w", err)
		}
		pre, post, use, err := fastForwardLocalBase(ctx, runner, base, remote)
		switch {
		case errors.Is(err, errNoRemoteBase):
			fmt.Fprintf(os.Stderr, "local %s not updated: %v\n", base, err)
		case err != nil:
			// Going on would integrate the old base and report success without
			// the commits that --fetch asked for.
			return fmt.Errorf("local %s not updated: %w", base, err)
		case use != nil:
			// Local base has to stay behind, but the user asked for the fetched
			// commits, so take them from the remote-tracking ref. The full name
			// keeps git from picking a local branch or tag called origin/main.
			integrationName = remote + "/" + base
			integrationRef = "refs/remotes/" + integrationName
			next := "integrating " + integrationName + " instead"
			if fetchOnly {
				next = "integrate the fetched commits with: gk sync --fetch"
			}
			printNote(cmd.ErrOrStderr(), fmt.Sprintf("local '%s' not updated — %s", base, use), next)
		case pre != post:
			fmt.Fprintf(os.Stderr, "local %s: %s → %s  (fast-forwarded from %s/%s)\n",
				base, pre, post, remote, base)
		}
	}

	if fetchOnly {
		if integrationName == base {
			renderSyncFetchOnly(cmd, runner, base, remote, currentBranch)
		}
		return nil
	}

	// Stale-base detection — informational. Printed before integration
	// so the user understands what `local <base>` they're rebasing onto.
	if integrationName == base {
		if staleHint := buildStaleBaseHint(ctx, runner, base, remote); staleHint != "" {
			fmt.Fprintln(cmd.ErrOrStderr(), staleHint)
		}
	}

	if err := guardWorkingTreeReady(ctx, runner, "sync"); err != nil {
		return err
	}
	dirty, err := client.IsDirty(ctx)
	if err != nil {
		return err
	}
	var stashed bool
	if dirty {
		switch {
		case autostash:
			created, sErr := stashIfChanged(ctx, runner, "push", "-m", "gk sync autostash")
			if sErr != nil {
				return WithHint(
					fmt.Errorf("stash failed: %w", sErr),
					diagnoseStashFailure(ctx, runner),
				)
			}
			if !created {
				hint := describeDirtyButNotStashed(ctx, runner)
				if hint == "" {
					hint = "stash push reported success but produced no entry"
				}
				Dbg("sync: --autostash created no stash entry — %s", hint)
			}
			stashed = created
		case promptAllowed():
			ok, perr := promptStashDirty(ctx, runner, "gk sync autostash")
			if perr != nil {
				if errors.Is(perr, errSkipDirty) {
					return WithHint(
						errors.New("working tree has uncommitted changes"),
						hintCommand("gk sync --autostash"),
					)
				}
				return perr
			}
			stashed = ok
		default:
			return WithHint(
				errors.New("working tree has uncommitted changes"),
				hintCommand("gk sync --autostash"),
			)
		}
		if stashed {
			defer popStashBestEffort(ctx, runner)
		}
	}

	// Self-FF (always-on): if origin/<self> is strictly ahead of local self,
	// fast-forward first. Catches the multi-machine push case without
	// requiring a separate command. Diverged refs are skipped silently. A
	// failure stops the sync: going on would rebase self without the commits
	// on origin/<self> and report success.
	selfFFPre, selfFFPost, err := tryAdvanceSelfFF(ctx, runner)
	if err != nil {
		return fmt.Errorf("%s not updated: %w", currentBranch, err)
	}

	// preHEAD is captured AFTER self-FF so the integration count
	// (`rev-list --count preHEAD..postHEAD`) reflects only what the
	// rebase/merge against base actually pulled in. The self-FF
	// delta — which moves HEAD before integration — is already
	// surfaced as its own line in renderSyncSummary, so including
	// it here would double-count: a `+12 commits` summary actually
	// composed of 11 self-FF + 1 base would read as if base had 12.
	preHEAD := headRev(ctx, runner)

	strategy, _ := resolveSyncStrategyWithSource(ctx, strategyFlag, cfg, runner)

	// Ancestor short-circuit: HEAD already an ancestor of base → any
	// strategy collapses to a fast-forward merge.
	requested := strategy
	if isFastForwardPossible(ctx, runner, integrationRef) {
		strategy = pullStrategyFFOnly
	}

	fmt.Fprintf(os.Stderr, "integrating %s into %s (%s)...\n", integrationName, currentBranch, strategy)
	if err := executePullStrategy(ctx, client, runner, integrationRef, strategy, stashed); err != nil {
		return err
	}

	postHEAD := headRev(ctx, runner)
	renderSyncSummary(cmd, runner, currentBranch, integrationName, integrationRef, preHEAD, postHEAD, requested, strategy, selfFFPre, selfFFPost)

	if stashed {
		if err := popStash(ctx, runner); err != nil {
			return fmt.Errorf("stash pop failed: %w", err)
		}
	}
	return nil
}

// errNoRemoteBase means that the fetch left no remote-tracking ref for base, as
// in a clone whose fetch refspec does not cover it.
var errNoRemoteBase = errors.New("no cached remote ref")

// fastForwardLocalBase moves refs/heads/<base> forward to <remote>/<base>
// when the remote ref is strictly ahead. Uses update-ref so the user
// doesn't need to be checked out on <base>; the working tree stays put
// on the current feature branch.
//
// Returns (preSHA, postSHA) — pre==post means no movement (already at
// remote, or diverged). When the remote is ahead but a worktree uses base,
// nothing moves and the use is returned. An error also means no movement;
// errNoRemoteBase is the one that leaves nothing newer to integrate.
func fastForwardLocalBase(ctx context.Context, runner git.Runner, base, remote string) (string, string, *gitsafe.BranchUse, error) {
	upstream := "refs/remotes/" + remote + "/" + base
	if !git.RefExists(ctx, runner, upstream) {
		return "", "", nil, fmt.Errorf("%w: %s/%s", errNoRemoteBase, remote, base)
	}
	pre := resolveShortSHA(ctx, runner, "refs/heads/"+base)
	if pre == "" {
		return "", "", nil, fmt.Errorf("local %s not resolvable", base)
	}
	if equalRefs(ctx, runner, "refs/heads/"+base, upstream) {
		return pre, pre, nil, nil
	}
	// Only ff if local base is strictly an ancestor of remote.
	ff, err := git.IsAncestor(ctx, runner, "refs/heads/"+base, upstream)
	if err != nil || !ff {
		return pre, pre, nil, err
	}
	use, err := moveUnusedBranch(ctx, runner, "gk sync", base, upstream)
	if err != nil || use != nil {
		return pre, pre, use, err
	}
	post := resolveShortSHA(ctx, runner, "refs/heads/"+base)
	return pre, post, nil, nil
}

// buildStaleBaseHint returns a multi-line warning when local <base>
// differs from <remote>/<base>. Empty string means clean (or the remote
// ref is unknown, in which case there's nothing to compare against).
//
// Sync uses local <base> by design, so this is informational, not an
// error: the user might genuinely want their local base regardless of
// what's on the remote.
func buildStaleBaseHint(ctx context.Context, runner git.Runner, base, remote string) string {
	upstream := remote + "/" + base
	if !git.RefExists(ctx, runner, "refs/remotes/"+upstream) {
		return ""
	}
	out, _, err := runner.Run(ctx, "rev-list", "--left-right", "--count", "refs/heads/"+base+"...refs/remotes/"+upstream)
	if err != nil {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 2 {
		return ""
	}
	aheadLocal, _ := strconv.Atoi(fields[0])  // commits in local base not in upstream
	behindLocal, _ := strconv.Atoi(fields[1]) // commits in upstream not in local base
	if aheadLocal == 0 && behindLocal == 0 {
		return ""
	}
	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()

	// SectionCaution (mustard) replaces the leading ⚠ glyph — the
	// section title "STALE BASE" already carries the warning
	// semantics, and the chrome is consistent with `gk doctor`'s
	// summary section colour for the same severity tier.
	summary := fmt.Sprintf("local %s differs from %s · ↑%d local · ↓%d %s",
		bold(base), bold(upstream), aheadLocal, behindLocal, remote)

	formatOpt := func(cmd, desc string) string {
		const labelWidth = 32
		pad := labelWidth - len(cmd)
		if pad < 1 {
			pad = 1
		}
		return bold(cmd) + strings.Repeat(" ", pad) + faint(desc)
	}
	body := []string{
		formatOpt("git checkout "+base+" && gk pull", "(refresh local "+base+" from "+upstream+")"),
		formatOpt("gk sync --fetch", "(refresh + integrate in one step)"),
	}

	return strings.TrimRight(ui.RenderSection("stale base", summary, body, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionCaution,
	}), "\n")
}

// tryAdvanceSelfFF fast-forwards the current branch to origin/<self> when
// (a) the upstream ref exists and (b) HEAD is strictly an ancestor.
// Returns the (pre, post) short SHAs when an FF actually moved HEAD, and
// empty strings when there is nothing to do or the two have diverged.
func tryAdvanceSelfFF(ctx context.Context, runner git.Runner) (string, string, error) {
	upstream := currentUpstreamRef(ctx, runner)
	if upstream == "" || !git.RefExists(ctx, runner, upstream) {
		return "", "", nil
	}
	if equalRefs(ctx, runner, "HEAD", upstream) {
		return "", "", nil
	}
	name := strings.TrimPrefix(strings.TrimPrefix(upstream, "refs/remotes/"), "refs/heads/")
	ff, err := git.IsAncestor(ctx, runner, "HEAD", upstream)
	if err != nil {
		return "", "", fmt.Errorf("compare it with %s: %w", name, err)
	}
	if !ff {
		return "", "", nil
	}
	pre := resolveShortSHA(ctx, runner, "HEAD")
	if _, _, err := runner.Run(ctx, "merge", "--ff-only", upstream); err != nil {
		return "", "", fmt.Errorf("fast-forward to %s: %w", name, err)
	}
	post := resolveShortSHA(ctx, runner, "HEAD")
	return pre, post, nil
}

// renderSyncSummary prints the post-integration block.
func renderSyncSummary(
	cmd *cobra.Command,
	runner git.Runner,
	branch, base, upstream, pre, post, requestedStrategy, strategy string,
	selfFFPre, selfFFPost string,
) {
	out := cmd.ErrOrStderr()
	bold := color.New(color.Bold).SprintFunc()
	faint := color.New(color.Faint).SprintFunc()
	ctx := cmd.Context()

	if selfFFPre != "" && selfFFPost != "" && selfFFPre != selfFFPost {
		fmt.Fprintf(out, "self-ff: %s → %s  %s\n", bold(selfFFPre), bold(selfFFPost), faint("(origin/"+branch+" was ahead)"))
	}

	if pre == "" || post == "" {
		return
	}
	if pre == post {
		fmt.Fprintf(out, "Already up to date with %s  %s\n", base, tipSuffix(ctx, runner, post))
		return
	}

	// Count "commits brought in from base", not "commits in pre..post".
	// On rebase, local commits past pre are rewritten with new SHAs and
	// land in post, so a naive pre..post conflates "what base pulled in"
	// with "what local was already carrying". `pre..base` (commits
	// reachable from base but not from pre) answers the question the
	// user actually asks: "how much did I pick up from main?" — and
	// for ff-only it is identical to pre..post.
	count := 0
	if n, _, err := runner.Run(ctx, "rev-list", "--count", pre+".."+upstream); err == nil {
		count, _ = strconv.Atoi(strings.TrimSpace(string(n)))
	}
	verb := "rebased"
	switch strategy {
	case pullStrategyFFOnly:
		verb = "fast-forwarded"
	case pullStrategyMerge:
		verb = "merged"
	}

	// SYNCED section — the headline ("rebased X onto Y · +N commits ·
	// strategy") goes in the title's summary slot so the eye lands on
	// the result first; the SHA range and diffstat sit in the body
	// for users who want details. SectionHealth (olive) signals
	// success, matching `gk doctor` SUMMARY when all checks pass.
	summary := fmt.Sprintf("%s %s onto %s · +%d commit%s · %s",
		verb, branch, base, count, plural(count), strategy)
	if requestedStrategy != strategy && requestedStrategy != "" {
		summary = fmt.Sprintf("%s %s onto %s · +%d commit%s · %s → %s",
			verb, branch, base, count, plural(count), requestedStrategy, strategy)
	}

	body := []string{fmt.Sprintf("%s → %s", bold(shortSHA(pre)), bold(shortSHA(post)))}
	if stat, _, err := runner.Run(ctx, "diff", "--shortstat", pre+".."+post); err == nil {
		if s := strings.TrimSpace(string(stat)); s != "" {
			body = append(body, faint(s))
		}
	}

	fmt.Fprint(out, ui.RenderSection("synced", summary, body, ui.SectionOpts{
		Layout: ui.SectionLayoutBar,
		Color:  ui.SectionHealth,
	}))
}

// renderSyncFetchOnly prints the --fetch-only summary. Compares HEAD to
// the *local* base (the integration source) since that's what a follow-up
// `gk sync` would use. The --fetch step has already advanced local base
// when it could, so this comparison is against the most up-to-date state
// available without doing the integration.
func renderSyncFetchOnly(cmd *cobra.Command, runner git.Runner, base, remote, currentBranch string) {
	ctx := cmd.Context()
	out := cmd.ErrOrStderr()
	faint := color.New(color.Faint).SprintFunc()
	raw, _, err := runner.Run(ctx, "rev-list", "--left-right", "--count", "HEAD...refs/heads/"+base)
	if err != nil {
		fmt.Fprintln(out, "fetched; integrate with `gk sync`")
		return
	}
	fields := strings.Fields(strings.TrimSpace(string(raw)))
	if len(fields) != 2 {
		fmt.Fprintln(out, "fetched; integrate with `gk sync`")
		return
	}
	ahead, _ := strconv.Atoi(fields[0])
	behind, _ := strconv.Atoi(fields[1])
	switch {
	case ahead == 0 && behind == 0:
		fmt.Fprintf(out, "Already up to date with %s\n", base)
	case behind > 0 && ahead == 0:
		fmt.Fprintf(out, "fetched %s: %s %s waiting  %s\n",
			base,
			color.GreenString("+%d", behind),
			plural2(behind, "commit"),
			faint("(run `gk sync` to integrate)"))
	case behind > 0 && ahead > 0:
		fmt.Fprintf(out, "fetched %s: ↑%d local · ↓%d base  %s\n",
			base, ahead, behind,
			faint("(diverged — run `gk sync` to rebase/merge)"))
	case ahead > 0:
		fmt.Fprintf(out, "fetched %s: ↑%d local, base unchanged\n", base, ahead)
	}
	if hint := buildStaleBaseHint(ctx, runner, base, remote); hint != "" {
		fmt.Fprintln(out, hint)
	}
}

// runSyncLegacy preserves the v0.6 sync semantics (fetch + FF current branch
// to origin/<self> only) behind --upstream-only. Removed in v0.8.
func runSyncLegacy(cmd *cobra.Command) error {
	if os.Getenv(deprecationEnvVar) == "" {
		fmt.Fprintln(os.Stderr,
			"deprecated: gk sync --upstream-only will be removed in v0.8; use `gk pull` for the same effect")
	}

	cfg, _ := config.Load(cmd.Flags())
	noFetch, _ := cmd.Flags().GetBool("no-fetch")
	fetchOnly, _ := cmd.Flags().GetBool("fetch-only")
	autostash, _ := cmd.Flags().GetBool("autostash")

	if fetchOnly && noFetch {
		return errors.New("--fetch-only and --no-fetch are mutually exclusive")
	}

	runner := &git.ExecRunner{Dir: RepoFlag()}
	client := git.NewClient(runner)
	ctx := cmd.Context()

	if !noFetch {
		remote := "--all"
		if cfg != nil && cfg.Remote != "" {
			remote = cfg.Remote
		}
		fmt.Fprintf(os.Stderr, "fetching %s...\n", strings.TrimPrefix(remote, "--"))
		if err := fetchRemotes(ctx, runner, remote); err != nil {
			return fmt.Errorf("fetch failed: %w", err)
		}
	}
	if fetchOnly {
		fmt.Fprintln(os.Stderr, "done (fetch only)")
		return nil
	}

	if err := guardWorkingTreeReady(ctx, runner, "sync"); err != nil {
		return err
	}
	dirty, err := client.IsDirty(ctx)
	if err != nil {
		return err
	}
	currentBranch, err := client.CurrentBranch(ctx)
	if err != nil {
		return fmt.Errorf("cannot determine current branch: %w", err)
	}
	var stashed bool
	if dirty {
		switch {
		case autostash:
			created, sErr := stashIfChanged(ctx, runner, "push", "-m", "gk sync autostash")
			if sErr != nil {
				return WithHint(
					fmt.Errorf("stash failed: %w", sErr),
					diagnoseStashFailure(ctx, runner),
				)
			}
			if !created {
				hint := describeDirtyButNotStashed(ctx, runner)
				if hint == "" {
					hint = "stash push reported success but produced no entry"
				}
				Dbg("sync: --autostash created no stash entry — %s", hint)
			}
			stashed = created
		case promptAllowed():
			ok, perr := promptStashDirty(ctx, runner, "gk sync autostash")
			if perr != nil {
				if errors.Is(perr, errSkipDirty) {
					return WithHint(
						errors.New("working tree has uncommitted changes"),
						hintCommand("gk sync --autostash"),
					)
				}
				return perr
			}
			stashed = ok
		default:
			return WithHint(
				errors.New("working tree has uncommitted changes"),
				hintCommand("gk sync --autostash"),
			)
		}
		if stashed {
			defer popStashBestEffort(ctx, runner)
		}
	}

	up := currentUpstreamRef(ctx, runner)
	if up != "" && !git.RefExists(ctx, runner, up) {
		up = ""
	}
	rep, err := syncOne(ctx, runner, currentBranch, up, true)
	if err != nil {
		var de *DivergedError
		if errors.As(err, &de) {
			writeSyncReport(cmd.OutOrStdout(), []syncReport{{Branch: currentBranch, Status: "diverged", Upstream: up}})
			return de
		}
		return fmt.Errorf("sync %s: %w", currentBranch, err)
	}
	if up == "" {
		writeSyncReport(cmd.OutOrStdout(), []syncReport{{Branch: currentBranch, Status: "no-upstream"}})
	} else {
		writeSyncReport(cmd.OutOrStdout(), []syncReport{rep})
	}

	if stashed {
		if err := popStash(ctx, runner); err != nil {
			return fmt.Errorf("stash pop failed: %w", err)
		}
	}
	return nil
}

// syncReport is the per-branch outcome row used by the legacy report.
type syncReport struct {
	Branch   string
	Status   string // "up-to-date" | "fast-forwarded" | "no-upstream" | "diverged"
	Upstream string
	From     string
	To       string
}

// fetchRemotes runs `git fetch --prune` (with optional --all) for the legacy path.
func fetchRemotes(ctx context.Context, r git.Runner, remote string) error {
	args := []string{"fetch", "--prune"}
	if remote == "--all" {
		args = append(args, "--all")
	} else {
		args = append(args, remote)
	}
	_, stderr, err := r.Run(ctx, args...)
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

// currentUpstreamRef returns the full name of the configured upstream of the
// current branch, or "" when there is none. The ref may be missing locally.
// @{upstream} does not resolve when local branches are called both origin/main
// and remotes/origin/main.
func currentUpstreamRef(ctx context.Context, r git.Runner) string {
	head, _, err := r.Run(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	out, _, err := r.Run(ctx, "for-each-ref", "--format=%(upstream)", strings.TrimSpace(string(head)))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// resolveShortSHA returns a 7-char abbreviated SHA via git rev-parse.
func resolveShortSHA(ctx context.Context, r git.Runner, ref string) string {
	stdout, _, err := r.Run(ctx, "rev-parse", "--short=7", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(stdout))
}

// syncOne fast-forwards a single branch to its upstream (legacy path).
func syncOne(ctx context.Context, r git.Runner, branch, upstream string, isCurrent bool) (syncReport, error) {
	if upstream == "" {
		return syncReport{Branch: branch, Status: "no-upstream"}, nil
	}
	before := resolveShortSHA(ctx, r, branch)
	if equalRefs(ctx, r, branch, upstream) {
		return syncReport{Branch: branch, Status: "up-to-date", Upstream: upstream, From: before, To: before}, nil
	}
	ff, err := git.IsAncestor(ctx, r, branch, upstream)
	if err != nil {
		return syncReport{}, fmt.Errorf("compare %s with %s: %w", branch, upstream, err)
	}
	if !ff {
		return syncReport{}, &DivergedError{Code: 4, Branch: branch}
	}
	if isCurrent {
		if _, stderr, err := r.Run(ctx, "merge", "--ff-only", upstream); err != nil {
			return syncReport{}, fmt.Errorf("merge --ff-only: %w: %s", err, strings.TrimSpace(string(stderr)))
		}
	} else {
		fullSHA, _, rerr := r.Run(ctx, "rev-parse", upstream)
		if rerr != nil {
			return syncReport{}, rerr
		}
		if _, stderr, err := r.Run(ctx, "update-ref", "refs/heads/"+branch, strings.TrimSpace(string(fullSHA))); err != nil {
			return syncReport{}, fmt.Errorf("update-ref: %w: %s", err, strings.TrimSpace(string(stderr)))
		}
	}
	after := resolveShortSHA(ctx, r, branch)
	return syncReport{Branch: branch, Status: "fast-forwarded", Upstream: upstream, From: before, To: after}, nil
}

// equalRefs returns true when two refs point at the same commit.
func equalRefs(ctx context.Context, r git.Runner, a, b string) bool {
	aSHA, _, errA := r.Run(ctx, "rev-parse", a)
	bSHA, _, errB := r.Run(ctx, "rev-parse", b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.TrimSpace(string(aSHA)) == strings.TrimSpace(string(bSHA))
}

// writeSyncReport renders the legacy report table (used by --upstream-only).
func writeSyncReport(w interface{ Write(p []byte) (int, error) }, reports []syncReport) {
	for _, r := range reports {
		r.Upstream = strings.TrimPrefix(strings.TrimPrefix(r.Upstream, "refs/remotes/"), "refs/heads/")
		switch r.Status {
		case "up-to-date":
			fmt.Fprintf(w, "= %-28s up to date (%s)\n", r.Branch, r.Upstream)
		case "fast-forwarded":
			fmt.Fprintf(w, "→ %-28s %s → %s  (%s)\n", r.Branch, r.From, r.To, r.Upstream)
		case "no-upstream":
			fmt.Fprintf(w, "? %-28s no upstream configured — skipped\n", r.Branch)
		case "diverged":
			fmt.Fprintf(w, "! %-28s diverged from %s — use `gk pull`\n", r.Branch, r.Upstream)
		}
	}
}

func localTrunkBranch(ctx context.Context, r git.Runner) string {
	for _, cand := range []string{"main", "master"} {
		if localBranchExists(ctx, r, cand) {
			return cand
		}
	}
	return ""
}
