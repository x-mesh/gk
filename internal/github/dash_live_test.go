package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIssueFeed_PollIsConditional(t *testing.T) {
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The newest changes come first, so that one page holds them.
		want := url.Values{"filter": {"all"}, "state": {"all"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"50"}}
		if r.URL.Path != "/orgs/o/issues" || !reflect.DeepEqual(r.URL.Query(), want) {
			t.Errorf("request = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		switch {
		case status == http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		case status != 0:
			w.WriteHeader(status)
		case r.Header.Get("If-None-Match") == `"f1"`:
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Header().Set("ETag", `"f1"`)
			writeJSON(t, w, []map[string]any{
				{"number": 7, "node_id": "PR_7", "state": "open", "updated_at": "2026-11-17T01:00:00Z", "pull_request": map[string]any{"url": "u"}, "repository": map[string]any{"full_name": "o/r"}},
				{"number": 70, "node_id": "I_70", "state": "closed", "updated_at": "2026-11-17T00:59:00Z", "repository": map[string]any{"full_name": "o/s"}},
			})
		}
	}))
	defer srv.Close()
	f := &IssueFeed{Client: &Client{APIBase: srv.URL, Token: "tok"}, Org: "o"}

	items, changed, err := f.Poll(context.Background())
	if err != nil || !changed || len(items) != 2 {
		t.Fatalf("first poll: items=%+v changed=%v err=%v", items, changed, err)
	}
	want := FeedItem{Repo: "o/r", Number: 7, NodeID: "PR_7", PR: true, Open: true, UpdatedAt: time.Date(2026, 11, 17, 1, 0, 0, 0, time.UTC)}
	if items[0] != want || items[1].PR || items[1].Open || items[1].Repo != "o/s" {
		t.Errorf("items = %+v", items)
	}
	if items, changed, err := f.Poll(context.Background()); err != nil || changed || items != nil {
		t.Errorf("second poll: items=%v changed=%v err=%v, want a 304", items, changed, err)
	}

	// An account that is not an org, or one that the token cannot read: the
	// first answer of a feed says so. After an answer with items, the same
	// status is a failure that can pass.
	var rl *RateLimitError
	for _, status = range []int{http.StatusNotFound, http.StatusForbidden} {
		fresh := &IssueFeed{Client: f.Client, Org: "o"}
		if _, _, err := fresh.Poll(context.Background()); !errors.Is(err, ErrNoIssueFeed) {
			t.Errorf("status %d on the first poll: err = %v, want ErrNoIssueFeed", status, err)
		}
		if _, _, err := f.Poll(context.Background()); err == nil || errors.Is(err, ErrNoIssueFeed) || errors.As(err, &rl) {
			t.Errorf("status %d after an answer: err = %v, want a plain failure", status, err)
		}
	}
	status = http.StatusTooManyRequests
	if _, _, err := f.Poll(context.Background()); !errors.As(err, &rl) {
		t.Errorf("rate limited: err = %v", err)
	}
	status = http.StatusBadGateway
	if _, _, err := f.Poll(context.Background()); err == nil || errors.Is(err, ErrNoIssueFeed) || errors.As(err, &rl) {
		t.Errorf("502: err = %v, want a plain failure", err)
	}
	// A failure keeps the ETag, so the next poll is conditional again.
	status = 0
	if _, changed, err := f.Poll(context.Background()); err != nil || changed {
		t.Errorf("poll after the failures: changed=%v err=%v", changed, err)
	}
}

func TestChecksChanged(t *testing.T) {
	var mu sync.Mutex
	etags := map[string]string{"check-runs": `"r1"`, "status": `"s1"`}
	limited, statusDown := false, false
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, r.URL.Path)
		if limited {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		part := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if statusDown && part == "status" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		etag := etags[part]
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		writeJSON(t, w, map[string]any{})
	}))
	defer srv.Close()
	c := &Client{APIBase: srv.URL, Token: "tok"}
	h := &HeadChecks{Repo: "o/r", SHA: "abc123"}
	ask := func() (bool, error) { return c.ChecksChanged(context.Background(), h) }

	// What changed before the first ask is unknown, so it reports a change.
	if changed, err := ask(); err != nil || !changed {
		t.Fatalf("first ask: changed=%v err=%v", changed, err)
	}
	if len(paths) != 2 || !strings.HasPrefix(paths[0], "/repos/o/r/commits/abc123/") {
		t.Errorf("paths = %v", paths)
	}
	if changed, err := ask(); err != nil || changed {
		t.Errorf("no change: changed=%v err=%v", changed, err)
	}
	for _, part := range []string{"check-runs", "status"} {
		mu.Lock()
		etags[part] += "x"
		mu.Unlock()
		if changed, err := ask(); err != nil || !changed {
			t.Errorf("%s changed: changed=%v err=%v", part, changed, err)
		}
		if changed, err := ask(); err != nil || changed {
			t.Errorf("after %s: changed=%v err=%v", part, changed, err)
		}
	}
	// One request fails and the other sees a change: the change is reported
	// with the error, because the next ask would not see it again.
	mu.Lock()
	etags["check-runs"] += "x"
	statusDown = true
	mu.Unlock()
	var rl *RateLimitError
	if changed, err := ask(); !changed || err == nil || errors.As(err, &rl) {
		t.Errorf("a change next to a failure: changed=%v err=%v", changed, err)
	}
	mu.Lock()
	statusDown = false
	mu.Unlock()
	if changed, err := ask(); err != nil || changed {
		t.Errorf("after the failure: changed=%v err=%v", changed, err)
	}
	mu.Lock()
	limited = true
	mu.Unlock()
	if _, err := ask(); !errors.As(err, &rl) {
		t.Errorf("rate limited: err = %v", err)
	}
}

