package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/easy"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/policy/rules"
	"github.com/x-mesh/gk/internal/secrets"
	"github.com/x-mesh/gk/internal/secrets/gitleaksrules"
	"github.com/x-mesh/gk/internal/ui"
)

func init() {
	cmd := &cobra.Command{
		Use:   "push [<remote>] [<branch>]",
		Short: "Guarded push: secret scan + protected-branch confirmation",
		Args:  cobra.MaximumNArgs(2),
		RunE:  runPush,
	}
	// --from names the branch to push regardless of the current checkout —
	// the mirror image of `gk merge --into <branch>`. In a bare/worktree
	// layout you merge into main from another worktree, then push that main
	// without switching to it: `gk push --from main`.
	cmd.Flags().String("from", "", "branch to push, regardless of the current checkout (defaults to the current branch)")
	cmd.Flags().Bool("force", false, "allow non-fast-forward (uses --force-with-lease)")
	cmd.Flags().Bool("skip-scan", false, "skip the secret-pattern scan")
	// --no-verify is the alias-friendly spelling that matches `gk commit -n`;
	// note `git push -n` means --dry-run, but gk push has no dry-run, so there
	// is no clash. Both flags do the same thing: skip the secret scan.
	cmd.Flags().BoolP("no-verify", "n", false, "skip the secret-pattern scan (same as --skip-scan; matches 'gk commit -n')")
	cmd.Flags().Bool("yes", false, "skip interactive confirmations (for automation)")
	// -v shows ±1 source line of masked context around each secret-scan hit
	// (also enabled persistently via `gk config set push.scan_context true`).
	// A local flag, mirroring pull/status, so it never clashes with the global
	// persistent --verbose.
	cmd.Flags().BoolP("verbose", "v", false, "show ±1 source line of context around each secret-scan hit")
	// --scan-context is the verbose secret context WITHOUT the verbose
	// git-progress stream. `gk land` forwards this (not --verbose) so a child
	// push shows ±1 context but never opens the streaming TUI viewport, which
	// would flash and vanish inside land's own step output.
	cmd.Flags().Bool("scan-context", false, "show secret-scan context only, without the git-progress stream (used by gk land)")
	_ = cmd.Flags().MarkHidden("scan-context")
	cmd.Flags().Bool("create-remote", false, "if the push fails because the GitHub repo does not exist, create it with the gh CLI and retry (private by default). Works non-interactively; without it, an interactive terminal is prompted")
	cmd.Flags().Bool("public", false, "with --create-remote (or the create prompt), make the new repo public instead of private")
	rootCmd.AddCommand(cmd)
}

