package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/commitlint"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/gitsafe"
	"github.com/x-mesh/gk/internal/ui"
)

func init() {
	cmd := &cobra.Command{
		Use:   "ship [status|dry-run|squash|auto|patch|minor|major]",
		Short: "Run the release ship gate and publish a tag",
		Long: `Runs the final ship gate for a release: verify a clean release branch,
infer or accept the next SemVer tag, run preflight checks, create an annotated
tag, and push the branch plus tag. Pushing the tag triggers the release workflow
when the repository has tag-based release automation.

Shipping from a non-base branch (e.g. develop while base is main) fast-forwards
the base to your branch's tip and releases from base — so the tag lands on base,
not the feature branch. This only happens when the base can fast-forward; if the
histories have diverged, ship stops and asks you to integrate first (gk sync) or
pass --allow-non-base to tag the current branch in place instead.

Release pipeline (config ship:):
  ship.watch runs after the tag push (blocking CI tracking, e.g. gh run watch);
  ship.verify runs after watch (artifact/tap checks); ship.version_files lists
  explicit version files, replacing auto-detection. All reuse the preflight
  step shape. "Ship complete" prints only after every hook passes.
  ship.wait: false (or --wait=false) returns right after the push instead,
  printing the skipped watch/verify commands to run manually.
  ship.auto_confirm: true makes -y the default; --yes=false restores the
  prompt for one run.

If a push fails, run gk ship again. It continues with the release commit it
made: it does not run preflight or write the changelog a second time. This holds
while HEAD is that commit; with new commits, the full release runs again.

When CHANGELOG.md's [Unreleased] is empty, ship drafts the section from the
conventional commits in the release range and shows it in the plan for review.
The global --json flag with --dry-run emits the whole plan as JSON for tooling.`,
		Args: cobra.MaximumNArgs(1),
		RunE: runShip,
	}
	cmd.Flags().String("version", "", "release version to tag (v prefix optional)")
	cmd.Flags().Bool("major", false, "bump the latest tag by one major version")
	cmd.Flags().Bool("minor", false, "bump the latest tag by one minor version")
	cmd.Flags().Bool("patch", false, "bump the latest tag by one patch version")
	cmd.Flags().Bool("no-release", false, "push the branch without creating or pushing a release tag")
	cmd.Flags().Bool("push", true, "push the branch and release tag")
	cmd.Flags().Bool("skip-preflight", false, "skip configured preflight checks")
	cmd.Flags().Bool("preflight", false, "run only the configured preflight checks (lint/test/…) and exit — validate before a real ship; works on a dirty tree, never tags or pushes")
	cmd.Flags().BoolP("no-verify", "n", false, "skip the secret-pattern scan before pushing (matches 'gk commit -n' / 'gk push -n')")
	cmd.Flags().Bool("allow-dirty", false, "allow shipping with a dirty working tree")
	cmd.Flags().Bool("allow-non-base", false, "tag the current branch in place instead of fast-forwarding base (skip the base merge)")
	cmd.Flags().BoolP("yes", "y", false, "skip the final confirmation prompt (config: ship.auto_confirm)")
	cmd.Flags().Bool("wait", true, "run the post-tag watch/verify pipeline; --wait=false returns right after the push (config: ship.wait)")
	cmd.Flags().Bool("dry-run", false, "print the ship plan without tagging or pushing")
	cmd.Flags().Bool("no-fetch", false, "skip the up-front git fetch --tags (use a stale local view)")
	// -v shows ±1 source line of masked context around each secret-scan hit
	// (also via `gk config set push.scan_context true`). Local flag, like push.
	cmd.Flags().BoolP("verbose", "v", false, "show ±1 source line of context around each secret-scan hit")
	rootCmd.AddCommand(cmd)
}

type shipFlags struct {
	// scan is the config of the secret scan before the push.
	scan          pushScanOptions
	version       string
	bump          string
	mode          shipMode
	noRelease     bool
	push          bool
	skipPreflight bool
	noVerify      bool
	allowDirty    bool
	allowNonBase  bool
	yes           bool
	// noWait skips the post-tag watch/verify pipeline. Inverted from the
	// --wait flag / ship.wait config on purpose: the zero value keeps the
	// pipeline running, so direct shipFlags{...} constructions (tests)
	// don't silently opt out of post hooks.
	noWait  bool
	dryRun  bool
	noFetch bool
	// jsonOut mirrors the global --json flag: with --dry-run it emits the
	// machine-readable plan (the contract agent tooling consumes) instead
	// of the human rendering.
	jsonOut bool
	// jsonExplicit is true only when --json was typed on the command line,
	// false when it was implied by GK_AGENT. A live run refuses an EXPLICIT
	// --json (the user asked for the plan document, which a streaming run
	// can't produce) but tolerates the IMPLIED one — streaming progress to
	// stderr and emitting a result envelope to stdout instead of erroring.
	jsonExplicit bool
	// scanContext shows ±1 masked source line around each secret-scan hit,
	// resolved from the global --verbose flag or push.scan_context config.
	scanContext bool
}

type shipMode string

const (
	shipModeInteractive shipMode = "interactive"
	shipModeAuto        shipMode = "auto"
	shipModeStatus      shipMode = "status"
	shipModeDryRun      shipMode = "dry-run"
	shipModeSquash      shipMode = "squash"
	shipModePreflight   shipMode = "preflight"
)

type shipDeps struct {
	Runner git.Runner
	Config *config.Config
	In     io.Reader
	Out    io.Writer
	ErrOut io.Writer
}

type shipPlan struct {
	Branch      string
	Base        string
	Remote      string
	LatestTag   string
	NextTag     string
	Bump        string
	CommitCount int
	RepoRoot    string
	// VersionFiles lists every version file the release bumps — the
	// ship.version_files config when set, else the single auto-detected
	// file (VERSION / package.json / marketplace.json / pyproject.toml /
	// Cargo.toml / pubspec.yaml). Each entry's Path is resolved to an
	// absolute path; Pattern/Key carry the optional override. Empty = tag-only.
	VersionFiles []config.VersionFile
	Changelog    string
	// Preflight/Watch/Verify carry the configured pipeline steps so the
	// plan (human render and --json) shows the whole release pipeline,
	// not just the git half.
	Preflight   []config.PreflightStep
	Watch       []config.PreflightStep
	Verify      []config.PreflightStep
	Prepare     []config.PreflightStep
	Artifact    []config.PreflightStep
	PostRelease []config.PreflightStep
	// MergeToBase is set when shipping from a non-base branch that can
	// fast-forward Base: ship advances Base to Branch's tip and releases from
	// Base instead of tagging the feature branch in place. False when on the
	// base branch already, or when --allow-non-base tags the branch directly.
	MergeToBase bool
	// BumpDowngraded marks an inferred breaking-change bump that was held at
	// minor because the latest tag is still 0.x (SemVer 0.x convention);
	// rendered as a note so the user knows --major is the way to v1.
	BumpDowngraded bool
	// ChangelogDraft holds the commit-derived changelog body used when
	// [Unreleased] is empty — shown in the plan for review and written under
	// the new version section on execution. Empty means the user-written
	// [Unreleased] body (or nothing) is promoted as before.
	ChangelogDraft string
	// Resume is the release that an earlier run prepared at HEAD and did not
	// publish. The run then goes straight to the tag and the push.
	Resume *shipResume
	// ReplaceTag is set when NextTag exists locally at an earlier attempt of
	// this release that was not published.
	ReplaceTag bool
}

func runShip(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load(cmd.Flags())
	if err != nil || cfg == nil {
		d := config.Defaults()
		cfg = &d
	}

	flags, err := readShipFlags(cmd, args, cfg)
	if err != nil {
		return err
	}
	return runShipCore(cmd.Context(), shipDeps{
		Runner: &git.ExecRunner{Dir: RepoFlag()},
		Config: cfg,
		In:     cmd.InOrStdin(),
		Out:    cmd.OutOrStdout(),
		ErrOut: cmd.ErrOrStderr(),
	}, flags)
}