func TestDashItems(t *testing.T) {
	pr := dashPRNodeJSON(78, "fix/a")
	pr["__typename"], pr["id"] = "PullRequest", "PR_78"
	pr["reviewRequests"] = map[string]any{"totalCount": 3, "nodes": []any{
		map[string]any{"requestedReviewer": map[string]any{"__typename": "User", "login": "me"}},
		map[string]any{"requestedReviewer": map[string]any{"__typename": "Team"}},
		map[string]any{"requestedReviewer": nil},
	}}
	issue := dashIssueNodeJSON(70)
	issue["__typename"], issue["issueState"] = "Issue", "CLOSED"
	issue["assigned"] = map[string]any{"nodes": []any{map[string]any{"login": "me"}, map[string]any{"login": "you"}}}
	// GitHub could not read the review requests of this one: the rest of the
	// node is there, with an error for the field.
	partial := dashPRNodeJSON(79, "fix/b")
	partial["__typename"], partial["id"], partial["reviewRequests"] = "PullRequest", "PR_79", nil
	nodes := map[string]map[string]any{"PR_78": pr, "I_70": issue, "PR_79": partial}

	var got dashReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		// The answer has one node for each ID, in the order of the request.
		ids, _ := got.Variables["ids"].([]any)
		out, errs := []any{}, []any{}
		for i, id := range ids {
			n, ok := nodes[fmt.Sprint(id)]
			switch {
			case !ok:
				// The node that is gone comes back as null with its own error.
				out = append(out, nil)
				errs = append(errs, map[string]any{"type": "NOT_FOUND", "path": []any{"nodes", i}, "message": "Could not resolve to a node"})
			case n["id"] == "PR_79":
				out = append(out, n)
				errs = append(errs, map[string]any{"type": "SERVICE_UNAVAILABLE", "path": []any{"nodes", i, "reviewRequests"}, "message": "review requests are not available"})
			default:
				out = append(out, n)
			}
		}
		writeJSON(t, w, map[string]any{"data": map[string]any{"nodes": out, "viewer": map[string]any{"login": "me"}}, "errors": errs})
	}))
	defer srv.Close()
	c := &Client{APIBase: srv.URL, Token: "tok"}

	res, err := c.DashItems(context.Background(), []string{"I_70", "GONE", "PR_78"}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Query, "nodes(ids: $ids)") || !strings.Contains(got.Query, "context(name: $rc)") || got.Variables["rc"] != "reviewer" {
		t.Errorf("query = %s\nvariables = %v", got.Query, got.Variables)
	}
	if ids := got.Variables["ids"]; !reflect.DeepEqual(ids, []any{"I_70", "GONE", "PR_78"}) {
		t.Errorf("ids = %v", ids)
	}
	if len(res.PRs) != 1 || len(res.Issues) != 1 || len(res.Notes) != 0 {
		t.Fatalf("res = %+v", res)
	}
	p := res.PRs[0]
	if p.NodeID != "PR_78" || p.Number != 78 || p.Rollup != "SUCCESS" || len(p.Checks) != 2 || len(p.ReviewRequested) != 1 || p.ReviewRequested[0] != "me" || !p.TeamReview {
		t.Errorf("pr = %+v", p)
	}
	is := res.Issues[0]
	if is.Number != 70 || is.State != "CLOSED" || len(is.Assigned) != 2 || is.Assigned[0] != "me" || len(is.LinkedPRs) != 1 {
		t.Errorf("issue = %+v", is)
	}
	if res.Viewer != "me" {
		t.Errorf("viewer = %q", res.Viewer)
	}

	// A node that came with an error in one of its fields is not whole: it is
	// left out like one that is gone, and the error is a note.
	res, err = c.DashItems(context.Background(), []string{"PR_79", "PR_78"}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.PRs) != 1 || res.PRs[0].NodeID != "PR_78" || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "review requests are not available") {
		t.Errorf("with a node that is not whole: PRs %+v, notes %q", res.PRs, res.Notes)
	}

	if _, err := c.DashItems(context.Background(), []string{"PR_78"}, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Query, "$rc") {
		t.Errorf("query without a review context names $rc:\n%s", got.Query)
	}
	if _, err := (&Client{APIBase: srv.URL}).DashItems(context.Background(), []string{"PR_78"}, ""); !errors.Is(err, ErrNoToken) {
		t.Errorf("no token: err = %v", err)
	}
}

func TestIssueFeed_Repository(t *testing.T) {
	body := []map[string]any{{"number": 7, "node_id": "PR_7", "state": "open", "updated_at": "2026-11-17T01:00:00Z", "pull_request": map[string]any{"url": "u"}, "repository_url": "https://ghe.example/api/v3/repos/O/r"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := url.Values{"state": {"all"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"50"}}
		if r.URL.Path != "/repos/o/r/issues" || !reflect.DeepEqual(r.URL.Query(), want) {
			t.Errorf("request = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		writeJSON(t, w, body)
	}))
	defer srv.Close()
	f := &IssueFeed{Client: &Client{APIBase: srv.URL, Token: "tok"}, Repo: "o/r"}
	// The name is GitHub's own, which can differ in case from the one asked.
	items, _, err := f.Poll(context.Background())
	if err != nil || len(items) != 1 || items[0].Repo != "O/r" || !items[0].PR {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
	// Issues turned off: the feed is empty, whatever pull requests there are.
	body = []map[string]any{}
	if _, _, err := f.Poll(context.Background()); !errors.Is(err, ErrNoIssueFeed) {
		t.Errorf("an empty feed: err = %v, want ErrNoIssueFeed", err)
	}
}