func runPush(cmd *cobra.Command, args []string) error {
	cfg, _ := config.Load(cmd.Flags())
	runner := &git.ExecRunner{Dir: RepoFlag()}
	client := git.NewClient(runner)
	ctx := cmd.Context()

	force, _ := cmd.Flags().GetBool("force")
	skipScan, _ := cmd.Flags().GetBool("skip-scan")
	if nv, _ := cmd.Flags().GetBool("no-verify"); nv {
		skipScan = true
	}
	yes, _ := cmd.Flags().GetBool("yes")
	// The local -v shadows the global persistent --verbose for this command, so
	// fold both in: a user can write `gk push -v` or `gk --verbose push`. verbose
	// drives BOTH the git-progress stream and the secret-scan context. The
	// hidden --scan-context asks for the context ALONE (no stream) — gk land
	// forwards it so a child push doesn't flash a streaming viewport.
	verbose, _ := cmd.Flags().GetBool("verbose")
	verbose = verbose || Verbose()
	scanCtx, _ := cmd.Flags().GetBool("scan-context")
	showScanContext := verbose || scanCtx || cfg.Push.ScanContext

	remote := cfg.Remote
	if remote == "" {
		remote = "origin"
	}
	branch := ""
	switch len(args) {
	case 1:
		remote = args[0]
	case 2:
		remote = args[0]
		branch = args[1]
	}
	from, _ := cmd.Flags().GetString("from")
	branch, err := resolvePushBranch(branch, from)
	if err != nil {
		return err
	}
	if branch == "" {
		b, err := client.CurrentBranch(ctx)
		if err != nil {
			return err
		}
		branch = b
	}

	// Nothing to push on an unborn HEAD (a fresh repo whose files were
	// never committed). git would fail with the cryptic "src refspec
	// <branch> does not match any"; say plainly what's wrong and point at
	// the fix so the user doesn't chase a phantom remote/auth problem.
	if err := unbornHEADPushError(ctx, runner, branch); err != nil {
		return err
	}

	// Protected branch gate
	if isProtected(branch, cfg.Push.Protected) && force {
		if !cfg.Push.AllowForce {
			if !yes && !promptAllowed() {
				return fmt.Errorf("refusing to force-push to protected branch %q in non-interactive mode", branch)
			}
			if !yes {
				fmt.Fprintf(cmd.ErrOrStderr(), "force-pushing to protected branch %q. type the branch name to confirm: ", branch)
				sc := bufio.NewScanner(cmd.InOrStdin())
				if !sc.Scan() {
					return fmt.Errorf("confirmation aborted")
				}
				if strings.TrimSpace(sc.Text()) != branch {
					return fmt.Errorf("confirmation did not match; aborting")
				}
			}
		}
	}

	Dbg("push: remote=%s branch=%s force=%v protected=%v", remote, branch, force, isProtected(branch, cfg.Push.Protected))

	// Secret scan
	if !skipScan {
		base := resolveBaseForStatus(ctx, runner, client, cfg).Resolved
		cmp := resolveScanCmp(ctx, runner, remote, branch, base)
		opts, err := pushScanOptionsFrom(cfg)
		if err != nil {
			return fmt.Errorf("secret scan: %w", err)
		}
		findings, dropped, err := scanCommitsToPushWith(ctx, runner, remote, cmp, opts)
		if err != nil {
			return fmt.Errorf("secret scan: %w", err)
		}
		disabledScanNote(cmd.ErrOrStderr(), dropped)
		Dbg("push: secret-scan — %d finding(s)", len(findings))
		if len(findings) > 0 {
			renderScanFindings(cmd.ErrOrStderr(), findings, showScanContext)
			fmt.Fprintln(cmd.ErrOrStderr(), "  use --no-verify (or --skip-scan) to override (not recommended)")
			return fmt.Errorf("aborting push")
		}
	} else {
		Dbg("push: secret-scan skipped (--skip-scan)")
	}

	// Actual push — auto-set upstream when the branch has none yet.
	hasUpstream := branchHasUpstream(ctx, runner, branch)
	gitArgs := []string{"push"}
	if force {
		gitArgs = append(gitArgs, "--force-with-lease")
	}
	if !hasUpstream {
		gitArgs = append(gitArgs, "--set-upstream")
	}
	gitArgs = append(gitArgs, remote, branch)
	Dbg("push: hasUpstream=%v argv=%v", hasUpstream, gitArgs)

	// Snapshot ahead-count and HEAD before push so we can render a
	// summary line afterwards. Best-effort — failure here just means
	// we fall back to whatever git's own output already conveys.
	ahead := pushAheadCount(ctx, runner, remote, branch, hasUpstream)
	short := pushHeadShort(ctx, runner, branch)

	// --verbose mode streams git's progress (objects/deltas/refs) into a
	// scrollable viewport so the user can watch the push proceed.
	if verbose && ui.IsTerminal() {
		args := []string{}
		if RepoFlag() != "" {
			args = append(args, "-C", RepoFlag())
		}
		args = append(args, gitArgs...)
		title := fmt.Sprintf("pushing %s → %s", branch, remote)
		if err := ui.RunCommandStreamTUI(ctx, title, "git", args...); err != nil {
			return err
		}
		return nil
	}

	stop := ui.StartBubbleSpinner(fmt.Sprintf("pushing %s → %s", branch, remote))
	stdout, stderr, err := runner.Run(ctx, gitArgs...)
	stop()
	if err != nil {
		// The remote repo may simply not exist yet (a fresh `gk init` adds
		// the origin URL but never creates the GitHub repo). When that's the
		// failure, offer to create it with `gh` and retry rather than making
		// the user drop to the shell.
		if retried, rErr := maybeCreateRemoteAndRetry(cmd, runner, remote, branch, string(stderr), gitArgs); retried {
			return rErr
		}
		fmt.Fprint(cmd.ErrOrStderr(), string(stderr))
		return err
	}

	// JSON mode: render structured result, suppress git's raw output. The
	// reported count is reportedPushCount(stderr, ahead), NOT the raw pre-push
	// ahead — so the agent envelope agrees with the human summary when git
	// reports a no-op against a stale remote-tracking ref (see pushReport).
	if JSONOut() {
		_ = stdout // git push writes nothing to stdout
		return emitAgentResult(cmd.OutOrStdout(), pushResult{
			Remote: remote,
			Branch: branch,
			Ahead:  reportedPushCount(string(stderr), ahead),
			Head:   short,
		})
	}

	// Default: surface git's output (it's where users see the URL +
	// ref-update line) and append a one-line gk-style summary so the
	// flow has a clear "what just happened" signal.
	fmt.Fprint(cmd.OutOrStdout(), string(stdout))
	gitOut, summary := pushReport(string(stderr), ahead, EasyEngine(), remote, branch, short)
	fmt.Fprint(cmd.ErrOrStderr(), gitOut)
	if summary != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), summary)
	}
	return nil
}

