package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
)

var liveT0 = time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)

func livePR(n int, author string) ghapi.DashPR {
	return ghapi.DashPR{
		NodeID: "PR_" + strconv.Itoa(n), Number: n, Repo: "o/r", Title: "pr " + strconv.Itoa(n), State: "OPEN",
		Author: author, HeadOID: "sha" + strconv.Itoa(n), Rollup: "SUCCESS", UpdatedAt: liveT0,
	}
}

func liveIssue(n int, author string, assigned ...string) ghapi.DashIssue {
	return ghapi.DashIssue{Number: n, Repo: "o/r", Title: "issue " + strconv.Itoa(n), State: "OPEN", Author: author, Assigned: assigned, UpdatedAt: liveT0}
}

func prNumbers(l ghapi.DashPRList) []int {
	out := []int{}
	for _, p := range l.Items {
		out = append(out, p.Number)
	}
	return out
}

func issueNumbers(l ghapi.DashIssueList) []int {
	out := []int{}
	for _, is := range l.Items {
		out = append(out, is.Number)
	}
	return out
}

func TestApplyDashItems_PullRequests(t *testing.T) {
	base := ghapi.DashResult{
		Viewer:   "me",
		MyPRs:    ghapi.DashPRList{Total: 1, Items: []ghapi.DashPR{livePR(1, "me")}},
		OtherPRs: ghapi.DashPRList{Total: 1, Items: []ghapi.DashPR{livePR(2, "you")}},
	}
	applyKnown := func(res ghapi.DashResult, replace bool, prs ...ghapi.DashPR) (*ghapi.DashResult, bool) {
		out, known := applyDashItems(dashInputs{Res: &res}, &ghapi.DashItemsResult{Viewer: "me", PRs: prs}, replace)
		return out.Res, known
	}
	apply := func(res ghapi.DashResult, replace bool, prs ...ghapi.DashPR) *ghapi.DashResult {
		t.Helper()
		out, known := applyKnown(res, replace, prs...)
		if !known {
			t.Error("a pull request with no team request needs no full read")
		}
		return out
	}
	check := func(name string, res *ghapi.DashResult, mine, review, others []int, totals [3]int) {
		t.Helper()
		if got := prNumbers(res.MyPRs); !slices.Equal(got, mine) {
			t.Errorf("%s: mine = %v, want %v", name, got, mine)
		}
		if got := prNumbers(res.ReviewPRs); !slices.Equal(got, review) {
			t.Errorf("%s: review = %v, want %v", name, got, review)
		}
		if got := prNumbers(res.OtherPRs); !slices.Equal(got, others) {
			t.Errorf("%s: others = %v, want %v", name, got, others)
		}
		if got := [3]int{res.MyPRs.Total, res.ReviewPRs.Total, res.OtherPRs.Total}; got != totals {
			t.Errorf("%s: totals = %v, want %v", name, got, totals)
		}
	}

	mine, asked, merged := livePR(4, "me"), livePR(2, "you"), livePR(1, "me")
	asked.ReviewRequested, merged.State = []string{"me"}, "MERGED"
	check("new ones", apply(base, true, livePR(3, "you"), mine), []int{4, 1}, []int{}, []int{3, 2}, [3]int{2, 0, 2})
	check("a review request", apply(base, true, asked), []int{1}, []int{2}, []int{}, [3]int{1, 1, 0})
	check("merged", apply(base, true, merged), []int{}, []int{}, []int{2}, [3]int{0, 0, 1})
	// The lists that came in are those of the snapshot on the screen.
	check("the input", &base, []int{1}, []int{}, []int{2}, [3]int{1, 0, 1})

	// The content of the item wins with replace, and that of the list without.
	edited := livePR(2, "you")
	edited.Title = "edited"
	if got := apply(base, true, edited).OtherPRs.Items[0].Title; got != "edited" {
		t.Errorf("replace kept the title %q", got)
	}
	if got := apply(base, false, edited).OtherPRs.Items[0].Title; got != "pr 2" {
		t.Errorf("without replace the title is %q, want that of the list", got)
	}
	// Without replace, the item still corrects where it is listed.
	check("a stale search lists a merged one", apply(base, false, merged), []int{}, []int{}, []int{2}, [3]int{0, 0, 1})
	check("a stale search lacks a new one", apply(base, false, livePR(3, "you")), []int{1}, []int{}, []int{3, 2}, [3]int{1, 0, 2})
	// A list with a newer state than the item keeps it: the search has seen
	// what the item has not.
	newer := base
	reopened := livePR(1, "me")
	reopened.UpdatedAt = liveT0.Add(time.Minute)
	newer.MyPRs = ghapi.DashPRList{Total: 1, Items: []ghapi.DashPR{reopened}}
	check("a newer list", apply(newer, false, merged), []int{1}, []int{}, []int{2}, [3]int{1, 0, 1})

	// A list that holds one page of more is in the order of the search: only
	// a full read says whether a pull request is on that page. Until then a
	// new one gets no row, and one that moves there stays where it is.
	paged := base
	paged.OtherPRs.Total = 30
	paged.ReviewPRs = ghapi.DashPRList{Total: 30, Items: []ghapi.DashPR{livePR(5, "you")}}
	res, known := applyKnown(paged, true, livePR(3, "you"))
	check("new, for one page of many", res, []int{1}, []int{5}, []int{2}, [3]int{1, 30, 30})
	if known {
		t.Error("a new pull request for one page of many needs a full read")
	}
	movedTitle := asked
	movedTitle.Title = "edited"
	res, known = applyKnown(paged, true, movedTitle)
	check("moved to one page of many", res, []int{1}, []int{5}, []int{2}, [3]int{1, 30, 30})
	if known || res.OtherPRs.Items[0].Title != "edited" {
		t.Errorf("moved to one page of many: known=%v title=%q, want a full read and the new title", known, res.OtherPRs.Items[0].Title)
	}
	// A change of a row on that page shows at once.
	check("a row of one page of many", apply(paged, true, edited), []int{1}, []int{5}, []int{2}, [3]int{1, 30, 30})

	// Only the search knows whether the viewer is in a team that is asked for
	// a review: the pull request stays where the search put it, and a full
	// read follows.
	team := livePR(2, "you")
	team.TeamReview = true
	res, known = applyKnown(base, true, team)
	check("a team request, listed in others", res, []int{1}, []int{}, []int{2}, [3]int{1, 0, 1})
	if known {
		t.Error("a team request needs a full read")
	}
	inReview := base
	inReview.ReviewPRs, inReview.OtherPRs = base.OtherPRs, ghapi.DashPRList{}
	for _, replace := range []bool{true, false} {
		res, known = applyKnown(inReview, replace, team)
		check("a team request, listed in review", res, []int{1}, []int{2}, []int{}, [3]int{1, 1, 0})
		if known {
			t.Error("a team request needs a full read")
		}
	}
	newTeam := livePR(3, "you")
	newTeam.TeamReview = true
	res, known = applyKnown(base, true, newTeam)
	check("a team request, new", res, []int{1}, []int{}, []int{3, 2}, [3]int{1, 0, 2})
	if known {
		t.Error("a new pull request with a team request needs a full read")
	}
	// The viewer's own pull request and a request to the viewer are known.
	own := livePR(1, "me")
	own.TeamReview = true
	check("a team request on mine", apply(base, true, own), []int{1}, []int{}, []int{2}, [3]int{1, 0, 1})

	failed := base
	failed.PRErr = errors.New("502")
	check("a failed section", apply(failed, true, livePR(3, "you")), []int{1}, []int{}, []int{2}, [3]int{1, 0, 1})
}

