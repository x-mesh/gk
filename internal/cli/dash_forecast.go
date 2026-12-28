package cli

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/x-mesh/gk/internal/git"
)

// Forecast bounds. A pair costs one merge-tree of about 14 ms, and N PRs make
// N(N-1)/2 pairs, so the PRs of one base and the whole run are capped.
const (
	dashForecastLimit  = 20
	dashForecastBudget = 10 * time.Second
)

// dashForecastWorkers is how many merges of one forecast run at once. One
// at a time, the 190 pairs of 20 PRs took 3.2 s before the first screen. The
// cap leaves cores to the screen and to the agents that the dashboard
// watches.
var dashForecastWorkers = min(runtime.GOMAXPROCS(0), 8)

// forEach calls fn for 0..n-1 on up to workers goroutines and returns when
// all calls are done.
func forEach(n, workers int, fn func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, n) {
		wg.Go(func() {
			for i := range next {
				fn(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

// forecastTemps makes the temporary commit of base + a for each PR a once,
// also when pairs with a run at the same time.
type forecastTemps struct {
	mu sync.Mutex
	m  map[int]*forecastTemp
}

type forecastTemp struct {
	once sync.Once
	oid  string
	err  error
}

func (t *forecastTemps) get(number int, build func() (string, error)) (string, error) {
	t.mu.Lock()
	if t.m == nil {
		t.m = map[int]*forecastTemp{}
	}
	e, ok := t.m[number]
	if !ok {
		e = &forecastTemp{}
		t.m[number] = e
	}
	t.mu.Unlock()
	e.once.Do(func() { e.oid, e.err = build() })
	return e.oid, e.err
}

// oid returns the temporary commit made for a PR, or "".
func (t *forecastTemps) oid(number int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.m[number]; ok {
		return e.oid
	}
	return ""
}

// dashForecastEnv fixes the identity and date of the temporary commits, so
// they need no user config and the same inputs give the same OID.
var dashForecastEnv = []string{
	"GIT_AUTHOR_NAME=gk dash", "GIT_AUTHOR_EMAIL=gk-dash@localhost", "GIT_AUTHOR_DATE=2000-01-01T00:00:00Z",
	"GIT_COMMITTER_NAME=gk dash", "GIT_COMMITTER_EMAIL=gk-dash@localhost", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z",
}

type dashForecastPR struct {
	Number    int
	HeadOID   string
	Base      string
	UpdatedAt time.Time
}

type dashBaseConflict struct {
	Number int
	Files  []string
}

type dashPairConflict struct {
	A, B  int
	Files []string
}

// dashForecastUnknown is a PR (B is 0) or a pair the forecast could not
// compute. It is never reported as clean.
type dashForecastUnknown struct {
	A, B   int
	Reason string
}

const (
	dashReasonNoHead = "head not found: run gk dash --fetch"
	dashReasonNoBase = "base not found"
)

type dashForecastGroup struct {
	Base          string
	Total         int
	Considered    int
	Clean         []int // PRs that merged with the base without conflicts
	BaseConflicts []dashBaseConflict
	Pairs         []dashPairConflict
	Unknown       []dashForecastUnknown
	Uncomputed    int    // pairs left when the time budget ran out
	Note          string // why pairs were skipped for the whole group
}

// dashForecastMemo keeps pair results for the life of the process, so a
// refresh of gk dash does not merge the same commits again. It is cleared at
// dashForecastMemoMax entries, so a long --watch with changing heads stays
// bounded.
const dashForecastMemoMax = 4096

var dashForecastMemo = struct {
	sync.Mutex
	m map[string]dashPairResult
}{m: map[string]dashPairResult{}}

type dashPairResult struct {
	files []string
	err   error
}

// forecastPRConflicts merges each PR with its base and then each pair of PRs
// of the same base, with git merge-tree. It reads <remote>/<base> as the base
// and writes only objects: no ref, index, or worktree changes.
func forecastPRConflicts(ctx context.Context, r *git.ExecRunner, remote string, prs []dashForecastPR, limit int, budget time.Duration) []dashForecastGroup {
	byBase := map[string][]dashForecastPR{}
	var bases []string
	for _, p := range prs {
		if _, ok := byBase[p.Base]; !ok {
			bases = append(bases, p.Base)
		}
		byBase[p.Base] = append(byBase[p.Base], p)
	}
	sort.Strings(bases)
	// The setup is not forecast work, so it runs before the budget starts.
	scratch, cleanup, setupErr := dashScratchObjects(ctx, r)
	defer cleanup()
	deadline := time.Now().Add(budget)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var commitRunner *git.ExecRunner
	if setupErr == nil {
		commitRunner = &git.ExecRunner{Dir: r.Dir, ExtraEnv: append(append([]string(nil), scratch.ExtraEnv...), dashForecastEnv...)}
	}

	var groups []dashForecastGroup
	for _, base := range bases {
		list := byBase[base]
		sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
		g := dashForecastGroup{Base: base, Total: len(list)}
		if len(list) > limit {
			list = list[:limit]
		}
		g.Considered = len(list)
		if setupErr != nil {
			for _, p := range list {
				g.Unknown = append(g.Unknown, dashForecastUnknown{A: p.Number, Reason: setupErr.Error()})
			}
			groups = append(groups, g)
			continue
		}
		groups = append(groups, forecastGroup(ctx, scratch, commitRunner, remote, g, list))
	}
	return groups
}

// dashScratchObjects returns a runner that reads the repository's objects but
// writes new ones to a temporary directory, and a cleanup that removes it.
// merge-tree and commit-tree write the merged trees and the temporary commits;
// without this every refresh with new PR heads would leave unreachable objects
// in the repository until git gc prunes them.
func dashScratchObjects(ctx context.Context, r *git.ExecRunner) (*git.ExecRunner, func(), error) {
	out, stderr, err := r.Run(ctx, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, func() {}, fmt.Errorf("forecast skipped: %w", dashGitErr("rev-parse", stderr, err))
	}
	dir, err := os.MkdirTemp("", "gk-dash-objects-*")
	if err != nil {
		return nil, func() {}, fmt.Errorf("forecast skipped: %w", err)
	}
	env := append(append([]string(nil), r.ExtraEnv...),
		"GIT_OBJECT_DIRECTORY="+dir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+dashQuoteAlternate(strings.TrimSpace(string(out))))
	return &git.ExecRunner{Dir: r.Dir, ExtraEnv: env}, func() { _ = os.RemoveAll(dir) }, nil
}

func forecastGroup(ctx context.Context, r, commitRunner *git.ExecRunner, remote string, g dashForecastGroup, list []dashForecastPR) dashForecastGroup {
	baseOID, ok := dashRevParse(ctx, r, "refs/remotes/"+remote+"/"+g.Base+"^{commit}")
	if ctx.Err() != nil {
		// A git call cut off by the deadline fails like a missing ref.
		for _, p := range list {
			g.Unknown = append(g.Unknown, dashForecastUnknown{A: p.Number, Reason: "time limit"})
		}
		return g
	}
	if !ok {
		g.Note = fmt.Sprintf("%s/%s not found locally: run gk dash --fetch", remote, g.Base)
		for _, p := range list {
			g.Unknown = append(g.Unknown, dashForecastUnknown{A: p.Number, Reason: dashReasonNoBase})
		}
		return g
	}

	type cleanPR struct {
		pr   dashForecastPR
		tree string
	}
	// Each PR is merged with the base on its own, so the merges run at once
	// and their outcomes are read back in list order.
	type prOutcome struct {
		unknown  string // the reason the PR could not be merged, or ""
		conflict []string
		tree     string
	}
	outcomes := make([]prOutcome, len(list))
	forEach(len(list), dashForecastWorkers, func(i int) {
		p := list[i]
		if ctx.Err() != nil {
			outcomes[i].unknown = "time limit"
			return
		}
		// A git call cut off by the deadline fails like a missing object, so
		// the deadline is checked before a failure is read as one.
		if _, ok := dashRevParse(ctx, r, p.HeadOID+"^{commit}"); !ok || p.HeadOID == "" {
			outcomes[i].unknown = dashReasonNoHead
			if ctx.Err() != nil {
				outcomes[i].unknown = "time limit"
			}
			return
		}
		mb, ok := dashMergeBase(ctx, r, baseOID, p.HeadOID)
		if !ok {
			outcomes[i].unknown = "no merge base with " + g.Base
			if ctx.Err() != nil {
				outcomes[i].unknown = "time limit"
			}
			return
		}
		scan, err := scanMergeConflictsTree(ctx, r, mb, baseOID, p.HeadOID)
		switch {
		case err != nil:
			outcomes[i].unknown = err.Error()
		case len(scan.conflicts) > 0:
			outcomes[i].conflict = scan.conflicts
		default:
			outcomes[i].tree = scan.treeOID
		}
	})
	var clean []cleanPR
	for i, p := range list {
		switch o := outcomes[i]; {
		case o.unknown != "":
			g.Unknown = append(g.Unknown, dashForecastUnknown{A: p.Number, Reason: o.unknown})
		case len(o.conflict) > 0:
			g.BaseConflicts = append(g.BaseConflicts, dashBaseConflict{Number: p.Number, Files: o.conflict})
		default:
			g.Clean = append(g.Clean, p.Number)
			clean = append(clean, cleanPR{pr: p, tree: o.tree})
		}
	}
	for _, c := range clean {
		if c.tree == "" {
			// git before 2.40 writes no result tree, so there is nothing to
			// merge the second PR into. The PR-to-base forecast stays.
			g.Note = "git 2.40 or later is needed to forecast conflicts between PRs"
			return g
		}
	}

	type pair struct{ a, b cleanPR }
	var pairs []pair
	for i := 0; i < len(clean); i++ {
		for j := i + 1; j < len(clean); j++ {
			pairs = append(pairs, pair{clean[i], clean[j]})
		}
	}
	type pairOutcome struct {
		res        dashPairResult
		uncomputed bool
	}
	results := make([]pairOutcome, len(pairs))
	temps := &forecastTemps{}
	forEach(len(pairs), dashForecastWorkers, func(i int) {
		if ctx.Err() != nil {
			results[i].uncomputed = true
			return
		}
		pr := pairs[i]
		res := forecastPair(ctx, r, commitRunner, temps, baseOID, pr.a.pr, pr.a.tree, pr.b.pr)
		results[i] = pairOutcome{res: res, uncomputed: res.err != nil && ctx.Err() != nil}
	})
	for i, pr := range pairs {
		switch o := results[i]; {
		case o.uncomputed:
			g.Uncomputed++
		case o.res.err != nil:
			g.Unknown = append(g.Unknown, dashForecastUnknown{A: pr.a.pr.Number, B: pr.b.pr.Number, Reason: o.res.err.Error()})
		case len(o.res.files) > 0:
			g.Pairs = append(g.Pairs, dashPairConflict{A: pr.a.pr.Number, B: pr.b.pr.Number, Files: o.res.files})
		}
	}
	return g
}

// forecastPair merges b into a temporary commit of base + a. The merge base
// is that of b and the merge of base and a, so a PR stacked on a, whose head
// already contains a, does not conflict with a's own changes.
func forecastPair(ctx context.Context, r, commitRunner *git.ExecRunner, temps *forecastTemps, baseOID string, a dashForecastPR, aTree string, b dashForecastPR) dashPairResult {
	key := baseOID + " " + a.HeadOID + " " + b.HeadOID
	dashForecastMemo.Lock()
	if res, ok := dashForecastMemo.m[key]; ok {
		dashForecastMemo.Unlock()
		return res
	}
	dashForecastMemo.Unlock()

	tmp, err := temps.get(a.Number, func() (string, error) {
		out, stderr, err := commitRunner.Run(ctx, "commit-tree", aTree, "-p", baseOID, "-p", a.HeadOID, "-m", "gk dash forecast")
		if err != nil {
			return "", dashGitErr("commit-tree", stderr, err)
		}
		return strings.TrimSpace(string(out)), nil
	})
	if err != nil {
		return dashPairResult{err: err}
	}
	mb, ok := dashMergeBase(ctx, r, b.HeadOID, tmp)
	if !ok {
		return dashPairResult{err: fmt.Errorf("no merge base of #%d", b.Number)}
	}
	scan, err := scanMergeConflictsTree(ctx, r, mb, tmp, b.HeadOID)
	res := dashPairResult{files: scan.conflicts, err: err}
	if err == nil {
		dashForecastMemo.Lock()
		if len(dashForecastMemo.m) >= dashForecastMemoMax {
			dashForecastMemo.m = map[string]dashPairResult{}
		}
		dashForecastMemo.m[key] = res
		dashForecastMemo.Unlock()
	}
	return res
}

func dashRevParse(ctx context.Context, r git.Runner, rev string) (string, bool) {
	out, _, err := r.Run(ctx, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func dashMergeBase(ctx context.Context, r git.Runner, a, b string) (string, bool) {
	out, _, err := r.Run(ctx, "merge-base", a, b)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func dashGitErr(cmd string, stderr []byte, err error) error {
	if msg := strings.TrimSpace(string(stderr)); msg != "" {
		return fmt.Errorf("%s: %s", cmd, msg)
	}
	return fmt.Errorf("%s: %w", cmd, err)
}

// dashQuoteAlternate quotes path for GIT_ALTERNATE_OBJECT_DIRECTORIES. Git
// splits that variable on ':', so a repository path with a colon would become
// two paths; an entry in double quotes is read as one C-style quoted path.
func dashQuoteAlternate(path string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	return `"` + r.Replace(path) + `"`
}