// pushReport decides what to print after a successful push, given git's stderr
// and the pre-push ahead count. Returns the (possibly emptied) git output to
// echo and the localized one-line summary to append. The reported commit count
// is delegated to reportedPushCount; on a no-op push git's duplicate English
// "Everything up-to-date" line is dropped in favor of the localized summary,
// while a real push's stderr (URL + ref-update lines) is always kept.
func pushReport(gitStderr string, ahead int, eng *easy.Engine, remote, branch, short string) (gitOut, summary string) {
	upToDate := strings.TrimSpace(gitStderr) == "Everything up-to-date"
	if eng != nil {
		summary = eng.PushSummaryHint(reportedPushCount(gitStderr, ahead), remote, branch, short)
	}
	if summary != "" && upToDate {
		return "", summary
	}
	return gitStderr, summary
}

// reportedPushCount is the commit count to report after a push. git's
// "Everything up-to-date" (emitted under the LC_ALL=C guardEnv) is authoritative:
// when git sent nothing we report 0 even if the pre-push `ahead` is stale and
// positive — commits already on the real remote still count against a stale
// remote-tracking ref. Otherwise the pre-push ahead count stands. Shared by the
// human summary and the --json/agent envelope so the two never disagree.
func reportedPushCount(gitStderr string, ahead int) int {
	if strings.TrimSpace(gitStderr) == "Everything up-to-date" {
		return 0
	}
	return ahead
}

// resolvePushBranch decides which branch `gk push` targets, given the
// positional [<branch>] argument and the --from flag. --from is the mirror
// of `gk merge --into`: it names the branch to push regardless of the current
// checkout (e.g. push main from another worktree without switching to it).
// When both are set they must agree. An empty return means "fall back to the
// current branch".
func resolvePushBranch(posBranch, from string) (string, error) {
	if from != "" {
		if posBranch != "" && posBranch != from {
			return "", fmt.Errorf("conflicting branch: positional %q vs --from %q", posBranch, from)
		}
		return from, nil
	}
	return posBranch, nil
}

// pushResult is the JSON shape emitted when --json is active on push.
type pushResult struct {
	Remote string `json:"remote"`
	Branch string `json:"branch"`
	Ahead  int    `json:"ahead"`
	Head   string `json:"head"`
}

// pushAheadCount returns how many commits the local branch will push: counted
// against its upstream when one exists, else the commits not yet on any of the
// remote's refs (the first-push case). Returning 0 for a no-upstream branch
// would render a false "already up-to-date" summary for a genuine first push,
// so that case counts `<branch> --not --remotes=<remote>` instead. Returns 0
// when git fails — best-effort, callers must tolerate a 0 on transient failures.
func pushAheadCount(ctx context.Context, r git.Runner, remote, branch string, hasUpstream bool) int {
	args := []string{"rev-list", "--count", remote + "/" + branch + ".." + branch}
	if !hasUpstream {
		args = []string{"rev-list", "--count", branch, "--not", "--remotes=" + remote}
	}
	out, _, err := r.Run(ctx, args...)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0
	}
	return n
}

