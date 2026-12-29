package cli

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	ghapi "github.com/x-mesh/gk/internal/github"
)

// The screen of an org or a repository asks GitHub for changes between two full
// reads. One ask is a conditional request for the issue feed of the scope, which GitHub answers
// with 304 and no rate-limit cost while nothing changed, and on every second
// ask one more for the checks of a pull request head. What changed is then
// read directly (DashItems), which costs 1 GraphQL point and does not wait for
// the search index.
const (
	dashProbeDefault = time.Second
	dashProbeMin     = time.Second
	// dashProbeMax is how far rate limits can stretch the probe period.
	dashProbeMax = 16 * time.Second
	// dashLiveInterval is the period of the full read while the probe works.
	// The probe shows the changes, so the full read only corrects what the
	// probe cannot see: 180 points an hour, where 15 s cost 720.
	dashLiveInterval = time.Minute
	// dashReconcileDelay is how long the full read waits after a change that
	// the probe cannot place, such as a new mention, for the search index.
	dashReconcileDelay = 3 * time.Second
	// dashRecentAge is how long a direct read stands in for a search that may
	// not have the change yet.
	dashRecentAge = time.Minute
	// dashHeadNew is how long a head with no checks counts as in progress:
	// CI starts some seconds after a push.
	dashHeadNew = 2 * time.Minute
	// dashHeadSweep bounds the requests in flight when many heads are new.
	dashHeadSweep    = 4
	dashProbeTimeout = 10 * time.Second
	// The direct reads have a budget, so that an org with a change every
	// second does not use up the token: dashDirectBurst reads at once, and one
	// more every dashDirectEvery, which is at most 370 points in an hour. A
	// change past the budget waits for the full read.
	dashDirectBurst = 10
	dashDirectEvery = 10 * time.Second
	// dashProbeFailLimit is the failed probes in a row after which the full
	// read goes back to its plain interval.
	dashProbeFailLimit = 3
)

type dashProbeTickMsg struct{ gen int }

// dashProbeMsg is the end of one probe. items is nil when nothing changed.
// needFull says that something changed that items does not show. slow says
// that GitHub rate-limited the conditional requests of the probe itself.
type dashProbeMsg struct {
	items    *ghapi.DashItemsResult
	at       time.Time // when the direct read started
	needFull bool
	slow     bool
	err      error
}

// dashRecent is a direct read that a later full read may not show yet.
type dashRecent struct {
	at    time.Time
	items *ghapi.DashItemsResult
}

// dashWatch is what the screen shows, as one probe needs it.
type dashWatch struct {
	shown map[string]bool // row keys of the pull requests and issues in the lists
	heads []dashWatchHead
	// counts says that the screen counts open items that it does not list, as
	// a repository does: one that closes then changes a count.
	counts bool
}

type dashWatchHead struct {
	key, repo, sha, nodeID string
	active                 bool
}

type dashHead struct {
	checks ghapi.HeadChecks
	nodeID string
	active bool
	asked  time.Time
	err    error // of the last ask; nil when it worked
}

// dashLive holds what the probes of one screen remember. One probe runs at a
// time, and only that probe uses the fields below now.
type dashLive struct {
	client        *ghapi.Client
	feed          *ghapi.IssueFeed
	reviewContext string
	now           func() time.Time

	seen   map[string]time.Time // the update time of each item on the feed's page
	primed bool                 // the feed was read once: what follows is a change
	heads  map[string]*dashHead // by row key
	turn   int

	// A feed that fails is asked less and less often, up to dashProbeMax, and
	// the probes in between report feedErr.
	feedErr   error
	feedFails int
	feedAfter time.Time

	// credit is the direct reads left in the budget as of creditAt.
	credit   float64
	creditAt time.Time
}