func TestApplyDashItems_Issues(t *testing.T) {
	base := ghapi.DashResult{
		Viewer:    "me",
		Assigned:  ghapi.DashIssueList{Total: 1, Items: []ghapi.DashIssue{liveIssue(10, "you", "me")}},
		Mentioned: ghapi.DashIssueList{Total: 1, Items: []ghapi.DashIssue{liveIssue(11, "you")}},
	}
	apply := func(replace bool, is ghapi.DashIssue) (*ghapi.DashResult, bool) {
		out, known := applyDashItems(dashInputs{Res: &base}, &ghapi.DashItemsResult{Viewer: "me", Issues: []ghapi.DashIssue{is}}, replace)
		return out.Res, known
	}

	// Only the search knows about a mention, so an open issue that it did not
	// list as mentioned needs a full read.
	res, known := apply(true, liveIssue(12, "me", "me"))
	if known || !slices.Equal(issueNumbers(res.Assigned), []int{12, 10}) || !slices.Equal(issueNumbers(res.Authored), []int{12}) || res.Assigned.Total != 2 || res.Authored.Total != 1 {
		t.Errorf("a new issue of mine: known=%v assigned=%v authored=%v", known, issueNumbers(res.Assigned), issueNumbers(res.Authored))
	}
	if res, known = apply(true, liveIssue(13, "you", "you")); known || len(res.Assigned.Items) != 1 || len(res.Authored.Items) != 0 || len(res.Mentioned.Items) != 1 {
		t.Errorf("an issue of others: known=%v res=%+v", known, res)
	}
	// The same holds for an issue that the search did list as mentioned: the
	// change may be the end of the mention. The row stays until the full read.
	mentioned := liveIssue(11, "you")
	mentioned.Title = "edited"
	if res, known = apply(true, mentioned); known || res.Mentioned.Items[0].Title != "edited" {
		t.Errorf("a mentioned issue: known=%v title=%q", known, res.Mentioned.Items[0].Title)
	}
	unassigned := liveIssue(10, "you")
	if res, _ = apply(true, unassigned); len(res.Assigned.Items) != 0 || res.Assigned.Total != 0 {
		t.Errorf("unassigned from me: assigned = %v (%d)", issueNumbers(res.Assigned), res.Assigned.Total)
	}
	closed := liveIssue(11, "you")
	closed.State = "CLOSED"
	if res, known = apply(true, closed); !known || len(res.Mentioned.Items) != 0 {
		t.Errorf("closed: known=%v mentioned=%v", known, issueNumbers(res.Mentioned))
	}
	if res, _ = apply(false, closed); len(res.Mentioned.Items) != 0 {
		t.Errorf("closed, under a stale search: mentioned = %v", issueNumbers(res.Mentioned))
	}
	if len(base.Assigned.Items) != 1 || len(base.Mentioned.Items) != 1 || len(base.Authored.Items) != 0 {
		t.Errorf("the input changed: %+v", base)
	}

	// A list that holds one page of more gets no new row: only a full read
	// says whether the issue is on that page.
	base.Assigned.Total = 30
	if res, known = apply(true, liveIssue(12, "me", "me")); known || !slices.Equal(issueNumbers(res.Assigned), []int{10}) || res.Assigned.Total != 30 || !slices.Equal(issueNumbers(res.Authored), []int{12}) {
		t.Errorf("a new issue for one page of many: known=%v assigned=%v (%d) authored=%v", known, issueNumbers(res.Assigned), res.Assigned.Total, issueNumbers(res.Authored))
	}
}

// liveFake is GitHub for an org screen: the issue feed, the checks of the
// heads, the direct read, and the two search queries of the full read.
type liveFake struct {
	mu       sync.Mutex
	feed     []map[string]any
	feedETag int
	feedCode int            // answers the feed with this status when set
	checkBad map[string]int // head SHA to the status that its checks fail with
	gqlCode  int            // answers a direct read with this status when set
	checks   map[string]int // head SHA to the version of its checks
	nodes    map[string]any // node ID to the node of the direct read
	searchPR []any          // the nodes that the search lists as others
	asked    [][]string     // the IDs of each direct read
	gets     map[string]int // GET requests by path
	repo     map[string]any // the repository block of the searches, for a repo: scope
	left     int            // GraphQL points left
	limitGQL bool
}