// pushHeadShort returns the abbreviated SHA at the tip of branch, or ""
// when git fails. Used purely for display.
func pushHeadShort(ctx context.Context, r git.Runner, branch string) string {
	out, _, err := r.Run(ctx, "rev-parse", "--short", branch)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// branchHasUpstream reports whether <branch>@{upstream} resolves.
// Uses rev-parse; returns false if branch has no configured upstream.
func branchHasUpstream(ctx context.Context, r git.Runner, branch string) bool {
	_, _, err := r.Run(ctx, "rev-parse", "--abbrev-ref", "--symbolic-full-name", branch+"@{upstream}")
	return err == nil
}

// isProtected reports whether branch is in the protected list.
func isProtected(branch string, list []string) bool {
	for _, p := range list {
		if p == branch {
			return true
		}
	}
	return false
}

// resolveScanCmp picks the ref to diff HEAD against for the pre-push secret
// scan: the branch's own upstream (remote/branch) when it exists, else the
// base branch's remote ref, else "" (no comparison point — scan the whole
// history). Anchoring the scan to a real base does two things: it scopes the
// scan to what THIS push adds (content already on the remote is not
// re-flagged), and — because scanCommitsToPush diffs base...HEAD with a 3-dot
// net diff — it numbers hunks against the current HEAD file, so reported line
// numbers match what the user sees in their editor. (A plain
// "remote/branch..HEAD" log -p numbered hunks per-commit, so a token added in
// an early commit was reported at its line in THAT commit, drifting from the
// final file once later commits inserted lines above it.)
//
// The comparison point must be a ref the remote ALREADY has — only then are the
// commits it excludes guaranteed not to be published by this push. We therefore
// never fall back to a purely-local base: if neither remote/branch nor
// remote/base exists (a fresh/empty remote), a local base tip would exclude
// commits the remote lacks, so `git push` would publish them unscanned. Return
// "" in that case so scanCommitsToPush scans the whole reachable history.
func resolveScanCmp(ctx context.Context, r git.Runner, remote, branch, base string) string {
	hasCommit := func(ref string) bool {
		_, _, err := r.Run(ctx, "rev-parse", "--verify", ref+"^{commit}")
		return err == nil
	}
	if up := remote + "/" + branch; hasCommit(up) {
		return up
	}
	if base != "" {
		if rb := remote + "/" + base; hasCommit(rb) {
			return rb
		}
	}
	return ""
}

// scanCommitsToPush scans the additions this push would publish. remote is the
// target remote; cmp is the ref to compare HEAD against (from resolveScanCmp),
// and "" means no base is known for the current-tree diff.
//
// Only added (`+`) lines from non-test files are scanned. This mirrors
// what gitleaks-style scanners do — removals already exist in the base
// branch (so flagging them again is noise), and test files routinely
// contain intentional fake secrets used to verify detection logic.
// Without these filters every fixture cleanup commit becomes a ship
// blocker, which we hit immediately after tightening the privacy gate.
func scanCommitsToPush(ctx context.Context, r git.Runner, remote, cmp string) ([]secrets.Finding, error) {
	findings, _, err := scanCommitsToPushWith(ctx, r, remote, cmp, pushScanOptions{})
	return findings, err
}

// pushScanOptions are the config of the push and ship secret scan.
type pushScanOptions struct {
	// disabled reports whether secrets.disable_rules turns a rule off.
	disabled func(id string) bool
	// skipped reports whether secrets.skip_paths skips a file.
	skipped func(path string) bool
	// extra are the compiled push.secret_patterns, applied to added lines.
	extra []*regexp.Regexp
}

// pushScanOptionsFrom reads the scan config. A push.secret_patterns entry
// that does not compile stops the push: a pattern the user relies on must
// not be dropped without a word.
func pushScanOptionsFrom(cfg *config.Config) (pushScanOptions, error) {
	var o pushScanOptions
	if cfg == nil {
		return o, nil
	}
	if len(cfg.Secrets.DisableRules) > 0 {
		o.disabled = cfg.Secrets.Disabled
	}
	if len(cfg.Secrets.SkipPaths) > 0 {
		o.skipped = cfg.Secrets.Skipped
	}
	compiled, bad := secrets.CompilePatterns(cfg.Push.SecretPatterns)
	if len(bad) > 0 {
		return o, fmt.Errorf("push.secret_patterns: %q is not a valid regular expression", bad[0])
	}
	o.extra = compiled
	return o, nil
}

// scanCommitsToPushWith is scanCommitsToPush with the scan config. It also
// returns how many findings secrets.disable_rules and secrets.skip_paths
// dropped.
func scanCommitsToPushWith(ctx context.Context, r git.Runner, remote, cmp string, opts pushScanOptions) ([]secrets.Finding, int, error) {
	blobs := rules.NewBlobReader(ctx, r)
	findings, err := scanPushRange(ctx, r, remote, cmp, blobs, opts)
	if err == nil {
		err = blobs.Err()
	}
	if err != nil {
		return nil, 0, err
	}
	kept, dropped := filterPushFindings(findings, opts)
	return kept, dropped, nil
}

// filterPushFindings drops the findings of the rules that
// secrets.disable_rules turns off and of the files that secrets.skip_paths
// skips, and returns how many it dropped.
func filterPushFindings(findings []secrets.Finding, opts pushScanOptions) ([]secrets.Finding, int) {
	if opts.disabled == nil && opts.skipped == nil {
		return findings, 0
	}
	kept := findings[:0]
	for _, f := range findings {
		if opts.disabled != nil && opts.disabled(f.Kind) || opts.skipped != nil && opts.skipped(f.File) {
			continue
		}
		kept = append(kept, f)
	}
	return kept, len(findings) - len(kept)
}

// disabledScanNote tells that the config dropped findings, so a push that
// passes does not read as clean.
func disabledScanNote(w io.Writer, n int) {
	if n > 0 {
		fmt.Fprintf(w, "note: %d secret finding(s) that secrets.disable_rules or secrets.skip_paths leave out were not reported\n", n)
	}
}

// skipPathsNote tells that secrets.skip_paths dropped findings of the AI
// commit gate, so a commit that passes does not read as clean.
func skipPathsNote(w io.Writer, n int) {
	if n > 0 {
		fmt.Fprintf(w, "note: %d secret finding(s) in files that secrets.skip_paths skips were not reported\n", n)
	}
}

// scanPushRange is scanCommitsToPush with the reader of the YAML files whose
// parent keys sit above a hunk.
func scanPushRange(ctx context.Context, r git.Runner, remote, cmp string, blobs *rules.BlobReader, opts pushScanOptions) ([]secrets.Finding, error) {
	if cmp == "" {
		// Unborn HEAD (a brand-new repo before its first commit): there is
		// nothing published to scan, and `git log HEAD` would fail with
		// "ambiguous argument 'HEAD'" — the confusing error a fresh
		// `gk push` used to surface. Skip cleanly; git push itself will
		// then report there is nothing to push.
		if _, _, err := r.Run(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
			return nil, nil
		}
		// No comparison point (for example, the branch and configured base do
		// not exist on the target remote): scan every HEAD commit that is not
		// already reachable from another ref on that remote. With no matching
		// remote-tracking refs this naturally scans the whole history.
		stdout, _, err := r.Run(ctx, pushHistoryArgs(remote)...)
		if err != nil {
			return nil, err
		}
		return scanDiffAdditionsWith(string(stdout), blobs.Read, opts.extra), nil
	}

	// Pass A — net 3-dot diff: what HEAD adds over its merge-base with cmp,
	// with hunk line numbers anchored to the current HEAD file so a reported
	// line matches what the user sees in their editor. This covers every
	// secret that still survives in the final tree (the common case).
	netOut, _, err := r.Run(ctx, pushNetDiffArgs(cmp)...)
	if err != nil {
		return nil, err
	}
	findings := scanDiffAdditionsWith(string(netOut), blobs.Read, opts.extra)

	// Pass B — per-commit patches that are not reachable from any tracking ref
	// for the target remote. Comparing only cmp..HEAD is too broad: a commit
	// absent from the feature branch's upstream may already be published on
	// remote/develop, in which case re-scanning it creates a historical false
	// positive. Conversely, a secret added and removed entirely in genuinely
	// unpushed commits cancels out of the net diff above but remains recoverable
	// from history; this pass still catches it. Its hunk numbers are per-commit,
	// so pass A's accurate lines win on overlap.
	histOut, _, err := r.Run(ctx, pushHistoryArgs(remote)...)
	if err != nil {
		return nil, err
	}
	return mergeScanFindings(findings, scanDiffAdditionsWith(string(histOut), blobs.Read, opts.extra)), nil
}

// pushScanExclude leaves the archives out of the patches of the push scan.
// The scan does not open archives, and a patch shows one only as "Binary
// files differ", but git decompresses each archive in full to decide that.
// On a history with many committed jars that was most of the scan time.
var pushScanExclude = func() []string {
	args := []string{"--"}
	for _, ext := range secrets.ArchiveExts {
		args = append(args, ":(top,exclude,glob,icase)**/*"+ext)
	}
	return args
}()

// pushHistoryArgs is the git command for the commits that the push adds.
// A pathspec turns on history simplification, which leaves out a merged
// branch whose changes the merge does not keep, so the command asks for the
// full history.
func pushHistoryArgs(remote string) []string {
	return append([]string{"log", "-p", "--no-color", "--full-history", "HEAD", "--not", "--remotes=" + remote}, pushScanExclude...)
}

// pushNetDiffArgs is the git command for what HEAD adds over cmp.
func pushNetDiffArgs(cmp string) []string {
	return append([]string{"diff", "--no-color", cmp + "...HEAD"}, pushScanExclude...)
}

// mergeScanFindings returns primary plus any finding in extra that primary does
// not already cover. Two findings are "the same" when their kind, file, and
// masked sample match — so a secret seen in both the net diff (primary, with an
// accurate HEAD line) and the per-commit history scan (extra, possibly a
// drifted line) is reported once, from primary. Findings unique to extra are
// the add-then-removed secrets the net diff cannot see; they are appended.
func mergeScanFindings(primary, extra []secrets.Finding) []secrets.Finding {
	key := func(f secrets.Finding) string {
		return f.Kind + "\x00" + f.File + "\x00" + f.Sample
	}
	seen := make(map[string]bool, len(primary))
	for _, f := range primary {
		seen[key(f)] = true
	}
	out := primary
	for _, f := range extra {
		if k := key(f); !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}

// scanDiffAdditions scans the added lines of a unified diff (`git diff` or
// `git log -p` output) with the embedded ruleset that `gk guard check` uses,
// and drops the findings in test files.
//
// Each finding also gets its line and the post-image lines above and below
// it, masked, for verbose output. A neighbor is shown only when the diff
// holds it as an added or unchanged line; a removed line is not in the
// post-image.
func scanDiffAdditions(diff string) []secrets.Finding { return scanDiffAdditionsWith(diff, nil, nil) }

// scanDiffAdditionsWith is scanDiffAdditions that reads the post-image of a
// YAML file through blob to find the parent keys above a hunk, and that also
// applies the user's push.secret_patterns to the added lines.
func scanDiffAdditionsWith(diff string, blob gitleaksrules.BlobFunc, extra []*regexp.Regexp) []secrets.Finding {
	var findings []secrets.Finding
	for _, f := range gitleaksrules.ScanDiffWithBlobs(diff, blob) {
		if !isTestFile(f.File) {
			findings = append(findings, f)
		}
	}
	findings = append(findings, customFindings(diff, extra)...)
	findings = dropRustTestModules(diff, blob, findings)
	if len(findings) == 0 {
		return nil
	}

	type pos struct {
		commit, path string
		line         int
	}
	// Only the lines around a finding are kept: the diff of a first push can
	// hold the whole history.
	text := map[pos]string{}
	for _, f := range findings {
		for d := -1; d <= 1; d++ {
			text[pos{f.Commit, f.File, f.FileLine + d}] = ""
		}
	}
	found := map[pos]bool{}
	gitleaksrules.WalkDiff(diff, func(l gitleaksrules.DiffLine) {
		if l.Op != gitleaksrules.DiffAdded && l.Op != gitleaksrules.DiffContext {
			return
		}
		p := pos{l.Commit, l.Path, l.Line}
		if _, ok := text[p]; ok {
			text[p] = l.Text
			found[p] = true
		}
	})
	for i, f := range findings {
		p := pos{f.Commit, f.File, f.FileLine}
		if !found[p] {
			continue
		}
		before, after := pos{p.commit, p.path, p.line - 1}, pos{p.commit, p.path, p.line + 1}
		masked := gitleaksrules.MaskLines(f.File, []string{text[before], text[p], text[after]})
		findings[i].LineText = secrets.MaskLine(masked[1])
		if found[before] {
			findings[i].ContextBefore = secrets.MaskLine(masked[0])
		}
		if found[after] {
			findings[i].ContextAfter = secrets.MaskLine(masked[2])
		}
	}
	return findings
}

// dropRustTestModules drops the findings in the test modules of a Rust file.
// Rust keeps unit tests in the source file, so the test-file check by name
// does not see them, and their fixtures held most of the URL credentials
// that a push stopped on. A test module is a mod with a body under
// #[cfg(test)], from that attribute to the brace that closes the body; the
// lines after it are not tests, and neither is text in a comment or a
// string. The post-image is read through blob; without it the findings stay.
func dropRustTestModules(diff string, blob gitleaksrules.BlobFunc, findings []secrets.Finding) []secrets.Finding {
	if blob == nil || !slices.ContainsFunc(findings, func(f secrets.Finding) bool { return strings.HasSuffix(f.File, ".rs") }) {
		return findings
	}
	type section struct{ commit, path string }
	blobOf := map[section]string{}
	gitleaksrules.WalkDiff(diff, func(l gitleaksrules.DiffLine) {
		if l.Op == gitleaksrules.DiffFile && strings.HasSuffix(l.Path, ".rs") {
			blobOf[section{l.Commit, l.Path}] = l.Blob
		}
	})
	modules := map[string][]lineRange{}
	kept := findings[:0]
	for _, f := range findings {
		id := blobOf[section{f.Commit, f.File}]
		if !strings.HasSuffix(f.File, ".rs") || id == "" {
			kept = append(kept, f)
			continue
		}
		ranges, ok := modules[id]
		if !ok {
			if content, read := blob(id); read {
				ranges = rustTestModules(content)
			}
			modules[id] = ranges
		}
		if !slices.ContainsFunc(ranges, func(r lineRange) bool { return r.first <= f.FileLine && f.FileLine <= r.last }) {
			kept = append(kept, f)
		}
	}
	return kept
}

// lineRange is the lines first to last of a file, 1-based and inclusive.
type lineRange struct{ first, last int }

var (
	rustCfgTest = regexp.MustCompile(`^#\s*\[\s*cfg\s*\(\s*test\s*\)\s*\]`)
	// The item after the attributes: an optional visibility, mod, its
	// name, and the brace that opens its body.
	rustModOpen = regexp.MustCompile(`^(?:pub\s*(?:\([^)]*\))?\s+)?mod\s+[A-Za-z_][A-Za-z0-9_]*\s*\{`)
)

// rustTestModules returns the lines of the test modules in a Rust file. A
// module whose body does not close is not one: the file does not parse.
func rustTestModules(content string) []lineRange {
	code := rustCode(content)
	var out []lineRange
	for i := 0; i < len(code); i++ {
		if code[i] != '#' {
			continue
		}
		m := rustCfgTest.FindStringIndex(code[i:])
		if m == nil {
			continue
		}
		j := i + m[1]
		// Other attributes may follow #[cfg(test)] before the item.
		for {
			j += len(code[j:]) - len(strings.TrimLeft(code[j:], " \t\r\n"))
			if !strings.HasPrefix(code[j:], "#") {
				break
			}
			end := strings.IndexByte(code[j:], ']')
			if end < 0 {
				return out
			}
			j += end + 1
		}
		open := rustModOpen.FindStringIndex(code[j:])
		if open == nil {
			continue
		}
		body := j + open[1] - 1
		closing := matchingBrace(code, body)
		if closing < 0 {
			return out
		}
		out = append(out, lineRange{1 + strings.Count(code[:i], "\n"), 1 + strings.Count(code[:closing], "\n")})
		i = closing
	}
	return out
}

// matchingBrace returns the index of the brace that closes the one at open,
// or -1.
func matchingBrace(code string, open int) int {
	depth := 0
	for i := open; i < len(code); i++ {
		switch code[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// rustCode returns content with its comments, strings, and character
// literals turned into spaces, newlines kept, so what is left is code at the
// same offsets and lines.
func rustCode(content string) string {
	b := []byte(content)
	blank := func(from, to int) {
		for k := from; k < to && k < len(b); k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	ident := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	s := content
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "//"):
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				end = len(s) - i
			}
			blank(i, i+end)
			i += end
		case strings.HasPrefix(s[i:], "/*"):
			// Block comments nest in Rust.
			depth, j := 0, i
			for j < len(s) {
				if strings.HasPrefix(s[j:], "/*") {
					depth++
					j += 2
				} else if strings.HasPrefix(s[j:], "*/") {
					j += 2
					if depth--; depth == 0 {
						break
					}
				} else {
					j++
				}
			}
			blank(i, j)
			i = j
		case (s[i] == 'r' || strings.HasPrefix(s[i:], "br")) && (i == 0 || !ident(s[i-1])) && rawStringStart(s[i:]) > 0:
			start := rawStringStart(s[i:])
			hashes := strings.Count(s[i:i+start], "#")
			end := strings.Index(s[i+start:], "\""+strings.Repeat("#", hashes))
			if end < 0 {
				blank(i, len(s))
				return string(b)
			}
			j := i + start + end + 1 + hashes
			blank(i, j)
			i = j
		case s[i] == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			blank(i, j+1)
			i = j + 1
		case s[i] == '\'':
			// A character literal, not a lifetime: an escape, or one
			// character and the closing quote.
			if strings.HasPrefix(s[i+1:], "\\") && i+3 <= len(s) {
				if end := strings.IndexByte(s[i+3:], '\''); end >= 0 {
					blank(i, i+3+end+1)
					i += 3 + end + 1
					continue
				}
			} else if _, size := utf8.DecodeRuneInString(s[i+1:]); size > 0 && i+1+size < len(s) && s[i+1+size] == '\'' {
				blank(i, i+2+size)
				i += 2 + size
				continue
			}
			i++
		default:
			i++
		}
	}
	return string(b)
}

// rawStringStart returns the length of the opening of a raw string at the
// start of s, r#" or br##" and the like, or 0 when s does not start one.
func rawStringStart(s string) int {
	i := 1
	if strings.HasPrefix(s, "br") {
		i = 2
	}
	for i < len(s) && s[i] == '#' {
		i++
	}
	if i < len(s) && s[i] == '"' {
		return i + 1
	}
	return 0
}

// customFindings applies the push.secret_patterns regexes to the added
// lines outside test files. A finding's kind is custom- and the start of its
// pattern, as the push scan named it before.
func customFindings(diff string, extra []*regexp.Regexp) []secrets.Finding {
	if len(extra) == 0 {
		return nil
	}
	var out []secrets.Finding
	gitleaksrules.WalkDiff(diff, func(l gitleaksrules.DiffLine) {
		if l.Op != gitleaksrules.DiffAdded || isTestFile(l.Path) {
			return
		}
		for _, re := range extra {
			sm := re.FindStringSubmatch(l.Text)
			if sm == nil {
				continue
			}
			label := re.String()
			if len(label) > 12 {
				label = label[:12]
			}
			v := secrets.NewSecret(secrets.SecretValue(sm))
			out = append(out, secrets.Finding{
				Kind: "custom-" + strings.TrimSpace(label), File: strings.Clone(l.Path), FileLine: l.Line, Line: l.Line,
				Commit: strings.Clone(l.Commit), Sample: v.String(), Secret: v,
			})
		}
	})
	return out
}

// renderScanFindings prints the "potential secrets detected" block shared by
// push and ship. With verbose set, each hit is followed by its masked ±1 source
// context (when the diff-aware scanner captured it) so a reviewer can judge a
// false positive in place without leaving the terminal.
func renderScanFindings(w io.Writer, findings []secrets.Finding, verbose bool) {
	fmt.Fprintln(w, "potential secrets detected:")
	for _, f := range findings {
		fmt.Fprintf(w, "  [%s] %s: %s\n", f.Kind, f.Location(), f.Sample)
		if verbose && f.LineText != "" {
			if f.ContextBefore != "" {
				fmt.Fprintf(w, "      %d │ %s\n", f.FileLine-1, f.ContextBefore)
			}
			fmt.Fprintf(w, "    > %d │ %s\n", f.FileLine, f.LineText)
			if f.ContextAfter != "" {
				fmt.Fprintf(w, "      %d │ %s\n", f.FileLine+1, f.ContextAfter)
			}
		}
	}
}