// probe asks the feed and the due heads, and reads what changed. Its error
// is a rate limit, a missing feed, or else the failure of the feed, of the
// checks of a head, or of the direct read. The feed and the heads report
// their failure again on each probe until they work, so the screen can count
// the failed probes in a row.
func (l *dashLive) probe(ctx context.Context, w dashWatch) dashProbeMsg {
	// Without a deadline, a connection that hangs would end the probes.
	ctx, cancel := context.WithTimeout(ctx, dashProbeTimeout)
	defer cancel()
	var feedIDs, headIDs []string
	var msg dashProbeMsg
	var feedErr, headErr error
	var wg sync.WaitGroup
	wg.Go(func() { feedIDs, msg.needFull, feedErr = l.pollFeed(ctx, w) })
	wg.Go(func() { headIDs, headErr = l.pollHeads(ctx, w.heads) })
	wg.Wait()
	ids := feedIDs
	for _, id := range headIDs {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	var rl *ghapi.RateLimitError
	switch {
	case errors.As(feedErr, &rl), errors.As(headErr, &rl):
		// The ETags moved on, so the changes found are due to a full read.
		msg.err, msg.slow, msg.needFull = rl, true, msg.needFull || len(ids) > 0
		return msg
	case feedErr != nil:
		msg.err = feedErr
	default:
		msg.err = headErr
	}
	if len(ids) == 0 {
		return msg
	}
	if !l.spend() {
		msg.needFull = true
		return msg
	}
	msg.at = l.now()
	items, err := l.client.DashItems(ctx, ids, l.reviewContext)
	if err != nil {
		if errors.As(err, &rl) || msg.err == nil {
			msg.err = err
		}
		msg.needFull = true
		return msg
	}
	msg.items = items
	// An item that GitHub did not return is gone or moved: only a full read
	// drops its row.
	if len(items.PRs)+len(items.Issues) < len(ids) {
		msg.needFull = true
	}
	return msg
}

// spend takes one direct read from the budget.
func (l *dashLive) spend() bool {
	now := l.now()
	if l.creditAt.IsZero() {
		l.credit = dashDirectBurst
	} else {
		l.credit = min(dashDirectBurst, l.credit+float64(now.Sub(l.creditAt))/float64(dashDirectEvery))
	}
	l.creditAt = now
	if l.credit < 1 {
		return false
	}
	l.credit--
	return true
}

// pollFeed returns the node IDs of the items that changed since the last
// poll. A closed item that the screen does not show changes no row, so it is
// left out. It needs a full read when the screen counts such items.
func (l *dashLive) pollFeed(ctx context.Context, w dashWatch) (ids []string, needFull bool, err error) {
	if l.now().Before(l.feedAfter) {
		return nil, false, l.feedErr
	}
	items, changed, err := l.feed.Poll(ctx)
	var rl *ghapi.RateLimitError
	if err != nil && !errors.As(err, &rl) && !errors.Is(err, ghapi.ErrNoIssueFeed) {
		l.feedFails++
		l.feedErr, l.feedAfter = err, l.now().Add(min(time.Second<<min(l.feedFails, 8), dashProbeMax))
		return nil, false, err
	}
	l.feedFails, l.feedErr, l.feedAfter = 0, nil, time.Time{}
	if err != nil || !changed {
		return nil, false, err
	}
	seen := make(map[string]time.Time, len(items))
	for _, it := range items {
		k := rowKey(it.Repo, it.Number)
		seen[k] = it.UpdatedAt
		if !l.primed || !it.UpdatedAt.After(l.seen[k]) {
			continue
		}
		if !it.Open && !w.shown[k] {
			needFull = needFull || w.counts
			continue
		}
		if it.NodeID == "" {
			needFull = true
			continue
		}
		ids = append(ids, it.NodeID)
	}
	l.seen, l.primed = seen, true
	return ids, needFull, nil
}

// pollHeads asks every head that is new to the probe, or else, on every
// second probe, one head: of those with checks in progress the one that was
// asked longest ago, and with none in progress the one of all that was asked
// longest ago. So a probe sends two conditional requests a second at most, and
// a head with checks in progress waits for no settled one. While that leaves a
// head unasked for longer than the plain interval, the screen reads in full
// at that interval (dashTUI.headsCovered).
//
// It returns the node IDs of the pull requests whose checks changed. A new
// head counts as changed: its checks may have moved since the read that showed
// it. The error is a rate limit, or else the failure of a head on the screen,
// which stays until that head is asked again and answers.
func (l *dashLive) pollHeads(ctx context.Context, heads []dashWatchHead) ([]string, error) {
	now := l.now()
	next := make(map[string]*dashHead, len(heads))
	var ask []*dashHead
	var turn *dashHead
	for _, h := range heads {
		st := l.heads[h.key]
		switch {
		case st == nil || st.checks.SHA != h.sha:
			st = &dashHead{checks: ghapi.HeadChecks{Repo: h.repo, SHA: h.sha}}
			ask = append(ask, st)
		case turn == nil || (h.active && !turn.active) || (h.active == turn.active && st.asked.Before(turn.asked)):
			turn = st
		}
		st.nodeID, st.active = h.nodeID, h.active
		next[h.key] = st
	}
	l.heads = next
	l.turn++
	if len(ask) == 0 && turn != nil && l.turn%2 == 0 {
		ask = []*dashHead{turn}
	}

	var mu sync.Mutex
	var ids []string
	var limit *ghapi.RateLimitError
	var wg sync.WaitGroup
	slots := make(chan struct{}, dashHeadSweep)
	for _, st := range ask {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			changed, err := l.client.ChecksChanged(ctx, &st.checks)
			mu.Lock()
			defer mu.Unlock()
			st.asked = now
			var rl *ghapi.RateLimitError
			if errors.As(err, &rl) {
				limit = rl
			} else {
				st.err = err
			}
			if changed {
				ids = append(ids, st.nodeID)
			}
		})
	}
	wg.Wait()
	if limit != nil {
		return ids, limit
	}
	for _, h := range heads {
		if err := next[h.key].err; err != nil {
			return ids, err
		}
	}
	return ids, nil
}