func readShipFlags(cmd *cobra.Command, args []string, cfg *config.Config) (shipFlags, error) {
	f := shipFlags{mode: shipModeInteractive}
	scan, err := pushScanOptionsFrom(cfg)
	if err != nil {
		return f, fmt.Errorf("ship: secret scan: %w", err)
	}
	f.scan = scan
	f.version, _ = cmd.Flags().GetString("version")
	f.noRelease, _ = cmd.Flags().GetBool("no-release")
	f.push, _ = cmd.Flags().GetBool("push")
	f.skipPreflight, _ = cmd.Flags().GetBool("skip-preflight")
	f.noVerify, _ = cmd.Flags().GetBool("no-verify")
	f.allowDirty, _ = cmd.Flags().GetBool("allow-dirty")
	f.allowNonBase, _ = cmd.Flags().GetBool("allow-non-base")
	f.yes = resolveShipBool(cmd, "yes", cfg.Ship.AutoConfirm)
	f.noWait = !resolveShipBool(cmd, "wait", cfg.Ship.Wait)
	f.dryRun, _ = cmd.Flags().GetBool("dry-run")
	f.noFetch, _ = cmd.Flags().GetBool("no-fetch")
	f.jsonOut = JSONOut()
	f.jsonExplicit = cmd.Flags().Changed("json")
	// Local -v shadows the global --verbose for this command; fold both in.
	shipVerbose, _ := cmd.Flags().GetBool("verbose")
	f.scanContext = shipVerbose || Verbose() || cfg.Push.ScanContext
	if DryRun() {
		f.dryRun = true
	}
	if len(args) == 1 {
		switch args[0] {
		case "status":
			f.mode = shipModeStatus
		case "dry-run":
			f.mode = shipModeDryRun
			f.dryRun = true
		case "squash":
			f.mode = shipModeSquash
			f.noRelease = true
			f.push = false
		case "auto":
			f.mode = shipModeAuto
			f.yes = true
		case "patch", "minor", "major":
			f.bump = args[0]
		default:
			return f, fmt.Errorf("ship: unknown mode %q", args[0])
		}
	}

	var bumps []string
	for _, name := range []string{"major", "minor", "patch"} {
		on, _ := cmd.Flags().GetBool(name)
		if on {
			bumps = append(bumps, name)
		}
	}
	if len(bumps) > 1 {
		return f, fmt.Errorf("ship: choose only one of --major, --minor, --patch")
	}
	if len(bumps) == 1 {
		if f.bump != "" && f.bump != bumps[0] {
			return f, fmt.Errorf("ship: choose only one bump source")
		}
		f.bump = bumps[0]
	}
	if f.version != "" && f.bump != "" {
		return f, fmt.Errorf("ship: --version cannot be combined with --%s", f.bump)
	}
	// --preflight is a standalone "check only" mode that never builds a release
	// plan; resolve it last so it wins over any positional mode it's mixed with.
	if pf, _ := cmd.Flags().GetBool("preflight"); pf {
		f.mode = shipModePreflight
	}
	return f, nil
}

// resolveShipBool picks the effective value of a config-backed bool flag:
// an explicit flag — either polarity, so --wait=false / --yes=false opt out
// of a config default for one invocation — wins; otherwise the config value
// decides. Same contract as resolveGraphFlag (log.go).
func resolveShipBool(cmd *cobra.Command, name string, fromConfig bool) bool {
	if cmd.Flags().Changed(name) {
		v, _ := cmd.Flags().GetBool(name)
		return v
	}
	return fromConfig
}

func runShipCore(ctx context.Context, deps shipDeps, flags shipFlags) error {
	if deps.Out == nil {
		deps.Out = io.Discard
	}
	if deps.ErrOut == nil {
		deps.ErrOut = io.Discard
	}
	if deps.In == nil {
		deps.In = strings.NewReader("")
	}
	if deps.Config == nil {
		d := config.Defaults()
		deps.Config = &d
	}

	// --preflight: run only the configured checks and exit. No plan, no
	// clean-tree requirement, no tag/push — so an agent can validate
	// lint/test/etc. on the working tree BEFORE committing to a release.
	if flags.mode == shipModePreflight {
		return runShipPreflightOnly(ctx, deps, flags)
	}

	plan, err := buildShipPlan(ctx, deps.Runner, deps.Config, flags)
	if err != nil {
		return err
	}
	if flags.mode == shipModeStatus {
		renderShipStatus(deps.Out, plan)
		return nil
	}

	// --json is a plan-output contract: with --dry-run it emits the whole
	// pipeline as JSON so agent tooling can read it before driving the real
	// run with -y.
	//
	// resultEnvelopeTo is non-nil only on a LIVE run reached under an
	// agent-implied --json (GK_AGENT, no --json typed): there we stream the
	// human pipeline to stderr and emit one result envelope to stdout at the
	// end — far friendlier than refusing `GK_AGENT=1 gk ship -y` outright.
	// An EXPLICIT --json on a live run is still refused: the user asked for
	// the plan document, which a streaming execution cannot produce.
	var resultEnvelopeTo io.Writer
	if flags.jsonOut {
		live := !flags.dryRun && flags.mode != shipModeDryRun
		if !live {
			return renderShipPlanJSON(deps.Out, plan, flags)
		}
		if flags.jsonExplicit {
			return WithHint(
				fmt.Errorf("ship: --json emits the release plan and requires --dry-run"),
				hintCommand("gk ship --dry-run --json"),
			)
		}
		resultEnvelopeTo = deps.Out
		deps.Out = deps.ErrOut // human progress → stderr; stdout stays clean for the envelope
	}

	renderShipPlan(deps.Out, plan, flags)

	if flags.dryRun || flags.mode == shipModeDryRun {
		return nil
	}

	if flags.mode == shipModeSquash {
		if err := confirmShip(deps, plan, flags); err != nil {
			return err
		}
		return runShipSquash(ctx, deps.Runner, plan)
	}

	if !flags.skipPreflight && plan.Resume == nil {
		cleaned, err := autoCleanShipCommitLint(ctx, deps, plan)
		if err != nil {
			return err
		}
		if cleaned {
			fmt.Fprintln(deps.Out, color.New(color.FgYellow).Sprint("ship: cleaned release commits before preflight"))
			plan, err = buildShipPlan(ctx, deps.Runner, deps.Config, flags)
			if err != nil {
				return err
			}
			renderShipPlan(deps.Out, plan, flags)
		}
		if err := runShipPreflight(ctx, deps, plan, flags); err != nil {
			return err
		}
	}

	if err := confirmShip(deps, plan, flags); err != nil {
		return err
	}
	if plan.Resume == nil {
		if err := runShipHookList(ctx, deps, "Prepare", plan.Prepare, false); err != nil {
			return err
		}

		changed, err := applyShipReleaseFiles(plan)
		if err != nil {
			return err
		}
		if changed {
			if _, stderr, err := deps.Runner.Run(ctx, "add", "-A"); err != nil {
				return fmt.Errorf("ship: stage release files: %s: %w", strings.TrimSpace(string(stderr)), err)
			}
			if _, stderr, err := deps.Runner.Run(ctx, "commit", "-m", "release: "+plan.NextTag); err != nil {
				return fmt.Errorf("ship: release commit: %s: %w", strings.TrimSpace(string(stderr)), err)
			}
			ok := color.New(color.FgGreen, color.Bold).SprintFunc()
			tag := color.New(color.FgMagenta, color.Bold).SprintFunc()
			fmt.Fprintf(deps.Out, "%s committed release metadata: %s\n", ok("✓"), tag(plan.NextTag))
		}
		if !flags.noRelease {
			if err := saveShipResume(ctx, deps.Runner, plan, flags); err != nil {
				fmt.Fprintf(deps.ErrOut, "ship: could not save the release state, so a failed push cannot be continued: %v\n", err)
			}
		}
	}

	// Fast-forward the base branch to this branch's tip so the release lands on
	// base. Done before tagging so the tag (created on HEAD) sits on a commit
	// that base now points at too. gitsafe.BranchFF moves the ref via a
	// compare-and-swap update-ref (no silent overwrite under a concurrent
	// worktree, unlike the old `branch -f`), writes a backup ref at the prior
	// base tip first, and refuses if base is checked out elsewhere.
	if plan.MergeToBase {
		newSHA, err := gitsafe.ResolveRef(ctx, deps.Runner, "refs/heads/"+plan.Branch)
		if err != nil {
			return fmt.Errorf("ship: resolve %s: %w", plan.Branch, err)
		}
		res, err := gitsafe.BranchFF(ctx, deps.Runner, time.Now, "ship", plan.Base, newSHA)
		if err != nil {
			return fmt.Errorf("ship: fast-forward %s → %s: %w", plan.Base, plan.Branch, err)
		}
		// The diverged-base case is already gated as state:"blocked" in
		// buildShipPlan, so by here a block means base moved or is checked out
		// in another worktree — report it as blocked too, not a hard failure.
		if res.Outcome == gitsafe.FFBlocked {
			return WithBlocked(
				fmt.Errorf("ship: %s를 %s로 fast-forward할 수 없습니다: %s", plan.Base, plan.Branch, res.Reason),
				"base-ff-blocked",
				"base가 다른 worktree에 체크아웃돼 있으면 거기서 정리하고, 분기됐다면 `gk sync` 후 다시 ship 하세요",
				errRemedy{Command: selfCmd("sync"), Safety: "safe"},
			)
		}
		ok := color.New(color.FgGreen, color.Bold).SprintFunc()
		fmt.Fprintf(deps.Out, "%s fast-forwarded %s → %s\n", ok("✓"), plan.Base, plan.Branch)
	}

	if !flags.noRelease {
		if err := tagShipRelease(ctx, deps.Runner, deps.Out, plan); err != nil {
			return err
		}
	}

	if flags.push {
		if err := runShipPush(ctx, deps.Runner, deps.Out, deps.ErrOut, plan, flags); err != nil {
			return err
		}
		if !flags.noRelease {
			clearShipResume(ctx, deps.Runner)
		}
	}

	// Post-release pipeline: watch (blocking CI tracking) then verify
	// (artifact checks), both configured under `ship:`. Runs before the
	// completion banner so "Ship complete" means the whole pipeline — not
	// just the git half — succeeded. Only meaningful when the release tag
	// actually reached the remote. wait=false (--wait=false / ship.wait)
	// returns right after the push; the skipped commands are printed so
	// the user can fire them once CI has had time to run.
	if !flags.noRelease && flags.push {
		if flags.noWait {
			printShipSkippedPipeline(deps.Out, plan)
		} else if err := runShipPostHooks(ctx, deps, plan); err != nil {
			return err
		}
	}
	if err := runShipHookList(ctx, deps, "Artifact", plan.Artifact, true); err != nil {
		return err
	}
	if err := runShipHookList(ctx, deps, "Post-release", plan.PostRelease, true); err != nil {
		return err
	}

	header := color.New(color.FgCyan, color.Bold).SprintFunc()
	good := color.New(color.FgGreen, color.Bold).SprintFunc()
	tag := color.New(color.FgMagenta, color.Bold).SprintFunc()
	fmt.Fprintln(deps.Out, header("─── Ship complete ────────────────────────────"))
	shippedOn := plan.Branch
	if plan.MergeToBase {
		shippedOn = fmt.Sprintf("%s (fast-forwarded from %s)", plan.Base, plan.Branch)
	}
	fmt.Fprintf(deps.Out, "  %s shipped %s on %s\n", good("✓"), tag(plan.NextTag), color.New(color.Bold).Sprint(shippedOn))
	if !flags.noRelease && flags.push {
		fmt.Fprintf(deps.Out, "  %s release workflow triggered by tag push: %s\n", good("→"), tag(plan.NextTag))
	}

	// Agent-implied --json on a live run: the human banner above went to
	// stderr; emit the machine-readable outcome to the captured stdout.
	if resultEnvelopeTo != nil {
		_ = emitAgentResult(resultEnvelopeTo, shipResultJSON{
			Tag:          plan.NextTag,
			Branch:       plan.Branch,
			Base:         plan.Base,
			MergedToBase: plan.MergeToBase,
			Pushed:       flags.push && !flags.noRelease,
			ShippedOn:    shippedOn,
		})
	}
	return nil
}

