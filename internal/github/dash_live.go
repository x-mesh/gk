package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ErrNoIssueFeed means that GitHub has no issue feed for the scope: the
// account is a user and not an org, or the token cannot read its issues. Only
// the first answer of a feed says so. After an answer with items, the same
// status is a failure that can pass.
//
// An empty feed of a repository means the same. A repository with issues
// turned off answers with an empty list, also when it has pull requests.
var ErrNoIssueFeed = errors.New("github has no issue feed for this scope")

// issueFeedPage is how many items one Poll reads. More than this many changes
// between two polls are left to the next full read of the caller.
const issueFeedPage = 50

// FeedItem is one issue or pull request of an IssueFeed.
type FeedItem struct {
	Repo      string // owner/name
	Number    int
	NodeID    string
	PR        bool
	Open      bool
	UpdatedAt time.Time
}

// IssueFeed lists the issues and pull requests of an org that the token can
// see, or of one repository, the most recently updated first. It keeps the ETag of its answer, so a
// Poll with no change is one conditional request. GitHub answers that with
// 304, which does not count against the primary rate limit.
type IssueFeed struct {
	Client *Client
	Org    string
	Repo   string // owner/name; when set, the feed is of this repository and not of Org

	etag     string
	answered bool
}

// Poll returns the newest page of the feed. changed is false when GitHub
// answered 304, and items is then nil.
func (f *IssueFeed) Poll(ctx context.Context) (items []FeedItem, changed bool, err error) {
	path := "/orgs/" + url.PathEscape(f.Org) + "/issues?filter=all&"
	if f.Repo != "" {
		path = "/repos/" + f.Repo + "/issues?"
	}
	path += fmt.Sprintf("state=all&sort=updated&direction=desc&per_page=%d", issueFeedPage)
	resp, err := f.Client.getConditional(ctx, path, f.etag)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, false, nil
	}
	if rl := asRateLimit(resp, time.Now()); rl != nil {
		return nil, false, rl
	}
	noFeed := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden
	switch {
	case resp.StatusCode == http.StatusOK:
	case noFeed && !f.answered:
		return nil, false, fmt.Errorf("%w (%s)", ErrNoIssueFeed, resp.Status)
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, false, fmt.Errorf("github issue feed returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var payload []struct {
		Number      int             `json:"number"`
		NodeID      string          `json:"node_id"`
		State       string          `json:"state"`
		UpdatedAt   time.Time       `json:"updated_at"`
		PullRequest json.RawMessage `json:"pull_request"`
		// The feed of an org has the first, and both feeds have the second.
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		RepositoryURL string `json:"repository_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, false, fmt.Errorf("decode issue feed: %w", err)
	}
	if f.Repo != "" && len(payload) == 0 {
		return nil, false, fmt.Errorf("%w (empty)", ErrNoIssueFeed)
	}
	items = make([]FeedItem, 0, len(payload))
	for _, p := range payload {
		repo := p.Repository.FullName
		if _, name, ok := strings.Cut(p.RepositoryURL, "/repos/"); ok && repo == "" {
			repo = name
		}
		items = append(items, FeedItem{
			Repo: repo, Number: p.Number, NodeID: p.NodeID,
			PR: len(p.PullRequest) > 0, Open: p.State == "open", UpdatedAt: p.UpdatedAt,
		})
	}
	f.etag, f.answered = resp.Header.Get("ETag"), true
	return items, true, nil
}

// HeadChecks is a commit whose checks a poller watches: the head of a pull
// request. It keeps the ETags of the commit's check runs and statuses.
type HeadChecks struct {
	Repo string // owner/name
	SHA  string

	runs, status string
}

// ChecksChanged reports whether the check runs or the statuses of h changed
// since the last call. The first call for a commit reports true: what changed
// before it is not known. It sends two conditional requests at the same time.
// When one of them fails and the other saw a change, it returns both the
// change and the error: the ETag of that change is used up.
func (c *Client) ChecksChanged(ctx context.Context, h *HeadChecks) (bool, error) {
	base := "/repos/" + h.Repo + "/commits/" + url.PathEscape(h.SHA)
	var runsChanged, statusChanged bool
	var runsErr, statusErr error
	var wg sync.WaitGroup
	wg.Go(func() { runsChanged, runsErr = c.etagChanged(ctx, base+"/check-runs?per_page=100", &h.runs) })
	wg.Go(func() { statusChanged, statusErr = c.etagChanged(ctx, base+"/status", &h.status) })
	wg.Wait()
	changed := runsChanged || statusChanged
	// A rate limit comes first, so the caller waits for its reset.
	var rl *RateLimitError
	if errors.As(runsErr, &rl) || errors.As(statusErr, &rl) {
		return changed, rl
	}
	if runsErr != nil {
		return changed, runsErr
	}
	return changed, statusErr
}

// etagChanged asks for path on the condition of *etag and keeps the ETag of a
// new answer. It reads no body.
func (c *Client) etagChanged(ctx context.Context, path string, etag *string) (bool, error) {
	resp, err := c.getConditional(ctx, path, *etag)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return false, nil
	}
	if rl := asRateLimit(resp, time.Now()); rl != nil {
		return false, rl
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("github %s returned %s", path, resp.Status)
	}
	*etag = resp.Header.Get("ETag")
	return true, nil
}

// DashItemsResult is one direct read of pull requests and issues.
type DashItemsResult struct {
	PRs    []DashPR
	Issues []DashIssue
	Viewer string
	Notes  []string
}

// DashItems reads the pull requests and issues with the given node IDs. It
// reads them directly and not through the search index, so the answer is
// current when a search still returns the state from before. Each pull request
// carries ReviewRequested and TeamReview, and each issue State and Assigned,
// which the dashboard searches do not read. An ID that GitHub cannot resolve is
// left out, and so is a node with an error in one of its fields.
func (c *Client) DashItems(ctx context.Context, ids []string, reviewContext string) (*DashItemsResult, error) {
	if c.Token == "" {
		return nil, ErrNoToken
	}
	status, decl := "", "$ids: [ID!]!"
	vars := map[string]any{"ids": ids}
	if reviewContext != "" {
		status, decl = dashReviewStatus, decl+", $rc: String!"
		vars["rc"] = reviewContext
	}
	query := fmt.Sprintf(dashPRFragment, status) + "\n" + dashIssueFragment + "\n" + `query(` + decl + `) {
  nodes(ids: $ids) {
    __typename
    ... on PullRequest { ...DashPR reviewRequests(first: 20) { totalCount nodes { requestedReviewer { __typename ... on User { login } } } } }
    ... on Issue { ...DashIssue issueState: state assigned: assignees(first: 20) { nodes { login } } }
  }
  viewer { login }
}
`
	var data struct {
		Nodes  []json.RawMessage `json:"nodes"`
		Viewer struct {
			Login string `json:"login"`
		} `json:"viewer"`
	}
	// A node that is gone, or that the token cannot read, is null with an
	// error of its own: that is not a note for the screen. An error below a
	// node is one: the node lacks a field, and would read as a pull request
	// with no review requests or no checks.
	partial := map[int]bool{}
	notes, err := c.graphqlSkip(ctx, "items", query, vars, &data, func(e graphqlError) bool {
		if len(e.Path) < 2 || e.Path[0] != "nodes" {
			return false
		}
		if len(e.Path) == 2 {
			return true
		}
		if i, ok := e.Path[1].(float64); ok {
			partial[int(i)] = true
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	res := &DashItemsResult{Viewer: data.Viewer.Login, Notes: notes}
	for i, raw := range data.Nodes {
		if partial[i] {
			continue
		}
		var kind struct {
			Typename string `json:"__typename"`
		}
		if json.Unmarshal(raw, &kind) != nil {
			continue
		}
		switch kind.Typename {
		case "PullRequest":
			var n struct {
				dashPRNode
				ReviewRequests struct {
					Total int `json:"totalCount"`
					Nodes []struct {
						Reviewer *dashLogin `json:"requestedReviewer"`
					} `json:"nodes"`
				} `json:"reviewRequests"`
			}
			if err := json.Unmarshal(raw, &n); err != nil {
				return nil, fmt.Errorf("decode github items query: %w", err)
			}
			pr := n.pr()
			for _, r := range n.ReviewRequests.Nodes {
				if r.Reviewer != nil && r.Reviewer.Login != "" {
					pr.ReviewRequested = append(pr.ReviewRequested, r.Reviewer.Login)
				}
			}
			pr.TeamReview = n.ReviewRequests.Total > len(pr.ReviewRequested)
			res.PRs = append(res.PRs, pr)
		case "Issue":
			var n struct {
				dashIssueNode
				State    string `json:"issueState"`
				Assigned struct {
					Nodes []dashLogin `json:"nodes"`
				} `json:"assigned"`
			}
			if err := json.Unmarshal(raw, &n); err != nil {
				return nil, fmt.Errorf("decode github items query: %w", err)
			}
			is := n.issue()
			is.State = n.State
			for _, a := range n.Assigned.Nodes {
				is.Assigned = append(is.Assigned, a.Login)
			}
			res.Issues = append(res.Issues, is)
		}
	}
	return res, nil
}
