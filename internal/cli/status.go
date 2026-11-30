package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/branchparent"
	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/easy"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/ui"
)

var statusVisFlags []string
var statusFetch bool
var statusTopN int
var statusLegend bool
var statusXYStyleFlag string
var statusVerbose int
var statusExitCode bool
var statusWatch bool
var statusWatchInterval time.Duration
var statusExplainBase bool

// watchIntervalValue is the --watch-interval flag type. It accepts a bare
// number as SECONDS (e.g. "100" → 100s, "0.5" → 500ms) — the common case — and
// still parses a Go duration string ("500ms", "2s", "1m") for precision or
// habit. A friendlier `--watch-interval 2` instead of forcing `2s`.
type watchIntervalValue struct{ d *time.Duration }

func (v watchIntervalValue) String() string {
	if v.d == nil || *v.d <= 0 {
		return "2s"
	}
	return v.d.String()
}

func (v watchIntervalValue) Set(s string) error {
	s = strings.TrimSpace(s)
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f <= 0 {
			return fmt.Errorf("watch-interval must be positive")
		}
		*v.d = time.Duration(f * float64(time.Second))
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid interval %q: pass seconds (e.g. 2) or a duration (e.g. 500ms, 2s, 1m)", s)
	}
	if d <= 0 {
		return fmt.Errorf("watch-interval must be positive")
	}
	*v.d = d
	return nil
}

func (v watchIntervalValue) Type() string { return "seconds" }

var statusFetchDefault bool

// effectiveVis holds the resolved visualization set for the current runStatus
// invocation. Populated at the top of runStatus from flag > config > default
// and read by statusVisEnabled. A nil value means "no viz" (e.g., --vis none).
var effectiveVis []string

// effectiveXYStyle is the resolved display mode for the per-entry
// porcelain-code column ("labels" / "glyphs" / "raw"). Set once at the
// top of runStatus and read by renderXY from every section renderer.
var effectiveXYStyle string

// statusFetchTimeout is the hard ceiling on the optional upstream fetch at
// the top of runStatus. On slow or flaky networks, status still returns
// within this budget by falling back to the locally cached ahead/behind.
const statusFetchTimeout = 3 * time.Second

// statusFetchDebounce skips the auto-fetch when we already fetched within
// this window. The TTL is deliberately short — long enough to absorb a
// burst of `st` in the same second, short enough that a user actively
// watching for remote changes still sees them promptly.
const statusFetchDebounce = 3 * time.Second

func init() {
	cmd := &cobra.Command{
		Use:     "status",
		Aliases: []string{"st"},
		Short:   "Show concise working tree status",
		RunE:    runStatus,
	}
	cmd.Flags().StringSliceVar(&statusVisFlags, "vis", nil, "visualizations (repeatable or comma-list): gauge,bar,progress,types,staleness,tree,conflict,churn,risk,base,local,since-push,stash,heatmap,glyphs,wip,squash,ancestry,collision,github; pass 'none' to disable the configured default")
	cmd.Flags().BoolVarP(&statusFetch, "fetch", "f", false, "fetch the current branch's upstream before reporting ↑N ↓N (opt-in; no network activity by default)")
	cmd.Flags().IntVar(&statusTopN, "top", 0, "limit the entry list to the first N rows; 0 = unlimited. A footer shows the hidden remainder")
	cmd.Flags().BoolVar(&statusLegend, "legend", false, "print a one-time key for every glyph and color in the current output and exit")
	cmd.Flags().StringVar(&statusXYStyleFlag, "xy-style", "", "per-entry state column: 'labels' (new/mod/staged/conflict, default), 'glyphs' (+ ~ ● ⚔ #), or 'raw' (git's two-char code like ??/.M/UU)")
	cmd.Flags().CountVarP(&statusVerbose, "verbose", "v", "show a richer status summary; repeat for diagnostic details")
	cmd.Flags().BoolVar(&statusExitCode, "exit-code", false, "exit 0 clean, 1 dirty, 2 submodule-only dirty, 3 conflicts, 4 behind remote")
	cmd.Flags().BoolVar(&statusWatch, "watch", false, "live change-feed: a timeline of which files change (fsnotify, polling fallback) — for watching an AI agent edit in real time; press [s] for the full status dashboard, [d] for the diff of the newest changed file")
	cmd.Flags().Var(watchIntervalValue{d: &statusWatchInterval}, "watch-interval", "polling-fallback refresh interval for --watch, in seconds (e.g. 2) or a duration (500ms, 2s); implies --watch")
	cmd.Flags().BoolVar(&statusExplainBase, "explain-base", false, "print a multi-line block explaining how the base branch was resolved (sources, mismatches, action hints)")
	cmd.Flags().BoolVar(&statusFetchDefault, "fetch-default", false, "with --explain-base, also query the remote's live default branch via ls-remote (one network call)")
	cmd.Flags().Bool("ai", false, "explain the current status and next safe actions with AI")
	cmd.Flags().String("provider", "", "override ai.provider for --ai")
	cmd.Flags().String("lang", "", "override AI status language (en|ko|...)")
	addAINoCacheFlag(cmd)
	rootCmd.AddCommand(cmd)
}

// resolveStatusVis picks the active viz set for this invocation:
//   - if --vis is not passed, use config's status.vis (default gauge,bar,progress)
//   - if --vis is passed with "none", disable all viz layers
//   - otherwise, the explicit flag value wins
func resolveStatusVis(cmd *cobra.Command, cfg *config.Config) []string {
	if cmd.Flags().Changed("vis") {
		if len(statusVisFlags) == 1 && statusVisFlags[0] == "none" {
			return nil
		}
		return statusVisFlags
	}
	if cfg != nil {
		return cfg.Status.Vis
	}
	return nil
}

func statusVisEnabled(name string) bool {
	for _, v := range effectiveVis {
		if v == name {
			return true
		}
	}
	return false
}

// shouldAutoFetch reports whether this invocation should fetch the upstream
// ref before reading porcelain. Fetch is opt-in: the CLI flag wins, and
// `status.auto_fetch: true` in config is kept as an always-fetch escape
// hatch for users who want the old v0.8.0-and-earlier behavior.
func shouldAutoFetch(cmd *cobra.Command, cfg *config.Config) bool {
	if statusFetch {
		return true
	}
	if cfg != nil && cfg.Status.AutoFetch {
		return true
	}
	return false
}

// maybeFetchUpstream does a best-effort, strictly-bounded fetch of the
// current branch's upstream ref. Scope is intentionally minimal:
//
//   - Only the configured upstream remote + branch; no --all, no --tags,
//     no submodule recursion, no FETCH_HEAD write (so we never contend
//     with a parallel `gk pull`).
//   - Hard 3s timeout via context — slow/offline networks never block
//     status beyond that budget.
//   - GIT_TERMINAL_PROMPT=0 + SSH_ASKPASS= empty so a stale credential
//     cannot pop an interactive prompt mid-workflow.
//   - stderr discarded so "remote: ..." chatter never interleaves with
//     the status output.
//   - Debounced: a marker under $GIT_COMMON_DIR/gk/last-fetch records
//     the last successful fetch. A burst of `st` calls inside
//     statusFetchDebounce only fires the network once; the fast path
//     stat()'s the default `.git/gk/last-fetch` path so we can skip
//     every git spawn on warm calls in the common (non-worktree) layout.
//   - Returns silently on every error path — status always renders with
//     whatever is already in refs/remotes/*, even offline.
func maybeFetchUpstream(parent context.Context, repoDir string) {
	// Fast path: in a regular repo (non-worktree), .git is the common
	// dir and we can check the debounce marker without any git spawn.
	// On worktrees .git is a file (not a dir), this fast path misses
	// and we fall through to the careful rev-parse below.
	if fastPathDebounced(repoDir) {
		return
	}

	remote, branch, gitDir, ok := resolveUpstreamAndGitDir(parent, repoDir)
	if !ok {
		return
	}
	if gitDir != "" && recentlyFetched(gitDir) {
		return
	}

	ctx, cancel := context.WithTimeout(parent, statusFetchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git",
		"-c", "submodule.recurse=false",
		"fetch",
		"--quiet",
		"--no-tags",
		"--no-write-fetch-head",
		"--no-recurse-submodules",
		remote, branch,
	)
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"SSH_ASKPASS=",
		"GCM_INTERACTIVE=never",
	)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	stopSpinner := ui.StartBubbleSpinner("fetching " + remote + "...")
	err := cmd.Run()
	stopSpinner()

	if err != nil {
		// Fetch failed (offline, auth, timeout). Touching the marker
		// on failure would mask a transient issue — leave the marker
		// alone so the next `st` retries immediately.
		return
	}
	if gitDir != "" {
		markFetch(gitDir)
	}
}

// fileKindGlyph returns a single-cell geometric glyph + color function for
// the file at path, classifying it by purpose rather than by git state.
// Chosen for semantic density: a reviewer can see at a glance whether a
// dirty entry is production source, test, config, docs, or generated —
// information the two-letter XY porcelain code cannot express.
//
//	●  source code          green
//	◐  test file            magenta
//	◆  config               yellow
//	¶  docs / README        blue
//	▣  binary / asset       faint
//	↻  generated / vendored faint
//	⊙  lockfile             faint
//	·  fallback / unknown   faint
//
// Detection is cheap: pure path matching, no file I/O or git calls.
// Precedence matches user intuition: a file is a test *before* it is
// "Go source", a lockfile *before* it is "JSON", a generated path
// *before* it is classified by extension.
func fileKindGlyph(path string) (glyph string, paint func(format string, a ...interface{}) string) {
	base := filepath.Base(path)
	lower := strings.ToLower(base)
	dir := strings.ToLower(path)

	// Lockfiles (exact-name match so a pnpm-lock.yaml isn't "YAML config").
	if lockfileBasenames[base] {
		return "⊙", color.New(color.Faint).Sprintf
	}
	// Generated / vendored paths (prefix match on lowercase path).
	generatedPrefixes := []string{"dist/", "build/", "vendor/", "node_modules/", ".next/", ".nuxt/", "target/", "out/"}
	for _, p := range generatedPrefixes {
		if strings.HasPrefix(dir, p) || strings.Contains(dir, "/"+p) {
			return "↻", color.New(color.Faint).Sprintf
		}
	}
	if strings.HasSuffix(lower, ".pb.go") || strings.HasSuffix(lower, "_gen.go") ||
		strings.HasSuffix(lower, ".min.js") || strings.HasSuffix(lower, ".min.css") {
		return "↻", color.New(color.Faint).Sprintf
	}

	// Tests (suffix/prefix heuristics across common languages).
	if strings.HasSuffix(lower, "_test.go") ||
		strings.HasSuffix(lower, ".test.ts") || strings.HasSuffix(lower, ".test.tsx") ||
		strings.HasSuffix(lower, ".test.js") || strings.HasSuffix(lower, ".test.jsx") ||
		strings.HasSuffix(lower, ".spec.ts") || strings.HasSuffix(lower, ".spec.js") ||
		strings.HasPrefix(lower, "test_") ||
		strings.HasSuffix(lower, "_spec.rb") ||
		strings.Contains(dir, "/tests/") || strings.Contains(dir, "/testdata/") {
		return "◐", color.MagentaString
	}

	// Docs (README/LICENSE/*.md/.rst/.txt/.adoc).
	if lower == "readme" || lower == "readme.md" || lower == "license" ||
		lower == "changelog.md" || lower == "contributing.md" {
		return "¶", color.BlueString
	}
	ext := filepath.Ext(lower)
	switch ext {
	case ".md", ".rst", ".txt", ".adoc", ".org":
		return "¶", color.BlueString
	}

	// Config (common formats + .env + dotfile configs at any depth).
	switch ext {
	case ".yml", ".yaml", ".toml", ".json", ".ini", ".conf", ".cfg", ".env":
		return "◆", color.YellowString
	}
	if strings.HasPrefix(lower, ".env") || lower == "dockerfile" || lower == "makefile" || lower == ".gitignore" || lower == ".editorconfig" {
		return "◆", color.YellowString
	}

	// Binary / asset.
	binaryExts := map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".ico": true,
		".pdf": true, ".zip": true, ".tar": true, ".gz": true, ".bz2": true, ".7z": true, ".rar": true,
		".mp3": true, ".mp4": true, ".mov": true, ".wav": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true,
		".so": true, ".dylib": true, ".dll": true, ".exe": true, ".a": true, ".o": true,
	}
	if binaryExts[ext] {
		return "▣", color.New(color.Faint).Sprintf
	}

	// Source code (broad net for known languages).
	sourceExts := map[string]bool{
		".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true,
		".py": true, ".rb": true, ".rs": true, ".c": true, ".cc": true, ".cpp": true, ".h": true, ".hpp": true,
		".java": true, ".kt": true, ".scala": true, ".swift": true, ".m": true, ".mm": true,
		".php": true, ".lua": true, ".ex": true, ".exs": true, ".erl": true, ".clj": true, ".cljs": true,
		".hs": true, ".ml": true, ".elm": true, ".zig": true, ".nim": true, ".dart": true,
		".sh": true, ".bash": true, ".zsh": true, ".fish": true, ".ps1": true,
		".sql": true, ".graphql": true, ".proto": true,
	}
	if sourceExts[ext] {
		return "●", color.GreenString
	}

	return "·", color.New(color.Faint).Sprintf
}

// glyphPrefix returns the colored glyph + trailing space to prepend to an
// entry line when `--vis glyphs` is enabled; empty string otherwise. We
// intentionally do NOT reserve the 2-cell column when disabled — wasting
// horizontal space on every invocation to preserve muscle memory for the
// rare user who A/B toggles the flag would penalize the common case where
// glyphs is either on (column always present) or off (column never).
func glyphPrefix(path string, enabled bool) string {
	if !enabled {
		return ""
	}
	g, paint := fileKindGlyph(path)
	return paint(g) + " "
}

// renderStatusHeatmap produces a 2D density grid: rows = top-level
// directory (or root), columns = status kind (C/S/M/?). Each cell's
// glyph encodes the count — `·` for zero, then `░▒▓█` scaled to the
// grid's peak. Designed to stay useful on 100+ dirty-file states where
// the flat/tree listing overflows a screen: the user can see in a
// glance which subtree has the most entries and of which kind.
//
// Output (NO_COLOR-safe, single-cell glyphs):
//
//	              C    S    M    ?
//	src/api/      ·    ·    ▓    ░
//	src/ui/       ·    ▒    ▓▓   ▓
//	tests/        ·    ·    ▒    ·
//	node_modules  ·    ·    ·    ▓▓▓
func renderStatusHeatmap(entries []git.StatusEntry) []string {
	if len(entries) == 0 {
		return nil
	}
	type key struct {
		dir  string
		kind int // 0=conflict, 1=staged, 2=modified, 3=untracked
	}
	counts := map[key]int{}
	dirOrder := []string{}
	dirSeen := map[string]bool{}
	peak := 0

	classify := func(e git.StatusEntry) int {
		if e.Kind == git.KindUnmerged {
			return 0
		}
		if e.Kind == git.KindUntracked {
			return 3
		}
		if len(e.XY) >= 2 && e.XY[0] != '.' && e.XY[0] != ' ' && (e.XY[1] == '.' || e.XY[1] == ' ') {
			return 1
		}
		return 2
	}

	for _, e := range entries {
		top := topDir(e.Path)
		if !dirSeen[top] {
			dirSeen[top] = true
			dirOrder = append(dirOrder, top)
		}
		k := key{dir: top, kind: classify(e)}
		counts[k]++
		if counts[k] > peak {
			peak = counts[k]
		}
	}

	// Alphabetical row order for deterministic output; peak-dense dirs
	// would be a nicer sort, but stable ordering matters more for
	// regression testing and user muscle memory.
	sort.Strings(dirOrder)

	// Compute directory name column width, adapting to TTY width. On
	// 60-col terminals the whole 4-column heatmap plus the name budget
	// must fit within the viewport or the grid wraps into garbage. Each
	// status column takes 3 cells (`  X`) and the "heatmap:" prefix
	// costs ~10 cells, so the budget for the name column is roughly
	// `width - prefix(10) - 4 cols × 3 cells = width - 22`.
	nameCap := 24
	if ttyW, ok := ui.TTYWidth(); ok && ttyW > 0 {
		remaining := ttyW - 22
		if remaining < 4 {
			remaining = 4
		}
		if remaining < nameCap {
			nameCap = remaining
		}
	}
	nameW := 4
	for _, d := range dirOrder {
		if rlen := len([]rune(d)); rlen > nameW {
			nameW = rlen
		}
	}
	if nameW > nameCap {
		nameW = nameCap
	}

	heat := []rune{' ', '░', '▒', '▓', '█'}
	glyphOf := func(n int) string {
		if n == 0 {
			return "·"
		}
		if peak <= 1 {
			return string(heat[4])
		}
		idx := 1 + (n-1)*(len(heat)-1)/maxIntStatus(peak-1, 1)
		if idx >= len(heat) {
			idx = len(heat) - 1
		}
		return string(heat[idx])
	}

	faint := color.New(color.Faint).SprintFunc()
	colColors := []func(string, ...interface{}) string{
		color.RedString, color.GreenString, color.YellowString,
		color.New(color.Faint).Sprintf,
	}
	colLabels := []string{"C", "S", "M", "?"}

	// Header row.
	var header strings.Builder
	fmt.Fprintf(&header, "%s %-*s", faint("heatmap:"), nameW, "")
	for _, lbl := range colLabels {
		fmt.Fprintf(&header, "  %s", faint(lbl))
	}

	lines := []string{header.String()}
	for _, d := range dirOrder {
		displayName := d
		runes := []rune(d)
		if len(runes) > nameW {
			// Rune-aware truncation: byte slicing here would cut a multi-
			// byte CJK/Korean path name mid-codepoint and produce `?`
			// tofu. Trim to `nameW-1` runes and append an ellipsis.
			displayName = string(runes[:nameW-1]) + "…"
		}
		var row strings.Builder
		fmt.Fprintf(&row, "%s %-*s", faint(strings.Repeat(" ", len("heatmap:"))), nameW, displayName)
		for kind := 0; kind < 4; kind++ {
			n := counts[key{dir: d, kind: kind}]
			cell := glyphOf(n)
			if n > 0 {
				cell = colColors[kind](cell)
			} else {
				cell = faint(cell)
			}
			fmt.Fprintf(&row, "  %s", cell)
		}
		lines = append(lines, row.String())
	}
	return lines
}