// shipResultJSON is the result envelope for a completed live run reached
// under an agent-implied --json. Fields are append-only.
type shipResultJSON struct {
	Tag          string `json:"tag"`
	Branch       string `json:"branch"`
	Base         string `json:"base,omitempty"`
	MergedToBase bool   `json:"merged_to_base"`
	Pushed       bool   `json:"pushed"`
	ShippedOn    string `json:"shipped_on"`
}

func buildShipPlan(ctx context.Context, r git.Runner, cfg *config.Config, flags shipFlags) (shipPlan, error) {
	remote := cfg.Remote
	if remote == "" {
		remote = "origin"
	}

	// Sync remote tags up front so the next-tag inference and the
	// duplicate-tag check both see whatever someone else may have
	// already pushed. Without this, a stale local view bumps to
	// (e.g.) v0.2.0 only to be rejected later when push tries to
	// publish a tag that already exists on origin. Failures here are
	// not fatal — offline / restricted setups still need to ship.
	if !flags.noFetch {
		stop := ui.StartBubbleSpinner(fmt.Sprintf("ship: fetching tags from %s", remote))
		_, _, fetchErr := r.Run(ctx, "fetch", "--tags", "--prune-tags", remote)
		stop()
		if fetchErr != nil {
			Dbg("ship: fetch --tags failed (continuing): %v", fetchErr)
		}
	}

	statusOut, _, err := r.Run(ctx, "status", "--porcelain")
	if err != nil {
		return shipPlan{}, fmt.Errorf("ship: git status: %w", err)
	}
	if strings.TrimSpace(string(statusOut)) != "" && !flags.allowDirty {
		return shipPlan{}, fmt.Errorf("ship: working tree is dirty; commit/stash changes or pass --allow-dirty")
	}

	branchOut, _, err := r.Run(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return shipPlan{}, fmt.Errorf("ship: current branch: %w", err)
	}
	branch := strings.TrimSpace(string(branchOut))
	if branch == "" || branch == "HEAD" {
		return shipPlan{}, fmt.Errorf("ship: refusing to ship from detached HEAD")
	}

	client := git.NewClient(r)
	base := cfg.BaseBranch
	if base == "" {
		if detected, derr := client.DefaultBranch(ctx, remote); derr == nil {
			base = detected
		}
	}
	mergeToBase := false
	if base != "" && branch != base {
		canFF := false
		if !flags.allowNonBase {
			var ferr error
			if canFF, ferr = git.IsAncestor(ctx, r, base, branch); ferr != nil {
				return shipPlan{}, fmt.Errorf("ship: compare base %s with %s: %w", base, branch, ferr)
			}
		}
		switch {
		case flags.allowNonBase:
			// Explicit opt-out: tag this branch in place, no merge.
		case canFF:
			// Base can fast-forward to this branch — ship advances base and
			// releases from it, so the tag lands on base, not the feature branch.
			mergeToBase = true
		default:
			// Diverged base is a blocked precondition, not a hard failure:
			// ship changed nothing. ship's gate is local (IsAncestor(base,
			// branch)), so the fix is to bring base INTO the branch — `gk sync`
			// rebases the branch onto its local base, after which base is an
			// ancestor and ship can fast-forward. (pull --with-base updates the
			// local base FROM the remote — the wrong direction here; pointing at
			// it is the no-op loop RELEASE-ENG flagged.) Reported as
			// state:"blocked" with the remedy that actually clears it.
			return shipPlan{}, WithBlocked(
				fmt.Errorf("ship: %q는 base %q를 fast-forward할 수 없습니다 (히스토리 분기)", branch, base),
				"base-diverged",
				"먼저 base를 branch로 통합하세요: `gk sync` 후 다시 ship — 또는 그 자리에 태그하려면 --allow-non-base",
				errRemedy{Command: selfCmd("sync"), Safety: "safe"},
			)
		}
	}

	repoRoot := ""
	if out, _, err := r.Run(ctx, "rev-parse", "--show-toplevel"); err == nil {
		repoRoot = strings.TrimSpace(string(out))
	}

	if !flags.noRelease {
		if rec := loadShipResume(ctx, r); rec != nil {
			if err := rec.check(branch, flags); err != nil {
				return shipPlan{}, err
			}
			_, changelog := detectShipReleaseFiles(repoRoot)
			return shipPlan{
				Branch: branch, Base: base, Remote: remote, RepoRoot: repoRoot,
				LatestTag: rec.LatestTag, NextTag: rec.Tag, Bump: rec.Bump, CommitCount: rec.CommitCount,
				Changelog: changelog, MergeToBase: mergeToBase, Resume: rec,
				Watch: cfg.Ship.Watch, Verify: cfg.Ship.Verify,
				Artifact: cfg.Ship.Artifact, PostRelease: cfg.Ship.PostRelease,
			}, nil
		}
	}

	unpublishedTag := ""
	if !flags.noRelease {
		unpublishedTag = unpublishedShipTag(ctx, r, remote, branch)
	}
	describeArgs := []string{"describe", "--tags", "--abbrev=0"}
	if unpublishedTag != "" {
		describeArgs = append(describeArgs, "--exclude", unpublishedTag)
	}

	latestTag := "v0.0.0"
	if out, _, err := r.Run(ctx, describeArgs...); err == nil {
		if tag := strings.TrimSpace(string(out)); tag != "" {
			latestTag = tag
		}
	}

	rangeSpec := "HEAD"
	if latestTag != "v0.0.0" {
		rangeSpec = latestTag + "..HEAD"
	}
	logOut, _, err := r.Run(ctx, "log", "--format=%B%x1e", rangeSpec)
	if err != nil {
		return shipPlan{}, fmt.Errorf("ship: git log: %w", err)
	}
	commits := parseShipCommitMessages(string(logOut))
	if len(commits) == 0 && !flags.noRelease {
		return shipPlan{}, fmt.Errorf("ship: no commits since %s", latestTag)
	}

	bump := flags.bump
	bumpDowngraded := false
	if bump == "" {
		bump = inferShipBump(commits)
		// SemVer 0.x convention: breaking changes bump the minor, not the
		// major. Graduating to v1.0.0 is a deliberate decision the user
		// makes with --major / --version — never an inference from a "!:"
		// commit.
		if bump == "major" && strings.HasPrefix(latestTag, "v0.") {
			bump = "minor"
			bumpDowngraded = true
		}
	}

	nextTag := ""
	if !flags.noRelease {
		if flags.version != "" {
			nextTag = normalizeShipVersion(flags.version)
		} else {
			nextTag, err = bumpShipVersion(latestTag, bump)
			if err != nil {
				return shipPlan{}, err
			}
		}
		if err := validateShipVersion(nextTag); err != nil {
			return shipPlan{}, err
		}
		if _, _, err := r.Run(ctx, "rev-parse", "--verify", "refs/tags/"+nextTag); err == nil && nextTag != unpublishedTag {
			return shipPlan{}, WithHint(
				fmt.Errorf("ship: tag %s already exists locally", nextTag),
				"delete with `git tag -d "+nextTag+"` (only if it hasn't been pushed) or pick a different version with --version")
		}
		// Also check the remote — catching this in plan saves the user
		// from a mid-ship push rejection that leaves the local repo
		// with an orphan tag and main already pushed.
		if remoteHasTag(ctx, r, remote, nextTag) {
			return shipPlan{}, WithHint(
				fmt.Errorf("ship: tag %s already exists on remote %q", nextTag, remote),
				"someone else already shipped "+nextTag+" — pull first, then bump (e.g. `gk ship --patch`) or pick a specific version with --version")
		}
	}

	versionFile, changelog := detectShipReleaseFiles(repoRoot)
	if len(cfg.Ship.VersionFiles) == 0 && versionFile != "" && latestTag != "v0.0.0" {
		detectedVersion, verr := readShipVersionFile(config.VersionFile{Path: versionFile})
		wantVersion := strings.TrimPrefix(latestTag, "v")
		if verr != nil || detectedVersion != wantVersion {
			detail := fmt.Sprintf("detected %s=%q but latest tag is %s", filepath.Base(versionFile), detectedVersion, latestTag)
			if verr != nil {
				detail = verr.Error()
			}
			return shipPlan{}, WithBlocked(
				fmt.Errorf("ship: refusing ambiguous auto-detected version source: %s", detail),
				"ship-version-source-ambiguous",
				"declare the authoritative release files with ship.version_files, or use the repository's custom release workflow",
				errRemedy{Command: selfCmd("ship --dry-run --json"), Safety: "safe"},
			)
		}
	}

	// ship.version_files overrides the auto-detection: an explicit list is
	// the user's statement of every file that carries the version, so a
	// missing entry should fail loudly later rather than fall back. Paths are
	// resolved to absolute here; Pattern/Key ride along to applyShipReleaseFiles.
	var versionFiles []config.VersionFile
	if len(cfg.Ship.VersionFiles) > 0 {
		for _, vf := range cfg.Ship.VersionFiles {
			p := vf.Path
			if !filepath.IsAbs(p) && repoRoot != "" {
				p = filepath.Join(repoRoot, p)
			}
			versionFiles = append(versionFiles, config.VersionFile{Path: p, Pattern: vf.Pattern, Key: vf.Key})
		}
	} else if versionFile != "" {
		versionFiles = []config.VersionFile{{Path: versionFile}}
	}

	// When the changelog has an empty [Unreleased] section, draft one from
	// the conventional commits in the release range so the version section
	// never ships hollow. The draft is part of the plan — the user reviews
	// it at the confirm gate (or in --dry-run/--json) before it is written.
	// The section of this version is already there when a release was prepared,
	// not published, and got more commits.
	changelogDraft := ""
	if changelog != "" && !flags.noRelease && shipChangelogUnreleasedEmpty(changelog) && !shipChangelogHasVersion(changelog, nextTag) {
		changelogDraft = draftShipChangelog(commits)
	}

	return shipPlan{
		Branch:         branch,
		Base:           base,
		Remote:         remote,
		LatestTag:      latestTag,
		NextTag:        nextTag,
		ReplaceTag:     unpublishedTag != "" && nextTag == unpublishedTag,
		Bump:           bump,
		CommitCount:    len(commits),
		RepoRoot:       repoRoot,
		VersionFiles:   versionFiles,
		Changelog:      changelog,
		Preflight:      cfg.Preflight.Steps,
		Watch:          cfg.Ship.Watch,
		Verify:         cfg.Ship.Verify,
		Prepare:        cfg.Ship.Prepare,
		Artifact:       cfg.Ship.Artifact,
		PostRelease:    cfg.Ship.PostRelease,
		MergeToBase:    mergeToBase,
		BumpDowngraded: bumpDowngraded,
		ChangelogDraft: changelogDraft,
	}, nil
}