// dashWatchOf lists what a screen built from res shows.
func dashWatchOf(res *ghapi.DashResult, now time.Time) dashWatch {
	w := dashWatch{shown: map[string]bool{}, counts: res.HasRepo}
	for _, l := range []ghapi.DashPRList{res.MyPRs, res.ReviewPRs, res.OtherPRs, res.RepoOpen} {
		for _, p := range l.Items {
			k := rowKey(p.Repo, p.Number)
			if w.shown[k] {
				continue
			}
			w.shown[k] = true
			if p.NodeID == "" || p.HeadOID == "" {
				continue
			}
			active := p.Rollup == "PENDING" || p.Rollup == "EXPECTED" || (p.Rollup == "" && now.Sub(p.UpdatedAt) < dashHeadNew)
			w.heads = append(w.heads, dashWatchHead{key: k, repo: p.Repo, sha: p.HeadOID, nodeID: p.NodeID, active: active})
		}
	}
	for _, l := range []ghapi.DashIssueList{res.Assigned, res.Mentioned, res.Authored, res.Unassigned} {
		for _, is := range l.Items {
			w.shown[rowKey(is.Repo, is.Number)] = true
		}
	}
	return w
}

// applyDashItems returns in with each item of a direct read in the lists that
// a full read would have it in. known is false when a full read
// has to place an item: only the search knows whether an issue mentions the
// viewer, and whether a team that is asked for a review has the viewer in it.
//
// With replace, the item is newer than the lists and its content wins. Without
// it the lists come from a read that started after the item was read, so their
// content stays and only the place of the item is corrected: the search index
// can trail the change that the item shows.
func applyDashItems(in dashInputs, items *ghapi.DashItemsResult, replace bool) (out dashInputs, known bool) {
	res := *in.Res
	viewer := items.Viewer
	if viewer == "" {
		viewer = res.Viewer
	}
	known = true
	if res.PRErr == nil {
		res.MyPRs.Items, res.ReviewPRs.Items, res.OtherPRs.Items = slices.Clone(res.MyPRs.Items), slices.Clone(res.ReviewPRs.Items), slices.Clone(res.OtherPRs.Items)
		res.RepoOpen.Items, res.RepoMerged.Items = slices.Clone(res.RepoOpen.Items), slices.Clone(res.RepoMerged.Items)
		for _, pr := range items.PRs {
			if !applyDashPR(&res, pr, viewer, replace) {
				known = false
			}
			if res.HasRepo && !applyDashRepoPR(&res, pr, replace) {
				known = false
			}
		}
	}
	if res.IssueErr == nil {
		res.Assigned.Items, res.Mentioned.Items, res.Authored.Items = slices.Clone(res.Assigned.Items), slices.Clone(res.Mentioned.Items), slices.Clone(res.Authored.Items)
		res.Unassigned.Items = slices.Clone(res.Unassigned.Items)
		for _, is := range items.Issues {
			if !applyDashIssue(&res, is, viewer, replace) {
				known = false
			}
		}
	}
	in.Res = &res
	return in, known
}

// applyDashPR puts pr in the one search list that holds it: mine by the author,
// review by a request to the viewer, others for the rest, and none when it is
// not open. A repository has no others list: applyDashRepoPR does that part. It
// returns false when only a full read can place pr:
//   - A team is asked for a review of a pull request of another author. The
//     pull request then stays in the review list if the search put it there,
//     and is in the others if not.
//   - The list for pr holds one page of more, in the order of the search. The
//     pull request then stays where it is.
func applyDashPR(res *ghapi.DashResult, pr ghapi.DashPR, viewer string, replace bool) (known bool) {
	var from *ghapi.DashPRList
	at := -1
	for _, l := range []*ghapi.DashPRList{&res.MyPRs, &res.ReviewPRs, &res.OtherPRs} {
		if i := slices.IndexFunc(l.Items, func(p ghapi.DashPR) bool { return p.Repo == pr.Repo && p.Number == pr.Number }); i >= 0 {
			from, at = l, i
			break
		}
	}
	node := pr
	if from != nil && !replace {
		// A newer state than the item is on its way from the probe.
		if from.Items[at].UpdatedAt.After(pr.UpdatedAt) {
			return true
		}
		node = from.Items[at]
	}
	var to *ghapi.DashPRList
	known = true
	if pr.State == "OPEN" {
		switch {
		case viewer != "" && pr.Author == viewer:
			to = &res.MyPRs
		case viewer != "" && slices.Contains(pr.ReviewRequested, viewer):
			to = &res.ReviewPRs
		case pr.TeamReview:
			known = false
			if to = &res.OtherPRs; from == &res.ReviewPRs {
				to = from
			}
		default:
			to = &res.OtherPRs
		}
		if res.HasRepo && to == &res.OtherPRs {
			to = nil
		}
	}
	if from == to {
		if from != nil {
			from.Items[at] = node
		}
		return known
	}
	if to != nil && to.Total > len(to.Items) {
		if from != nil {
			from.Items[at] = node
		}
		return false
	}
	if from != nil {
		from.Items = slices.Delete(from.Items, at, at+1)
		from.Total = max(from.Total-1, len(from.Items))
	}
	if to != nil {
		to.Total++
		to.Items = slices.Insert(to.Items, 0, node)
	}
	return known
}

