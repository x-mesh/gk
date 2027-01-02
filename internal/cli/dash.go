package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
)

// dashAPIBase points the dashboard client at a test server. Empty uses
// api.github.com.
var dashAPIBase = ""

// dashReadTimeout bounds the PR and issue queries of one read, and the lookup
// of an --org owner. GitHub ends a query after about 10 s, so a longer silence
// is a dead connection, and without a limit it would end the refreshes of the
// screen. Tests shorten it.
var dashReadTimeout = 30 * time.Second

// dashPingAfter is how long a connection to GitHub is silent before it is
// pinged, and how long the answer may take.
const dashPingAfter = 10 * time.Second

// dashHTTPClient drops an HTTP/2 connection that no longer answers. Go keeps
// one that the network cut, for example during sleep, and sends every later
// request on it, so a timeout alone would not bring the screen back.
func dashHTTPClient(ping time.Duration) *http.Client {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultClient
	}
	t = t.Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: ping, PingTimeout: ping}
	return &http.Client{Transport: t}
}

func init() {
	rootCmd.AddCommand(newDashCmd())
}

func newDashCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dash",
		Short: "Show your PRs and issues with local branch state and merge-conflict forecasts",
		Long: `Shows the open pull requests and issues that involve you, joined with the
local repository: the branch and worktree of each PR, whether the local base
trails the remote, and which open PRs would conflict with each other or with
their base if merged.

PR rows: mine, review (requested from you), cleanup (merged, local branch
left). Issue rows: assigned, mentioned, authored, unassigned (repository
scope only); issues assigned to someone else are counted, not listed. Each
row has a next action, with the gk command to run when there is one.

The Unreleased block lists the merged PRs that no release holds yet: for the
release branch and each base branch of the merged PRs, the PRs merged into
<remote>/<branch> after its latest tag. It reads commit subjects, so it does
not depend on the checked-out branch.

The scope is the current repository; --org reads a whole org or account,
without the local columns and the forecast. The forecast and the Unreleased
block use the remote branches as of the last fetch; --fetch fetches first.

With --org, the Unreleased block is a summary: one row for each of the 20
most recently pushed repositories that has commits after its latest tag, with
the count of commits and of merged PRs on the default branch or on develop.

The Activity line counts the PRs opened and merged and the commits of each of
the last 7 days. In a repository the commits are those of the branches that
PRs merge into, as of the last fetch; with --org they are those of the
default branches of the org's repositories, from the commit search.

The Activity counts and the --org Unreleased block come from their own
GraphQL queries, except the --org commit counts, which come from the commit
search. On the screen they fill in after the PRs and issues, and
auto-refresh repeats them every 5 minutes.

gk dash only reads: it sends GraphQL queries and runs git merge-tree, and it
changes no ref, index, or worktree. The one exception is --fetch, which runs
git fetch and so updates the remote-tracking branches. The last result is
saved in the git dir, for the next start of the screen. It needs a token: GH_TOKEN, GITHUB_TOKEN,
or 'gh auth login'.

In a terminal, gk dash opens a screen that reads again every --interval;
press w to turn auto-refresh off or on, r to refresh now. --watch=false
starts with auto-refresh off. The screen is live for a repository and for an
org: every --probe it asks GitHub whether a PR, an issue, or the checks of a PR
changed, with conditional requests that cost no rate-limit points while
nothing changed, and it reads what changed at once. It then reads everything
every minute, and every 15 s while those requests do not cover every PR on the
screen. The local branches and the forecast are still read every 15 s.
--interval sets one period for that, and --probe 0 turns the live checks off. The screen opens with the last result, marked
"saved" with its time, until GitHub answers. Piped, in agent mode, or with --json it prints
one snapshot.

The review verdict is GitHub's reviewDecision. When the repository has no
review rule, set github.dash.review_context to a commit status context (for
example a review bot's) to show its state instead.`,
		Args: cobra.MaximumNArgs(1), // permits the `--org acme` space form
		RunE: runDash,
	}
	cmd.Flags().String("org", "", "read the whole org/account instead of the current repo (optional name; defaults to github.owner or origin's owner)")
	cmd.Flags().Lookup("org").NoOptDefVal = orgFlagSentinel
	cmd.Flags().Bool("fetch", false, "fetch the remote before the forecast (no network git call by default)")
	cmd.Flags().Bool("watch", true, "start the screen with auto-refresh on; --watch=false starts with it off (press w on the screen to toggle it)")
	cmd.Flags().Duration("interval", dashDefaultInterval, "auto-refresh period on the screen, at least 15s; when not given, 1m while the --probe checks cover the screen")
	cmd.Flags().Duration("probe", dashProbeDefault, "how often the screen asks GitHub for changes, at least 1s; 0 turns it off")
	return cmd
}