// isAncestor reports whether ancestor is reachable from descendant — i.e. a
// fast-forward from ancestor to descendant is possible. A non-zero git exit
// (the "not an ancestor" case, or a missing ref) returns false.
func isAncestor(ctx context.Context, r git.Runner, ancestor, descendant string) bool {
	_, _, err := r.Run(ctx, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

// remoteHasTag returns true when the remote already advertises the
// given tag. Empty / errored ls-remote output is treated as "no" — the
// later push will surface real network failures, this check is only a
// soft guard to fail fast on the duplicate-tag case.
func remoteHasTag(ctx context.Context, r git.Runner, remote, tag string) bool {
	if remote == "" || tag == "" {
		return false
	}
	out, _, err := r.Run(ctx, "ls-remote", "--tags", "--exit-code", remote, "refs/tags/"+tag)
	if err != nil {
		// `ls-remote --exit-code` returns 2 when no matching ref is
		// found; either way "absent" is the safe interpretation here.
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

// shipPreflightJSON is the result of `gk ship --preflight` (--json / GK_AGENT):
// every configured step's outcome plus an overall pass/fail.
type shipPreflightJSON struct {
	Result     string                  `json:"result"` // pass | fail
	Steps      []shipPreflightStepJSON `json:"steps"`
	FailedStep string                  `json:"failed_step,omitempty"`
}

// agentState reports a failed preflight as blocked, so an agent that branches
// on the envelope state does not read a failing check as a pass.
func (r shipPreflightJSON) agentState() string {
	if r.Result == "fail" {
		return envStateBlocked
	}
	return ""
}

type shipPreflightStepJSON struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	OK      bool   `json:"ok"`
}

// runShipPreflightOnly runs the configured preflight steps without building a
// release plan (no clean-tree gate, no tag/push). Unlike the in-pipeline
// preflight it runs EVERY step rather than failing fast, so one call surfaces
// all problems for a single fix-up pass. commit-lint needs only the latest tag
// to form its range, fetched cheaply here.
func runShipPreflightOnly(ctx context.Context, deps shipDeps, flags shipFlags) error {
	steps := deps.Config.Preflight.Steps
	if len(steps) == 0 {
		if flags.jsonOut {
			return emitAgentResult(deps.Out, shipPreflightJSON{Result: "pass"})
		}
		fmt.Fprintln(deps.Out, "preflight: no steps configured")
		return nil
	}

	// commit-lint reads only plan.LatestTag (range = <tag>..HEAD, or HEAD when
	// untagged); get it best-effort so a tagless repo still works.
	plan := shipPlan{}
	if out, _, err := deps.Runner.Run(ctx, "describe", "--tags", "--abbrev=0"); err == nil {
		plan.LatestTag = strings.TrimSpace(string(out))
	}

	ok := color.New(color.FgGreen, color.Bold).SprintFunc()
	bad := color.New(color.FgRed, color.Bold).SprintFunc()
	results := make([]shipPreflightStepJSON, 0, len(steps))
	failed := ""
	for _, step := range steps {
		name := step.Name
		if name == "" {
			name = step.Command
		}
		serr := runStepWithProgress(name, func() error {
			if step.Command == "commit-lint" {
				return runShipCommitLint(ctx, deps.Runner, deps.Config, plan)
			}
			return runStep(ctx, deps.Runner, deps.Config, step)
		})
		results = append(results, shipPreflightStepJSON{Name: name, Command: step.Command, OK: serr == nil})
		if serr != nil && failed == "" {
			failed = name
		}
		if !flags.jsonOut {
			if serr == nil {
				fmt.Fprintf(deps.Out, "  %s %-22s\n", ok("✓"), name)
			} else {
				fmt.Fprintf(deps.Out, "  %s %-22s %s\n", bad("✗"), name, strings.TrimSpace(serr.Error()))
			}
		}
	}

	res := "pass"
	if failed != "" {
		res = "fail"
	}
	if flags.jsonOut {
		if err := emitAgentResult(deps.Out, shipPreflightJSON{Result: res, Steps: results, FailedStep: failed}); err != nil {
			return err
		}
	}
	if failed != "" {
		return WithBlocked(
			fmt.Errorf("ship: preflight failed (%s)", failed),
			"preflight-failed",
			"fix the reported step(s) and re-run `gk ship --preflight`; the real `gk ship` would stop here too",
		)
	}
	if !flags.jsonOut {
		fmt.Fprintln(deps.Out, ok("✓")+" preflight passed")
	}
	return nil
}

func runShipPreflight(ctx context.Context, deps shipDeps, plan shipPlan, flags shipFlags) error {
	if len(deps.Config.Preflight.Steps) == 0 {
		fmt.Fprintln(deps.Out, "preflight: no steps configured")
		return nil
	}
	for _, step := range deps.Config.Preflight.Steps {
		name := step.Name
		if name == "" {
			name = step.Command
		}
		if flags.dryRun {
			fmt.Fprintf(deps.Out, "  %-22s %s\n", name, resolveDescription(step.Command))
			continue
		}
		ok := color.New(color.FgGreen, color.Bold).SprintFunc()
		err := runStepWithProgress(name, func() error {
			if step.Command == "commit-lint" {
				return runShipCommitLint(ctx, deps.Runner, deps.Config, plan)
			}
			return runStep(ctx, deps.Runner, deps.Config, step)
		})
		if err != nil {
			return fmt.Errorf("ship: preflight failed at step %q: %w", name, err)
		}
		fmt.Fprintf(deps.Out, "  %s %-22s\n", ok("✓"), name)
	}
	return nil
}

func autoCleanShipCommitLint(ctx context.Context, deps shipDeps, plan shipPlan) (bool, error) {
	if !shipHasPreflightStep(deps.Config, "commit-lint") {
		return false, nil
	}
	if err := runShipCommitLint(ctx, deps.Runner, deps.Config, plan); err == nil {
		return false, nil
	}
	fmt.Fprintln(deps.Out, "ship: commit-lint failed in release range; squashing local release commits")
	if err := runShipSquash(ctx, deps.Runner, plan); err != nil {
		return false, WithHint(
			fmt.Errorf("ship: auto cleanup failed: %w", err),
			"choose one:\n"+
				"    • gk ship --skip-preflight     # ship now, leave the lint violations in history\n"+
				"    • gk ship squash               # rewrite local release commits (force-push needed if already pushed)\n"+
				"    • gk commit --amend            # tidy the offending commit messages by hand, then retry `gk ship`",
		)
	}
	return true, nil
}

func shipHasPreflightStep(cfg *config.Config, command string) bool {
	if cfg == nil {
		return false
	}
	for _, step := range cfg.Preflight.Steps {
		if step.Command == command {
			return true
		}
	}
	return false
}

func runShipCommitLint(ctx context.Context, r git.Runner, cfg *config.Config, plan shipPlan) error {
	rangeSpec := "HEAD"
	if plan.LatestTag != "" && plan.LatestTag != "v0.0.0" {
		rangeSpec = plan.LatestTag + "..HEAD"
	}
	// Commits already reachable from any remote are immutable release input,
	// not local release candidates this invocation can safely rewrite. Lint the
	// tag range minus remotes so a historical non-conventional merge/PR title
	// on main does not permanently block every later release.
	logArgs := []string{"log", "--no-merges", "--format=%H%x00%B%x1e", rangeSpec}
	if out, _, err := r.Run(ctx, "for-each-ref", "--format=%(refname)", "refs/remotes"); err == nil && strings.TrimSpace(string(out)) != "" {
		logArgs = append(logArgs, "--not", "--remotes")
	}
	// Skip merge commits: their auto-generated "Merge branch ..." headers are not
	// Conventional Commits and never will be, so linting them only blocks releases
	// that legitimately used a merge. This matches commitlint's default `ignores`.
	stdout, stderr, err := r.Run(ctx, logArgs...)
	if err != nil {
		return fmt.Errorf("git log: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	rules := commitlint.Rules{
		AllowedTypes:     cfg.Commit.Types,
		ScopeRequired:    cfg.Commit.ScopeRequired,
		MaxSubjectLength: cfg.Commit.MaxSubjectLength,
	}
	resume := readShipResume(ctx, r)
	fails := 0
	var first string
	for _, rec := range strings.Split(strings.TrimRight(string(stdout), "\x1e\n"), "\x1e") {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\x00", 2)
		if len(parts) < 2 {
			continue
		}
		sha := parts[0]
		if len(sha) > 8 {
			sha = sha[:8]
		}
		// The commit of a release that was prepared and not published. ship
		// wrote it, and "release" is not a type that a config has to allow.
		if resume.wrote(parts[1]) {
			continue
		}
		issues := commitlint.Lint(commitlint.Parse(parts[1]), rules)
		if len(issues) == 0 {
			continue
		}
		fails++
		if first == "" {
			first = fmt.Sprintf("%s [%s] %s", sha, issues[0].Code, issues[0].Message)
		}
	}
	if fails > 0 {
		return fmt.Errorf("%d release commit message(s) failed linting; first: %s", fails, first)
	}
	return nil
}

func confirmShip(deps shipDeps, plan shipPlan, flags shipFlags) error {
	if flags.yes {
		return nil
	}
	if !promptAllowed() {
		return fmt.Errorf("ship: confirmation required in non-interactive mode; pass --yes or --dry-run")
	}

	target := "branch only"
	if flags.mode == shipModeSquash {
		target = "squash commits since " + plan.LatestTag
	}
	if !flags.noRelease {
		target = plan.NextTag
	}
	from := plan.Branch
	if plan.MergeToBase {
		from = fmt.Sprintf("%s (→ %s fast-forward)", plan.Branch, plan.Base)
	}
	fmt.Fprintf(deps.ErrOut, "ship %s from %s and push=%v? [y/N] ", target, from, flags.push)
	sc := bufio.NewScanner(deps.In)
	if !sc.Scan() {
		return fmt.Errorf("ship: confirmation aborted")
	}
	answer := strings.ToLower(strings.TrimSpace(sc.Text()))
	if answer != "y" && answer != "yes" {
		return fmt.Errorf("ship: aborted")
	}
	return nil
}

func runShipPush(ctx context.Context, r git.Runner, out, errOut io.Writer, plan shipPlan, flags shipFlags) error {
	if !flags.noVerify {
		cmp := resolveScanCmp(ctx, r, plan.Remote, plan.Branch, plan.Base)
		findings, dropped, err := scanCommitsToPushWith(ctx, r, plan.Remote, cmp, flags.scan)
		if err != nil {
			return fmt.Errorf("ship: secret scan: %w", err)
		}
		disabledScanNote(errOut, dropped)
		if len(findings) > 0 {
			renderScanFindings(errOut, findings, flags.scanContext)
			return fmt.Errorf("ship: aborting push due to %d secret finding(s); use --no-verify to override", len(findings))
		}
	}

	// After a fast-forward, base carries the release, so a branch with no
	// upstream (a one-off release branch) stays local instead of leaving a
	// remote branch to delete by hand. A tracked branch such as develop is
	// still pushed so its remote does not fall behind the release.
	if !plan.MergeToBase || branchHasUpstream(ctx, r, plan.Branch) {
		stdout, stderr, err := r.Run(ctx, "push", plan.Remote, plan.Branch)
		if err != nil {
			fmt.Fprint(errOut, string(stderr))
			return shipPushErr("branch", stderr, err)
		}
		fmt.Fprint(out, string(stdout))
		fmt.Fprint(errOut, string(stderr))
	} else {
		fmt.Fprintf(errOut, "ship: not pushing %s: it has no upstream and %s carries the release\n", plan.Branch, plan.Base)
	}

	// When we fast-forwarded base, publish it too so the remote base reflects
	// the release (the tag push below is what triggers the release workflow).
	if plan.MergeToBase {
		stdout, stderr, err := r.Run(ctx, "push", plan.Remote, plan.Base)
		if err != nil {
			fmt.Fprint(errOut, string(stderr))
			return shipPushErr("base "+plan.Base, stderr, err)
		}
		fmt.Fprint(out, string(stdout))
		fmt.Fprint(errOut, string(stderr))
	}

	if !flags.noRelease {
		stdout, stderr, err := r.Run(ctx, "push", plan.Remote, plan.NextTag)
		if err != nil {
			fmt.Fprint(errOut, string(stderr))
			return shipPushErr("tag", stderr, err)
		}
		fmt.Fprint(out, string(stdout))
		fmt.Fprint(errOut, string(stderr))
	}
	return nil
}

func renderShipPlan(w io.Writer, plan shipPlan, flags shipFlags) {
	header := color.New(color.FgCyan, color.Bold).SprintFunc()
	label := color.New(color.Faint).SprintFunc()
	value := color.New(color.FgWhite, color.Bold).SprintFunc()
	tag := color.New(color.FgMagenta, color.Bold).SprintFunc()
	skip := color.New(color.FgYellow).SprintFunc()

	fmt.Fprintln(w, header("─── Ship plan ────────────────────────────────"))
	fmt.Fprintf(w, "  %s   %s\n", label("Branch:   "), value(plan.Branch))
	if plan.Base != "" {
		baseVal := value(plan.Base)
		if plan.MergeToBase {
			baseVal = value(plan.Base) + skip(fmt.Sprintf("  (fast-forward %s → %s, release from %s)", plan.Base, plan.Branch, plan.Base))
		}
		fmt.Fprintf(w, "  %s   %s\n", label("Base:     "), baseVal)
	}
	fmt.Fprintf(w, "  %s   %s\n", label("Remote:   "), value(plan.Remote))
	fmt.Fprintf(w, "  %s   %s\n", label("Commits:  "), value(fmt.Sprintf("%d since %s", plan.CommitCount, plan.LatestTag)))
	if flags.noRelease {
		fmt.Fprintf(w, "  %s   %s\n", label("Release:  "), skip("no"))
	} else {
		bumpVal := value(plan.Bump)
		if plan.BumpDowngraded {
			bumpVal += skip("  (breaking on 0.x stays minor — use --major for v1.0.0)")
		}
		fmt.Fprintf(w, "  %s   %s\n", label("Bump:     "), bumpVal)
		fmt.Fprintf(w, "  %s   %s\n", label("Next tag: "), tag(plan.NextTag))
	}
	if plan.Resume != nil {
		fmt.Fprintf(w, "  %s   %s\n", label("Resume:   "), skip(plan.Resume.describe()))
	}
	if plan.Resume != nil {
		fmt.Fprintf(w, "  %s   %s\n", label("Version:  "), label("in the release commit"))
	} else if len(plan.VersionFiles) > 0 {
		fmt.Fprintf(w, "  %s   %s\n", label("Version:  "), value(strings.Join(versionFilePaths(plan.VersionFiles), ", ")))
	} else {
		fmt.Fprintf(w, "  %s   %s\n", label("Version:  "), label("tag-only"))
	}
	if plan.Changelog != "" {
		clVal := label(plan.Changelog)
		if plan.ChangelogDraft != "" {
			clVal += skip("  ([Unreleased] empty — drafted from commits below)")
		}
		fmt.Fprintf(w, "  %s   %s\n", label("Changelog:"), clVal)
	}
	pushVal := value("true")
	if !flags.push {
		pushVal = skip("false")
	}
	fmt.Fprintf(w, "  %s   %s\n", label("Push:     "), pushVal)
	if flags.skipPreflight && plan.Resume == nil {
		fmt.Fprintf(w, "  %s   %s\n", label("Preflight:"), skip("skipped"))
	}
	postVal := func(steps []config.PreflightStep) string {
		v := label(shipStepSummary(steps))
		if flags.noWait {
			v += skip("  (skipped: wait=false)")
		}
		return v
	}
	if len(plan.Watch) > 0 {
		fmt.Fprintf(w, "  %s   %s\n", label("Watch:    "), postVal(plan.Watch))
	}
	if len(plan.Verify) > 0 {
		fmt.Fprintf(w, "  %s   %s\n", label("Verify:   "), postVal(plan.Verify))
	}
	if len(plan.Prepare) > 0 {
		fmt.Fprintf(w, "  %s   %s\n", label("Prepare:  "), label(shipStepSummary(plan.Prepare)))
	}
	if len(plan.Artifact) > 0 {
		fmt.Fprintf(w, "  %s   %s\n", label("Artifact: "), label(shipStepSummary(plan.Artifact)))
	}
	if len(plan.PostRelease) > 0 {
		fmt.Fprintf(w, "  %s   %s\n", label("Post:     "), label(shipStepSummary(plan.PostRelease)))
	}
	if plan.ChangelogDraft != "" {
		fmt.Fprintln(w, header("─── Changelog draft ──────────────────────────"))
		for _, ln := range strings.Split(strings.TrimRight(plan.ChangelogDraft, "\n"), "\n") {
			fmt.Fprintln(w, "  "+ln)
		}
	}
}

// runShipPostHooks drives the post-release pipeline configured under
// `ship:` — watch steps first (blocking CI tracking, e.g. `gh run watch`),
// then verify steps (artifact/tap/CDN checks). The release tag is already
// public when these run, so a watch failure aborts with a rerun hint
// instead of suggesting a re-ship; verify failures name the failing step
// and pass the command output through verbatim. ContinueOnFailure marks a
// step advisory in both lists.
func runShipPostHooks(ctx context.Context, deps shipDeps, plan shipPlan) error {
	if len(plan.Watch) == 0 && len(plan.Verify) == 0 {
		return nil
	}
	header := color.New(color.FgCyan, color.Bold).SprintFunc()
	good := color.New(color.FgGreen, color.Bold).SprintFunc()
	warn := color.New(color.FgYellow).SprintFunc()

	runList := func(title string, steps []config.PreflightStep, failHint func(config.PreflightStep) string) error {
		if len(steps) == 0 {
			return nil
		}
		fmt.Fprintln(deps.Out, header("─── "+title+" ─────────────────────────────────"))
		for _, step := range steps {
			name := step.Name
			if name == "" {
				name = step.Command
			}
			if err := runStep(ctx, deps.Runner, deps.Config, step); err != nil {
				if step.ContinueOnFailure {
					fmt.Fprintf(deps.Out, "  %s %-22s %v\n", warn("·"), name, err)
					continue
				}
				return WithHint(
					fmt.Errorf("ship: %s step %q failed: %w", strings.ToLower(title), name, err),
					failHint(step),
				)
			}
			fmt.Fprintf(deps.Out, "  %s %-22s\n", good("✓"), name)
		}
		return nil
	}

	if err := runList("Watch", plan.Watch, func(s config.PreflightStep) string {
		return "the release tag is already pushed — rerun the watcher when ready: " + s.Command
	}); err != nil {
		return err
	}
	return runList("Verify", plan.Verify, func(s config.PreflightStep) string {
		return "inspect the release artifacts, then recheck with: " + s.Command
	})
}

func runShipHookList(ctx context.Context, deps shipDeps, title string, steps []config.PreflightStep, published bool) error {
	if len(steps) == 0 {
		return nil
	}
	fmt.Fprintf(deps.Out, "─── %s ─────────────────────────────────\n", title)
	for _, step := range steps {
		name := step.Name
		if name == "" {
			name = step.Command
		}
		if err := runStep(ctx, deps.Runner, deps.Config, step); err != nil {
			if step.ContinueOnFailure {
				fmt.Fprintf(deps.Out, "  · %s: %v\n", name, err)
				continue
			}
			hint := "fix the step, then rerun ship"
			if published {
				hint = "the release may already be public — rerun this idempotent step after fixing it: " + step.Command
			}
			return WithHint(fmt.Errorf("ship: %s step %q failed: %w", strings.ToLower(title), name, err), hint)
		}
		fmt.Fprintf(deps.Out, "  ✓ %s\n", name)
	}
	return nil
}

// printShipSkippedPipeline notes the watch/verify steps a wait=false run
// leaves behind. The tag is already public at this point, so the commands
// stay valid — listed verbatim for the user to fire once CI has run.
func printShipSkippedPipeline(w io.Writer, plan shipPlan) {
	if len(plan.Watch) == 0 && len(plan.Verify) == 0 {
		return
	}
	lines := []string{"watch/verify skipped (wait=false) — run manually once CI has run:"}
	for _, s := range append(append([]config.PreflightStep{}, plan.Watch...), plan.Verify...) {
		lines = append(lines, "  "+s.Command)
	}
	printNote(w, lines...)
}

// shipStepSummary joins step display names for the one-line plan view.
func shipStepSummary(steps []config.PreflightStep) string {
	names := make([]string, 0, len(steps))
	for _, s := range steps {
		name := s.Name
		if name == "" {
			name = s.Command
		}
		names = append(names, name)
	}
	return strings.Join(names, " → ")
}

// shipStepJSON is the wire form of a pipeline step in `ship --dry-run --json`.
type shipStepJSON struct {
	Name              string `json:"name"`
	Command           string `json:"command"`
	ContinueOnFailure bool   `json:"continue_on_failure,omitempty"`
}

// shipPlanJSON is the machine-readable release plan emitted by
// `gk ship --dry-run --json` — the contract agent tooling (e.g. a /release
// skill) parses instead of scraping the human rendering.
type shipPlanJSON struct {
	Branch         string   `json:"branch"`
	Base           string   `json:"base,omitempty"`
	Remote         string   `json:"remote"`
	LatestTag      string   `json:"latest_tag"`
	NextTag        string   `json:"next_tag,omitempty"`
	Bump           string   `json:"bump,omitempty"`
	BumpDowngraded bool     `json:"bump_downgraded_0x,omitempty"`
	CommitCount    int      `json:"commit_count"`
	MergeToBase    bool     `json:"merge_to_base"`
	VersionFiles   []string `json:"version_files,omitempty"`
	Changelog      string   `json:"changelog,omitempty"`
	ChangelogDraft string   `json:"changelog_draft,omitempty"`
	NoRelease      bool     `json:"no_release,omitempty"`
	// Resume is true when the run publishes a release that an earlier run
	// prepared: preflight, the changelog, and the commit are done.
	Resume bool `json:"resume,omitempty"`
	Push   bool `json:"push"`
	// Wait mirrors the resolved --wait / ship.wait value: false means the
	// live run returns right after the push without running watch/verify.
	Wait        bool           `json:"wait"`
	Preflight   []shipStepJSON `json:"preflight,omitempty"`
	Watch       []shipStepJSON `json:"watch,omitempty"`
	Verify      []shipStepJSON `json:"verify,omitempty"`
	Prepare     []shipStepJSON `json:"prepare,omitempty"`
	Artifact    []shipStepJSON `json:"artifact,omitempty"`
	PostRelease []shipStepJSON `json:"post_release,omitempty"`
}

func shipStepsToJSON(steps []config.PreflightStep) []shipStepJSON {
	out := make([]shipStepJSON, 0, len(steps))
	for _, s := range steps {
		name := s.Name
		if name == "" {
			name = s.Command
		}
		out = append(out, shipStepJSON{Name: name, Command: s.Command, ContinueOnFailure: s.ContinueOnFailure})
	}
	return out
}

// renderShipPlanJSON writes the plan as indented JSON to w (stdout). The
// human plan rendering is suppressed entirely in this mode so the stream
// stays parseable.
func renderShipPlanJSON(w io.Writer, plan shipPlan, flags shipFlags) error {
	out := shipPlanJSON{
		Branch:         plan.Branch,
		Base:           plan.Base,
		Remote:         plan.Remote,
		LatestTag:      plan.LatestTag,
		NextTag:        plan.NextTag,
		Bump:           plan.Bump,
		BumpDowngraded: plan.BumpDowngraded,
		CommitCount:    plan.CommitCount,
		MergeToBase:    plan.MergeToBase,
		VersionFiles:   versionFilePaths(plan.VersionFiles),
		Changelog:      plan.Changelog,
		ChangelogDraft: plan.ChangelogDraft,
		NoRelease:      flags.noRelease,
		Resume:         plan.Resume != nil,
		Push:           flags.push,
		Wait:           !flags.noWait,
		Preflight:      shipStepsToJSON(plan.Preflight),
		Watch:          shipStepsToJSON(plan.Watch),
		Verify:         shipStepsToJSON(plan.Verify),
		Prepare:        shipStepsToJSON(plan.Prepare),
		Artifact:       shipStepsToJSON(plan.Artifact),
		PostRelease:    shipStepsToJSON(plan.PostRelease),
	}
	if flags.skipPreflight {
		out.Preflight = nil
	}
	return emitAgentResult(w, out)
}

func renderShipStatus(w io.Writer, plan shipPlan) {
	fmt.Fprintln(w, "Ship status")
	fmt.Fprintf(w, "  Branch:    %s\n", plan.Branch)
	fmt.Fprintf(w, "  Latest:    %s\n", plan.LatestTag)
	fmt.Fprintf(w, "  Commits:   %d\n", plan.CommitCount)
	if plan.NextTag != "" {
		fmt.Fprintf(w, "  Next tag:  %s (%s)\n", plan.NextTag, plan.Bump)
	}
	if len(plan.VersionFiles) > 0 {
		fmt.Fprintf(w, "  Version:   %s\n", strings.Join(versionFilePaths(plan.VersionFiles), ", "))
	} else {
		fmt.Fprintln(w, "  Version:   tag-only")
	}
	if plan.Changelog != "" {
		fmt.Fprintf(w, "  Changelog: %s\n", plan.Changelog)
	}
}

func runShipSquash(ctx context.Context, r git.Runner, plan shipPlan) error {
	if plan.LatestTag == "v0.0.0" {
		return fmt.Errorf("ship: cannot squash without a previous tag")
	}
	if branchHasUpstream(ctx, r, plan.Branch) {
		releaseOut, _, err := r.Run(ctx, "log", "--format=%H", plan.LatestTag+"..HEAD")
		if err != nil {
			return fmt.Errorf("ship: list release commits: %w", err)
		}
		aheadOut, _, err := r.Run(ctx, "log", "--format=%H", plan.Branch+"@{upstream}..HEAD")
		if err != nil {
			return fmt.Errorf("ship: list unpushed commits: %w", err)
		}
		if !shipCommitsSubset(linesSet(string(releaseOut)), linesSet(string(aheadOut))) {
			return fmt.Errorf("ship: refusing to squash commits that may already be pushed")
		}
	}

	preOut, _, err := r.Run(ctx, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("ship: capture pre-squash HEAD: %w", err)
	}
	pre := strings.TrimSpace(string(preOut))
	if _, stderr, err := r.Run(ctx, "reset", "--soft", plan.LatestTag); err != nil {
		return fmt.Errorf("ship: squash reset: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	msg := "chore: release changes"
	switch plan.Bump {
	case "major":
		msg = "feat!: release changes"
	case "minor":
		msg = "feat: release changes"
	}
	if _, stderr, err := r.Run(ctx, "commit", "-m", msg); err != nil {
		return fmt.Errorf("ship: squash commit: %s: %w", strings.TrimSpace(string(stderr)), err)
	}
	if diffOut, _, err := r.Run(ctx, "diff", pre, "HEAD"); err != nil {
		return fmt.Errorf("ship: verify squash: %w", err)
	} else if strings.TrimSpace(string(diffOut)) != "" {
		_, _, _ = r.Run(ctx, "reset", "--hard", pre)
		return fmt.Errorf("ship: squash verification failed; restored %s", pre)
	}
	return nil
}

func detectShipReleaseFiles(repoRoot string) (versionFile, changelog string) {
	if repoRoot == "" {
		return "", ""
	}
	for _, name := range []string{"VERSION", "package.json", "marketplace.json", "pyproject.toml", "Cargo.toml", "pubspec.yaml"} {
		path := filepath.Join(repoRoot, name)
		if _, err := os.Stat(path); err == nil {
			versionFile = path
			break
		}
	}
	if path := filepath.Join(repoRoot, "CHANGELOG.md"); fileExists(path) {
		changelog = path
	}
	return versionFile, changelog
}

func applyShipReleaseFiles(plan shipPlan) (bool, error) {
	if plan.NextTag == "" {
		return false, nil
	}
	changed := false
	version := strings.TrimPrefix(plan.NextTag, "v")
	for _, vf := range plan.VersionFiles {
		ok, err := bumpShipVersionFile(vf, version)
		if err != nil {
			return false, err
		}
		changed = changed || ok
	}
	if plan.Changelog != "" {
		var ok bool
		var err error
		if plan.ChangelogDraft != "" {
			// [Unreleased] was empty — write the commit-derived draft the
			// user just reviewed at the confirm gate.
			ok, err = writeShipChangelogSection(plan.Changelog, version, plan.ChangelogDraft)
		} else {
			ok, err = promoteShipChangelog(plan.Changelog, version)
		}
		if err != nil {
			return false, err
		}
		changed = changed || ok
	}
	return changed, nil
}

// shipScopeRE captures the scope of a conventional-commit subject —
// "feat(pull): x" → "pull". ccHeaderRE (log.go) only captures the type.
var shipScopeRE = regexp.MustCompile(`^[a-z]+\(([^)]+)\)!?:`)

// shipDraftSections maps conventional-commit types onto the Keep-a-Changelog
// sections this changelog format uses, in render order. Types absent here
// (docs, chore, ci, test, build, style, revert) are release-note noise and
// stay out of the draft; when nothing maps the draft is empty and ship keeps
// its old behavior (no changelog edit).
var shipDraftSections = []struct {
	title string
	types []string
}{
	{"Added", []string{"feat"}},
	{"Changed", []string{"refactor", "perf"}},
	{"Fixed", []string{"fix"}},
}

// draftShipChangelog groups the release range's commit subjects into a
// Keep-a-Changelog body. The commit scope becomes a bold lead-in and
// breaking commits are marked explicitly so a reader can audit the bump.
// Returns "" when no commit maps to a section.
func draftShipChangelog(commits []string) string {
	grouped := map[string][]string{}
	for _, commit := range commits {
		subject := strings.TrimSpace(strings.Split(commit, "\n")[0])
		ccType, _ := ccClassify(subject)
		if ccType == "" {
			continue
		}
		item := strings.TrimSpace(ccHeaderRE.ReplaceAllString(subject, ""))
		if item == "" {
			continue
		}
		if m := shipScopeRE.FindStringSubmatch(subject); m != nil {
			item = "**" + m[1] + ":** " + item
		}
		if head, _, ok := strings.Cut(subject, ":"); ok && strings.HasSuffix(head, "!") {
			item += " (breaking)"
		}
		grouped[ccType] = append(grouped[ccType], item)
	}
	var b strings.Builder
	for _, sec := range shipDraftSections {
		var items []string
		for _, t := range sec.types {
			items = append(items, grouped[t]...)
		}
		if len(items) == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("### " + sec.title + "\n\n")
		for _, item := range items {
			b.WriteString("- " + item + "\n")
		}
	}
	return b.String()
}

// shipChangelogUnreleasedEmpty reports whether path has an [Unreleased]
// marker with nothing under it. Read errors and a missing marker count as
// "not empty" so the draft path never papers over a malformed changelog.
func shipChangelogUnreleasedEmpty(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	s := string(b)
	idx := strings.Index(s, "## [Unreleased]")
	if idx < 0 {
		return false
	}
	rest := s[idx+len("## [Unreleased]"):]
	if next := strings.Index(rest, "\n## ["); next >= 0 {
		rest = rest[:next]
	}
	return strings.TrimSpace(rest) == ""
}

func shipChangelogHasVersion(path, tag string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(b), "\n## ["+strings.TrimPrefix(tag, "v")+"]")
}

// writeShipChangelogSection inserts "## [version] - <today>" with the given
// body right under the [Unreleased] marker — the commit-derived counterpart
// of promoteShipChangelog, which moves a user-written [Unreleased] body.
func writeShipChangelogSection(path, version, body string) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("ship: read changelog: %w", err)
	}
	before := string(b)
	marker := "## [Unreleased]"
	idx := strings.Index(before, marker)
	if idx < 0 {
		return false, nil
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return false, nil
	}
	rest := strings.TrimLeft(before[idx+len(marker):], "\n")
	date := time.Now().Format("2006-01-02")
	section := marker + "\n\n## [" + version + "] - " + date + "\n\n" + body + "\n\n"
	after := before[:idx] + section + rest
	if err := os.WriteFile(path, []byte(after), 0o644); err != nil {
		return false, fmt.Errorf("ship: write changelog: %w", err)
	}
	return true, nil
}

func promoteShipChangelog(path, version string) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("ship: read changelog: %w", err)
	}
	before := string(b)
	marker := "## [Unreleased]"
	idx := strings.Index(before, marker)
	if idx < 0 {
		return false, nil
	}
	afterMarker := idx + len(marker)
	rest := before[afterMarker:]
	nextIdx := strings.Index(rest, "\n## [")
	if nextIdx < 0 {
		nextIdx = len(rest)
	}
	unreleasedBody := rest[:nextIdx]
	if strings.TrimSpace(unreleasedBody) == "" {
		return false, nil
	}
	date := time.Now().Format("2006-01-02")
	replacement := marker + "\n\n## [" + version + "] - " + date + unreleasedBody
	after := before[:idx] + replacement + rest[nextIdx:]
	if after == before {
		return false, nil
	}
	if err := os.WriteFile(path, []byte(after), 0o644); err != nil {
		return false, fmt.Errorf("ship: write changelog: %w", err)
	}
	return true, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func linesSet(raw string) map[string]bool {
	set := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			set[line] = true
		}
	}
	return set
}

