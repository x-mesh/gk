package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/gitstate"
)

// dashMemoMaxAge bounds the reuse when no stamped file moved. It covers what a
// stat cannot show, for example objects that arrived without a ref.
const dashMemoMaxAge = time.Minute

// dashMemo keeps the answers of the git reads of gk dash while the refs, the
// configs, and FETCH_HEAD are unchanged. The screen repeats about 30 of them on
// every refresh.
type dashMemo struct {
	runner *git.ExecRunner

	mu    sync.Mutex
	stamp string
	at    time.Time
	gen   *dashMemoGen
}

func newDashMemo(runner *git.ExecRunner) *dashMemo { return &dashMemo{runner: runner} }

// dashMemoGen is the answers of one repository state. It is a git.Runner for
// one read of the dashboard. A ref that moves during the read leaves the answers
// under the older stamp, so the next read drops them.
type dashMemoGen struct {
	runner *git.ExecRunner

	mu       sync.Mutex
	runs     map[string]dashMemoRun
	forecast map[string][]dashForecastGroup
}

type dashMemoRun struct {
	stdout, stderr []byte
	err            error
}

// open returns the answers that hold for the repository as it is now.
func (m *dashMemo) open(ctx context.Context, now time.Time) *dashMemoGen {
	stamp := dashRepoStamp(ctx, m.runner.Dir)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gen == nil || stamp == "" || stamp != m.stamp || now.Sub(m.at) >= dashMemoMaxAge {
		m.gen = &dashMemoGen{runner: m.runner, runs: map[string]dashMemoRun{}, forecast: map[string][]dashForecastGroup{}}
		m.stamp, m.at = stamp, now
	}
	return m.gen
}

// drop makes the next read ask git for everything. It is the manual refresh.
func (m *dashMemo) drop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gen = nil
}

// dashRepoStamp fingerprints the files that decide the answers. It is empty
// outside a repository.
func dashRepoStamp(ctx context.Context, dir string) string {
	if dir == "" {
		dir, _ = os.Getwd()
	}
	common, gitDir, err := gitstate.Dirs(ctx, dir)
	if err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(repoListingStamp(common))
	stampRefTree(&b, filepath.Join(common, "refs", "tags"))
	b.WriteString(contentStamp(filepath.Join(gitDir, "HEAD")))
	b.WriteByte(0)
	for _, p := range []string{filepath.Join(gitDir, "FETCH_HEAD"), filepath.Join(common, "FETCH_HEAD"), filepath.Join(common, "shallow")} {
		b.WriteString(fileStamp(p))
		b.WriteByte(0)
	}
	return b.String()
}

// dashMemoable reports whether the stamp covers what the command reads. git
// status is not here: it reads the working tree.
func dashMemoable(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "for-each-ref", "rev-parse", "rev-list", "merge-base", "symbolic-ref", "show-ref", "describe", "log":
		return true
	case "worktree":
		return len(args) > 1 && args[1] == "list"
	}
	return false
}

func (g *dashMemoGen) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	if !dashMemoable(args) {
		return g.runner.Run(ctx, args...)
	}
	key := strings.Join(args, "\x00")
	g.mu.Lock()
	r, ok := g.runs[key]
	g.mu.Unlock()
	if ok {
		return r.stdout, r.stderr, r.err
	}
	r.stdout, r.stderr, r.err = g.runner.Run(ctx, args...)
	// Exit code 1 is an answer: no such ref, no merge base. symbolic-ref says
	// it with 128. Any other failure can be a canceled read, so the next refresh
	// asks again.
	if r.err == nil || git.IsExitCode(r.err, 1) || (args[0] == "symbolic-ref" && git.IsExitCode(r.err, 128)) {
		g.mu.Lock()
		g.runs[key] = r
		g.mu.Unlock()
	}
	return r.stdout, r.stderr, r.err
}

// forecastConflicts is forecastPRConflicts, kept while the repository and the
// PRs are the same. A forecast that ran out of time or failed is not kept.
func (g *dashMemoGen) forecastConflicts(ctx context.Context, remote string, prs []dashForecastPR) []dashForecastGroup {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\x00", remote)
	for _, p := range prs {
		fmt.Fprintf(&b, "%d\x00%s\x00%s\x00%d\x00", p.Number, p.HeadOID, p.Base, p.UpdatedAt.UnixNano())
	}
	key := b.String()
	g.mu.Lock()
	groups, ok := g.forecast[key]
	g.mu.Unlock()
	if ok {
		return groups
	}
	groups = forecastPRConflicts(ctx, g.runner, remote, prs, dashForecastLimit, dashForecastBudget)
	if ctx.Err() == nil && forecastSettled(groups) {
		g.mu.Lock()
		g.forecast[key] = groups
		g.mu.Unlock()
	}
	return groups
}

// forecastSettled reports whether only a change of the repository or of the PRs
// can change the forecast. A missing commit is settled: a fetch moves the stamp.
func forecastSettled(groups []dashForecastGroup) bool {
	for _, g := range groups {
		if g.Uncomputed > 0 {
			return false
		}
		for _, u := range g.Unknown {
			if u.Reason != dashReasonNoHead && u.Reason != dashReasonNoBase {
				return false
			}
		}
	}
	return true
}