// topDir returns the first path segment of p, or "." for root-level
// files. Used by renderStatusHeatmap to bucket entries into rows.
func topDir(p string) string {
	if p == "" {
		return "."
	}
	if i := strings.IndexByte(p, '/'); i > 0 {
		return p[:i] + "/"
	}
	return "."
}

// visibleWidth approximates the terminal cell width of s, subtracting ANSI
// CSI SGR escape sequences (`\x1b[...m`) and counting runes (close enough
// for the BMP glyphs gk uses; CJK-wide runes that exist in some branch
// names will undercount, which only triggers a false-negative drop — we
// keep the suffix we could have omitted, never wrap when we shouldn't).
func visibleWidth(s string) int {
	w := 0
	i := 0
	for i < len(s) {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			// Skip until final byte (alpha) of CSI sequence.
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			i = j + 1
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		w++
		i += size
	}
	return w
}

// stripControlChars removes ASCII control characters (bytes < 0x20, including
// ESC) from s before it is written to the terminal. Git itself rejects branch
// names that contain control characters, so this is defence-in-depth for any
// value that passes through external sources (e.g. commit messages, stash refs).
func stripControlChars(s string) string {
	out := make([]byte, 0, len(s))
	for i := range len(s) {
		if s[i] >= 0x20 || s[i] == '\t' {
			out = append(out, s[i])
		}
	}
	return string(out)
}

// compactBranch returns the branch name truncated with a middle ellipsis
// if it exceeds maxWidth. Branch names carry signal at both ends (scope
// prefix + feature tail), so `feature/api-v2-auth-refactor` → `feat…efactor`
// preserves both anchors rather than hard-cutting to a head-only prefix.
// For names within the budget, returns as-is.
func compactBranch(name string, maxWidth int) string {
	runes := []rune(name)
	if maxWidth <= 0 || len(runes) <= maxWidth {
		return name
	}
	// Leave room for the ellipsis character (1 cell).
	keep := maxWidth - 1
	head := keep / 2
	tail := keep - head
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

// compactUpstreamSuffix renders the trailing "  → <remote>/<branch>"
// fragment for the gauge-head layout. Keeping the branch component even when
// it matches the local branch avoids ambiguous output such as "main → origin".
func compactUpstreamSuffix(_, upstream string, cyan func(format string, a ...interface{}) string, faint func(a ...interface{}) string) string {
	if upstream == "" {
		return ""
	}
	slash := strings.IndexByte(upstream, '/')
	if slash <= 0 || slash >= len(upstream)-1 {
		return " " + faint("→") + " " + cyan("%s", upstream)
	}
	target := upstream
	// Single-space around `→` so the arrow binds visually to the pair it
	// connects (branch→remote reads as one unit) while the outer double-
	// space before the suffix still separates the branch-identity block
	// from the subsequent age ribbons.
	return " " + faint("→") + " " + cyan("%s", target)
}

// detachedShortSHA returns the abbreviated commit id for the current HEAD
// when the branch name is "(detached)". Empty string on any error.
func detachedShortSHA(ctx context.Context, runner *git.ExecRunner) string {
	out, _, err := runner.Run(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// sincePushSuffix returns a compact "since push Xh (Nc)" fragment meant
// to be appended to the branch line. Three return paths:
//   - non-empty string: there are unpushed commits, render them
//   - "up to date" (faint): @{u} resolves AND no unpushed commits exist
//   - empty string: unresolvable (no upstream configured, offline where
//     refs/remotes isn't populated, or rev-list failed)
//
// The caller currently only renders when non-empty. Distinguishing "up
// to date" from "can't tell" is tracked for a follow-up that threads a
// (string, ok bool) signal; for now the zero/error cases still collapse.
// sincePushSuffix now returns (suffix, ok). ok=false means the value
// cannot be determined (no upstream, rev-list failed, offline with no
// cached remote ref). Callers should render a dim `?` marker in that
// case rather than silently pretending "up to date" — that was the bug
// the error-vs-zero refine surfaces.
//
//	ok=false              → unknown        → caller: "· since push ?"
//	ok=true, suffix==""   → known up-to-date → caller: silent (no chip)
//	ok=true, suffix!=""   → unpushed exists → caller: "· <suffix>"
//
// Push state resolves against `@{u}` first (precise "ahead of MY upstream"),
// then falls back to "commits on HEAD that exist on no remote-tracking ref"
// (`HEAD --not --remotes`) when no upstream is configured — so local-only
// branches still report their unpushed count. The fallback label switches to
// "unpushed" (the branch was never pushed, so "since push" would mislead),
// matching `gk log --safety`'s vocabulary. With no remotes at all we stay
// ok=false, since every commit would otherwise look local-only.
func sincePushSuffix(ctx context.Context, runner *git.ExecRunner) (string, bool) {
	label := "since push"
	out, _, err := runner.Run(ctx, "rev-list", "@{u}..HEAD", "--format=%ct")
	if err != nil {
		// No upstream: fall back to "on HEAD but on no remote", guarded by the
		// presence of at least one remote ref.
		if !anyRemoteTrackingRef(ctx, runner) {
			return "", false
		}
		out, _, err = runner.Run(ctx, "rev-list", "HEAD", "--not", "--remotes", "--format=%ct")
		if err != nil {
			return "", false
		}
		label = "unpushed"
	}
	// Empty output = resolved but no unpushed commits = known up-to-date.
	if len(strings.TrimSpace(string(out))) == 0 {
		return "", true
	}
	oldest := int64(0)
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "commit ") {
			continue
		}
		ts, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			continue
		}
		count++
		if oldest == 0 || ts < oldest {
			oldest = ts
		}
	}
	if count == 0 || oldest == 0 {
		// Non-empty rev-list output but no parseable timestamps — treat as
		// unknown rather than silently claiming up-to-date.
		return "", false
	}
	age := shortAge(time.Unix(oldest, 0))
	if age == "" {
		age = "now"
	}
	if count == 1 {
		return fmt.Sprintf("%s %s", label, age), true
	}
	return fmt.Sprintf("%s %s (%dc)", label, age, count), true
}

// renderStashSummary returns a compact one-liner describing the stash
// list — count, newest/oldest age, and a warning when the stash top
// touches any currently-dirty file (classic pop-conflict footgun).
// Empty string when there are no stashes.
//
// Cost: one `git stash list --format=...` call (~3ms). Overlap check is
// an additional `git stash show --name-only stash@{0}` only — we only
// check the TOP stash because that's the one users pop by default.
func renderStashSummary(ctx context.Context, runner *git.ExecRunner) string {
	out, _, err := runner.Run(ctx, "stash", "list", "--format=%gd%x00%ct%x00%s")
	if err != nil || len(strings.TrimSpace(string(out))) == 0 {
		return ""
	}
	type stashEntry struct {
		ref  string
		ts   int64
		subj string
	}
	var stashes []stashEntry
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "\x00", 3)
		if len(f) != 3 {
			continue
		}
		ts, _ := strconv.ParseInt(f[1], 10, 64)
		stashes = append(stashes, stashEntry{ref: f[0], ts: ts, subj: f[2]})
	}
	if len(stashes) == 0 {
		return ""
	}

	// stash list is newest-first; oldest = last entry.
	newest := stashes[0]
	oldest := stashes[len(stashes)-1]

	faint := color.New(color.Faint).SprintFunc()
	parts := []string{
		faint("stash:"),
		fmt.Sprintf("%d %s", len(stashes), pluralize(len(stashes), "entry", "entries")),
		faint("· newest ") + shortAge(time.Unix(newest.ts, 0)),
	}
	if len(stashes) > 1 {
		parts = append(parts, faint("· oldest ")+shortAge(time.Unix(oldest.ts, 0)))
	}

	// Overlap check — only for the top stash, since that's `git stash pop`'s
	// implicit target and the most likely collision.
	if overlap := topStashOverlap(ctx, runner); overlap > 0 {
		parts = append(parts, color.YellowString("⚠ %d overlap with dirty", overlap))
	}
	return "  " + strings.Join(parts, "  ")
}

// renderStatusLegend prints the glyph + color vocabulary currently in
// scope for `gk status`. Only layers present in effectiveVis are shown
// so the output stays relevant to what the user will actually see.
func renderStatusLegend(w io.Writer, vis []string) {
	faint := color.New(color.Faint).SprintFunc()
	bold := color.New(color.Bold).SprintFunc()
	fmt.Fprintln(w, bold(selfRewrite("gk status vocabulary")))

	enabled := func(name string) bool {
		for _, v := range vis {
			if v == name {
				return true
			}
		}
		return false
	}

	sec := func(label string) {
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, faint("— "+label+" —"))
	}

	sec("porcelain XY codes")
	fmt.Fprintf(w, "  %s  staged change   (index side)\n", color.GreenString("A./M./R./D.."))
	fmt.Fprintf(w, "  %s  worktree change (unstaged)\n", color.YellowString(".M/.D/.R./.T"))
	fmt.Fprintf(w, "  %s  merge conflict\n", color.RedString("UU/AA/DD/AU/UA"))
	fmt.Fprintf(w, "  %s  untracked\n", color.New(color.FgHiBlack).Sprint("??"))

	if enabled("gauge") {
		sec("--vis gauge — ahead/behind divergence")
		fmt.Fprintf(w, "  [%s%s%s]  left=ahead (darker), right=behind (lighter), │ is the upstream anchor\n",
			color.GreenString("▓▓"), color.New(color.Faint).Sprint("│"), color.RedString("▒▒"))
	}
	if enabled("bar") {
		sec("--vis bar — composition")
		fmt.Fprintf(w, "  %s conflict   %s staged   %s modified   %s untracked\n",
			color.RedString("▓"), color.GreenString("█"), color.YellowString("▒"), color.New(color.Faint).Sprint("░"))
	}
	if enabled("progress") {
		sec("--vis progress — path to clean")
		fmt.Fprintln(w, "  filled% = staged / (total dirty)")
		fmt.Fprintln(w, "  verbs: resolve, stage, commit, add  — each action clears its bucket")
	}
	if enabled("tree") {
		sec("--vis tree")
		fmt.Fprintln(w, "  ├─└─│  box-drawing branches; (N) badge = subtree file count")
	}
	if enabled("glyphs") {
		sec("--vis glyphs — file-kind column")
		fmt.Fprintf(w, "  %s source   %s test   %s config   %s docs   %s asset   %s generated   %s lockfile   %s unknown\n",
			color.GreenString("●"), color.MagentaString("◐"), color.YellowString("◆"),
			color.BlueString("¶"), color.New(color.Faint).Sprint("▣"),
			color.New(color.Faint).Sprint("↻"), color.New(color.Faint).Sprint("⊙"),
			color.New(color.Faint).Sprint("·"))
	}
	if enabled("wip") {
		sec("--vis wip — WIP chain at HEAD")
		fmt.Fprintln(w, "  wip: ×N at HEAD (\"subject\")  — same chain `gk commit` unwraps; silent when HEAD isn't WIP")
	}
	if enabled("squash") {
		sec("--vis squash — squash debt in the unlanded range")
		fmt.Fprintf(w, "  %s  fixup!/squash!/WIP commits above the upstream (or base); folds via gk rebase --plan\n", color.YellowString("◈ N"))
	}
	if enabled("ancestry") {
		sec("--vis ancestry — branch stack position")
		fmt.Fprintln(w, "  depth: a → b → main (N hops · +Nc)  — follows branch.<name>.gk-parent; silent without parent metadata")
	}
	if enabled("collision") {
		sec("--vis collision — cross-worktree dirty overlap")
		fmt.Fprintf(w, "  %s N files also dirty in <worktree>  — the same paths modified in two checkouts merge-conflict later\n", color.New(color.FgYellow, color.Bold).Sprint("⊠"))
	}
	if enabled("staleness") {
		sec("--vis staleness")
		fmt.Fprintln(w, "  · last commit Nd <sha>  — only shown when HEAD is ≥1 day old (sha = HEAD's short SHA)")
		fmt.Fprintln(w, "  · 12m             — per dirty entry (changed + untracked): last write (mtime) as relative age; 'now' under a minute")
	}
	if enabled("heatmap") {
		sec("--vis heatmap — 2-D density (rows=dir, cols=C/S/M/?)")
		fmt.Fprintln(w, "  · (zero)  ░ ▒ ▓ █ (ascending density, scaled to the peak cell)")
	}
	if enabled("local") || enabled("since-push") || enabled("stash") || enabled("base") || enabled("conflict") || enabled("churn") || enabled("risk") || enabled("types") {
		sec("other active layers")
		if enabled("local") {
			fmt.Fprintln(w, "  · N unstaged · N staged · N conflicts — working-tree change badge on the BRANCH line (hidden when clean)")
		}
		if enabled("since-push") {
			fmt.Fprintln(w, "  · since push Xh (Nc) / · unpushed Xh (Nc) — oldest unpushed commit age+count; falls back to --remotes when no upstream")
		}
		if enabled("stash") {
			fmt.Fprintln(w, "  stash: N entries — summary line; ⚠ warns if top stash overlaps a dirty file")
		}
		if enabled("base") {
			fmt.Fprintln(w, "  from <trunk> <source> [gauge] — divergence vs base_branch")
			fmt.Fprintln(w, "    source labels: config / GK_BASE_BRANCH / git config / origin/HEAD / fallback")
			fmt.Fprintln(w, "  ⚠ base 'X' (source) ≠ origin/HEAD 'Y' — config disagrees with cached remote HEAD")
			fmt.Fprintln(w, "    inspect: gk status --explain-base    (add --fetch-default to query live origin)")
		}
		if enabled("conflict") {
			fmt.Fprintln(w, "  [N hunks · both modified] — appended to conflicts section rows")
		}
		if enabled("churn") {
			fmt.Fprintln(w, "  ▁▂▃▄▅▆▇█ — per-file 8-cell sparkline of last commits' add+del totals")
		}
		if enabled("risk") {
			fmt.Fprintf(w, "  %s — high-risk marker (diff LOC + author diversity over 30d)\n",
				color.New(color.FgRed, color.Bold).Sprint("⚠"))
		}
		if enabled("types") {
			fmt.Fprintln(w, "  types: .ext×N chip — extension histogram over dirty entries")
		}
	}
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, faint("For the log vocabulary: gk log --legend"))
}

// isFreshRepo reports whether HEAD has no resolvable commit yet (pre-
// first-commit state right after `git init`). Callers use this to skip
// commit-time / gauge / base-divergence rendering that would fail or
// mislead (e.g., "clean 100%" makes no sense when there's nothing to
// compare against).
func isFreshRepo(ctx context.Context, runner *git.ExecRunner) bool {
	_, _, err := runner.Run(ctx, "rev-parse", "--verify", "-q", "HEAD")
	return err != nil
}