func shipCommitsSubset(needles, haystack map[string]bool) bool {
	for sha := range needles {
		if !haystack[sha] {
			return false
		}
	}
	return true
}

func parseShipCommitMessages(raw string) []string {
	parts := strings.Split(raw, "\x1e")
	commits := make([]string, 0, len(parts))
	for _, part := range parts {
		msg := strings.TrimSpace(part)
		if msg != "" {
			commits = append(commits, msg)
		}
	}
	return commits
}

func inferShipBump(commits []string) string {
	bump := "patch"
	for _, commit := range commits {
		firstLine := strings.TrimSpace(strings.Split(commit, "\n")[0])
		if strings.Contains(firstLine, "!:") || strings.Contains(commit, "BREAKING CHANGE:") {
			return "major"
		}
		if strings.HasPrefix(firstLine, "feat:") || strings.HasPrefix(firstLine, "feat(") {
			bump = "minor"
		}
	}
	return bump
}

func normalizeShipVersion(version string) string {
	version = strings.TrimSpace(version)
	if strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}

var shipVersionPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

func validateShipVersion(version string) error {
	if !shipVersionPattern.MatchString(version) {
		return fmt.Errorf("ship: version must look like vMAJOR.MINOR.PATCH")
	}
	return nil
}

func bumpShipVersion(latestTag, bump string) (string, error) {
	version := strings.TrimPrefix(strings.TrimSpace(latestTag), "v")
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("ship: latest tag %q is not SemVer; pass --version", latestTag)
	}
	nums := make([]int, 3)
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return "", fmt.Errorf("ship: latest tag %q is not SemVer; pass --version", latestTag)
		}
		nums[i] = n
	}

	switch bump {
	case "major":
		nums[0]++
		nums[1] = 0
		nums[2] = 0
	case "minor":
		nums[1]++
		nums[2] = 0
	case "patch":
		nums[2]++
	default:
		return "", fmt.Errorf("ship: unknown bump %q", bump)
	}
	return fmt.Sprintf("v%d.%d.%d", nums[0], nums[1], nums[2]), nil
}