// applyDashRepoPR puts pr in the open or the merged pull requests of a
// repository. It returns false when only a full read can tell the count or the
// rows of the open ones: they are one page of more, and pr joins or leaves it.
//
// Without replace, the lists come from a later read that did not use the search
// index, so pr only leaves the open ones, in case that read was behind.
func applyDashRepoPR(res *ghapi.DashResult, pr ghapi.DashPR, replace bool) (known bool) {
	same := func(p ghapi.DashPR) bool { return p.Repo == pr.Repo && p.Number == pr.Number }
	open, merged := &res.RepoOpen, &res.RepoMerged
	i := slices.IndexFunc(open.Items, same)
	if !replace && i >= 0 && open.Items[i].UpdatedAt.After(pr.UpdatedAt) {
		return true
	}
	more := open.Total > len(open.Items)
	if pr.State == "OPEN" {
		switch {
		case !replace:
		case i >= 0:
			open.Items[i] = pr
		case more:
			return false
		default:
			open.Total++
			open.Items = slices.Insert(open.Items, 0, pr)
		}
		return true
	}
	if i >= 0 {
		open.Items = slices.Delete(open.Items, i, i+1)
		open.Total = max(open.Total-1, len(open.Items))
	}
	if pr.State == "MERGED" {
		// A full read leaves out the checks of a merged pull request.
		pr.NodeID, pr.Rollup, pr.Checks, pr.ChecksTotal, pr.ReviewStatus = "", "", nil, 0, nil
		if j := slices.IndexFunc(merged.Items, same); j < 0 {
			merged.Total++
			merged.Items = slices.Insert(merged.Items, 0, pr)
		} else if replace {
			merged.Items[j] = pr
		}
	}
	return !more
}

// applyDashIssue puts is in the lists of the screen: assigned, authored, and
// for a repository unassigned by what the issue says, and mentioned only when
// the search listed it there. It returns false for an open issue: the change
// may have added a mention of the user or removed one, and only the search
// finds that. It adds no row to a list that holds one page of more, and returns
// false when an issue leaves such a list of a repository.
func applyDashIssue(res *ghapi.DashResult, is ghapi.DashIssue, viewer string, replace bool) bool {
	same := func(o ghapi.DashIssue) bool { return o.Repo == is.Repo && o.Number == is.Number }
	lists := []*ghapi.DashIssueList{&res.Assigned, &res.Mentioned, &res.Authored, &res.Unassigned}
	if !replace {
		for _, l := range lists {
			if i := slices.IndexFunc(l.Items, same); i >= 0 && l.Items[i].UpdatedAt.After(is.UpdatedAt) {
				return true
			}
		}
	}
	open := is.State == "OPEN"
	more := res.Unassigned.Total > len(res.Unassigned.Items)
	listed := slices.ContainsFunc(lists, func(l *ghapi.DashIssueList) bool { return slices.ContainsFunc(l.Items, same) })
	if res.HasRepo && replace && !open && listed {
		res.RepoIssues = max(res.RepoIssues-1, 0)
	}
	for _, b := range []struct {
		list *ghapi.DashIssueList
		// member is whether the issue belongs in the list. sure is false for
		// the mentioned list, where it stays only if the search put it there.
		member, sure bool
	}{
		{&res.Assigned, open && viewer != "" && slices.Contains(is.Assigned, viewer), true},
		{&res.Mentioned, open, false},
		{&res.Authored, open && viewer != "" && is.Author == viewer, true},
		{&res.Unassigned, res.HasRepo && open && len(is.Assigned) == 0, true},
	} {
		i := slices.IndexFunc(b.list.Items, same)
		switch {
		case i >= 0 && b.member:
			if replace {
				b.list.Items[i] = is
			}
		case i >= 0:
			b.list.Items = slices.Delete(b.list.Items, i, i+1)
			b.list.Total = max(b.list.Total-1, len(b.list.Items))
		case b.member && b.sure && b.list.Total <= len(b.list.Items):
			b.list.Total++
			b.list.Items = slices.Insert(b.list.Items, 0, is)
		}
	}
	return !open && !more
}