// dashEnv is what one dashboard read needs. collectDash uses it for the first
// read and for every refresh.
type dashEnv struct {
	client        *ghapi.Client
	runner        *git.ExecRunner
	prefix        string
	remote        string
	baseBranch    string // base_branch from the config; "" means the remote's default branch
	reviewContext string
	warmCounts    bool
	memo          *dashMemo // nil reads everything
	// deferSlow leaves the slow reads (dashSlowParts) to the caller: the
	// screen starts them apart from the main read and fills their blocks
	// later.
	deferSlow bool
}

func runDash(cmd *cobra.Command, args []string) error {
	ctx := cmdCtx(cmd)
	if len(args) > 0 && !cmd.Flags().Changed("org") {
		return fmt.Errorf("unexpected argument %q — did you mean `--org %s`?", args[0], args[0])
	}
	interval, _ := cmd.Flags().GetDuration("interval")
	if interval < dashMinInterval {
		return fmt.Errorf("--interval %s is below the minimum of %s", interval, dashMinInterval)
	}
	probe, _ := cmd.Flags().GetDuration("probe")
	if probe != 0 && probe < dashProbeMin {
		return fmt.Errorf("--probe %s is below the minimum of %s (0 turns it off)", probe, dashProbeMin)
	}
	screen := promptAllowed()
	// The default is on, so only an explicit --watch asks for the screen.
	if cmd.Flags().Changed("watch") && boolFlag(cmd, "watch") && !screen {
		return errors.New("--watch needs a terminal; without one gk dash prints one snapshot")
	}
	env, err := newDashEnv(ctx, cmd, args)
	if err != nil {
		return err
	}
	if boolFlag(cmd, "fetch") && strings.HasPrefix(env.prefix, "repo:") {
		if _, stderr, err := env.runner.Run(ctx, "fetch", "--quiet", env.remote); err != nil {
			return fmt.Errorf("fetch %s: %w", env.remote, dashGitErr("git fetch", stderr, err))
		}
	}
	if screen {
		return runDashTUI(ctx, env, dashScreenOpts{interval: interval, intervalSet: cmd.Flags().Changed("interval"), probe: probe, watch: boolFlag(cmd, "watch")})
	}
	snap, in, err := collectDashRead(ctx, env, nil)
	if err != nil {
		return err
	}
	cache := openDashCache(ctx, env)
	cache.store(cache.encode(snap, in.Res))
	if JSONOut() {
		return emitAgentResult(cmd.OutOrStdout(), snap)
	}
	renderDash(cmd.OutOrStdout(), snap, dashWidth())
	return nil
}

func newDashEnv(ctx context.Context, cmd *cobra.Command, args []string) (dashEnv, error) {
	cfg, err := config.Load(cmd.Flags())
	if err != nil {
		return dashEnv{}, fmt.Errorf("load config: %w", err)
	}
	token, err := ghapi.ResolveToken(ctx)
	if err != nil {
		return dashEnv{}, fmt.Errorf("gk dash: %w", err)
	}
	if token == "" {
		return dashEnv{}, errors.New("gk dash needs a GitHub token: set GH_TOKEN or GITHUB_TOKEN, or run 'gh auth login'")
	}
	env := dashEnv{
		client:        &ghapi.Client{HTTP: dashHTTPClient(dashPingAfter), Token: token, APIBase: dashAPIBase},
		runner:        &git.ExecRunner{Dir: RepoFlag()},
		remote:        cfg.Remote,
		baseBranch:    cfg.BaseBranch,
		reviewContext: cfg.GitHub.Dash.ReviewContext,
		warmCounts:    cfg.GitHub.Counts.WarmOnList,
	}
	env.memo = newDashMemo(env.runner)
	if env.remote == "" {
		env.remote = "origin"
	}
	scopeCtx, cancel := context.WithTimeout(ctx, dashReadTimeout)
	defer cancel()
	prefix, _, err := resolveGitHubScope(scopeCtx, cmd, args, *cfg, env.runner, env.client)
	if err != nil {
		return dashEnv{}, err
	}
	env.prefix = prefix
	return env, nil
}

// collectDash reads GitHub, then the local repository and the forecast for a
// repo: scope. A failed GitHub read is an error, never an empty snapshot.
func collectDash(ctx context.Context, env dashEnv) (dashSnapshot, error) {
	snap, _, err := collectDashRead(ctx, env, nil)
	return snap, err
}