func (f *liveFake) server(t *testing.T) *httptest.Server {
	f.checks, f.nodes, f.gets, f.left = map[string]int{}, map[string]any{}, map[string]int{}, 4000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		conditional := func(version int) bool {
			etag := `"v` + strconv.Itoa(version) + `"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return true
			}
			w.Header().Set("ETag", etag)
			return false
		}
		if r.Method == http.MethodGet {
			f.gets[r.URL.Path]++
			switch {
			case r.URL.Path == "/orgs/o/issues" && f.feedCode == http.StatusTooManyRequests:
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(f.feedCode)
			case r.URL.Path == "/orgs/o/issues" && f.feedCode != 0:
				w.WriteHeader(f.feedCode)
			case r.URL.Path == "/orgs/o/issues", r.URL.Path == "/repos/o/r/issues":
				if !conditional(f.feedETag) {
					writeDashJSON(t, w, f.feed)
				}
			case strings.HasPrefix(r.URL.Path, "/repos/o/r/commits/"):
				sha := strings.Split(r.URL.Path, "/")[5]
				if code := f.checkBad[sha]; code != 0 {
					w.WriteHeader(code)
				} else if !conditional(f.checks[sha]) {
					writeDashJSON(t, w, map[string]any{})
				}
			default:
				t.Errorf("unexpected GET %s", r.URL.Path)
			}
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Query     string `json:"query"`
			Variables struct {
				IDs []string `json:"ids"`
			} `json:"variables"`
		}
		_ = json.Unmarshal(body, &req)
		switch {
		case f.limitGQL:
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusForbidden)
		case strings.Contains(req.Query, "nodes(ids") && f.gqlCode != 0:
			w.WriteHeader(f.gqlCode)
		case strings.Contains(req.Query, "nodes(ids"):
			f.asked = append(f.asked, req.Variables.IDs)
			nodes := []any{}
			for _, id := range req.Variables.IDs {
				nodes = append(nodes, f.nodes[id])
			}
			writeDashJSON(t, w, map[string]any{"data": map[string]any{
				"nodes": nodes, "viewer": map[string]any{"login": "me"},
				"rateLimit": map[string]any{"remaining": f.left, "resetAt": liveT0.Add(time.Hour).Format(time.RFC3339)},
			}})
		case strings.Contains(req.Query, "mine: search"):
			writeDashJSON(t, w, map[string]any{"data": map[string]any{
				"mine":   map[string]any{"issueCount": 0, "nodes": []any{}},
				"review": map[string]any{"issueCount": 0, "nodes": []any{}},
				"others": map[string]any{"issueCount": len(f.searchPR), "nodes": append([]any{}, f.searchPR...)},
				"viewer": map[string]any{"login": "me"}, "repository": f.repo,
			}})
		default:
			empty := map[string]any{"issueCount": 0, "nodes": []any{}}
			writeDashJSON(t, w, map[string]any{"data": map[string]any{"assigned": empty, "mentioned": empty, "authored": empty, "repository": f.repo}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *liveFake) set(do func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	do()
}

// liveNode is a pull request as the direct read and the searches return it.
func liveNode(n int, state string, updated time.Time) map[string]any {
	return map[string]any{
		"__typename": "PullRequest", "id": "PR_" + strconv.Itoa(n), "number": n, "title": "pr " + strconv.Itoa(n),
		"url": "https://github.com/o/r/pull/" + strconv.Itoa(n), "state": state, "headRefName": "b" + strconv.Itoa(n),
		"headRefOid": "sha" + strconv.Itoa(n), "baseRefName": "main", "updatedAt": updated.Format(time.RFC3339),
		"repository": map[string]any{"nameWithOwner": "o/r"}, "author": map[string]any{"login": "you"},
		"commits": map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": map[string]any{
			"state": "SUCCESS", "contexts": map[string]any{"totalCount": 0, "nodes": []any{}}}}}}},
	}
}

func liveFeedItem(n int, state string, updated time.Time) map[string]any {
	return map[string]any{
		"number": n, "node_id": "PR_" + strconv.Itoa(n), "state": state, "updated_at": updated.Format(time.RFC3339),
		"pull_request": map[string]any{}, "repository": map[string]any{"full_name": "o/r"},
	}
}

func newLiveProbe(t *testing.T, f *liveFake) (*dashLive, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: liveT0}
	client := &ghapi.Client{Token: "tok", APIBase: f.server(t).URL}
	return &dashLive{client: client, feed: &ghapi.IssueFeed{Client: client, Org: "o"}, now: clock.now}, clock
}

func TestDashLive_ProbeReadsWhatTheFeedShowsAsChanged(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0), liveFeedItem(6, "closed", liveT0)}}
	l, _ := newLiveProbe(t, f)
	ctx := context.Background()
	shown := dashWatch{shown: map[string]bool{"o/r#7": true}}

	// The first page is where the probe starts from, not a change.
	if msg := l.probe(ctx, shown); msg.items != nil || msg.needFull || msg.err != nil || len(f.asked) != 0 {
		t.Fatalf("first probe: %+v, direct reads %v", msg, f.asked)
	}
	if msg := l.probe(ctx, shown); msg.items != nil || len(f.asked) != 0 {
		t.Fatalf("no change: %+v", msg)
	}

	// One update, one closed item that no row shows, and one new item.
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(8, "open", liveT0.Add(2*time.Second)), liveFeedItem(7, "open", liveT0.Add(time.Second)), liveFeedItem(6, "closed", liveT0.Add(time.Second))}
		f.nodes["PR_7"], f.nodes["PR_8"] = liveNode(7, "OPEN", liveT0.Add(time.Second)), liveNode(8, "OPEN", liveT0.Add(2*time.Second))
	})
	msg := l.probe(ctx, shown)
	if msg.err != nil || msg.needFull || msg.items == nil || len(msg.items.PRs) != 2 {
		t.Fatalf("after the change: %+v", msg)
	}
	if len(f.asked) != 1 || !slices.Equal(f.asked[0], []string{"PR_8", "PR_7"}) {
		t.Errorf("direct reads = %v, want one of PR_8 and PR_7", f.asked)
	}

	// A closed item that a row shows is read, and an item that GitHub no
	// longer returns is left to a full read.
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(7, "closed", liveT0.Add(3*time.Second))}
		delete(f.nodes, "PR_7")
	})
	if msg = l.probe(ctx, shown); !msg.needFull || msg.items == nil || len(msg.items.PRs) != 0 {
		t.Errorf("an item that is gone: %+v", msg)
	}
	if last := f.asked[len(f.asked)-1]; !slices.Equal(last, []string{"PR_7"}) {
		t.Errorf("direct read = %v, want PR_7", last)
	}

	// A failed direct read loses the change unless a full read follows.
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(8, "open", liveT0.Add(4*time.Second))}
		f.limitGQL = true
	})
	var rl *ghapi.RateLimitError
	if msg = l.probe(ctx, shown); !msg.needFull || !errors.As(msg.err, &rl) || msg.slow {
		t.Errorf("a rate-limited direct read: %+v", msg)
	}
	f.set(func() { f.feedCode = http.StatusTooManyRequests })
	if msg = l.probe(ctx, shown); !errors.As(msg.err, &rl) || !msg.slow {
		t.Errorf("a rate-limited feed: %+v", msg)
	}
	// A feed that answered before is not gone on a 404: that failure can pass.
	f.set(func() { f.feedCode = http.StatusNotFound })
	if msg = l.probe(ctx, shown); msg.err == nil || errors.Is(msg.err, ghapi.ErrNoIssueFeed) || errors.As(msg.err, &rl) {
		t.Errorf("a 404 after an answer: %+v, want a plain failure", msg)
	}
}

// An account that is not an org has no feed, which the first answer says.
func TestDashLive_NoFeedOnTheFirstAnswer(t *testing.T) {
	f := &liveFake{}
	l, _ := newLiveProbe(t, f)
	f.set(func() { f.feedCode = http.StatusNotFound })
	if msg := l.probe(context.Background(), dashWatch{}); !errors.Is(msg.err, ghapi.ErrNoIssueFeed) {
		t.Errorf("no feed: %+v", msg)
	}
}

func TestDashLive_ProbeAsksTheHeads(t *testing.T) {
	f := &liveFake{}
	l, clock := newLiveProbe(t, f)
	ctx := context.Background()
	head := func(n int, active bool) dashWatchHead {
		s := strconv.Itoa(n)
		return dashWatchHead{key: "o/r#" + s, repo: "o/r", sha: "sha" + s, nodeID: "PR_" + s, active: active}
	}
	f.set(func() {
		for n := 1; n <= 3; n++ {
			f.nodes["PR_"+strconv.Itoa(n)] = liveNode(n, "OPEN", liveT0)
		}
	})
	asks := func() [3]int {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out [3]int
		for i := range out {
			out[i] = f.gets["/repos/o/r/commits/sha"+strconv.Itoa(i+1)+"/check-runs"]
		}
		return out
	}
	probes := func(w dashWatch, n int) {
		for range n {
			clock.advance(time.Second)
			l.probe(ctx, w)
		}
	}

	// A head that is new to the probe is read once: its checks may have moved
	// since the read that showed it.
	running := dashWatch{heads: []dashWatchHead{head(1, true), head(2, false), head(3, false)}}
	if msg := l.probe(ctx, running); msg.items == nil || len(msg.items.PRs) != 3 || asks() != [3]int{1, 1, 1} {
		t.Fatalf("first probe: %+v, asks %v", msg, asks())
	}
	// Then one head on every second probe. The head with checks in progress
	// waits for no settled one, which the screen covers with its full read.
	probes(running, 10)
	if got := asks(); got != [3]int{6, 1, 1} {
		t.Errorf("10 probes with checks in progress on #1: asks %v, want [6 1 1]", got)
	}
	// With no checks in progress, the heads take turns, and the one that was
	// asked longest ago goes first.
	settled := dashWatch{heads: []dashWatchHead{head(1, false), head(2, false), head(3, false)}}
	probes(settled, 4)
	if got := asks(); got != [3]int{6, 2, 2} {
		t.Errorf("4 settled probes: asks %v, want [6 2 2]", got)
	}
	probes(settled, 6)
	if got := asks(); got != [3]int{7, 3, 3} {
		t.Errorf("10 settled probes: asks %v, want [7 3 3]", got)
	}
	// Two heads with checks in progress take turns too.
	probes(dashWatch{heads: []dashWatchHead{head(1, true), head(2, false), head(3, true)}}, 8)
	if got := asks(); got != [3]int{9, 3, 5} {
		t.Errorf("8 probes with checks in progress on #1 and #3: asks %v, want [9 3 5]", got)
	}

	// A change of the checks is read when its head is asked.
	f.set(func() { f.checks["sha2"]++ })
	before := len(f.asked)
	probes(settled, 6)
	if len(f.asked) != before+1 || !slices.Equal(f.asked[len(f.asked)-1], []string{"PR_2"}) {
		t.Errorf("direct reads after the checks of #2 changed: %v", f.asked[before:])
	}
	// A push gives the pull request a new head, which is asked at once.
	pushed := head(2, false)
	pushed.sha = "sha9"
	if msg := l.probe(ctx, dashWatch{heads: []dashWatchHead{pushed}}); msg.items == nil || f.gets["/repos/o/r/commits/sha9/status"] != 1 {
		t.Errorf("a new head was not read: %+v", msg)
	}
	if len(l.heads) != 1 {
		t.Errorf("the probe keeps %d heads, want the one on the screen", len(l.heads))
	}
}

// The feed and the heads report a failure on each probe until it ends, so the
// screen can count the failed probes in a row. What still works is still read.
func TestDashLive_ProbeFailuresStayUntilTheyEnd(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0)}}
	l, clock := newLiveProbe(t, f)
	ctx := context.Background()
	watch := dashWatch{
		shown: map[string]bool{"o/r#7": true},
		heads: []dashWatchHead{{key: "o/r#7", repo: "o/r", sha: "sha7", nodeID: "PR_7", active: true}},
	}
	f.set(func() { f.nodes["PR_7"] = liveNode(7, "OPEN", liveT0) })
	if msg := l.probe(ctx, watch); msg.err != nil || msg.items == nil {
		t.Fatalf("first probe: %+v", msg)
	}
	feedGets := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.gets["/orgs/o/issues"]
	}

	// A failing feed is asked less and less often.
	f.set(func() { f.feedCode = http.StatusInternalServerError })
	start := feedGets()
	for range 3 {
		if msg := l.probe(ctx, watch); msg.err == nil || !strings.Contains(msg.err.Error(), "500") {
			t.Fatalf("a failing feed: %+v", msg)
		}
	}
	if got := feedGets() - start; got != 1 {
		t.Errorf("3 probes at one time asked a failing feed %d times, want 1", got)
	}
	clock.advance(2 * time.Second)
	l.probe(ctx, watch)
	clock.advance(2 * time.Second)
	l.probe(ctx, watch)
	if got := feedGets() - start; got != 2 {
		t.Errorf("the feed was asked %d times, want 2: the wait doubles", got)
	}
	// The heads are asked all the same, and a change of their checks is read.
	f.set(func() { f.checks["sha7"]++ })
	read := false
	for range 2 {
		msg := l.probe(ctx, watch)
		read = read || (msg.items != nil && len(msg.items.PRs) == 1)
		if msg.err == nil {
			t.Error("the probe hid the failure of the feed")
		}
	}
	if !read {
		t.Error("a change of the checks was not read while the feed failed")
	}
	f.set(func() { f.feedCode = 0 })
	clock.advance(dashProbeMax)
	if msg := l.probe(ctx, watch); msg.err != nil {
		t.Errorf("after the feed came back: %+v", msg)
	}

	// The checks of a head that fail are reported until that head answers.
	f.set(func() { f.checkBad = map[string]int{"sha7": http.StatusForbidden} })
	failed := 0
	for range 4 {
		if msg := l.probe(ctx, watch); msg.err != nil {
			failed++
		}
	}
	if failed < 3 {
		t.Errorf("%d of 4 probes reported the failing checks, want each one after the ask", failed)
	}
	f.set(func() { f.checkBad = nil })
	l.probe(ctx, watch)
	if msg := l.probe(ctx, watch); msg.err != nil {
		t.Errorf("after the checks came back: %+v", msg)
	}

	// A failed direct read is a failed probe, and a full read has to follow.
	clock.advance(time.Second)
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(7, "open", clock.t)}
		f.gqlCode = http.StatusInternalServerError
	})
	if msg := l.probe(ctx, watch); msg.err == nil || !msg.needFull || msg.items != nil {
		t.Errorf("a failed direct read: %+v", msg)
	}
}

// An org with a change on every probe gets dashDirectBurst direct reads and
// then one every dashDirectEvery. The changes past that wait for a full read.
func TestDashLive_DirectReadsHaveABudget(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0)}}
	l, clock := newLiveProbe(t, f)
	ctx := context.Background()
	watch := dashWatch{shown: map[string]bool{"o/r#7": true}}
	f.set(func() { f.nodes["PR_7"] = liveNode(7, "OPEN", liveT0) })
	l.probe(ctx, watch)
	changes := 0
	change := func() dashProbeMsg {
		changes++
		f.set(func() {
			f.feedETag++
			f.feed = []map[string]any{liveFeedItem(7, "open", liveT0.Add(time.Duration(changes)*time.Second))}
		})
		return l.probe(ctx, watch)
	}
	for i := range dashDirectBurst {
		if msg := change(); msg.items == nil || msg.needFull {
			t.Fatalf("change %d: %+v, want a direct read", i+1, msg)
		}
	}
	if msg := change(); msg.items != nil || !msg.needFull || msg.err != nil {
		t.Fatalf("past the budget: %+v, want a full read and no direct read", msg)
	}
	if len(f.asked) != dashDirectBurst {
		t.Errorf("%d direct reads, want %d", len(f.asked), dashDirectBurst)
	}
	clock.advance(dashDirectEvery)
	if msg := change(); msg.items == nil {
		t.Errorf("after dashDirectEvery: %+v, want a direct read", msg)
	}
	if msg := change(); msg.items != nil {
		t.Errorf("the budget gave two reads back in %s: %+v", dashDirectEvery, msg)
	}
	// The budget does not grow past the burst.
	clock.advance(time.Hour)
	for i := range dashDirectBurst {
		if msg := change(); msg.items == nil {
			t.Fatalf("change %d after an hour: %+v, want a direct read", i+1, msg)
		}
	}
	if msg := change(); msg.items != nil {
		t.Errorf("an hour gave more than the burst: %+v", msg)
	}
}

func TestDashWatchOf(t *testing.T) {
	running, fresh, idle, noID := livePR(1, "me"), livePR(2, "you"), livePR(3, "you"), livePR(4, "you")
	running.Rollup, fresh.Rollup, idle.Rollup, noID.NodeID = "PENDING", "", "", ""
	fresh.UpdatedAt, idle.UpdatedAt = liveT0.Add(-time.Minute), liveT0.Add(-time.Hour)
	res := &ghapi.DashResult{
		MyPRs:    ghapi.DashPRList{Items: []ghapi.DashPR{running}},
		OtherPRs: ghapi.DashPRList{Items: []ghapi.DashPR{fresh, idle, noID, livePR(5, "you")}},
		Assigned: ghapi.DashIssueList{Items: []ghapi.DashIssue{liveIssue(10, "you", "me")}},
	}
	w := dashWatchOf(res, liveT0)
	for _, k := range []string{"o/r#1", "o/r#4", "o/r#10"} {
		if !w.shown[k] {
			t.Errorf("%s is not in shown: %v", k, w.shown)
		}
	}
	got := map[string]bool{}
	for _, h := range w.heads {
		got[h.key] = h.active
	}
	// Checks in progress, or none yet shortly after an update, are active.
	want := map[string]bool{"o/r#1": true, "o/r#2": true, "o/r#3": false, "o/r#5": false}
	if len(got) != len(want) {
		t.Fatalf("heads = %v, want %v", got, want)
	}
	for k, active := range want {
		if got[k] != active {
			t.Errorf("%s active = %v, want %v", k, got[k], active)
		}
	}
}

// newLiveScreen is the screen of org o against f, with the probe on and no
// slow reads.
func newLiveScreen(t *testing.T, f *liveFake) (*dashTUI, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: liveT0}
	env := dashEnv{client: &ghapi.Client{Token: "tok", APIBase: f.server(t).URL}, runner: &git.ExecRunner{Dir: t.TempDir()}, prefix: "org:o", remote: "origin"}
	m := newDashScreen(context.Background(), env, 15*time.Second, true)
	t.Cleanup(m.cancel)
	m.now, m.parts = clock.now, nil
	m.goLive(env, time.Second)
	return m, clock
}

func liveFullRead(t *testing.T, m *dashTUI) {
	t.Helper()
	if !m.inFlight {
		t.Fatal("no full read is in flight")
	}
	snap, in, err := m.read(context.Background(), m.in)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(dashResultMsg{seq: m.seq, snap: snap, in: in})
}

func liveProbe(t *testing.T, m *dashTUI) dashProbeMsg {
	t.Helper()
	if !m.probing {
		m.Update(dashProbeTickMsg{gen: m.probeGen})
	}
	if !m.probing {
		t.Fatal("the tick started no probe")
	}
	var w dashWatch
	if m.in != nil {
		w = dashWatchOf(m.in.Res, m.now())
	}
	msg := m.live.probe(context.Background(), w)
	m.Update(msg)
	return msg
}

func shownPRs(m *dashTUI) []int {
	out := []int{}
	for _, r := range m.snap.PRs.Items {
		out = append(out, r.Number)
	}
	slices.Sort(out)
	return out
}

// The search index can trail a change. The screen has to show the change from
// the direct read, before any full read, and a full read that still returns
// the state from before must not take it back.
func TestDashLive_ShowsAChangeThatTheSearchDoesNotHaveYet(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0)}}
	m, clock := newLiveScreen(t, f)
	f.set(func() {
		f.searchPR = []any{liveNode(7, "OPEN", liveT0)}
		f.nodes["PR_7"] = liveNode(7, "OPEN", liveT0)
	})
	m.Init()
	liveProbe(t, m)
	liveFullRead(t, m)
	liveProbe(t, m) // the head of #7 is new to the probe
	if got := shownPRs(m); !slices.Equal(got, []int{7}) || m.fullInterval() != dashLiveInterval {
		t.Fatalf("start: PRs %v, full read every %s", got, m.fullInterval())
	}
	reads := m.seq

	// #8 opens and #7 merges. The search knows neither yet.
	clock.advance(5 * time.Second)
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(8, "open", clock.t), liveFeedItem(7, "closed", clock.t)}
		f.nodes["PR_7"], f.nodes["PR_8"] = liveNode(7, "MERGED", clock.t), liveNode(8, "OPEN", clock.t)
	})
	if msg := liveProbe(t, m); msg.needFull {
		t.Errorf("pull requests need no full read: %+v", msg)
	}
	if got := shownPRs(m); !slices.Equal(got, []int{8}) || m.seq != reads {
		t.Fatalf("after the probe: PRs %v after %d full reads, want #8 with no full read", got, m.seq-reads)
	}
	if !m.snap.FetchedAt.Equal(clock.t) || m.snap.PRs.Counts[2].Total != 1 {
		t.Errorf("snapshot of %s with %d others, want the time of the probe and 1", m.snap.FetchedAt, m.snap.PRs.Counts[2].Total)
	}

	// The full read comes from the stale search: #7 open, no #8.
	clock.advance(dashRecentAge / 2)
	m.Update(dashTickMsg{gen: m.gen})
	liveFullRead(t, m)
	if got := shownPRs(m); !slices.Equal(got, []int{8}) {
		t.Errorf("a stale full read changed the PRs to %v, want #8", got)
	}

	// Once the search has both, the full read alone gives the same rows, and
	// the direct read is too old to stand in for it.
	f.set(func() { f.searchPR = []any{liveNode(8, "OPEN", clock.t)} })
	clock.advance(dashRecentAge)
	m.Update(dashTickMsg{gen: m.gen})
	liveFullRead(t, m)
	if got := shownPRs(m); !slices.Equal(got, []int{8}) || len(m.recent) != 0 {
		t.Errorf("after the search caught up: PRs %v, %d direct reads kept", got, len(m.recent))
	}
}

// A probe that failed in part still shows what it read.
func TestDashLive_ShowsTheItemsOfAProbeThatFailedInPart(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0)}}
	m, clock := newLiveScreen(t, f)
	f.set(func() {
		f.searchPR = []any{liveNode(7, "OPEN", liveT0)}
		f.nodes["PR_7"] = liveNode(7, "OPEN", liveT0)
	})
	m.Init()
	liveProbe(t, m)
	liveFullRead(t, m)
	clock.advance(time.Second)
	edited := livePR(7, "you")
	edited.Title, edited.UpdatedAt = "edited", clock.t
	m.Update(dashProbeMsg{items: &ghapi.DashItemsResult{Viewer: "me", PRs: []ghapi.DashPR{edited}}, at: clock.t, err: errors.New("checks: 403")})
	if got := m.snap.PRs.Items[0].Title; got != "edited" || m.probeFails != 1 {
		t.Errorf("title %q after %d failed probes, want the edited one and 1", got, m.probeFails)
	}
}

// A change of an issue in the mentioned list may be the end of the mention,
// which only the search knows: the full read comes forward and does not wait
// for the live interval.
func TestDashLive_MentionedIssueChangeBringsTheFullReadForward(t *testing.T) {
	m, clock := newTestDashTUI(t, true)
	m.interval, m.live, m.probeEvery = 15*time.Second, &dashLive{}, time.Second
	m.Init()
	res := &ghapi.DashResult{Viewer: "me", Mentioned: ghapi.DashIssueList{Total: 1, Items: []ghapi.DashIssue{liveIssue(11, "you")}}}
	in := dashInputs{Scope: "org:o", Now: clock.now(), Res: res}
	m.Update(dashResultMsg{seq: m.seq, snap: buildDashSnapshot(in), in: &in})
	if !m.nextAt.Equal(clock.now().Add(dashLiveInterval)) {
		t.Fatalf("next full read in %v, want one live interval", m.nextAt.Sub(clock.now()))
	}

	clock.advance(20 * time.Second)
	edited := liveIssue(11, "you")
	edited.Title, edited.UpdatedAt = "edited", clock.now()
	m.Update(dashProbeMsg{items: &ghapi.DashItemsResult{Viewer: "me", Issues: []ghapi.DashIssue{edited}}, at: clock.now()})
	if got := m.in.Res.Mentioned.Items[0].Title; got != "edited" {
		t.Errorf("title = %q, want the one that the probe read", got)
	}
	if !m.nextAt.Equal(clock.now().Add(dashReconcileDelay)) {
		t.Errorf("next full read in %v, want dashReconcileDelay", m.nextAt.Sub(clock.now()))
	}
}

// A probe that ends during a full read is newer than that read.
func TestDashLive_ProbeDuringAFullReadWins(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0)}}
	m, clock := newLiveScreen(t, f)
	f.set(func() {
		f.searchPR = []any{liveNode(7, "OPEN", liveT0)}
		f.nodes["PR_7"] = liveNode(7, "OPEN", liveT0)
	})
	m.Init()
	liveProbe(t, m)
	liveFullRead(t, m)
	liveProbe(t, m)

	clock.advance(dashLiveInterval)
	m.Update(dashTickMsg{gen: m.gen})
	snap, in, err := m.read(context.Background(), m.in)
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Second)
	edited := liveNode(7, "OPEN", clock.t)
	edited["title"] = "edited"
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(7, "open", clock.t)}
		f.nodes["PR_7"] = edited
	})
	liveProbe(t, m)
	m.Update(dashResultMsg{seq: m.seq, snap: snap, in: in})
	if got := m.snap.PRs.Items[0].Title; got != "edited" {
		t.Errorf("title = %q, want the one that the probe read", got)
	}
}

func TestDashLive_FullReadComesForwardForWhatTheProbeCannotShow(t *testing.T) {
	m, clock := newTestDashTUI(t, true)
	m.interval, m.live, m.probeEvery = 15*time.Second, &dashLive{}, time.Second
	m.Init()
	m.Update(okResult(m))
	if !m.nextAt.Equal(clock.now().Add(dashLiveInterval)) {
		t.Fatalf("next full read at %v, want one live interval", m.nextAt)
	}
	start := clock.now()

	// Not closer to the last full read than the plain interval: a busy org
	// then costs what the plain auto-refresh does.
	clock.advance(5 * time.Second)
	m.Update(dashProbeMsg{needFull: true})
	if !m.scheduled || !m.nextAt.Equal(start.Add(15*time.Second)) {
		t.Errorf("next full read at %v, want the plain interval after the last one", m.nextAt.Sub(start))
	}
	gen := m.gen
	m.Update(dashProbeMsg{needFull: true})
	if m.gen != gen {
		t.Error("a second change moved a full read that was soon enough")
	}
	clock.advance(10 * time.Second)
	m.Update(dashTickMsg{gen: m.gen})
	m.Update(okResult(m))

	// After the plain interval, the full read waits only for the search.
	clock.advance(20 * time.Second)
	m.Update(dashProbeMsg{needFull: true})
	if !m.nextAt.Equal(clock.now().Add(dashReconcileDelay)) {
		t.Errorf("next full read in %v, want dashReconcileDelay", m.nextAt.Sub(clock.now()))
	}

	// A change during a full read is not in it for sure.
	clock.advance(dashReconcileDelay)
	m.Update(dashTickMsg{gen: m.gen})
	m.Update(dashProbeMsg{needFull: true})
	m.Update(okResult(m))
	if !m.nextAt.Equal(clock.now().Add(15 * time.Second)) {
		t.Errorf("next full read in %v, want the plain interval", m.nextAt.Sub(clock.now()))
	}
	// A failed full read is tried again at the plain interval too.
	clock.advance(15 * time.Second)
	m.Update(dashTickMsg{gen: m.gen})
	m.Update(dashResultMsg{seq: m.seq, err: errors.New("502")})
	if !m.nextAt.Equal(clock.now().Add(15 * time.Second)) {
		t.Errorf("after a failure the next full read is in %v, want the plain interval", m.nextAt.Sub(clock.now()))
	}
}

// The plain auto-refresh reads the checks of every pull request at each
// interval. The full read keeps that interval while the probe does less.
func TestDashLive_FullReadIntervalFollowsTheHeads(t *testing.T) {
	m, clock := newTestDashTUI(t, true)
	m.interval, m.live, m.probeEvery = 15*time.Second, &dashLive{}, time.Second
	settled := func(n int) ghapi.DashPR { return livePR(n, "you") }
	running := func(n int) ghapi.DashPR {
		p := livePR(n, "you")
		p.Rollup = "PENDING"
		return p
	}
	many := func(n int) []ghapi.DashPR {
		var prs []ghapi.DashPR
		for i := range n {
			prs = append(prs, settled(i+1))
		}
		return prs
	}
	for _, tc := range []struct {
		name  string
		probe time.Duration
		prs   []ghapi.DashPR
		want  time.Duration
	}{
		{"no pull request", time.Second, nil, dashLiveInterval},
		{"settled ones", time.Second, many(2), dashLiveInterval},
		{"only one, with checks in progress", time.Second, []ghapi.DashPR{running(1)}, dashLiveInterval},
		// The probe asks about #1 first, so #2 is left to the full read.
		{"checks in progress next to a settled one", time.Second, []ghapi.DashPR{running(1), settled(2)}, 15 * time.Second},
		{"all with checks in progress", time.Second, []ghapi.DashPR{running(1), running(2)}, dashLiveInterval},
		// One head on every second probe: 7 heads take 14 s, and 8 take 16 s.
		{"as many as an interval has probes for", time.Second, many(7), dashLiveInterval},
		{"more than an interval has probes for", time.Second, many(8), 15 * time.Second},
		{"a slow probe, one head", 4 * time.Second, many(1), dashLiveInterval},
		{"a slow probe, two heads", 4 * time.Second, many(2), 15 * time.Second},
	} {
		m.probeEvery = tc.probe
		m.in = &dashInputs{Res: &ghapi.DashResult{OtherPRs: ghapi.DashPRList{Total: len(tc.prs), Items: tc.prs}}, Now: clock.now()}
		if got := m.fullInterval(); got != tc.want {
			t.Errorf("%s: full read every %s, want %s", tc.name, got, tc.want)
		}
	}
}

// When the probe shows that checks started, the full read that was a minute
// away comes forward to the plain interval.
func TestDashLive_ChecksInProgressBringTheFullReadForward(t *testing.T) {
	f := &liveFake{feed: []map[string]any{liveFeedItem(7, "open", liveT0)}}
	m, clock := newLiveScreen(t, f)
	f.set(func() {
		f.searchPR = []any{liveNode(7, "OPEN", liveT0), liveNode(8, "OPEN", liveT0)}
		f.nodes["PR_7"], f.nodes["PR_8"] = liveNode(7, "OPEN", liveT0), liveNode(8, "OPEN", liveT0)
	})
	m.Init()
	liveProbe(t, m)
	liveFullRead(t, m)
	liveProbe(t, m)
	if !m.nextAt.Equal(clock.now().Add(dashLiveInterval)) {
		t.Fatalf("next full read in %v, want the live interval", m.nextAt.Sub(clock.now()))
	}
	pending := liveNode(7, "OPEN", liveT0)
	pending["commits"] = map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": map[string]any{
		"state": "PENDING", "contexts": map[string]any{"totalCount": 0, "nodes": []any{}}}}}}}
	f.set(func() {
		f.checks["sha7"]++
		f.nodes["PR_7"] = pending
	})
	clock.advance(2 * time.Second)
	liveProbe(t, m)
	liveProbe(t, m)
	rollup := ""
	for _, p := range m.in.Res.OtherPRs.Items {
		if p.Number == 7 {
			rollup = p.Rollup
		}
	}
	if rollup != "PENDING" {
		t.Fatalf("the probe did not read the checks in progress of #7: rollup %q", rollup)
	}
	if !m.nextAt.Equal(m.lastFetch.Add(15 * time.Second)) {
		t.Errorf("next full read %v after the last one, want the plain interval", m.nextAt.Sub(m.lastFetch))
	}
}

func TestDashLive_FullReadInterval(t *testing.T) {
	m, _ := newTestDashTUI(t, true)
	m.interval = 15 * time.Second
	if got := m.fullInterval(); got != 15*time.Second {
		t.Errorf("without the probe: %s", got)
	}
	m.live, m.probeEvery = &dashLive{}, time.Second
	if got := m.fullInterval(); got != dashLiveInterval {
		t.Errorf("with the probe: %s, want %s", got, dashLiveInterval)
	}
	// --interval is kept as given.
	m.intervalSet = true
	if got := m.fullInterval(); got != 15*time.Second {
		t.Errorf("with --interval: %s", got)
	}
	m.intervalSet, m.interval = false, 2*time.Minute
	if got := m.fullInterval(); got != 2*time.Minute {
		t.Errorf("a longer default: %s", got)
	}
}

func TestDashLive_ProbeFailures(t *testing.T) {
	m, clock := newTestDashTUI(t, true)
	m.interval, m.live, m.probeEvery = 15*time.Second, &dashLive{}, time.Second
	m.Init()
	m.Update(okResult(m))
	if !strings.Contains(m.status(), "live · checks every 1s · full refresh in 60s") {
		t.Errorf("status = %q", m.status())
	}

	// Three failed probes in a row: the full read takes over at its plain
	// interval, and the header says why.
	for range dashProbeFailLimit {
		m.Update(dashProbeMsg{err: errors.New("dial tcp: no route")})
	}
	if m.fullInterval() != 15*time.Second || !m.nextAt.Equal(clock.now().Add(15*time.Second)) {
		t.Errorf("after the failures: full read every %s, next in %v", m.fullInterval(), m.nextAt.Sub(clock.now()))
	}
	if st := m.status(); !strings.Contains(st, "auto-refresh on") || !strings.Contains(st, "live check failed: dial tcp") {
		t.Errorf("status = %q", st)
	}
	m.Update(dashProbeMsg{})
	if m.probeFails != 0 || m.fullInterval() != dashLiveInterval || !strings.Contains(m.status(), "live ·") {
		t.Errorf("after a good probe: %d failures, status %q", m.probeFails, m.status())
	}

	// GitHub limits the probe's own requests: the probe waits for the reset
	// and then asks half as often. The full read uses another limit, and goes
	// on at its plain interval.
	reset := clock.now().Add(time.Minute)
	m.Update(dashProbeMsg{err: &ghapi.RateLimitError{Status: "429", Reset: reset}, slow: true})
	if m.limited() || m.probeEvery != 2*time.Second || m.fullInterval() != 15*time.Second || !m.nextAt.Equal(clock.now().Add(15*time.Second)) {
		t.Fatalf("a limited probe: limited %v, probe every %s, full read every %s, next in %v", m.limited(), m.probeEvery, m.fullInterval(), m.nextAt.Sub(clock.now()))
	}
	if st := m.status(); !strings.Contains(st, "auto-refresh on") || !strings.Contains(st, "live paused · rate limited until") {
		t.Errorf("status = %q", st)
	}
	m.Update(dashProbeTickMsg{gen: m.probeGen})
	if m.probing {
		t.Error("a probe started during its rate limit")
	}
	for range 6 {
		m.Update(dashProbeMsg{err: &ghapi.RateLimitError{Status: "429", Reset: reset}, slow: true})
	}
	if m.probeEvery != dashProbeMax {
		t.Errorf("probe every %s, want the cap %s", m.probeEvery, dashProbeMax)
	}
	clock.advance(time.Minute)
	if m.fullInterval() != dashLiveInterval {
		t.Errorf("after the reset the full read is every %s, want the live interval", m.fullInterval())
	}
	m.Update(dashProbeTickMsg{gen: m.probeGen})
	if !m.probing {
		t.Fatal("no probe started after the reset")
	}

	// A limit of the direct read is the limit of the full read too: both wait,
	// and the pace of the probe stays.
	every := m.probeEvery
	reset = clock.now().Add(time.Minute)
	m.Update(dashProbeMsg{err: &ghapi.RateLimitError{Status: "403", Reset: reset}})
	if !m.limited() || m.probeEvery != every {
		t.Fatalf("a limited direct read: limited %v, probe every %s", m.limited(), m.probeEvery)
	}
	m.Update(dashProbeTickMsg{gen: m.probeGen})
	if m.probing {
		t.Error("a probe started during the rate limit of the direct read")
	}
	clock.advance(time.Minute)
	m.Update(dashProbeTickMsg{gen: m.probeGen})
	if !m.probing {
		t.Fatal("no probe started after the reset of the direct read")
	}

	// An account has no feed: the plain auto-refresh stays, with no warning.
	m.Update(dashProbeMsg{err: ghapi.ErrNoIssueFeed})
	if m.live != nil || m.fullInterval() != 15*time.Second || strings.Contains(m.status(), "live") {
		t.Errorf("no feed: live %v, status %q", m.live != nil, m.status())
	}
	m.Update(dashProbeTickMsg{gen: m.probeGen})
	if m.probing {
		t.Error("a probe started without a feed")
	}
}

func TestDashLive_WatchOffStopsTheProbe(t *testing.T) {
	m, clock := newTestDashTUI(t, true)
	m.interval, m.live, m.probeEvery = 15*time.Second, &dashLive{}, time.Second
	m.Init()
	if !m.probing {
		t.Fatal("Init started no probe")
	}
	m.Update(okResult(m))
	m.Update(dashProbeMsg{})
	old := m.probeGen
	m.Update(key("w"))
	m.Update(dashProbeTickMsg{gen: old})
	if m.probing {
		t.Error("a probe started with auto-refresh off")
	}
	// Auto-refresh is off, so nothing pulls a full read forward.
	m.Update(dashProbeMsg{needFull: true})
	if m.scheduled {
		t.Error("a full read was scheduled with auto-refresh off")
	}
	clock.advance(5 * time.Second)
	m.Update(key("w"))
	if !m.probing || m.probeGen == old {
		t.Errorf("w on: probing %v, generation %d (was %d)", m.probing, m.probeGen, old)
	}
	if !m.scheduled || !m.nextAt.Equal(clock.now().Add(dashLiveInterval-5*time.Second)) {
		t.Errorf("w on: next full read in %v, want the rest of the live interval", m.nextAt.Sub(clock.now()))
	}
	m.Update(dashProbeTickMsg{gen: old})
	m.Update(dashProbeMsg{})
	m.Update(dashProbeTickMsg{gen: old})
	if m.probing {
		t.Error("a tick of the old generation started a probe")
	}
}

// Only an org has the feed.
func TestDashLive_ForAnOrgAndARepository(t *testing.T) {
	for prefix, want := range map[string]bool{"org:o": true, "user:o": false, "repo:o/r": true} {
		m, _ := newTestDashTUI(t, true)
		m.goLive(dashEnv{client: &ghapi.Client{}, prefix: prefix}, time.Second)
		if (m.live != nil) != want {
			t.Errorf("%s: live = %v, want %v", prefix, m.live != nil, want)
		}
	}
	m, _ := newTestDashTUI(t, true)
	if m.goLive(dashEnv{client: &ghapi.Client{}, prefix: "org:o"}, 0); m.live != nil {
		t.Error("--probe 0 left the probe on")
	}
}

func TestDashCmdProbeFlag(t *testing.T) {
	withAgentMode(t, false)
	r, oid := dashCmdRepo(t)
	srv := (&dashFake{}).server(t, oid)
	if _, err := runDashCmd(t, r.Dir, srv, "tok", "--probe", "500ms"); err == nil || !strings.Contains(err.Error(), "minimum") {
		t.Errorf("--probe 500ms: err = %v", err)
	}
	for _, v := range []string{"0", "1s"} {
		if _, err := runDashCmd(t, r.Dir, srv, "tok", "--probe", v); err != nil {
			t.Errorf("--probe %s: err = %v", v, err)
		}
	}
	if def := newDashCmd().Flags().Lookup("probe").DefValue; def != "1s" {
		t.Errorf("--probe default = %s, want 1s", def)
	}
}

func TestApplyDashItems_Repository(t *testing.T) {
	base := ghapi.DashResult{
		HasRepo: true, Viewer: "me", RepoIssues: 5,
		MyPRs:      ghapi.DashPRList{Total: 1, Items: []ghapi.DashPR{livePR(1, "me")}},
		RepoOpen:   ghapi.DashPRList{Total: 2, Items: []ghapi.DashPR{livePR(1, "me"), livePR(2, "you")}},
		RepoMerged: ghapi.DashPRList{Total: 1, Items: []ghapi.DashPR{livePR(9, "you")}},
		Unassigned: ghapi.DashIssueList{Total: 1, Items: []ghapi.DashIssue{liveIssue(20, "you")}},
	}
	apply := func(replace bool, items ghapi.DashItemsResult) (*ghapi.DashResult, bool) {
		items.Viewer = "me"
		out, known := applyDashItems(dashInputs{Res: &base}, &items, replace)
		return out.Res, known
	}
	pr := func(n int, author, state string) ghapi.DashItemsResult {
		p := livePR(n, author)
		p.State, p.Rollup = state, "SUCCESS"
		return ghapi.DashItemsResult{PRs: []ghapi.DashPR{p}}
	}
	issue := func(n int, state string, assigned ...string) ghapi.DashItemsResult {
		is := liveIssue(n, "you", assigned...)
		is.State = state
		return ghapi.DashItemsResult{Issues: []ghapi.DashIssue{is}}
	}

	res, known := apply(true, pr(3, "you", "OPEN"))
	if !known || !slices.Equal(prNumbers(res.RepoOpen), []int{3, 1, 2}) || res.RepoOpen.Total != 3 || len(res.OtherPRs.Items) != 0 || res.MyPRs.Total != 1 {
		t.Errorf("a new pull request: known=%v open=%v (%d) others=%v", known, prNumbers(res.RepoOpen), res.RepoOpen.Total, prNumbers(res.OtherPRs))
	}
	res, known = apply(true, pr(1, "me", "MERGED"))
	if !known || !slices.Equal(prNumbers(res.RepoOpen), []int{2}) || len(res.MyPRs.Items) != 0 || !slices.Equal(prNumbers(res.RepoMerged), []int{1, 9}) || res.RepoMerged.Items[0].Rollup != "" {
		t.Errorf("merged: known=%v open=%v mine=%v merged=%+v", known, prNumbers(res.RepoOpen), prNumbers(res.MyPRs), res.RepoMerged)
	}
	edited := pr(9, "you", "MERGED")
	edited.PRs[0].Title = "edited"
	if res, _ = apply(true, edited); len(res.RepoMerged.Items) != 1 || res.RepoMerged.Items[0].Title != "edited" {
		t.Errorf("an edited merged one: merged=%+v", res.RepoMerged)
	}
	if res, known = apply(true, pr(2, "you", "CLOSED")); !known || !slices.Equal(prNumbers(res.RepoOpen), []int{1}) || len(res.RepoMerged.Items) != 1 {
		t.Errorf("closed: known=%v open=%v merged=%v", known, prNumbers(res.RepoOpen), prNumbers(res.RepoMerged))
	}
	// The open pull requests of a later full read are right: an older direct
	// read adds none, and only takes a closed one out.
	if res, _ = apply(false, pr(3, "you", "OPEN")); !slices.Equal(prNumbers(res.RepoOpen), []int{1, 2}) {
		t.Errorf("an open one under a later full read: open=%v", prNumbers(res.RepoOpen))
	}
	if res, _ = apply(false, pr(2, "you", "MERGED")); !slices.Equal(prNumbers(res.RepoOpen), []int{1}) {
		t.Errorf("a merged one under a later full read: open=%v", prNumbers(res.RepoOpen))
	}

	if res, known = apply(true, issue(20, "CLOSED")); !known || len(res.Unassigned.Items) != 0 || res.RepoIssues != 4 {
		t.Errorf("a closed issue: known=%v unassigned=%v open issues=%d", known, issueNumbers(res.Unassigned), res.RepoIssues)
	}
	if res, _ = apply(false, issue(20, "CLOSED")); res.RepoIssues != 5 {
		t.Errorf("a closed issue under a later full read: open issues=%d, want its count", res.RepoIssues)
	}
	if res, known = apply(true, issue(20, "OPEN", "you")); known || len(res.Unassigned.Items) != 0 {
		t.Errorf("an issue assigned to another user: known=%v unassigned=%v", known, issueNumbers(res.Unassigned))
	}
	if res, _ = apply(true, issue(21, "OPEN")); !slices.Equal(issueNumbers(res.Unassigned), []int{21, 20}) {
		t.Errorf("a new issue: unassigned=%v", issueNumbers(res.Unassigned))
	}

	// One page of more: only a full read has the row that moves up.
	base.RepoOpen.Total, base.Unassigned.Total = 30, 30
	if res, known = apply(true, pr(3, "you", "OPEN")); known || len(res.RepoOpen.Items) != 2 {
		t.Errorf("a new pull request for one page of many: known=%v open=%v", known, prNumbers(res.RepoOpen))
	}
	if res, known = apply(true, pr(2, "you", "CLOSED")); known || res.RepoOpen.Total != 29 {
		t.Errorf("closed on one page of many: known=%v total=%d", known, res.RepoOpen.Total)
	}
	if _, known = apply(true, issue(20, "CLOSED")); known {
		t.Error("an issue left one page of many, and no full read follows")
	}
	if !slices.Equal(prNumbers(base.RepoOpen), []int{1, 2}) || len(base.Unassigned.Items) != 1 || len(base.RepoMerged.Items) != 1 {
		t.Errorf("the input changed: %+v", base)
	}
}

func liveRepoFake(prs ...any) *liveFake {
	empty := map[string]any{"totalCount": 0, "nodes": []any{}}
	return &liveFake{
		feed: []map[string]any{liveFeedItem(7, "open", liveT0)},
		repo: map[string]any{
			"open": map[string]any{"totalCount": len(prs), "nodes": prs}, "merged": empty,
			"issues": map[string]any{"totalCount": 0}, "unassigned": empty,
		},
	}
}

func newLiveRepoScreen(t *testing.T, f *liveFake) (*dashTUI, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: liveT0}
	env := dashEnv{client: &ghapi.Client{Token: "tok", APIBase: f.server(t).URL}, runner: &git.ExecRunner{Dir: t.TempDir()}, prefix: "repo:o/r", remote: "origin"}
	m := newDashScreen(context.Background(), env, 15*time.Second, true)
	t.Cleanup(m.cancel)
	m.now, m.parts = clock.now, nil
	m.goLive(env, time.Second)
	return m, clock
}

func TestDashLive_RepositoryShowsAChangeWithNoFullRead(t *testing.T) {
	f := liveRepoFake(liveNode(7, "OPEN", liveT0))
	m, clock := newLiveRepoScreen(t, f)
	f.set(func() { f.nodes["PR_7"] = liveNode(7, "OPEN", liveT0) })
	m.Init()
	liveProbe(t, m)
	liveFullRead(t, m)
	liveProbe(t, m)
	if got := shownPRs(m); !slices.Equal(got, []int{7}) || m.fullInterval() != dashLiveInterval {
		t.Fatalf("start: PRs %v, full read every %s", got, m.fullInterval())
	}
	reads := m.seq

	clock.advance(5 * time.Second)
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(8, "open", clock.t), liveFeedItem(7, "closed", clock.t)}
		f.nodes["PR_7"], f.nodes["PR_8"] = liveNode(7, "MERGED", clock.t), liveNode(8, "OPEN", clock.t)
	})
	liveProbe(t, m)
	if got := shownPRs(m); !slices.Equal(got, []int{8}) || m.seq != reads {
		t.Errorf("after the probe: PRs %v after %d full reads, want #8 with none", got, m.seq-reads)
	}

	// A closed item that is not on the screen can change a count.
	clock.advance(time.Second)
	f.set(func() {
		f.feedETag++
		f.feed = []map[string]any{liveFeedItem(99, "closed", clock.t)}
	})
	msg := liveProbe(t, m)
	if !msg.needFull {
		t.Error("a closed item off the screen brought no full read")
	}
	for _, ids := range f.asked {
		if slices.Contains(ids, "PR_99") {
			t.Errorf("a closed item off the screen was read directly: %v", ids)
		}
	}
}

// A repository with issues turned off has an empty feed, also with open pull
// requests: the plain auto-refresh stays.
func TestDashLive_RepositoryWithNoFeedKeepsThePlainInterval(t *testing.T) {
	f := liveRepoFake(liveNode(7, "OPEN", liveT0))
	f.feed = []map[string]any{}
	m, _ := newLiveRepoScreen(t, f)
	m.Init()
	liveFullRead(t, m)
	liveProbe(t, m)
	if m.live != nil || m.fullInterval() != 15*time.Second {
		t.Errorf("live %v, full read every %s", m.live != nil, m.fullInterval())
	}
}

func TestDashLive_LocalStateKeepsThePlainInterval(t *testing.T) {
	m, clock := newTestDashTUI(t, true)
	m.interval, m.live, m.probeEvery = 15*time.Second, &dashLive{}, time.Second
	var asked []dashInputs
	m.reread = func(_ context.Context, in dashInputs) dashInputs {
		asked = append(asked, in)
		in.LocalNotes = []string{"local " + strconv.Itoa(len(asked))}
		return in
	}
	m.Init()
	res := &ghapi.DashResult{HasRepo: true, Viewer: "me", Notes: []string{"github"}, RepoOpen: ghapi.DashPRList{Total: 1, Items: []ghapi.DashPR{livePR(7, "you")}}}
	in := dashInputs{Scope: "repo:o/r", Now: clock.now(), Res: res}
	m.Update(dashResultMsg{seq: m.seq, snap: buildDashSnapshot(in), in: &in})

	m.Update(dashClockMsg{})
	if m.localInFlight {
		t.Fatal("a local read started right after a full read")
	}
	clock.advance(15 * time.Second)
	m.Update(dashClockMsg{})
	if !m.localInFlight || m.inFlight {
		t.Fatalf("after 15s: local read %v, full read %v, want only the local one", m.localInFlight, m.inFlight)
	}
	// The clock ticks while the read runs: that asks for no second one.
	clock.advance(time.Second)
	m.Update(dashClockMsg{})
	if m.localAgain {
		t.Error("a clock tick during the local read asked for one more")
	}
	stale := m.reread(m.ctx, *m.in)

	// A pull request changes during the local read: its row stays, and the
	// local state is read once more for it.
	edited := livePR(7, "you")
	edited.HeadOID, edited.UpdatedAt = "new", clock.now()
	m.Update(dashProbeMsg{items: &ghapi.DashItemsResult{Viewer: "me", PRs: []ghapi.DashPR{edited}}, at: clock.now()})
	m.Update(dashLocalMsg{seq: m.seq, in: stale})
	if got := m.in.Res.RepoOpen.Items[0].HeadOID; got != "new" || !slices.Equal(m.snap.Notes, []string{"github", "local 1"}) {
		t.Errorf("after the local read: head %q, notes %q", got, m.snap.Notes)
	}
	if !m.localInFlight {
		t.Fatal("no second local read for the changed pull request")
	}

	// The end of a read from before a full read is dropped. It says nothing
	// about the age of the state on the screen, and the read that a changed
	// pull request asked for still runs.
	m.localAgain = false
	at := m.localAt
	clock.advance(10 * time.Second)
	m.Update(dashLocalMsg{seq: m.seq - 1, in: dashInputs{LocalNotes: []string{"old"}}})
	if slices.Contains(m.snap.Notes, "old") || !m.localAt.Equal(at) || m.localInFlight {
		t.Errorf("a dropped local read: notes %q, read at %v (was %v), in flight %v", m.snap.Notes, m.localAt, at, m.localInFlight)
	}
	m.localInFlight, m.localAgain = true, true
	m.Update(dashLocalMsg{seq: m.seq - 1})
	if !m.localInFlight {
		t.Error("a dropped local read also dropped the one asked for after it")
	}
	m.localInFlight = false

	m.Update(key("w"))
	clock.advance(time.Minute)
	m.Update(dashClockMsg{})
	if m.localInFlight {
		t.Error("a local read started with auto-refresh off")
	}
}

func TestRereadDashLocal(t *testing.T) {
	repo, _ := dashLocalRepo(t)
	env := dashEnv{runner: &git.ExecRunner{Dir: repo.Dir}, remote: "origin"}
	env.memo = newDashMemo(env.runner)
	in := dashInputs{Res: &ghapi.DashResult{HasRepo: true}, Now: time.Now()}
	first := rereadDashLocal(context.Background(), env, in)
	if first.Local == nil {
		t.Fatalf("no local state: %q", first.LocalNotes)
	}
	repo.RunGit("branch", "made-later")
	second := rereadDashLocal(context.Background(), env, first)
	if len(second.Local.Branches) != len(first.Local.Branches)+1 {
		t.Errorf("%d branches, then %d after a new one", len(first.Local.Branches), len(second.Local.Branches))
	}
}