// topStashOverlap returns the number of files touched by stash@{0} that
// are also present in the current working-tree index/status. Uses
// `git stash show --name-status stash@{0}` so rename entries (status `R`)
// contribute BOTH source and destination paths to the overlap set — a
// rename-only stash would otherwise appear to touch zero files and the
// pop-collision warning would silently miss it.
func topStashOverlap(ctx context.Context, runner *git.ExecRunner) int {
	stashFiles, _, err := runner.Run(ctx, "stash", "show", "--name-status", "stash@{0}")
	if err != nil {
		return 0
	}
	dirtyFiles, _, err := runner.Run(ctx, "diff", "--name-only", "HEAD")
	if err != nil {
		return 0
	}
	dirtySet := map[string]struct{}{}
	for _, line := range strings.Split(strings.TrimSpace(string(dirtyFiles)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			dirtySet[line] = struct{}{}
		}
	}
	// Parse --name-status lines: "<status>\t<path>" or for renames
	// "R<score>\t<src>\t<dst>". Add every path mentioned to the stashSet.
	stashSet := map[string]struct{}{}
	for _, line := range strings.Split(strings.TrimSpace(string(stashFiles)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		// fields[0] is the status letter (A/M/D/R/C/...), rest are paths.
		for i := 1; i < len(fields); i++ {
			p := strings.TrimSpace(fields[i])
			if p != "" {
				stashSet[p] = struct{}{}
			}
		}
	}
	n := 0
	for path := range stashSet {
		if _, ok := dirtySet[path]; ok {
			n++
		}
	}
	return n
}

func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

// branchDivergence returns (ahead, behind) commit counts of head versus
// base in a single `git rev-list --left-right --count base...head` call.
// The git output is "<behind>\t<ahead>" (left-of-base, right-of-head).
func branchDivergence(ctx context.Context, runner git.Runner, base, head string) (ahead, behind int, ok bool) {
	out, _, err := runner.Run(ctx, "rev-list", "--left-right", "--count", base+"..."+head)
	if err != nil {
		return 0, 0, false
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) != 2 {
		return 0, 0, false
	}
	behind, _ = strconv.Atoi(parts[0])
	ahead, _ = strconv.Atoi(parts[1])
	return ahead, behind, true
}

// untrackedDivergent represents a local branch with no @{u} configured
// whose same-named remote ref differs from the branch tip.
type untrackedDivergent struct {
	Branch        string
	Implicit      string // e.g. "origin/main"
	Ahead, Behind int
}

// scanUntrackedDivergent walks every local branch and reports those that
// satisfy: no upstream configured + a same-named remote ref exists +
// the two refs differ. Pure cached-ref scan (for-each-ref + rev-list);
// no fetch. Branches without a same-named remote ref are intentionally
// skipped — those are the fork/personal-branch case.
//
// The remote-ref existence test is satisfied with one for-each-ref over
// refs/remotes/<remote> (O(1) forks) rather than a rev-parse per
// candidate branch (O(N) forks); repos with several orphan branches see
// most of the savings.
func scanUntrackedDivergent(ctx context.Context, r git.Runner, remote string) []untrackedDivergent {
	if remote == "" {
		remote = "origin"
	}
	out, _, err := r.Run(ctx,
		"for-each-ref",
		"--format=%(refname:short)%00%(upstream:short)",
		"refs/heads",
	)
	if err != nil {
		return nil
	}
	remoteRefs := loadRemoteRefSet(ctx, r, remote)
	var result []untrackedDivergent
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x00", 2)
		if len(parts) < 2 {
			continue
		}
		branch, upstream := parts[0], parts[1]
		if upstream != "" {
			continue
		}
		implicit := remote + "/" + branch
		if !remoteRefs[implicit] {
			continue
		}
		ahead, behind, ok := branchDivergence(ctx, r, implicit, branch)
		if !ok || (ahead == 0 && behind == 0) {
			continue
		}
		result = append(result, untrackedDivergent{
			Branch: branch, Implicit: implicit, Ahead: ahead, Behind: behind,
		})
	}
	return result
}

// loadRemoteRefSet returns the set of remote-tracking ref shortnames
// (e.g. "origin/main") under refs/remotes/<remote>. One for-each-ref
// call replaces N per-branch rev-parse probes. Returns an empty set on
// error so callers degrade to "no implicit upstream found" rather than
// surfacing a partial scan.
func loadRemoteRefSet(ctx context.Context, r git.Runner, remote string) map[string]bool {
	set := map[string]bool{}
	out, _, err := r.Run(ctx,
		"for-each-ref",
		"--format=%(refname:short)",
		"refs/remotes/"+remote,
	)
	if err != nil {
		return set
	}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line != "" {
			set[line] = true
		}
	}
	return set
}

// renderOtherUntrackedHint summarizes untracked-divergent branches *other*
// than the one already covered by renderUntrackedRemoteHint. Surfaces the
// case where the current branch is fine (e.g. develop tracks origin/develop)
// but a sibling branch (e.g. main) has silently fallen out of sync. Returns
// "" when nothing to show.
func renderOtherUntrackedHint(items []untrackedDivergent) string {
	if len(items) == 0 {
		return ""
	}
	warn := color.New(color.FgYellow).SprintFunc()
	cyan := color.CyanString
	faint := color.New(color.Faint).SprintFunc()
	if len(items) == 1 {
		o := items[0]
		return fmt.Sprintf("  %s %s%s %s↑%d ↓%d  %s",
			warn("⚠"),
			faint("untracked: "),
			cyan(o.Branch),
			faint("differs from "+o.Implicit+" "),
			o.Ahead, o.Behind,
			faint("(`gk doctor --fix` to repair)"),
		)
	}
	// Multiple offenders — name the first two, collapse the rest.
	previews := make([]string, 0, len(items))
	for i, o := range items {
		if i == 2 {
			previews = append(previews, fmt.Sprintf("+%d more", len(items)-2))
			break
		}
		previews = append(previews, fmt.Sprintf("%s ↑%d ↓%d", o.Branch, o.Ahead, o.Behind))
	}
	return fmt.Sprintf("  %s %s%s  %s",
		warn("⚠"),
		faint(fmt.Sprintf("%d untracked branches diverge: ", len(items))),
		faint(strings.Join(previews, ", ")),
		faint("(`gk doctor --fix` to repair)"),
	)
}

// renderUntrackedRemoteHint returns a one-line hint when the current branch
// has no upstream configured but a same-named remote-tracking ref exists
// locally and diverges from HEAD. Returns "" when:
//   - branch is empty / detached
//   - the same-named remote ref is absent (fork / personal branch case)
//   - HEAD == remote ref (nothing to warn about)
//   - rev-list fails for any reason (offline with pruned cache, etc.)
//
// Uses cached refs only — no network. The fix command shown is the literal
// `git branch --set-upstream-to=...` so the user can copy-paste it; gk does
// not auto-apply it (constraint: no implicit git config writes).
func renderUntrackedRemoteHint(ctx context.Context, runner *git.ExecRunner, cfg *config.Config, branch string) string {
	if branch == "" {
		return ""
	}
	remote := "origin"
	if cfg != nil && cfg.Remote != "" {
		remote = cfg.Remote
	}
	implicit := remote + "/" + branch
	if !git.RefExists(ctx, runner, "refs/remotes/"+implicit) {
		return ""
	}
	ahead, behind, ok := branchDivergence(ctx, runner, implicit, "HEAD")
	if !ok || (ahead == 0 && behind == 0) {
		return ""
	}
	warn := color.New(color.FgYellow).SprintFunc()
	cyan := color.CyanString
	faint := color.New(color.Faint).SprintFunc()
	return fmt.Sprintf("  %s %s %s %s↑%d ↓%d  %s",
		warn("⚠"),
		faint("untracked —"),
		cyan(implicit),
		faint("differs "),
		ahead, behind,
		faint("fix: git branch --set-upstream-to="+implicit+" "+branch),
	)
}

// renderBaseDivergence returns a single line summarizing how the current
// branch has diverged from its base — `from main [..gauge..] (+3 −0)`.
// Suppressed when:
//   - the current branch is empty, or already is the base branch;
//   - the base cannot be resolved (e.g., fresh repo with no mainline);
//   - git rev-list fails for any reason (offline refs, pruned histories).
//
// One `rev-list` call; ≤10 ms on typical repos.
func renderBaseDivergence(cmd *cobra.Command, runner *git.ExecRunner, client *git.Client, cfg *config.Config, currentBranch string, dirty bool, res BaseResolution) string {
	if currentBranch == "" {
		return ""
	}
	cfgBase := res.Resolved
	// Swap cfgBase for the explicit/inferred parent when one is configured
	// for this branch. The Resolver returns cfgBase verbatim when no parent
	// is set, so branches without gk-parent metadata see byte-equal output.
	// Issues (e.g. "parent set but ref deleted") are printed to stderr once
	// per status invocation — silent fallback would leave the user wondering
	// why their stacked workflow line vanished.
	base, _, issues := branchparent.NewResolver(client).ResolveBaseWithIssues(cmd.Context(), currentBranch, cfgBase)
	for _, iss := range issues {
		fmt.Fprintln(cmd.ErrOrStderr(), iss.Message)
	}
	if base == "" || base == currentBranch {
		return ""
	}
	ahead, behind, ok := branchDivergence(cmd.Context(), runner, base, currentBranch)
	if !ok {
		return ""
	}
	// renderDivergenceGauge already prints "(↑N ↓M)" or "in sync" as its
	// suffix so no extra count string is needed here — the visual matches
	// the branch/upstream gauge on the line above, cementing the "same
	// semantics" reading.
	faint := color.New(color.Faint).SprintFunc()
	line := fmt.Sprintf("  %s %s",
		faint("from"),
		color.CyanString(base),
	)
	// Phase 1: provenance label. Only attached when we resolved through
	// the canonical resolver (base == res.Resolved); when branchparent
	// swapped the base for a parent ref we deliberately skip the label
	// because the source then refers to the trunk, not the parent.
	if base == res.Resolved && res.Source != BaseSourceUnresolved {
		if label := res.Source.DisplayLabel(); label != "" {
			line += "  " + faint(label)
		}
	}
	line += "  " + renderDivergenceGauge(ahead, behind)
	if hint := baseDivergenceHint(ahead, behind, dirty, base); hint != "" {
		line += "  " + faint(hint)
	}
	return line
}

// renderLocalBaseStaleSubline returns a one-line annotation surfacing
// how the *local* base ref relates to its remote counterpart. It pairs
// with renderBaseDivergence above: that line compares HEAD to local
// <base> (matching gk sync semantics), this one tells the user whether
// that local <base> is itself fresh.
//
// Returns "" when:
//   - the local base ref doesn't exist (branchDivergence already failed),
//   - <remote>/<base> is uncached (offline/fork without a tracking ref),
//   - local base equals <remote>/<base> exactly.
//
// Single rev-list call; cheap.
func renderLocalBaseStaleSubline(ctx context.Context, runner *git.ExecRunner, cfg *config.Config, base string) string {
	if base == "" {
		return ""
	}
	remote := "origin"
	if cfg != nil && cfg.Remote != "" {
		remote = cfg.Remote
	}
	upstream := remote + "/" + base
	// Probe both refs in one for-each-ref so the staleness subline costs
	// one fork instead of two when the base ref pair is fully present —
	// which is the common case for any branch with a tracked trunk.
	refsOut, _, refsErr := runner.Run(ctx,
		"for-each-ref",
		"--format=%(refname:short)",
		"refs/heads/"+base,
		"refs/remotes/"+upstream,
	)
	if refsErr != nil {
		return ""
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimRight(string(refsOut), "\n"), "\n") {
		if line != "" {
			seen[line] = true
		}
	}
	if !seen[base] || !seen[upstream] {
		return ""
	}
	out, _, err := runner.Run(ctx, "rev-list", "--left-right", "--count", "refs/heads/"+base+"..."+upstream)
	if err != nil {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 2 {
		return ""
	}
	aheadLocal, _ := strconv.Atoi(fields[0])
	behindLocal, _ := strconv.Atoi(fields[1])
	if aheadLocal == 0 && behindLocal == 0 {
		return ""
	}
	faint := color.New(color.Faint).SprintFunc()
	cyan := color.CyanString
	gauge := localBaseGauge(aheadLocal, behindLocal)
	hint := localBaseStaleHint(aheadLocal, behindLocal, base)
	return fmt.Sprintf("  %s local %s %s vs %s  %s",
		faint("↳"),
		cyan(base),
		gauge,
		cyan(upstream),
		faint(hint),
	)
}

// localBaseGauge formats "↑N ↓M" style markers for the local-base
// sub-line. Kept separate from renderDivergenceGauge because that one
// produces the bar visualization which would crowd the sub-line.
func localBaseGauge(ahead, behind int) string {
	switch {
	case ahead > 0 && behind > 0:
		return fmt.Sprintf("↑%d ↓%d", ahead, behind)
	case ahead > 0:
		return fmt.Sprintf("↑%d", ahead)
	case behind > 0:
		return fmt.Sprintf("↓%d", behind)
	default:
		return ""
	}
}

// localBaseStaleHint chooses the right remediation phrase. The intent is
// to nudge the user toward the simplest fix that works for their state:
//
//   - behind-only      → checkout + gk pull (or gk sync --fetch)
//   - ahead-only       → uncommonly the user has unpushed work on base;
//     suggest pushing rather than discarding
//   - diverged         → mention both directions; user must decide
func localBaseStaleHint(ahead, behind int, base string) string {
	switch {
	case ahead == 0 && behind > 0:
		return "→ refresh: git checkout " + base + " && gk pull  (or `gk sync --fetch`)"
	case ahead > 0 && behind == 0:
		return "→ unpushed: git checkout " + base + " && git push"
	default:
		return "→ diverged: git checkout " + base + " && gk pull  (resolve before sync)"
	}
}

// baseDivergenceHint returns a short action suggestion based on how the
// current branch sits relative to its base, or "" when the gauge alone is
// enough. Logic:
//
//   - in sync               → ""              (gauge already says "in sync")
//   - ahead-only, clean     → "→ ready to merge into <base>  ·  gk log --ahead --base"
//   - ahead-only, dirty     → ""              (WIP — entries list shows it)
//   - behind-only           → "→ behind <base>: gk sync"
//   - diverged              → "→ <base> moved: gk sync"
//
// The merge case stays advisory about *how* to merge (PR, ship, local merge
// are all workflow-specific) but appends `gk log --ahead --base` so the user
// can list exactly which commits would merge — the same range, against the
// same base, so the count matches the ↑N gauge on this line. The sync cases
// are prescriptive because `gk sync` is unambiguous: catch the current branch
// up to its base.
func baseDivergenceHint(ahead, behind int, dirty bool, base string) string {
	switch {
	case ahead == 0 && behind == 0:
		return ""
	case ahead > 0 && behind == 0:
		if dirty {
			return ""
		}
		return fmt.Sprintf("→ ready to merge into %s  ·  gk log --ahead --base", base)
	case ahead == 0 && behind > 0:
		return "→ behind " + base + ": gk sync"
	default:
		return "→ " + base + " moved: gk sync"
	}
}

// fastPathDebounced short-circuits maybeFetchUpstream on warm calls by
// stat()-ing the default marker path directly. It only succeeds when
// `<repoDir>/.git/gk/last-fetch` exists and is recent — i.e., a regular
// non-worktree repo that was fetched by a prior `gk status`. Worktrees
// (where .git is a file pointing elsewhere) intentionally miss this
// path and fall through to the rev-parse-based resolution.
func fastPathDebounced(repoDir string) bool {
	if repoDir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return false
		}
		repoDir = cwd
	}
	marker := filepath.Join(repoDir, ".git", "gk", "last-fetch")
	info, err := os.Stat(marker)
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < statusFetchDebounce
}

// resolveUpstreamAndGitDir collapses the two pieces of metadata we need
// (upstream branch + git common dir) into a single `git rev-parse` spawn.
// Output is two lines: "<remote>/<branch>\n<path-to-common-dir>".
//
// Returns ok=false when the branch has no upstream configured; callers
// skip fetching in that case. gitDir may still be non-empty for marker
// persistence in future flows.
func resolveUpstreamAndGitDir(ctx context.Context, repoDir string) (remote, branch, gitDir string, ok bool) {
	c := exec.CommandContext(ctx, "git", "rev-parse",
		"--abbrev-ref", "HEAD@{u}",
		"--git-common-dir",
	)
	c.Dir = repoDir
	c.Stderr = io.Discard
	out, err := c.Output()
	if err != nil {
		return "", "", "", false
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) < 2 {
		return "", "", "", false
	}
	upstream := strings.TrimSpace(lines[0])
	gitDir = strings.TrimSpace(lines[1])
	if gitDir != "" && !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(repoDir, gitDir)
	}
	if upstream == "" {
		// Upstream unresolved — skip fetch, still return gitDir so
		// callers can persist markers if they want to.
		return "", "", gitDir, false
	}
	parts := strings.SplitN(upstream, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", gitDir, false
	}
	return parts[0], parts[1], gitDir, true
}

// fetchMarkerPath returns the single marker file used to debounce
// maybeFetchUpstream. One marker per repo (rather than per-remote) keeps
// the fast path trivial; the 99% case of a single `origin` upstream is
// unaffected, and multi-remote setups simply share the debounce window.
func fetchMarkerPath(gitDir string) string {
	return filepath.Join(gitDir, "gk", "last-fetch")
}

// recentlyFetched reports whether the fetch marker was touched within
// statusFetchDebounce. Missing marker → not recent → do fetch.
func recentlyFetched(gitDir string) bool {
	info, err := os.Stat(fetchMarkerPath(gitDir))
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < statusFetchDebounce
}