// collectDashRead is collectDash that also returns what the snapshot was built
// from, for a screen that changes rows between two reads. When one of the two
// GitHub queries fails, its lists are those of prev, which can be nil.
func collectDashRead(ctx context.Context, env dashEnv, prev *dashInputs) (dashSnapshot, *dashInputs, error) {
	q := dashQuery(env.prefix)
	q.ReviewContext = env.reviewContext
	// The slow reads run next to the dashboard queries. A failure shows in
	// its own block and does not fail the snapshot.
	var parts []*dashPart
	var slow sync.WaitGroup
	slowCtx, stopSlow := context.WithCancel(ctx)
	defer stopSlow()
	if !env.deferSlow {
		parts = dashSlowParts(env, time.Now)
		for _, p := range parts {
			slow.Add(1)
			go func() {
				defer slow.Done()
				p.read(slowCtx)
			}()
		}
	}
	// The local reads that need no GitHub answer run while it is on its way.
	var local *dashMemoGen
	var loc dashLocal
	var locErr error
	var early sync.WaitGroup
	if q.Owner != "" && q.Repo != "" {
		memo := env.memo
		if memo == nil {
			memo = newDashMemo(env.runner)
		}
		local = memo.open(ctx, time.Now())
		early.Go(func() { loc, locErr = collectDashLocal(slowCtx, local, env.remote, nil) })
		// Its result is only kept in local, for the call that has the merged PRs.
		early.Go(func() { collectDashUnreleased(slowCtx, local, env.remote, env.baseBranch, nil) })
	}
	readCtx, cancel := context.WithTimeout(ctx, dashReadTimeout)
	defer cancel()
	res, err := env.client.Dashboard(readCtx, q)
	if err != nil {
		stopSlow()
		early.Wait()
		slow.Wait()
		return dashSnapshot{}, nil, fmt.Errorf("gk dash: %w", err)
	}
	early.Wait()
	in := dashInputs{Scope: env.prefix, Now: time.Now(), Res: res, ReviewContext: env.reviewContext}
	if res.PRErr == nil {
		in.PRsAt = in.Now
	}
	if res.IssueErr == nil {
		in.IssuesAt = in.Now
	}
	in.keepUnread(prev)
	if res.HasRepo {
		in.readLocal(ctx, env, local, loc, locErr)
		if env.warmCounts && res.PRErr == nil {
			warmGitHubCountFromList(ctx, env.runner, strings.TrimPrefix(env.prefix, "repo:"), true, res.RepoOpen.Total)
		}
	}
	snap := buildDashSnapshot(in)
	slow.Wait()
	for _, p := range parts {
		p.apply(&snap)
	}
	return snap, &in, nil
}

// readLocal fills the fields that come from the local repository, for the pull
// requests in in.Res. loc is the result of collectDashLocal.
func (in *dashInputs) readLocal(ctx context.Context, env dashEnv, local *dashMemoGen, loc dashLocal, locErr error) {
	in.Local, in.Forecast, in.Unreleased, in.Commits, in.LocalNotes = nil, nil, nil, nil, nil
	if locErr != nil {
		in.LocalNotes = []string{"local state: " + locErr.Error()}
		return
	}
	res := in.Res
	in.Local = &loc
	// An unknown release branch is a note of collectDashUnreleased.
	base, _ := dashReleaseBase(ctx, local, env.remote, env.baseBranch)
	var commitsErr error
	var reads sync.WaitGroup
	reads.Go(func() { loc.Behind = dashBaseBehinds(ctx, local, env.remote, dashBases(res)) })
	reads.Go(func() { in.Forecast = local.forecastConflicts(ctx, env.remote, forecastInputs(res)) })
	reads.Go(func() {
		in.Unreleased, in.LocalNotes = collectDashUnreleased(ctx, local, env.remote, base, res.RepoMerged.Items)
	})
	reads.Go(func() {
		in.Commits, commitsErr = localCommitSeries(ctx, local, env.remote, unreleasedBases(base, res.RepoMerged.Items), dashDayRanges(in.Now, dashActivityDays))
	})
	reads.Wait()
	if commitsErr != nil {
		in.LocalNotes = append(in.LocalNotes, "commit activity: "+commitsErr.Error())
	}
}

// rereadDashLocal reads the local repository again for the same GitHub data.
// It sends no request to GitHub.
func rereadDashLocal(ctx context.Context, env dashEnv, in dashInputs) dashInputs {
	memo := env.memo
	if memo == nil {
		memo = newDashMemo(env.runner)
	}
	local := memo.open(ctx, time.Now())
	loc, err := collectDashLocal(ctx, local, env.remote, nil)
	in.readLocal(ctx, env, local, loc, err)
	return in
}

// dashBases lists the base branches of the repository's open PRs.
func dashBases(res *ghapi.DashResult) []string {
	set := map[string]bool{}
	for _, p := range res.RepoOpen.Items {
		set[p.BaseRef] = true
	}
	out := make([]string, 0, len(set))
	for b := range set {
		if b != "" {
			out = append(out, b)
		}
	}
	sort.Strings(out)
	return out
}

// dashWidth is the terminal width, or 120 when stdout is not a terminal.
func dashWidth() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 20 {
		return w
	}
	return 120
}