// markFetch touches the debounce marker so subsequent calls within the
// window skip the network round-trip. Failures are swallowed — the worst
// case is that we fetch again on the next invocation.
func markFetch(gitDir string) {
	path := fetchMarkerPath(gitDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	_ = f.Close()
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

type statusJSON struct {
	Repo       string             `json:"repo"`
	Branch     string             `json:"branch"`
	Upstream   string             `json:"upstream,omitempty"`
	Ahead      int                `json:"ahead"`
	Behind     int                `json:"behind"`
	Clean      bool               `json:"clean"`
	Next       string             `json:"next,omitempty"`
	Counts     statusJSONCounts   `json:"counts"`
	Entries    []statusJSONEntry  `json:"entries"`
	Submodules []statusJSONModule `json:"submodules,omitempty"`
}

type statusJSONCounts struct {
	Committable     int `json:"committable"`
	Split           int `json:"split"`
	Staged          int `json:"staged"`
	Modified        int `json:"modified"`
	Untracked       int `json:"untracked"`
	Conflicts       int `json:"conflicts"`
	DirtySubmodules int `json:"dirty_submodules"`
}

type statusJSONEntry struct {
	Path   string `json:"path"`
	Orig   string `json:"orig,omitempty"`
	XY     string `json:"xy"`
	Sub    string `json:"sub,omitempty"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// ModifiedAt is the entry's filesystem mtime (RFC3339) — "last touched",
	// not authorship; absent for deleted paths. Lets agents order dirty files
	// by recency and spot stale leftovers without extra probes.
	ModifiedAt  string `json:"modified_at,omitempty"`
	Committable bool   `json:"committable"`
}

type statusJSONModule struct {
	Path   string `json:"path"`
	XY     string `json:"xy"`
	Sub    string `json:"sub"`
	Detail string `json:"detail"`
	Action string `json:"action,omitempty"`
}

func renderStatusJSON(w io.Writer, st *git.Status, g groupedEntries, entries []git.StatusEntry, repoDir string) error {
	out := statusJSON{
		Repo:     stripControlChars(repoDisplayPath()),
		Branch:   stripControlChars(st.Branch),
		Upstream: stripControlChars(st.Upstream),
		Ahead:    st.Ahead,
		Behind:   st.Behind,
		Clean:    committableCount(g) == 0,
		Next:     stripControlChars(nextStatusAction(g, st, statusVerbose)),
		Counts: statusJSONCounts{
			Committable:     committableCount(g),
			Split:           splitCount(g),
			Staged:          len(g.Staged),
			Modified:        len(g.Modified),
			Untracked:       len(g.Untracked),
			Conflicts:       len(g.Unmerged),
			DirtySubmodules: len(g.Submodules),
		},
		Entries: make([]statusJSONEntry, 0, len(entries)),
	}
	for _, e := range entries {
		out.Entries = append(out.Entries, statusJSONEntry{
			Path:        stripControlChars(e.Path),
			Orig:        stripControlChars(e.Orig),
			XY:          e.XY,
			Sub:         e.Sub,
			State:       statusEntryState(e),
			Detail:      strings.Join(submoduleEntryDetails(e), "; "),
			ModifiedAt:  entryModifiedAt(repoDir, e.Path),
			Committable: true,
		})
	}
	for _, e := range g.Submodules {
		out.Submodules = append(out.Submodules, statusJSONModule{
			Path:   stripControlChars(e.Path),
			XY:     e.XY,
			Sub:    e.Sub,
			Detail: submoduleStateLabel(e.Sub) + " inside",
			Action: stripControlChars(submoduleStatusAction(e.Path)),
		})
	}
	return emitAgentResult(w, out)
}

func statusEntryState(e git.StatusEntry) string {
	if isStatusSubmoduleEntry(e) {
		return "submodule"
	}
	switch {
	case e.Kind == git.KindUnmerged:
		return "conflict"
	case e.Kind == git.KindUntracked:
		return "untracked"
	case isSplitEntry(e):
		return "split"
	case len(e.XY) >= 2 && e.XY[0] != '.' && e.XY[0] != ' ' && (e.XY[1] == '.' || e.XY[1] == ' '):
		return "staged"
	default:
		return "modified"
	}
}

func statusExitCodeFor(g groupedEntries, st *git.Status) int {
	switch {
	case len(g.Unmerged) > 0:
		return 3
	case committableCount(g) > 0:
		return 1
	case len(g.Submodules) > 0:
		return 2
	case st != nil && st.Behind > 0:
		return 4
	default:
		return 0
	}
}

func runStatus(cmd *cobra.Command, args []string) error {
	// --watch-interval has no meaning without the watch loop, so passing it
	// implies --watch — far less surprising than printing a one-shot status
	// and exiting (the user clearly asked to keep watching).
	if statusWatch || cmd.Flags().Changed("watch-interval") {
		cfg, _ := loadStatusConfig()
		if statusAssistExplicit(cmd) || statusAssistAuto(cfg) {
			return fmt.Errorf("status --watch does not support --ai")
		}
		if JSONOut() {
			return fmt.Errorf("status --watch does not support --json")
		}
		if statusExitCode {
			return fmt.Errorf("status --watch does not support --exit-code")
		}
		// --watch is the live change-feed (compact status header + timeline,
		// fsnotify-driven). Press [s] inside it for the full status dashboard.
		return runChangeWatch(cmd)
	}
	code, err := runStatusOnce(cmd)
	if err != nil {
		return err
	}
	if statusExitCode {
		statusExitFunc(code)
	}
	return nil
}

// statusExitFunc is the indirection used by --exit-code so tests can swap in
// a recorder. Production binds to os.Exit; tests assign a closure that
// captures the code without terminating the test runner. Cobra's PostRun
// hooks are still bypassed when this fires — that is intentional, the flag
// exists for shell scripts that consume the integer exit code directly.
var statusExitFunc = os.Exit

func runStatusOnce(cmd *cobra.Command) (int, error) {
	if NoColorFlag() {
		color.NoColor = true
	}
	cfg, _ := loadStatusConfig()
	effectiveVis = resolveStatusVis(cmd, cfg)
	effectiveXYStyle = resolveXYStyle(cmd, cfg)
	// --legend short-circuits everything: print the glyph/color key for
	// the currently-active viz set and return. Useful for first-run users
	// or anyone wondering "what does ⊛ mean on this row?".
	if statusLegend {
		renderStatusLegend(cmd.OutOrStdout(), effectiveVis)
		return 0, nil
	}
	runner := &git.ExecRunner{Dir: RepoFlag()}
	if shouldAutoFetch(cmd, cfg) {
		maybeFetchUpstream(cmd.Context(), RepoFlag())
	}
	client := git.NewClient(runner)
	st, err := client.Status(cmd.Context())
	if err != nil {
		if isNotAGitRepoError(err) {
			return 1, WithHint(
				fmt.Errorf("gk status: git 저장소가 아닙니다"),
				"git init 으로 저장소를 초기화하거나, 올바른 디렉토리로 이동하세요",
			)
		}
		return 1, err
	}
	allGrouped := groupEntries(st.Entries)
	listEntries := committableEntries(st.Entries)
	exitCode := statusExitCodeFor(allGrouped, st)

	realW := cmd.OutOrStdout()
	if JSONOut() {
		// `--ai --json` emits the grounded assist facts (the same snapshot
		// the prompt is built from) instead of the porcelain JSON, so
		// editors/scripts get the structured next-action data without a
		// provider call.
		if statusAssistExplicit(cmd) {
			return exitCode, renderStatusAssistJSON(cmd.Context(), realW, runner, client, cfg, st, allGrouped)
		}
		return exitCode, renderStatusJSON(realW, st, allGrouped, listEntries, statusRepoDir(cmd.Context(), runner))
	}
	// Rich density wraps the normal-path output (branch + tree + footer)
	// in square boxes plus a highlighted next-action strip. Fresh-repo
	// and JSON paths skip rich rendering on purpose — they are already
	// terse single-purpose outputs and adding boxes is just noise.
	density := statusDensity(cmd, cfg)
	w := realW
	var richBuf strings.Builder
	if density == "rich" {
		w = &richBuf
	}
	bold := color.New(color.Bold).SprintFunc()
	cyan := color.CyanString
	faint := color.New(color.Faint).SprintFunc()

	// Sanitize branch/upstream at the display boundary so that any
	// control characters in external data cannot inject ANSI sequences.
	displayBranch := stripControlChars(st.Branch)
	displayUpstream := stripControlChars(st.Upstream)

	// Fresh repo (pre-first-commit): HEAD resolves to nothing, so commit-
	// based viz (gauge, since-push, base, staleness) all silently fail.
	// Print a one-line affirmative instead and skip the rest.
	var baseRes BaseResolution
	if isFreshRepo(cmd.Context(), runner) {
		fmt.Fprintf(w, "%s %s  %s\n",
			faint("branch:"),
			bold(displayBranch),
			faint("· no commits yet  (git add . && git commit)"),
		)
		if len(st.Entries) == 0 {
			fmt.Fprintln(w, faint("working tree clean"))
		}
		if density == "rich" {
			fmt.Fprint(realW, richBuf.String())
		}
		if err := maybeRenderStatusAssist(cmd.Context(), cmd, cfg, runner, st, allGrouped, baseRes, realW, cmd.ErrOrStderr()); err != nil {
			return exitCode, err
		}
		return exitCode, nil
	}

	// Detached HEAD: `git status --porcelain=v2` emits `branch.head (detached)`
	// which, when passed to rev-list downstream, produces "ambiguous argument"
	// errors that get swallowed silently. We render a dedicated warning line
	// and skip every upstream-dependent viz (gauge, since-push, base) so the
	// user sees the failure mode explicitly rather than missing rows.
	detached := st.Branch == "" || st.Branch == "(detached)"
	// branch line
	var line string
	switch {
	case detached:
		short := detachedShortSHA(cmd.Context(), runner)
		if short == "" {
			short = "?"
		}
		line = fmt.Sprintf("%s %s %s  %s",
			faint("branch:"),
			color.New(color.Faint).Sprint("HEAD @"),
			color.YellowString(short),
			color.New(color.FgYellow, color.Bold).Sprint("⚠ detached"),
		)
	default:
		// L1 refinement (adopted from .xm/op/refine-2026-04-22-gk-status-
		// branch-line-layout.json): when gauge is active on a branch that
		// has an upstream, hoist it to line-head so the single most
		// action-critical signal is the first thing the eye hits.
		//
		//   [··▓▓│▒▒▒▒··]  (↑2 ↓4)  feature/api-v2 → origin  · 3d · push 2h
		//
		// Fallback to branch-head layout when gauge is off or no upstream
		// exists — preserves muscle memory + the `branch:` label that
		// users relied on since v0.1.
		if statusVisEnabled("gauge") && st.Upstream != "" {
			line = renderDivergenceGauge(st.Ahead, st.Behind) +
				"  " + bold(compactBranch(displayBranch, 32)) +
				compactUpstreamSuffix(displayBranch, displayUpstream, cyan, faint)
		} else {
			line = fmt.Sprintf("%s %s", faint("branch:"), bold(displayBranch))
			if st.Upstream != "" {
				line += fmt.Sprintf("  %s %s", faint("⇄"), cyan(displayUpstream))
			}
			if st.Ahead != 0 || st.Behind != 0 {
				line += fmt.Sprintf("  ↑%d ↓%d", st.Ahead, st.Behind)
			}
		}
	}
	// C3 polish: staleness and since-push are informational tails — if
	// appending them would overflow the TTY, drop them rather than wrap
	// the line and destroy the gauge-head anchor. Wrapping a single-line
	// branch header is strictly worse than dropping a secondary age.
	ttyW, haveTTY := ui.TTYWidth()
	wouldOverflow := func(extra string) bool {
		if !haveTTY || ttyW <= 0 {
			return false
		}
		// len() is byte-count — Unicode glyphs inflate past cell count,
		// but the gauge/glyph glyphs we use are single-cell so treating
		// this as an upper bound (pessimistic) is fine.
		return visibleWidth(line)+visibleWidth(extra) > ttyW
	}
	// Local-change badge (working-tree layers). Mirrors renderBranchSection so
	// the compact path surfaces the same glance. Unpushed is owned by the
	// since-push chip + ↑A ↓B, so the badge omits it (no double count).
	if statusVisEnabled("local") && !detached {
		if badge := localChangeBadge(st); badge != "" {
			extra := "  " + faint(badge)
			if !wouldOverflow(extra) {
				line += extra
			}
		}
	}
	if statusVisEnabled("staleness") {
		if ago, sha := lastCommitAgo(cmd, runner); ago != "" {
			text := "· last commit " + ago
			if sha != "" {
				text += " " + sha
			}
			extra := "  " + faint(text)
			if !wouldOverflow(extra) {
				line += extra
			}
		}
	}
	if statusVisEnabled("since-push") && !detached {
		// Three-state rendering (error-vs-zero refine):
		//   ok=false           → "· since push ?"   (dim, unknown state)
		//   ok=true, suffix==""→ silent             (known up-to-date)
		//   ok=true, suffix!="" → "· <suffix>"       (known unpushed)
		unpushed, ok := sincePushSuffix(cmd.Context(), runner)
		var extra string
		if !ok {
			extra = "  " + faint("· since push ?")
		} else if unpushed != "" {
			// R6: drop the "(Nc)" count when the gauge is already showing it.
			if statusVisEnabled("gauge") {
				if i := strings.Index(unpushed, " ("); i > 0 {
					unpushed = unpushed[:i]
				}
			}
			extra = "  " + faint("· "+unpushed)
		}
		if extra != "" && !wouldOverflow(extra) {
			line += extra
		}
	}
	fmt.Fprintln(w, line)

	// Untracked-with-divergent-remote hint: when @{u} is unconfigured but
	// the same-named remote ref (e.g., origin/main) is cached and differs
	// from HEAD, surface a single-line warning so the user notices that
	// the local branch silently fell out of sync. Suppressed for fork
	// branches (no same-named remote ref) and SHA-equal cases (no diff).
	if !detached && st.Upstream == "" && st.Branch != "" {
		if hint := renderUntrackedRemoteHint(cmd.Context(), runner, cfg, st.Branch); hint != "" {
			fmt.Fprintln(w, hint)
		}
	}

	// Sibling-branch hint: even when the current branch is fine, a sibling
	// branch (e.g. main) without an upstream may have silently fallen out
	// of sync with its same-named remote ref. Scan once and surface a one-
	// line summary so the user notices without having to run `gk doctor`.
	if !detached {
		remote := "origin"
		if cfg != nil && cfg.Remote != "" {
			remote = cfg.Remote
		}
		others := scanUntrackedDivergent(cmd.Context(), runner, remote)
		filtered := others[:0]
		for _, o := range others {
			if o.Branch != st.Branch {
				filtered = append(filtered, o)
			}
		}
		if hint := renderOtherUntrackedHint(filtered); hint != "" {
			fmt.Fprintln(w, hint)
		}
	}

	// Hoist base resolution so the git-config / DefaultBranch round
	// trip happens once per status invocation. Renderers below
	// (verbose summary, base-divergence line, mismatch footer, explain
	// block) consume this single value. Detached / no-branch repos
	// have no base concept so we skip resolution entirely.
	var trackMismatch TrackingMismatch
	if !detached && st.Branch != "" {
		baseRes = resolveBaseForStatus(cmd.Context(), runner, client, cfg)
		if statusExplainBase && statusFetchDefault {
			// Match maybeFetchUpstream's hardening — `git ls-remote`
			// may hit SSH passphrases or GCM interactive dialogs and
			// hang the status call mid-prompt.
			hardened := &git.ExecRunner{
				Dir: runner.Dir,
				ExtraEnv: []string{
					"SSH_ASKPASS=",
					"GCM_INTERACTIVE=never",
				},
			}
			baseRes.OriginLive = fetchOriginLiveDefault(cmd.Context(), hardened, baseRes.Remote)
		}
		trackMismatch = detectTrackingMismatch(cmd.Context(), runner, st.Branch, baseRes.Remote, st.Upstream != "")
	}

	// `-v` is now reserved for rich-density visual layout (boxes,
	// always-visible last commit, highlighted next-action). The
	// technical verbose summary — repo path, head SHA, upstream,
	// base resolution diagnostics — is gated behind `-vv` so the
	// two layers don't fight for the same screen real estate.
	if statusVerbose >= 2 {
		renderStatusVerboseSummary(w, cmd, runner, cfg, st, allGrouped, baseRes)
	}

	if statusVisEnabled("stash") {
		if stashLine := renderStashSummary(cmd.Context(), runner); stashLine != "" {
			fmt.Fprintln(w, stashLine)
		}
	}

	if statusVisEnabled("wip") && !detached {
		if line := renderWIPDebtLine(cmd.Context(), runner, cfg); line != "" {
			fmt.Fprintln(w, line)
		}
	}

	if statusVisEnabled("squash") && !detached {
		if line := renderSquashDebtLine(cmd.Context(), runner, cfg, st.Upstream, baseRes.Resolved, st.Branch); line != "" {
			fmt.Fprintln(w, line)
		}
	}

	// Opt-in (off by default): open PR/issue counts for a GitHub origin.
	// Cache-only — never fetches on the status hot path; populated by
	// `gk context --include=github`.
	if statusVisEnabled("github") {
		if line := renderStatusGitHub(cmd.Context(), runner, cfg); line != "" {
			fmt.Fprintln(w, line)
		}
	}

	if statusVisEnabled("base") && !detached {
		dirty := committableCount(allGrouped) > 0
		if baseLine := renderBaseDivergence(cmd, runner, client, cfg, st.Branch, dirty, baseRes); baseLine != "" {
			fmt.Fprintln(w, baseLine)
			// Surface "your local <base> is stale vs origin/<base>" only
			// when we actually rendered the base line above — keeps the
			// sub-line semantically attached to its parent.
			if subline := renderLocalBaseStaleSubline(cmd.Context(), runner, cfg, baseRes.Resolved); subline != "" {
				fmt.Fprintln(w, subline)
			}
		}
	}

	if statusVisEnabled("ancestry") && !detached && st.Branch != "" {
		if line := renderAncestryLine(cmd.Context(), runner, client, st.Branch); line != "" {
			fmt.Fprintln(w, line)
		}
	}

	if statusVisEnabled("collision") && len(listEntries) > 0 {
		for _, line := range renderWorktreeCollisions(cmd.Context(), runner, listEntries) {
			fmt.Fprintln(w, line)
		}
	}

	if !detached {
		if footer := renderTrackingMismatchFooter(trackMismatch); footer != "" {
			fmt.Fprintln(w, footer)
		}
		if footer := renderBaseMismatchFooter(baseRes); footer != "" {
			fmt.Fprintln(w, footer)
		}
		if statusExplainBase {
			fmt.Fprintln(w, renderExplainBase(baseRes))
		}
	}

	// --top N applies globally to the committable entry list. Entries are
	// ordered by action priority before path so conflicts/staged work cannot
	// be hidden behind alphabetically earlier untracked files.
	hiddenByTop := 0
	totalEntries := len(listEntries)
	if statusTopN > 0 && len(listEntries) > statusTopN {
		sortedEntries := make([]git.StatusEntry, len(listEntries))
		copy(sortedEntries, listEntries)
		sortStatusEntriesForTop(sortedEntries)
		hiddenByTop = len(sortedEntries) - statusTopN
		listEntries = sortedEntries[:statusTopN]
	}

	// group entries by Kind
	grouped := groupEntries(listEntries)
	committableTotal := committableCount(allGrouped)
	onlySubmodulesDirty := committableTotal == 0 && len(allGrouped.Submodules) > 0
	if onlySubmodulesDirty {
		fmt.Fprintln(w, faint("working tree clean"))
	} else {
		if statusVisEnabled("bar") {
			if line := renderDensityBar(grouped); line != "" {
				fmt.Fprintln(w, line)
			}
		}
		if statusVisEnabled("progress") {
			if line := renderProgressMeter(grouped); line != "" {
				fmt.Fprintln(w, line)
			}
		}
	}
	if next := nextStatusAction(allGrouped, st, statusVerbose); next != "" {
		fmt.Fprintln(w, renderNextStatusAction(next))
	}
	showSubmoduleActions := statusVerbose > 0 && (!onlySubmodulesDirty || len(allGrouped.Submodules) != 1)
	renderSubmoduleSection(cmd.Context(), w, runner, allGrouped.Submodules, showSubmoduleActions, statusVerbose)
	if statusVisEnabled("types") && len(listEntries) > 0 {
		if line := renderTypesChip(listEntries); line != "" {
			fmt.Fprintln(w, line)
		}
	}
	if statusVisEnabled("heatmap") && len(listEntries) > 0 {
		for _, line := range renderStatusHeatmap(listEntries) {
			fmt.Fprintln(w, line)
		}
	}
	var entryAges map[string]string
	if statusVisEnabled("staleness") && len(listEntries) > 0 {
		entryAges = fetchEntryAges(statusRepoDir(cmd.Context(), runner), listEntries)
	}
	if statusVisEnabled("tree") && len(listEntries) > 0 {
		stats := fetchDiffStats(cmd.Context(), runner)
		renderStatusTree(w, listEntries, stats, entryAges)
	} else {
		useGlyphs := statusVisEnabled("glyphs")
		if len(grouped.Unmerged) > 0 {
			fmt.Fprintln(w, color.New(color.FgRed, color.Bold).Sprint("conflicts:"))
			showAnatomy := statusVisEnabled("conflict")
			for _, e := range grouped.Unmerged {
				suffix := ""
				if showAnatomy {
					if s := conflictAnatomy(RepoFlag(), e); s != "" {
						suffix = "  " + faint(s)
					}
				}
				fmt.Fprintf(w, "  %s%s %s%s%s\n", glyphPrefix(e.Path, useGlyphs), renderEntryState(e, effectiveXYStyle), e.Path, suffix, ageSuffix(entryAges, e.Path, faint))
			}
		}
		if len(grouped.Staged) > 0 {
			fmt.Fprintln(w, color.GreenString("staged:"))
			for _, e := range grouped.Staged {
				fmt.Fprintf(w, "  %s%s %s%s%s\n", glyphPrefix(e.Path, useGlyphs), renderEntryState(e, effectiveXYStyle), displayPath(e), renderEntryDetail(e), ageSuffix(entryAges, e.Path, faint))
			}
		}
		if len(grouped.Modified) > 0 {
			fmt.Fprintln(w, color.YellowString("modified:"))
			modified := grouped.Modified
			if statusVisEnabled("risk") {
				modified = sortByRisk(cmd.Context(), runner, modified)
			}
			showChurn := statusVisEnabled("churn") && len(listEntries) <= 50
			showRisk := statusVisEnabled("risk")
			for _, e := range modified {
				parts := []string{fmt.Sprintf("  %s%s %s%s", glyphPrefix(e.Path, useGlyphs), renderEntryState(e, effectiveXYStyle), displayPath(e), renderEntryDetail(e))}
				if showRisk {
					if marker := riskMarker(cmd.Context(), runner, e); marker != "" {
						parts[0] = fmt.Sprintf("  %s%s %s %s%s", glyphPrefix(e.Path, useGlyphs), renderEntryState(e, effectiveXYStyle), marker, displayPath(e), renderEntryDetail(e))
					}
				}
				parts[0] += ageSuffix(entryAges, e.Path, faint)
				if showChurn {
					if sl := fileChurnSparkline(cmd.Context(), runner, e.Path, 8); sl != "" {
						parts = append(parts, faint(sl))
					}
				}
				fmt.Fprintln(w, strings.Join(parts, "  "))
			}
		}
		if len(grouped.Untracked) > 0 {
			fmt.Fprintln(w, color.New(color.FgHiBlack).Sprint("untracked:"))
			// Same age vocabulary as staged/modified/tree rows — the flat
			// view used to keep a separate ≥1-day "(Nd old)" format here,
			// which meant the same file read differently per view.
			for _, e := range grouped.Untracked {
				fmt.Fprintf(w, "  %s%s %s%s\n", glyphPrefix(e.Path, useGlyphs), color.New(color.FgHiBlack).Sprint("??"), e.Path, ageSuffix(entryAges, e.Path, faint))
			}
		}
	}
	if len(listEntries) == 0 && len(allGrouped.Submodules) == 0 {
		fmt.Fprintln(w, faint("working tree clean"))
	}
	if hiddenByTop > 0 {
		fmt.Fprintln(w, faint(fmt.Sprintf("… +%d more (%d total · showing top %d)", hiddenByTop, totalEntries, statusTopN)))
	}

	// Easy Mode: append a contextual next-step hint when enabled and
	// --json is not active (JSON output is handled above and returns
	// early, so this branch only fires for human-readable output).
	//
	// Two-tier hint selection:
	//   1. Working-tree state (staged/unstaged/untracked/conflict) wins
	//      — these are local, always actionable, and the user's most
	//      direct next step.
	//   2. Otherwise (clean tree) fall back to upstream divergence so
	//      `gk status` always offers a path forward when there is one
	//      (push when ahead, pull when behind, sync when diverged, an
	//      "all clear" line when fully in sync).
	//
	// Catalog hints are kept verbatim — running TranslateTerms over
	// them mangles the literal commands they suggest.
	eng := EasyEngine()
	if eng != nil && eng.IsEnabled() {
		hasStaged := len(allGrouped.Staged) > 0
		hasUnstaged := len(allGrouped.Modified) > 0
		hasUntracked := len(allGrouped.Untracked) > 0
		hasConflict := len(allGrouped.Unmerged) > 0
		if hint := eng.StatusHint(hasStaged, hasUnstaged, hasUntracked, hasConflict); hint != "" {
			fmt.Fprintln(w, hint)
		} else if hint := eng.SyncHint(st.Ahead, st.Behind, st.Upstream != ""); hint != "" {
			fmt.Fprintln(w, hint)
		}
	}
	// Cross-worktree hint runs in normal mode too (uses effectiveHints
	// internally) so users see pending work elsewhere even with
	// --no-easy. Only fires when the current worktree is fully clean
	// and in sync, otherwise the StatusHint/SyncHint above already
	// gave a more specific direction.
	if eng != nil {
		hasStaged := len(allGrouped.Staged) > 0
		hasUnstaged := len(allGrouped.Modified) > 0
		hasUntracked := len(allGrouped.Untracked) > 0
		hasConflict := len(allGrouped.Unmerged) > 0
		if !hasStaged && !hasUnstaged && !hasUntracked && !hasConflict && st.Ahead == 0 && st.Behind == 0 {
			items, total := scanCrossWorktreeWork(cmd.Context(), runner, st.Branch)
			if total > 0 {
				if cross := eng.StatusCrossWorktreeHint(items, total); cross != "" {
					fmt.Fprintln(w, cross)
				}
			}
		}
	}

	if density == "rich" {
		flushRichStatus(cmd, realW, richBuf.String(), allGrouped, st, runner, statusLayout(cfg), displayBranch, displayUpstream, baseRes.Resolved)
	}
	if err := maybeRenderStatusAssist(cmd.Context(), cmd, cfg, runner, st, allGrouped, baseRes, realW, cmd.ErrOrStderr()); err != nil {
		return exitCode, err
	}
	return exitCode, nil
}

// flushRichStatus splits the captured normal-path output into a branch
// header line and a tree/footer body, frames each as a titled section
// using the configured layout (bar / rule), and appends a highlighted
// next-action footer describing the recommended follow-up command. The
// branch line is always the first non-empty line emitted by
// runStatusOnce; everything after it is treated as the working-tree
// body.
//
// Rich mode also renders two additional blocks: a divergence diagram
// (skipped when ↑0 ↓0 or no upstream) and a 7-day commit sparkline.
// Both are best-effort — git failures collapse the block instead of
// emitting a half-rendered section.
func flushRichStatus(cmd *cobra.Command, w io.Writer, body string, g groupedEntries, st *git.Status, runner *git.ExecRunner, layout ui.SectionLayout, displayBranch, displayUpstream, baseTrunk string) {
	ctx := cmd.Context()
	body = strings.TrimRight(body, "\n")
	lines := strings.Split(body, "\n")
	rest := lines
	// Skip the legacy branch line emitted by runStatusOnce — the dedicated
	// renderBranchSection below produces the canonical BRANCH section and
	// the legacy line was prone to losing the branch name to dim wrapping
	// at the section chrome.
	for i, ln := range lines {
		if strings.TrimSpace(ln) != "" {
			rest = lines[i+1:]
			break
		}
	}
	fmt.Fprint(w, renderBranchSection(cmd, runner, st, layout, displayBranch, displayUpstream, baseTrunk))
	treeTitle := "working tree"
	hasTreeEntries := len(g.Staged) > 0 || len(g.Modified) > 0 || len(g.Untracked) > 0 || len(g.Unmerged) > 0
	if !hasTreeEntries {
		treeTitle = "working tree · clean"
	}
	// The legacy footer emits a `next: <cmd>` line and Easy Mode adds
	// a `→ 다음 단계 …` hint; both repeat what the highlighted footer
	// will say below, so drop them from the section body. The trim is
	// best-effort — coloured strings are kept when ANSI bytes prefix
	// the marker.
	rest = filterLegacyNextHints(rest)
	if len(rest) > 0 {
		fmt.Fprint(w, renderSection(treeTitle, "", rest, layout))
	}
	if diag := renderDivergenceDiagram(ctx, runner, st.Upstream, st.Ahead, st.Behind); len(diag) > 0 {
		// Surface the ahead/behind counts in the title row so the
		// shape (body) and the magnitude (summary) read at a glance.
		divSummary := ""
		if st.Upstream != "" && (st.Ahead > 0 || st.Behind > 0) {
			divSummary = fmt.Sprintf("↑%d · ↓%d %s", st.Ahead, st.Behind, displayRemoteSide(st.Upstream))
		}
		// Gated on the flag, not on rich density: status.density=rich makes
		// every plain gk status take this path, and they must not pay for
		// the merge-tree checks.
		if statusVerbose >= 1 {
			if line := renderDivergenceMerged(ctx, runner, st.Upstream, st.Ahead, st.Behind); line != "" {
				diag = append(diag, line)
			}
		}
		fmt.Fprint(w, renderSection("divergence", divSummary, diag, layout))
	}
	if heat, total, ok := renderActivityHeatmap(ctx, runner); ok {
		// Total goes inline with the title; sparkline + day labels
		// stay in the body so the user can still see the shape of
		// the week.
		actSummary := fmt.Sprintf("%d commits last 7 days", total)
		fmt.Fprint(w, renderSection("activity 7d", actSummary, heat, layout))
	}
	next, why := suggestNextAction(g, st)
	fmt.Fprint(w, renderNextAction(next, why, layout))
}

// filterLegacyNextHints strips lines that the rich-mode footer would
// just repeat — the legacy `next:` line and the Easy Mode hint header
// — from the captured tree body. Match is on the hint phrasing, not
// the bare `→ ` marker, so unrelated lines that legitimately use `→`
// (e.g. `→ resolved:` from base resolution) are preserved.
func filterLegacyNextHints(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(stripANSIEscapes(ln))
		if strings.HasPrefix(trimmed, "next:") ||
			strings.HasPrefix(trimmed, "→ Next") ||
			strings.HasPrefix(trimmed, "→ 다음") {
			continue
		}
		out = append(out, ln)
	}
	return out
}

// stripANSIEscapes removes the most common ANSI SGR escape sequences from a
// string so prefix checks see the literal text. The match is naive
// (no full ANSI parser) but covers the colour helpers used elsewhere
// in this file.
func stripANSIEscapes(s string) string {
	for {
		i := strings.Index(s, "\x1b[")
		if i < 0 {
			return s
		}
		j := strings.IndexByte(s[i:], 'm')
		if j < 0 {
			return s
		}
		s = s[:i] + s[i+j+1:]
	}
}

// suggestNextAction picks the single most-actionable follow-up command
// for the current state. The decision tree mirrors the Easy Mode hint
// logic but is always emitted in rich mode (regardless of Easy state)
// because the highlighted strip is the visual payoff of -v / density=
// rich. Order matters: conflicts and rebase-in-progress would already
// have aborted earlier in runStatusOnce, so we only handle the steady-
// state combinations of dirty × diverged here.
func suggestNextAction(g groupedEntries, st *git.Status) (next, why string) {
	hasConflict := len(g.Unmerged) > 0
	hasStaged := len(g.Staged) > 0
	hasUnstaged := len(g.Modified) > 0
	hasUntracked := len(g.Untracked) > 0
	dirty := hasStaged || hasUnstaged || hasUntracked || hasConflict
	ahead, behind := st.Ahead, st.Behind
	hasUpstream := st.Upstream != ""
	detached := st.Branch == "" || st.Branch == "(detached)"

	switch {
	case hasConflict:
		return "gk continue   ·   gk abort", fmt.Sprintf("%d conflict(s) — resolve then continue", len(g.Unmerged))
	case detached:
		return "gk switch <branch>   ·   gk branch <new>", "detached HEAD — attach to a branch"
	case dirty && ahead > 0 && behind > 0:
		return "gk wip · gk sync · gk pop", fmt.Sprintf("dirty + diverged ↑%d ↓%d", ahead, behind)
	case dirty && behind > 0:
		return "gk wip · gk pull · gk pop", fmt.Sprintf("dirty + behind ↓%d", behind)
	case dirty:
		return "gk commit --dry-run", "uncommitted changes ready"
	case ahead > 0 && behind > 0:
		return "gk sync", fmt.Sprintf("diverged ↑%d ↓%d", ahead, behind)
	case behind > 0:
		return "gk log --behind   ·   gk pull", fmt.Sprintf("behind by %d", behind)
	case ahead > 0:
		return "gk push", fmt.Sprintf("ahead by %d", ahead)
	case !hasUpstream:
		return "git branch --set-upstream-to=origin/<branch>", "no upstream configured"
	default:
		return "자유롭게 작업하세요", "in sync · clean"
	}
}

func renderStatusVerboseSummary(
	w io.Writer,
	cmd *cobra.Command,
	runner git.Runner,
	cfg *config.Config,
	st *git.Status,
	g groupedEntries,
	baseRes BaseResolution,
) {
	ctx := cmd.Context()
	total := committableCount(g)
	cleanPct := 1.0
	if total > 0 {
		cleanPct = float64(len(g.Staged)) / float64(total)
	}

	upstream := stripControlChars(st.Upstream)
	if upstream == "" {
		upstream = "(none)"
	}
	upstreamNote := "local branch"
	if st.Upstream != "" {
		upstreamNote = "in sync"
		if st.Ahead != 0 || st.Behind != 0 {
			upstreamNote = fmt.Sprintf("↑%d ↓%d", st.Ahead, st.Behind)
		}
	}

	fetchMode, fetchNote := statusRefsSummary(ctx, cmd, runner, cfg, st)

	treeValue := "clean"
	if total > 0 {
		treeValue = fmt.Sprintf("%d files", total)
	}
	treeNote := fmt.Sprintf("%d staged · %d modified · %d untracked · %d conflicts",
		len(g.Staged), len(g.Modified), len(g.Untracked), len(g.Unmerged))
	if n := splitCount(g); n > 0 {
		treeNote += fmt.Sprintf(" · %d split", n)
	}
	if len(g.Submodules) > 0 {
		treeNote += fmt.Sprintf(" · %d submodules dirty", len(g.Submodules))
	}
	cleanBar := ui.ProgressBar(cleanPct, 28)
	if NoColorFlag() {
		cleanBar = ui.PlainProgressBar(cleanPct, 28)
	}

	rows := []ui.SummaryRow{
		{Key: "repo", Value: repoDisplayPath()},
		{Key: "head", Value: statusHeadSummary(ctx, runner)},
		{Key: "upstream", Value: upstream, Note: upstreamNote},
		{Key: "refs", Value: fetchMode, Note: fetchNote},
		{Key: "tree", Value: treeValue, Note: treeNote},
		{Key: "clean", Value: cleanBar},
	}
	if statusVerbose > 1 {
		rows = append(rows,
			ui.SummaryRow{Key: "vis", Value: strings.Join(effectiveVis, ",")},
			ui.SummaryRow{Key: "xy-style", Value: effectiveXYStyle},
		)
	}

	block := ui.SummaryTable(rows)
	if NoColorFlag() {
		block = ui.PlainSummaryTable(rows)
	}
	if block != "" {
		fmt.Fprintln(w, block)
	}

	// Compact one-line base diagnostic. Always-on when -v is set so the
	// user can spot a `gk status` mismatch warning's underlying numbers
	// without invoking --explain-base. Detached / no-branch repos pass
	// a zero BaseResolution from runStatusOnce; suppress in that case.
	if baseRes.Resolved != "" || baseRes.ConfigMerged != "" || baseRes.OriginHEAD != "" {
		if line := renderBaseVerboseLine(baseRes); line != "" {
			fmt.Fprintln(w, line)
		}
	}
}

func statusRefsSummary(ctx context.Context, cmd *cobra.Command, runner git.Runner, cfg *config.Config, st *git.Status) (mode, note string) {
	if shouldAutoFetch(cmd, cfg) {
		return "refreshed", "bounded upstream fetch before status"
	}
	if st != nil && st.Upstream == "" {
		if remotes, ok := configuredRemotes(ctx, runner); ok {
			if len(remotes) == 0 {
				return "no remotes", "add a remote before pull/fetch"
			}
			return "local refs", "set upstream or pass --fetch after choosing a remote"
		}
		return "local refs", "no upstream configured"
	}
	return "local refs", "pass --fetch to refresh upstream"
}

func statusHeadSummary(ctx context.Context, runner git.Runner) string {
	out, _, err := runner.Run(ctx, "log", "-1", "--pretty=format:%h %s")
	if err != nil {
		return "?"
	}
	s := stripControlChars(strings.TrimSpace(string(out)))
	if s == "" {
		return "?"
	}
	return s
}

func repoDisplayPath() string {
	if repo := RepoFlag(); repo != "" {
		return repo
	}
	wd, err := os.Getwd()
	if err != nil || wd == "" {
		return "."
	}
	return wd
}

type groupedEntries struct {
	Modified, Staged, Unmerged, Untracked, Submodules []git.StatusEntry
}

func groupEntries(entries []git.StatusEntry) groupedEntries {
	var g groupedEntries
	for _, e := range entries {
		switch e.Kind {
		case git.KindSubmodule:
			g.Submodules = append(g.Submodules, e)
		case git.KindUnmerged:
			g.Unmerged = append(g.Unmerged, e)
		case git.KindUntracked:
			g.Untracked = append(g.Untracked, e)
		default:
			if len(e.XY) >= 2 {
				x, y := e.XY[0], e.XY[1]
				switch {
				case x != '.' && x != ' ' && (y == '.' || y == ' '):
					g.Staged = append(g.Staged, e)
				default:
					g.Modified = append(g.Modified, e)
				}
			}
		}
	}
	return g
}

// localChangeBadge rolls the working-tree layers into a single compact chip
// for the BRANCH line: "· 5 unstaged · 1 staged · 2 conflicts". Zero layers
// are omitted; a fully clean tree returns "" so the chip disappears entirely.
// Submodule-only changes are intentionally excluded — they have their own
// dedicated treatment and would inflate the "unstaged" count misleadingly.
func localChangeBadge(st *git.Status) string {
	if st == nil {
		return ""
	}
	g := groupEntries(st.Entries)
	unstaged := len(g.Modified) + len(g.Untracked)
	staged := len(g.Staged)
	conflicts := len(g.Unmerged)
	var parts []string
	if unstaged > 0 {
		parts = append(parts, fmt.Sprintf("%d unstaged", unstaged))
	}
	if staged > 0 {
		parts = append(parts, fmt.Sprintf("%d staged", staged))
	}
	if conflicts > 0 {
		parts = append(parts, fmt.Sprintf("%d conflicts", conflicts))
	}
	if len(parts) == 0 {
		return ""
	}
	return "· " + strings.Join(parts, " · ")
}

func committableEntries(entries []git.StatusEntry) []git.StatusEntry {
	out := make([]git.StatusEntry, 0, len(entries))
	for _, e := range entries {
		if e.Kind != git.KindSubmodule {
			out = append(out, e)
		}
	}
	return out
}

func committableCount(g groupedEntries) int {
	return len(g.Modified) + len(g.Staged) + len(g.Unmerged) + len(g.Untracked)
}

func splitCount(g groupedEntries) int {
	n := 0
	for _, e := range g.Modified {
		if isSplitEntry(e) {
			n++
		}
	}
	for _, e := range g.Staged {
		if isSplitEntry(e) {
			n++
		}
	}
	return n
}

func isSplitEntry(e git.StatusEntry) bool {
	return len(e.XY) >= 2 && isXYActive(e.XY[0]) && isXYActive(e.XY[1])
}

func sortStatusEntriesForTop(entries []git.StatusEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		pi, pj := statusEntryPriority(entries[i]), statusEntryPriority(entries[j])
		if pi != pj {
			return pi < pj
		}
		return entries[i].Path < entries[j].Path
	})
}

func statusEntryPriority(e git.StatusEntry) int {
	switch {
	case e.Kind == git.KindUnmerged:
		return 0
	case len(e.XY) >= 2 && e.XY[0] != '.' && e.XY[0] != ' ' && (e.XY[1] == '.' || e.XY[1] == ' '):
		return 1
	case e.Kind == git.KindUntracked:
		return 3
	default:
		return 2
	}
}

func displayPath(e git.StatusEntry) string {
	if e.Orig != "" {
		return fmt.Sprintf("%s → %s", e.Orig, e.Path)
	}
	return e.Path
}

func renderSubmoduleSection(ctx context.Context, w io.Writer, runner *git.ExecRunner, entries []git.StatusEntry, showActions bool, verbose int) {
	if len(entries) == 0 {
		return
	}
	faint := color.New(color.Faint).SprintFunc()
	fmt.Fprintln(w, faint(fmt.Sprintf("submodules: %d dirty", len(entries))))
	for i, e := range entries {
		branch := "├─ "
		if i == len(entries)-1 {
			branch = "└─ "
		}
		action := ""
		if showActions {
			action = "  " + faint(submoduleStatusAction(e.Path))
		}
		fmt.Fprintf(w, "%s%s  %s  %s%s\n", faint(branch), renderSubmoduleState(), e.Path, faint("("+submoduleStateLabel(e.Sub)+" inside)"), action)
		if verbose > 1 {
			if detail := submoduleDetailSummary(ctx, runner.Dir, e.Path); detail != "" {
				fmt.Fprintf(w, "%s%s\n", faint("   "), faint(detail))
			}
		}
	}
}

func submoduleDetailSummary(ctx context.Context, repoDir, path string) string {
	dir := path
	if !filepath.IsAbs(dir) {
		if repoDir == "" {
			repoDir, _ = os.Getwd()
		}
		dir = filepath.Join(repoDir, path)
	}
	st, err := git.NewClient(&git.ExecRunner{Dir: dir}).Status(ctx)
	if err != nil {
		return ""
	}
	g := groupEntries(st.Entries)
	parts := make([]string, 0, 5)
	branch := stripControlChars(st.Branch)
	if branch == "" || branch == "(detached)" {
		branch = "detached"
	}
	parts = append(parts, "branch "+branch)
	if len(g.Unmerged) > 0 {
		parts = append(parts, fmt.Sprintf("%d conflicts", len(g.Unmerged)))
	}
	if len(g.Staged) > 0 {
		parts = append(parts, fmt.Sprintf("%d staged", len(g.Staged)))
	}
	if len(g.Modified) > 0 {
		parts = append(parts, fmt.Sprintf("%d modified", len(g.Modified)))
	}
	if len(g.Untracked) > 0 {
		parts = append(parts, fmt.Sprintf("%d untracked", len(g.Untracked)))
	}
	if len(parts) == 1 {
		parts = append(parts, "clean")
	}
	return strings.Join(parts, " · ")
}

func submoduleStatusAction(path string) string {
	return "cd " + statusShellQuote(path) + " && gk status"
}

func statusShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool { return !isShellSafeRune(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// isShellSafeRune reports whether r is safe to embed unquoted in a POSIX
// shell argument: alphanumerics, '/', '_', '-', '.'.
func isShellSafeRune(r rune) bool {
	return r == '/' || r == '_' || r == '-' || r == '.' ||
		(r >= '0' && r <= '9') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= 'a' && r <= 'z')
}

func renderSubmoduleState() string {
	return color.New(color.FgHiBlack).Sprintf("%-8s", "submod")
}

func submoduleStateLabel(sub string) string {
	if len(sub) < 4 || sub[0] != 'S' {
		return "dirty"
	}
	parts := make([]string, 0, 3)
	if sub[1] == 'C' {
		parts = append(parts, "new commit")
	}
	if sub[2] == 'M' {
		parts = append(parts, "modified")
	}
	if sub[3] == 'U' {
		parts = append(parts, "untracked")
	}
	if len(parts) == 0 {
		return "dirty"
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts, "+")
}

func isStatusSubmoduleEntry(e git.StatusEntry) bool {
	return len(e.Sub) >= 4 && e.Sub[0] == 'S'
}

func submoduleEntryDetails(e git.StatusEntry) []string {
	if !isStatusSubmoduleEntry(e) {
		return nil
	}
	details := make([]string, 0, 3)
	if e.Kind != git.KindSubmodule && len(e.XY) >= 2 {
		switch {
		case e.XY[0] == 'A' || e.XY[1] == 'A':
			details = append(details, "added")
		case e.XY[0] == 'D' || e.XY[1] == 'D':
			details = append(details, "removed")
		}
	}
	if e.Sub[1] == 'C' {
		details = append(details, "commit changed")
	}
	if e.Kind != git.KindSubmodule && len(details) == 0 && len(e.XY) >= 2 && (e.XY[0] == 'M' || e.XY[1] == 'M') {
		details = append(details, "commit changed")
	}
	if e.Sub[2] == 'M' {
		details = append(details, "modified inside")
	}
	if e.Sub[3] == 'U' {
		details = append(details, "untracked inside")
	}
	return details
}

func renderEntryDetail(e git.StatusEntry) string {
	details := submoduleEntryDetails(e)
	if isSplitEntry(e) {
		details = append(details, "staged + unstaged")
	}
	if len(details) == 0 {
		return ""
	}
	return color.New(color.Faint).Sprint("  (" + strings.Join(details, " · ") + ")")
}

func nextStatusAction(g groupedEntries, st *git.Status, verbose int) string {
	switch {
	case len(g.Unmerged) > 0:
		return "gk resolve"
	case committableCount(g) > 0:
		return "gk commit --dry-run"
	case len(g.Submodules) == 1 && verbose > 0:
		return submoduleStatusAction(g.Submodules[0].Path)
	case len(g.Submodules) > 0:
		return "gk status -v"
	case st != nil && st.Behind > 0:
		return "gk sync"
	case st != nil && st.Ahead > 0:
		return "gk push"
	default:
		return ""
	}
}

func renderNextStatusAction(action string) string {
	faint := color.New(color.Faint).SprintFunc()
	return fmt.Sprintf("%s %s", faint("next:"), action)
}

// fileChurnSparkline returns an N-cell sparkline of a file's recent commit
// activity (sum of adds+dels per commit) in chronological order (oldest left,
// newest right). Empty string when the file has no recent history.
func fileChurnSparkline(ctx context.Context, runner *git.ExecRunner, path string, cells int) string {
	out, _, err := runner.Run(ctx, "log", "-n", strconv.Itoa(cells), "--format=", "--numstat", "--", path)
	if err != nil || len(out) == 0 {
		return ""
	}
	var recent []int // newest-first from git
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cols := strings.SplitN(line, "\t", 3)
		if len(cols) != 3 {
			continue
		}
		a, _ := strconv.Atoi(cols[0])
		d, _ := strconv.Atoi(cols[1])
		recent = append(recent, a+d)
	}
	if len(recent) == 0 {
		return ""
	}
	// Reverse to oldest-first.
	for i, j := 0, len(recent)-1; i < j; i, j = i+1, j-1 {
		recent[i], recent[j] = recent[j], recent[i]
	}
	peak := 0
	for _, v := range recent {
		if v > peak {
			peak = v
		}
	}
	glyphs := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	var b strings.Builder
	// Left-pad with ' ' so output is always <cells> wide.
	for i := 0; i < cells-len(recent); i++ {
		b.WriteRune(' ')
	}
	for _, v := range recent {
		if v == 0 {
			b.WriteRune(' ')
			continue
		}
		idx := 0
		if peak > 1 {
			idx = (v - 1) * (len(glyphs) - 1) / maxIntStatus(peak-1, 1)
		}
		if idx >= len(glyphs) {
			idx = len(glyphs) - 1
		}
		b.WriteRune(glyphs[idx])
	}
	return b.String()
}

// riskMarker returns "⚠" when the path looks risky (large diff or touched by
// multiple authors recently). Empty string otherwise.
func riskMarker(ctx context.Context, runner *git.ExecRunner, e git.StatusEntry) string {
	score := fileRiskScore(ctx, runner, e)
	if score >= 50 {
		return color.New(color.FgRed, color.Bold).Sprint("⚠")
	}
	return ""
}

// fileRiskScore computes a lightweight risk score: current diff LOC +
// (30-day distinct-author count × 10). Files scored >= 50 are flagged.
func fileRiskScore(ctx context.Context, runner *git.ExecRunner, e git.StatusEntry) int {
	// current diff size (staged or worktree, whichever is present)
	diffSize := 0
	for _, base := range []string{"HEAD", "--cached"} {
		args := []string{"diff", "--numstat"}
		if base == "--cached" {
			args = append(args, "--cached", "--", e.Path)
		} else {
			args = append(args, "--", e.Path)
		}
		if out, _, err := runner.Run(ctx, args...); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				cols := strings.SplitN(strings.TrimSpace(line), "\t", 3)
				if len(cols) != 3 {
					continue
				}
				a, _ := strconv.Atoi(cols[0])
				d, _ := strconv.Atoi(cols[1])
				diffSize += a + d
			}
		}
	}
	// distinct authors in last 30 days
	out, _, err := runner.Run(ctx, "log", "--since=30.days.ago", "--format=%an", "--", e.Path)
	authorCount := 0
	if err == nil {
		authors := map[string]bool{}
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				authors[line] = true
			}
		}
		authorCount = len(authors)
	}
	return diffSize + authorCount*10
}

// collectAuthorCounts returns path → distinct-author count over the last 30
// days for all provided paths, using a single git log call (one __AUTHOR__
// marker per commit) instead of one call per file.
func collectAuthorCounts(ctx context.Context, runner *git.ExecRunner, paths []string) map[string]int {
	if len(paths) == 0 {
		return map[string]int{}
	}
	args := []string{"log", "--since=30.days.ago", "--name-only", "--format=__AUTHOR__%an", "--"}
	args = append(args, paths...)
	out, _, err := runner.Run(ctx, args...)
	if err != nil {
		return map[string]int{}
	}
	authorsPerFile := map[string]map[string]bool{}
	var curAuthor string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "__AUTHOR__") {
			curAuthor = line[len("__AUTHOR__"):]
			continue
		}
		if curAuthor == "" {
			continue
		}
		if authorsPerFile[line] == nil {
			authorsPerFile[line] = map[string]bool{}
		}
		authorsPerFile[line][curAuthor] = true
	}
	result := make(map[string]int, len(authorsPerFile))
	for p, authors := range authorsPerFile {
		result[p] = len(authors)
	}
	return result
}

// sortByRisk re-orders modified entries so high-risk files rise to the top.
// Uses 3 git calls total (2 concurrent diffs + 1 log) rather than 3N calls.
func sortByRisk(ctx context.Context, runner *git.ExecRunner, entries []git.StatusEntry) []git.StatusEntry {
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.Path
	}
	diffStats := fetchDiffStats(ctx, runner)
	authorCounts := collectAuthorCounts(ctx, runner, paths)

	type scored struct {
		entry git.StatusEntry
		score int
	}
	list := make([]scored, len(entries))
	for i, e := range entries {
		ds := diffStats[e.Path]
		list[i] = scored{e, ds.added + ds.removed + authorCounts[e.Path]*10}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	out := make([]git.StatusEntry, len(list))
	for i, s := range list {
		out[i] = s.entry
	}
	return out
}

func maxIntStatus(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// conflictKindName maps porcelain XY codes for unmerged entries to a short
// human label describing how the file conflicts.
func conflictKindName(xy string) string {
	switch xy {
	case "UU":
		return "both modified"
	case "AA":
		return "both added"
	case "DD":
		return "both deleted"
	case "AU":
		return "added by us"
	case "UA":
		return "added by them"
	case "DU":
		return "deleted by us"
	case "UD":
		return "deleted by them"
	}
	return "conflict"
}

// conflictAnatomy returns a compact "[N hunks · both modified]" summary for a
// single unmerged entry. Returns empty string if the file cannot be read
// (e.g., deleted side) — callers render an unadorned line in that case.
func conflictAnatomy(repoDir string, e git.StatusEntry) string {
	kind := conflictKindName(e.XY)
	hunks := conflictHunkCount(repoDir, e.Path)
	if hunks == 0 {
		return fmt.Sprintf("[%s]", kind)
	}
	unit := "hunks"
	if hunks == 1 {
		unit = "hunk"
	}
	return fmt.Sprintf("[%d %s · %s]", hunks, unit, kind)
}

// conflictHunkCount counts `<<<<<<<` conflict markers at line starts in the
// worktree file. Returns 0 when the file is unreadable (deleted-side conflicts).
func conflictHunkCount(repoDir, path string) int {
	p := path
	if !filepath.IsAbs(p) {
		if repoDir == "" {
			repoDir, _ = os.Getwd()
		}
		p = filepath.Join(repoDir, path)
	}
	f, err := os.Open(p)
	if err != nil {
		return 0
	}
	defer f.Close()
	buf := make([]byte, 64*1024)
	n, _ := f.Read(buf)
	data := buf[:n]
	// Read more if needed.
	for n == len(buf) {
		more := make([]byte, 64*1024)
		n, _ = f.Read(more)
		data = append(data, more[:n]...)
	}

	count := 0
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			line := data[start:i]
			if len(line) >= 7 && string(line[:7]) == "<<<<<<<" {
				count++
			}
			start = i + 1
		}
	}
	if start < len(data) {
		line := data[start:]
		if len(line) >= 7 && string(line[:7]) == "<<<<<<<" {
			count++
		}
	}
	return count
}

// treeNode is a lightweight path trie for renderStatusTree. Leaves hold the
// originating StatusEntry; directories hold children keyed by segment name.
type treeNode struct {
	name     string
	entry    *git.StatusEntry
	children map[string]*treeNode
}

// buildStatusTree groups entries by path segments into a trie, collapsing
// single-child directory chains into a single node ("api/v2/auth.ts") to
// avoid deep indentation for a single dangling file.
func buildStatusTree(entries []git.StatusEntry) *treeNode {
	root := &treeNode{children: map[string]*treeNode{}}
	for i := range entries {
		e := entries[i]
		path := e.Path
		if path == "" {
			continue
		}
		parts := strings.Split(path, "/")
		cur := root
		for j, part := range parts {
			if j == len(parts)-1 {
				leaf := &treeNode{name: part, entry: &entries[i]}
				cur.children[part] = leaf
			} else {
				next, ok := cur.children[part]
				if !ok {
					next = &treeNode{name: part, children: map[string]*treeNode{}}
					cur.children[part] = next
				}
				cur = next
			}
		}
	}
	collapseSingletons(root)
	return root
}

// collapseSingletons merges a directory chain whose every descendant is a
// singleton into a single node (api → api/v2 → api/v2/auth.ts becomes
// "api/v2/auth.ts" as a single leaf child of the parent).
func collapseSingletons(n *treeNode) {
	for k, c := range n.children {
		collapseSingletons(c)
		if c.entry == nil && len(c.children) == 1 {
			for gk, gc := range c.children {
				merged := &treeNode{name: c.name + "/" + gk, entry: gc.entry, children: gc.children}
				delete(n.children, k)
				n.children[merged.name] = merged
			}
		}
	}
}

// subtreeCount returns the number of entry leaves in this subtree.
func subtreeCount(n *treeNode) int {
	if n.entry != nil {
		return 1
	}
	total := 0
	for _, c := range n.children {
		total += subtreeCount(c)
	}
	return total
}

// renderStatusTree writes a hierarchical tree view of the entries to w using
// box-drawing glyphs. Directory lines carry a subtree-count badge; file lines
// carry the two-letter XY porcelain code colored by category and an optional
// "+N -N" diff-stat suffix when stats is non-nil.
//
// Under a narrow TTY (<60 cols) the 3-cell indent (`│  `) compresses to 2
// cells (`│ `) so deeply-nested paths still fit. Very narrow TTYs (<40) also
// suppress the subtree `(N)` badge which is the least load-bearing glyph.
func renderStatusTree(w io.Writer, entries []git.StatusEntry, stats map[string]diffStat, ages map[string]string) {
	root := buildStatusTree(entries)
	faint := color.New(color.Faint).SprintFunc()
	narrow, dropBadge := false, false
	if ttyW, ok := ui.TTYWidth(); ok && ttyW > 0 {
		narrow = ttyW < 60
		dropBadge = ttyW < 40
	}
	writeChildren(w, root, "", faint, stats, ages, narrow, dropBadge)
}

// fetchEntryAges lstat's each entry once and returns path → relative age
// label. Nil when the staleness vis is off — renderers treat nil as "no
// age column".
func fetchEntryAges(repoDir string, entries []git.StatusEntry) map[string]string {
	ages := make(map[string]string, len(entries))
	for _, e := range entries {
		if a := entryAge(repoDir, e.Path); a != "" {
			ages[e.Path] = a
		}
	}
	return ages
}

// ageSuffix renders " · 12m" for a path with a known age, "" otherwise.
func ageSuffix(ages map[string]string, path string, faint func(...interface{}) string) string {
	if a := ages[path]; a != "" {
		return "  " + faint("· "+a)
	}
	return ""
}

func writeChildren(w io.Writer, n *treeNode, prefix string, faint func(...interface{}) string, stats map[string]diffStat, ages map[string]string, narrow, dropBadge bool) {
	keys := make([]string, 0, len(n.children))
	for k := range n.children {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := n.children[keys[i]], n.children[keys[j]]
		// dirs first, then files; each group alphabetical.
		if (a.entry == nil) != (b.entry == nil) {
			return a.entry == nil
		}
		return keys[i] < keys[j]
	})
	branchMid, branchEnd := "├─ ", "└─ "
	indentMid, indentEnd := "│  ", "   "
	if narrow {
		branchMid, branchEnd = "├ ", "└ "
		indentMid, indentEnd = "│ ", "  "
	}
	for i, k := range keys {
		child := n.children[k]
		last := i == len(keys)-1
		branch, indent := branchMid, indentMid
		if last {
			branch, indent = branchEnd, indentEnd
		}
		if child.entry != nil {
			useGlyphs := statusVisEnabled("glyphs")
			stat := formatDiffStat(stats, child.entry.Path)
			fmt.Fprintf(w, "%s%s%s%s  %s%s%s%s\n", prefix, faint(branch), glyphPrefix(child.entry.Path, useGlyphs), renderEntryState(*child.entry, effectiveXYStyle), displayTreeName(child), renderEntryDetail(*child.entry), stat, ageSuffix(ages, child.entry.Path, faint))
		} else {
			if dropBadge {
				fmt.Fprintf(w, "%s%s%s/\n", prefix, faint(branch),
					color.New(color.Bold).Sprint(child.name),
				)
			} else {
				fmt.Fprintf(w, "%s%s%s/  %s\n", prefix, faint(branch),
					color.New(color.Bold).Sprint(child.name),
					faint(fmt.Sprintf("(%d)", subtreeCount(child))),
				)
			}
			writeChildren(w, child, prefix+faint(indent), faint, stats, ages, narrow, dropBadge)
		}
	}
}

// displayTreeName returns the leaf label, appending rename origin if present.
func displayTreeName(n *treeNode) string {
	if n.entry == nil {
		return n.name
	}
	if n.entry.Orig != "" {
		return fmt.Sprintf("%s → %s", n.entry.Orig, n.name)
	}
	return n.name
}

// diffStat holds the added/removed line counts for a single file derived from
// git diff --numstat. Both fields are 0 for untracked files (not in numstat).
type diffStat struct{ added, removed int }

// parseNumstat parses the output of `git diff --numstat` into a path→diffStat
// map. Binary files (marked "-") and malformed lines are silently skipped.
func parseNumstat(out []byte) map[string]diffStat {
	m := make(map[string]diffStat)
	for _, line := range strings.Split(string(out), "\n") {
		cols := strings.SplitN(strings.TrimSpace(line), "\t", 3)
		if len(cols) != 3 || cols[2] == "" || cols[0] == "-" {
			continue
		}
		a, err1 := strconv.Atoi(cols[0])
		d, err2 := strconv.Atoi(cols[1])
		if err1 != nil || err2 != nil {
			continue
		}
		m[cols[2]] = diffStat{added: a, removed: d}
	}
	return m
}

// fetchDiffStats runs git diff --numstat (unstaged) and git diff --cached
// --numstat (staged) concurrently and merges the counts. Binary files and
// errors are silently ignored; the caller gets an empty map on total failure.
func fetchDiffStats(ctx context.Context, runner *git.ExecRunner) map[string]diffStat {
	type result struct{ m map[string]diffStat }
	ch1, ch2 := make(chan result, 1), make(chan result, 1)

	go func() {
		out, _, _ := runner.Run(ctx, "diff", "--numstat")
		ch1 <- result{m: parseNumstat(out)}
	}()
	go func() {
		out, _, _ := runner.Run(ctx, "diff", "--cached", "--numstat")
		ch2 <- result{m: parseNumstat(out)}
	}()

	r1, r2 := <-ch1, <-ch2
	merged := r1.m
	for p, s := range r2.m {
		if ex, ok := merged[p]; ok {
			merged[p] = diffStat{added: ex.added + s.added, removed: ex.removed + s.removed}
		} else {
			merged[p] = s
		}
	}
	return merged
}

// formatDiffStat returns a colored "+N -N" suffix for path, or "" when no
// stat is available (untracked files, binary files, errors).
func formatDiffStat(stats map[string]diffStat, path string) string {
	s, ok := stats[path]
	if !ok || (s.added == 0 && s.removed == 0) {
		return ""
	}
	green := color.New(color.FgGreen).SprintfFunc()
	red := color.New(color.FgRed).SprintfFunc()
	var parts []string
	if s.added > 0 {
		parts = append(parts, green("+%d", s.added))
	}
	if s.removed > 0 {
		parts = append(parts, red("-%d", s.removed))
	}
	if len(parts) == 0 {
		return ""
	}
	return "  " + strings.Join(parts, " ")
}

// xyStyleLabels, xyStyleGlyphs, xyStyleRaw are the three valid values for
// --xy-style / status.xy_style. Anything else resolves to labels (default).
const (
	xyStyleLabels = "labels"
	xyStyleGlyphs = "glyphs"
	xyStyleRaw    = "raw"
)

// xyCellWidthLabels is the column width reserved in labels mode. 8 fits
// "conflict" (the longest label) + room for the trailing space handled by
// format strings at the call site.
const xyCellWidthLabels = 8

func renderEntryState(e git.StatusEntry, style string) string {
	if isStatusSubmoduleEntry(e) {
		switch style {
		case xyStyleGlyphs:
			return color.New(color.FgHiBlack).Sprint("#")
		case xyStyleRaw:
			return color.New(color.FgHiBlack).Sprint(e.XY)
		default:
			return color.New(color.FgHiBlack).Sprintf("%-*s", xyCellWidthLabels, "submod")
		}
	}
	return renderXY(e.XY, style)
}

// renderXY returns a styled, width-stable cell for the two-letter
// porcelain code. The style argument picks one of:
//
//	"labels" — word label (`new`, `mod`, `staged`, `conflict`), padded to 8 cells
//	"glyphs" — single-cell category marker (+ ~ ● ⚔ #)
//	"raw"    — literal two-character git code (`??`, `.M`, `UU`), unchanged
//
// The color follows the existing semantic map (dim gray for untracked,
// red for conflicts, green for staged-only, yellow otherwise). Callers
// that previously wrapped the code in color.GreenString etc. should
// drop that wrapper — renderXY owns color selection.
func renderXY(xy, style string) string {
	var body string
	switch style {
	case xyStyleGlyphs:
		body = xyGlyph(xy)
	case xyStyleRaw:
		body = xy
	default: // labels
		body = fmt.Sprintf("%-*s", xyCellWidthLabels, xyLabel(xy))
	}
	return applyXYColor(xy, body)
}

// applyXYColor wraps body in the semantic color for xy. Body may be the
// raw code, a word label, or a glyph — color is picked off the XY
// category, not the body, so all three modes stay visually consistent.
//
// Note: DD and AA (both-deleted / both-added unmerged) always mean
// conflict per git porcelain v1 even though they don't contain a U.
// Earlier versions of this routine missed them and colored them yellow
// by accident; this guard now fixes that.
func applyXYColor(xy, body string) string {
	switch {
	case xy == "??":
		return color.New(color.FgHiBlack).Sprint(body)
	case xy == "!!":
		return color.New(color.Faint).Sprint(body)
	case xy == "DD" || xy == "AA" || strings.ContainsAny(xy, "Uu"):
		return color.RedString(body)
	case len(xy) >= 2 && xy[0] != '.' && xy[0] != ' ' && (xy[1] == '.' || xy[1] == ' '):
		return color.GreenString(body)
	default:
		return color.YellowString(body)
	}
}

// xyLabel maps the two-letter porcelain code to a human-readable word.
// The mapping covers the common states first and falls through to the
// raw code for anything unusual (future-proofing against new porcelain
// extensions).
func xyLabel(xy string) string {
	if len(xy) < 2 {
		return xy
	}
	switch xy {
	case "??":
		return "new"
	case "!!":
		return "ignored"
	case "DD", "AA", "UU", "AU", "UA", "UD", "DU":
		return "conflict"
	}
	x, y := xy[0], xy[1]
	stagedOnly := isXYActive(x) && !isXYActive(y)
	worktreeOnly := !isXYActive(x) && isXYActive(y)

	switch {
	case stagedOnly:
		switch x {
		case 'M':
			return "staged"
		case 'A':
			return "added"
		case 'D':
			return "deleted"
		case 'R':
			return "renamed"
		case 'C':
			return "copied"
		case 'T':
			return "typ-ch"
		}
	case worktreeOnly:
		switch y {
		case 'M':
			return "mod"
		case 'D':
			return "del"
		case 'R':
			return "ren"
		case 'C':
			return "cop"
		case 'T':
			return "typ"
		}
	default: // both staged + worktree dirty
		return "split"
	}
	return xy
}

// xyGlyph collapses the porcelain code into a single-cell category
// marker. Granularity is deliberately lower than xyLabel — callers opting
// into glyph mode are trading per-action precision for visual density.
func xyGlyph(xy string) string {
	if len(xy) < 2 {
		return xy
	}
	switch xy {
	case "??":
		return "+"
	case "!!":
		return "#"
	case "DD", "AA", "UU", "AU", "UA", "UD", "DU":
		return "⚔"
	}
	x, y := xy[0], xy[1]
	stagedOnly := isXYActive(x) && !isXYActive(y)
	worktreeOnly := !isXYActive(x) && isXYActive(y)
	switch {
	case stagedOnly:
		return "●"
	case worktreeOnly:
		return "~"
	default:
		return "◉"
	}
}

// isXYActive reports whether a porcelain code slot encodes an actual
// change. Git uses `.` in porcelain v2 and ` ` in v1 for "nothing here";
// both collapse to inactive.
func isXYActive(c byte) bool { return c != '.' && c != ' ' }

// resolveXYStyle picks the effective XY display mode using flag > config > default.
// Unknown values fall back to "labels" — we never trust a bad input to
// leak raw porcelain codes by accident.
func resolveXYStyle(cmd *cobra.Command, cfg *config.Config) string {
	if cmd.Flags().Changed("xy-style") && statusXYStyleFlag != "" {
		return normalizeXYStyle(statusXYStyleFlag)
	}
	if cfg != nil && cfg.Status.XYStyle != "" {
		return normalizeXYStyle(cfg.Status.XYStyle)
	}
	return xyStyleLabels
}

func normalizeXYStyle(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case xyStyleGlyphs:
		return xyStyleGlyphs
	case xyStyleRaw:
		return xyStyleRaw
	default:
		return xyStyleLabels
	}
}

// lastCommitAgo returns a short relative age ("11d", "4h", "5m") of
// HEAD's committer date and its abbreviated SHA, or empty strings when
// there is no HEAD (fresh repo) or git fails. Status is the "what is
// the current state" command, so we render the age unconditionally —
// users explicitly asked for the freshness of their last commit to be
// visible even right after committing.
func lastCommitAgo(cmd *cobra.Command, runner *git.ExecRunner) (ago, sha string) {
	out, _, err := runner.Run(cmd.Context(), "log", "-1", "--format=%ct %H", "HEAD")
	if err != nil {
		return "", ""
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return "", ""
	}
	parts := strings.Fields(line)
	if len(parts) < 2 {
		return "", ""
	}
	var secs int64
	if _, err := fmt.Sscanf(parts[0], "%d", &secs); err != nil {
		return "", ""
	}
	age := time.Since(time.Unix(secs, 0))
	return formatAge(age), shortSHA(parts[1])
}

// headCommitInfo returns HEAD's age, full SHA, and subject for the rich
// BRANCH section's two-line layout. Returns empty strings on any git error
// or an unborn HEAD. The %n field separators keep a multi-word subject
// intact — splitting the old "%ct %H" line on spaces would mangle it.
func headCommitInfo(cmd *cobra.Command, runner *git.ExecRunner) (ago, fullSHA, subject string) {
	out, _, err := runner.Run(cmd.Context(), "log", "-1", "--format=%ct%n%H%n%s", "HEAD")
	if err != nil {
		return "", "", ""
	}
	lines := strings.SplitN(strings.TrimRight(string(out), "\n"), "\n", 3)
	if len(lines) < 2 {
		return "", "", ""
	}
	var secs int64
	if _, err := fmt.Sscanf(strings.TrimSpace(lines[0]), "%d", &secs); err != nil {
		return "", "", ""
	}
	ago = formatAge(time.Since(time.Unix(secs, 0)))
	fullSHA = strings.TrimSpace(lines[1])
	if len(lines) >= 3 {
		subject = lines[2]
	}
	return ago, fullSHA, subject
}

// statusRepoDir resolves the directory dirty paths are relative to: the
// worktree toplevel. Porcelain paths are root-relative, so joining them
// to the cwd silently breaks every mtime probe when gk runs from a
// subdirectory (the age just vanishes — cross-vendor review F1).
func statusRepoDir(ctx context.Context, runner *git.ExecRunner) string {
	out, _, err := runner.Run(ctx, "rev-parse", "--show-toplevel")
	if err == nil {
		if top := strings.TrimSpace(string(out)); top != "" {
			return top
		}
	}
	if runner.Dir != "" {
		return runner.Dir
	}
	wd, _ := os.Getwd()
	return wd
}

// entryModifiedAt returns the entry's mtime as RFC3339, or "" when the
// path cannot be stat'ed (deleted files).
func entryModifiedAt(repoDir, path string) string {
	p := path
	if !filepath.IsAbs(p) {
		if repoDir == "" {
			repoDir, _ = os.Getwd()
		}
		p = filepath.Join(repoDir, path)
	}
	info, err := os.Lstat(p)
	if err != nil {
		return ""
	}
	return info.ModTime().UTC().Format(time.RFC3339)
}

// entryAge returns a short relative age of a dirty entry's last write —
// "now" under a minute, then formatAge units. Empty when the path cannot
// be stat'ed (deleted files). mtime is the filesystem write time: a
// checkout or formatter refreshes it too, so read it as "last touched",
// not authorship. Cost: one lstat per displayed entry, no git calls.
func entryAge(repoDir, path string) string {
	p := path
	if !filepath.IsAbs(p) {
		if repoDir == "" {
			repoDir, _ = os.Getwd()
		}
		p = filepath.Join(repoDir, path)
	}
	info, err := os.Lstat(p)
	if err != nil {
		return ""
	}
	if age := time.Since(info.ModTime()); age >= time.Minute {
		return formatAge(age)
	}
	return "now"
}

// formatAge collapses a duration into the largest unit with 1-3 significant
// digits: 45s, 12m, 3h, 11d, 6w, 4mo, 2y.
func formatAge(d time.Duration) string {
	if d < time.Minute {
		return ""
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	days := int(d.Hours() / 24)
	if days < 14 {
		return fmt.Sprintf("%dd", days)
	}
	if days < 60 {
		return fmt.Sprintf("%dw", days/7)
	}
	if days < 365 {
		return fmt.Sprintf("%dmo", days/30)
	}
	return fmt.Sprintf("%dy", days/365)
}

// dimExts lists extensions treated as binary/generated/lockfile; the types
// chip dims them so a lockfile bump doesn't look as loud as a code change.
var dimExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".ico": true, ".webp": true, ".svg": true,
	".pdf": true, ".zip": true, ".tar": true, ".gz": true, ".bz2": true, ".7z": true, ".rar": true,
	".mp3": true, ".mp4": true, ".mov": true, ".wav": true,
	".bin": true, ".so": true, ".dylib": true, ".dll": true, ".exe": true, ".a": true, ".o": true,
	".lock": true, ".sum": true,
}

// lockfileBasenames maps well-known lock-file basenames so their extension
// reports as ".lock" regardless of the underlying format (.json/.yaml).
// go.sum is included because it's functionally a lockfile even though
// its extension is .sum; go.mod is intentionally omitted (manifest, not lock).
var lockfileBasenames = map[string]bool{
	"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true,
	"Gemfile.lock": true, "Cargo.lock": true, "composer.lock": true,
	"poetry.lock": true, "Pipfile.lock": true, "go.sum": true,
}

// extOf returns a short human label for a path's "kind": usually `.ts` etc.,
// collapsing known lockfile names into `.lock`, and falling back to the
// basename for extensionless files (`Makefile`, `Dockerfile`).
func extOf(path string) string {
	base := filepath.Base(path)
	if lockfileBasenames[base] {
		return ".lock"
	}
	if ext := filepath.Ext(base); ext != "" {
		return ext
	}
	return base
}

// renderTypesChip returns a one-line extension histogram over the dirty
// entries. Dim-listed extensions (binaries, lockfiles) render faint. Returns
// empty string when the tree has more than 40 distinct kinds (signal lost).
//
//	types: .ts×6 .md×2 .lock×1
func renderTypesChip(entries []git.StatusEntry) string {
	ttyW := 0
	if w, ok := ui.TTYWidth(); ok {
		ttyW = w
	}
	return renderTypesChipWithWidth(entries, ttyW)
}

func renderTypesChipWithWidth(entries []git.StatusEntry, ttyW int) string {
	counts := map[string]int{}
	for _, e := range entries {
		p := e.Path
		if p == "" && e.Orig != "" {
			p = e.Orig
		}
		counts[extOf(p)]++
	}
	if len(counts) == 0 || len(counts) > 40 {
		return ""
	}

	type kv struct {
		k string
		v int
	}
	list := make([]kv, 0, len(counts))
	for k, v := range counts {
		list = append(list, kv{k, v})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	capped := 0
	if len(list) > 8 {
		capped = len(list) - 8
		list = list[:8]
	}

	dim := color.New(color.Faint).SprintFunc()
	prefix := dim("types:")
	// Budget check: under a known narrow TTY, trim tail tokens and replace
	// them with `+N more`. Width budget = ttyW - visibleWidth(prefix) - 1
	// (the leading space after the prefix). When ttyW == 0 we keep the
	// historical behavior (all 8 tokens). Types cut by the top-8 cap above
	// count toward the same `+N more` tail so the chip never hides types
	// silently.
	budget := 0
	if ttyW > 0 {
		budget = ttyW - visibleWidth(prefix) - 1
	}
	parts := make([]string, 0, len(list))
	used := 0
	truncated := 0
	for idx, item := range list {
		s := fmt.Sprintf("%s×%d", item.k, item.v)
		styled := s
		if dimExts[item.k] {
			styled = dim(s)
		}
		cost := len(s) // raw token width; separator space handled below
		if len(parts) > 0 {
			cost++ // leading space separator
		}
		if budget > 0 && used+cost > budget {
			truncated = len(list) - idx
			break
		}
		parts = append(parts, styled)
		used += cost
	}
	joined := strings.Join(parts, " ")
	truncated += capped
	if truncated > 0 {
		suffix := dim(fmt.Sprintf("+%d more", truncated))
		// If even the shortest token didn't fit, still emit the suffix so
		// the user knows the chip is present but elided.
		if joined == "" {
			return fmt.Sprintf("%s %s", prefix, suffix)
		}
		return fmt.Sprintf("%s %s %s", prefix, joined, suffix)
	}
	return fmt.Sprintf("%s %s", prefix, joined)
}

// renderProgressMeter returns a one-line progress indicator for how close the
// working tree is to clean. The filled portion represents staged files (already
// one step from committed); the verb list enumerates the remaining actions
// bucketed by the next command the user must run.
//
//	clean: [███░░░░░░░] 30%  stage 5 · commit 3 · resolve 1 · add 1
func renderProgressMeter(g groupedEntries) string {
	staged := len(g.Staged)
	modified := len(g.Modified)
	conflicts := len(g.Unmerged)
	untracked := len(g.Untracked)
	total := staged + modified + conflicts + untracked

	width := 10
	if w, ok := ui.TTYWidth(); ok && w < 80 {
		width = 5
	}

	faint := color.New(color.Faint).SprintFunc()
	if total == 0 {
		return fmt.Sprintf("%s [%s] 100%%  %s",
			faint("clean:"),
			color.GreenString(strings.Repeat("█", width)),
			faint("nothing to do"),
		)
	}
	filled := staged * width / total
	pct := staged * 100 / total

	bar := color.GreenString(strings.Repeat("█", filled)) + faint(strings.Repeat("░", width-filled))

	parts := make([]string, 0, 4)
	if conflicts > 0 {
		parts = append(parts, fmt.Sprintf("resolve %d", conflicts))
	}
	if modified > 0 {
		parts = append(parts, fmt.Sprintf("stage %d", modified))
	}
	if staged > 0 {
		parts = append(parts, fmt.Sprintf("commit %d", staged))
	}
	if untracked > 0 {
		// "add" matches git's vocabulary (`git add` both stages modified
		// files AND tracks new ones), so the verb-list stays in one
		// namespace instead of inventing the compound "discard-or-track".
		parts = append(parts, fmt.Sprintf("add %d", untracked))
	}
	return fmt.Sprintf("%s [%s] %d%%  %s",
		faint("clean:"), bar, pct,
		strings.Join(parts, faint(" · ")),
	)
}

// renderDensityBar returns a one-line stacked composition bar of the working
// tree state (conflicts / staged / modified / untracked). Each segment uses a
// distinct block glyph so it remains legible without color.
//
//	tree: [▓▒█████▒▒░░░░░░░░░░░] 1C 5S 2M 8?  (16 files)
func renderDensityBar(g groupedEntries) string {
	c := len(g.Unmerged)
	s := len(g.Staged)
	m := len(g.Modified)
	u := len(g.Untracked)
	total := c + s + m + u

	width := 20
	if w, ok := ui.TTYWidth(); ok && w < 80 {
		width = 10
	}

	if total == 0 {
		faint := color.New(color.Faint).SprintFunc()
		return fmt.Sprintf("%s [%s]  %s",
			faint("tree:"),
			faint(strings.Repeat("·", width)),
			faint("(clean)"),
		)
	}

	// Allocate cells via largest-remainder so sum == width.
	counts := []int{c, s, m, u}
	cells := make([]int, len(counts))
	frac := make([]float64, len(counts))
	used := 0
	for i, n := range counts {
		raw := float64(n) / float64(total) * float64(width)
		cells[i] = int(raw)
		frac[i] = raw - float64(cells[i])
		used += cells[i]
	}
	for used < width {
		best := -1
		bestF := -1.0
		for i, f := range frac {
			if counts[i] == 0 {
				continue
			}
			if f > bestF {
				bestF = f
				best = i
			}
		}
		if best == -1 {
			break
		}
		cells[best]++
		frac[best] = -1
		used++
	}

	glyphs := []string{"▓", "█", "▒", "░"} // conflicts, staged, modified, untracked
	colorFns := []func(string, ...interface{}) string{
		color.RedString, color.GreenString, color.YellowString,
		color.New(color.Faint).Sprintf,
	}
	var bar strings.Builder
	for i, n := range cells {
		if n == 0 {
			continue
		}
		bar.WriteString(colorFns[i](strings.Repeat(glyphs[i], n)))
	}

	parts := make([]string, 0, 4)
	if c > 0 {
		parts = append(parts, color.RedString("%dC", c))
	}
	if s > 0 {
		parts = append(parts, color.GreenString("%dS", s))
	}
	if m > 0 {
		parts = append(parts, color.YellowString("%dM", m))
	}
	if u > 0 {
		parts = append(parts, color.New(color.Faint).Sprintf("%d?", u))
	}
	faint := color.New(color.Faint).SprintFunc()
	return fmt.Sprintf("%s [%s] %s  %s",
		faint("tree:"),
		bar.String(),
		strings.Join(parts, " "),
		faint(fmt.Sprintf("(%d files)", total)),
	)
}

// renderDivergenceGauge returns a compact horizontal gauge summarizing
// ahead/behind commits relative to upstream. Wide form fills 8 slots per
// side; narrow TTYs (<80 cols) fall back to 3 slots per side.
//
//	[······▓▓│········]  (↑2)
//	[▓▓│·]  ↑2            (narrow)
func renderDivergenceGauge(ahead, behind int) string {
	width, ok := ui.TTYWidth()
	narrow := ok && width < 80

	perSide := 8
	if narrow {
		perSide = 3
	}
	aFill := ahead
	if aFill > perSide {
		aFill = perSide
	}
	bFill := behind
	if bFill > perSide {
		bFill = perSide
	}
	// Asymmetric glyphs so direction is legible without color: ahead side
	// uses the denser `▓` (you're pushing outward), behind side uses the
	// lighter `▒` (upstream is filling in from the other direction). Red-
	// green colorblind users read direction from the shape contrast, not
	// from color.
	left := strings.Repeat("·", perSide-aFill) + strings.Repeat("▓", aFill)
	right := strings.Repeat("▒", bFill) + strings.Repeat("·", perSide-bFill)

	var suffix string
	switch {
	case ahead == 0 && behind == 0:
		suffix = "  " + color.New(color.Faint).Sprint("in sync")
	default:
		// Behind leads when both are present — it's the actionable half
		// (must pull/rebase before pushing). Parens dropped (refine polish
		// Round 2): they inherited from an older rendering that needed to
		// disambiguate a mid-line suffix, but with gauge-head layout the
		// arrow glyphs already carry that role.
		parts := make([]string, 0, 2)
		if behind > 0 {
			parts = append(parts, fmt.Sprintf("↓%d", behind))
		}
		if ahead > 0 {
			parts = append(parts, fmt.Sprintf("↑%d", ahead))
		}
		suffix = "  " + strings.Join(parts, " ")
	}
	return fmt.Sprintf("[%s%s%s]%s",
		color.GreenString(left),
		color.New(color.Faint).Sprint("│"),
		color.RedString(right),
		suffix,
	)
}

// scanCrossWorktreeWork inspects every other worktree (excluding the
// current one and bare/detached entries) and returns those with pending
// work — non-zero ahead, behind, or both. total counts every named-branch
// worktree we examined (used for the "all clean across N worktree(s)"
// message when items is empty).
//
// Best-effort: any worktree whose ahead/behind cannot be resolved is
// silently skipped so a single broken upstream cannot blank out the whole
// hint. Only checks divergence (ahead/behind) — dirty-tree detection is
// deferred because it requires per-worktree status calls (~10ms each)
// and would blow past the 50ms status budget.
//
// Per-worktree git calls are issued in parallel under a small worker
// pool (capped at 4) so a five-worktree repo stays inside the budget
// even when each call costs ~10ms. Output order matches the worktree
// list order so the rendered hint is deterministic.
func scanCrossWorktreeWork(ctx context.Context, r git.Runner, currentBranch string) ([]easy.WorktreeWorkItem, int) {
	out, _, err := r.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, 0
	}
	entries := parseWorktreePorcelain(string(out))

	// Index worktrees we'll actually probe; preserve their original
	// order so the parallel results can be merged back deterministically.
	type probe struct {
		idx    int
		branch string
		path   string
	}
	probes := make([]probe, 0, len(entries))
	total := 0
	for _, e := range entries {
		if e.Bare || e.Detached || e.Branch == "" {
			continue
		}
		total++
		if e.Branch == currentBranch {
			continue
		}
		probes = append(probes, probe{idx: len(probes), branch: e.Branch, path: e.Path})
	}
	if len(probes) == 0 {
		return nil, total
	}

	type result struct {
		idx    int
		branch string
		detail string
	}
	results := make([]result, len(probes))

	const maxWorkers = 4
	workers := maxWorkers
	if len(probes) < workers {
		workers = len(probes)
	}
	jobs := make(chan probe, len(probes))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				ahead, behind, ok := worktreeAheadBehind(ctx, r, p.path)
				if !ok {
					continue
				}
				detail := ""
				switch {
				case ahead > 0 && behind > 0:
					detail = fmt.Sprintf("↑%d ↓%d", ahead, behind)
				case ahead > 0:
					detail = fmt.Sprintf("↑%d", ahead)
				case behind > 0:
					detail = fmt.Sprintf("↓%d", behind)
				}
				if detail != "" {
					results[p.idx] = result{idx: p.idx, branch: p.branch, detail: detail}
				}
			}
		}()
	}
	for _, p := range probes {
		jobs <- p
	}
	close(jobs)
	wg.Wait()

	var items []easy.WorktreeWorkItem
	for _, res := range results {
		if res.detail == "" {
			continue
		}
		items = append(items, easy.WorktreeWorkItem{Branch: res.branch, Detail: res.detail})
	}
	return items, total
}

// worktreeAheadBehind returns (ahead, behind, ok) for the worktree
// rooted at path, by running `git -C <path> rev-list --left-right --count
// HEAD@{upstream}...HEAD`. The runner is invoked with `-C` so the same
// runner instance can be re-used (test mocks see a single call shape).
func worktreeAheadBehind(ctx context.Context, r git.Runner, path string) (int, int, bool) {
	out, _, err := r.Run(ctx, "-C", path, "rev-list", "--left-right", "--count", "HEAD@{upstream}...HEAD")
	if err != nil {
		return 0, 0, false
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) != 2 {
		return 0, 0, false
	}
	behind, err1 := strconv.Atoi(parts[0])
	ahead, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return ahead, behind, true
}
