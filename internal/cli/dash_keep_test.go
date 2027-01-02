package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
)

const (
	dashPRRead    = "mine: search"
	dashIssueRead = "assigned: search"
)

// dashPartServer answers as dashFake, except that a query with the text in
// fail answers 502.
func dashPartServer(t *testing.T, oid string) (srv *httptest.Server, fail *atomic.Value) {
	fail = &atomic.Value{}
	fail.Store("")
	return dashListServer(t, oid, func(w http.ResponseWriter, _ *http.Request, body string) bool {
		part := fail.Load().(string)
		if part == "" || !strings.Contains(body, part) {
			return false
		}
		w.WriteHeader(http.StatusBadGateway)
		return true
	}), fail
}

func dashPartScreen(t *testing.T, scope string) (*dashTUI, dashEnv, *atomic.Value) {
	t.Helper()
	resetForecastMemo()
	r, oid := dashCmdRepo(t)
	srv, fail := dashPartServer(t, oid)
	env := dashEnv{client: &ghapi.Client{Token: "tok", APIBase: srv.URL}, runner: &git.ExecRunner{Dir: r.Dir}, remote: "origin", baseBranch: "main", prefix: scope}
	m := newDashScreen(context.Background(), env, 15*time.Second, true)
	t.Cleanup(m.cancel)
	m.goLive(env, time.Second)
	m.parts = nil
	m.width, m.vp.Width, m.vp.Height = 160, 160, 60
	return m, env, fail
}

func TestDashScreenKeepsTheRowsOfAFailedQuery(t *testing.T) {
	const prRow, issueRow = "feat: a dashboard", "track the dashboard"
	for _, tc := range []struct{ name, scope, fail string }{
		{"PRs of a repository", "repo:o/r", dashPRRead},
		{"issues of a repository", "repo:o/r", dashIssueRead},
		{"PRs of an org", "org:o", dashPRRead},
		{"issues of an org", "org:o", dashIssueRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, fail := dashPartScreen(t, tc.scope)
			read := func() {
				t.Helper()
				m.scheduled = false
				m.Update(m.startFetch()())
			}
			check := func(when string, failed bool) {
				t.Helper()
				view := m.View()
				if !strings.Contains(view, prRow) || !strings.Contains(view, issueRow) {
					t.Fatalf("%s: a row is missing:\n%s", when, view)
				}
				if strings.Contains(view, "could not refresh: ") != failed {
					t.Errorf("%s: error shown = %v, want %v:\n%s", when, !failed, failed, view)
				}
				if tc.scope == "repo:o/r" && (!strings.Contains(view, "Forecast") || !strings.Contains(view, "ready to merge")) {
					t.Errorf("%s: the forecast of the PRs is missing:\n%s", when, view)
				}
			}
			read()
			check("first read", false)
			if m.fullInterval() != dashLiveInterval {
				t.Fatalf("full read every %s, want the live interval", m.fullInterval())
			}
			since := m.in.PRsAt
			if tc.fail == dashIssueRead {
				since = m.in.IssuesAt
			}

			fail.Store(tc.fail)
			for _, when := range []string{"failed read", "second failed read"} {
				read()
				check(when, true)
				if wait := time.Until(m.nextAt); !m.scheduled || wait > m.interval || wait < m.interval/2 {
					t.Errorf("%s: next read scheduled = %v in %s, want in %s", when, m.scheduled, wait, m.interval)
				}
				if !strings.Contains(m.View(), "last read "+since.Local().Format("15:04:05")) {
					t.Errorf("%s: no time of the last good read:\n%s", when, m.View())
				}
				if (&dashCache{}).encode(*m.snap, m.in.Res) != nil {
					t.Errorf("%s: saved as a whole snapshot", when)
				}
			}
			// The probe and the local read build the screen again.
			m.show(*m.in)
			check("shown again", true)
			if tc.scope == "repo:o/r" {
				m.Update(m.startLocal()())
				check("local read", true)
			}

			fail.Store("")
			read()
			check("recovered", false)
			if m.fullInterval() != dashLiveInterval {
				t.Errorf("recovered: full read every %s", m.fullInterval())
			}
		})
	}
}

// The direct reads of the probe go on for the rows that stay.
func TestDashScreenUpdatesKeptRows(t *testing.T) {
	m, _, fail := dashPartScreen(t, "repo:o/r")
	m.Update(m.startFetch()())
	fail.Store(dashPRRead)
	m.Update(m.startFetch()())

	// This direct read was sent before the next full read and ends during it.
	at := m.now()
	result := m.startFetch()()
	pr := m.in.Res.RepoOpen.Items[0]
	pr.Title, pr.UpdatedAt = "edited", at
	m.probing = true
	m.Update(dashProbeMsg{at: at, items: &ghapi.DashItemsResult{Viewer: "me", PRs: []ghapi.DashPR{pr}}})
	if !strings.Contains(m.View(), "edited") {
		t.Fatalf("the direct read does not show:\n%s", m.View())
	}
	m.Update(result)
	if !strings.Contains(m.View(), "edited") {
		t.Errorf("the failed read took the change back:\n%s", m.View())
	}

	pr.State, pr.UpdatedAt = "CLOSED", m.now()
	m.probing = true
	m.Update(dashProbeMsg{at: m.now(), items: &ghapi.DashItemsResult{Viewer: "me", PRs: []ghapi.DashPR{pr}}})
	if got := shownPRs(m); len(got) != 0 {
		t.Errorf("PRs = %v after the PR closed", got)
	}
}

// The screen opens with the rows of the last run, and the first read fails for
// one of the two lists.
func TestDashScreenKeepsTheSavedRowsOfAFailedQuery(t *testing.T) {
	m, env, fail := dashPartScreen(t, "repo:o/r")
	cache := openDashCache(context.Background(), env)
	m.Update(m.startFetch()())
	cache.store(cache.encode(*m.snap, m.in.Res))

	for _, part := range []string{dashPRRead, dashIssueRead} {
		m2 := newDashScreen(context.Background(), env, 15*time.Second, true)
		t.Cleanup(m2.cancel)
		m2.parts = nil
		m2.width, m2.vp.Width, m2.vp.Height = 160, 160, 60
		m2.openSaved(cache, env.prefix)
		fail.Store(part)
		for range 2 {
			m2.Update(m2.startFetch()())
			m2.show(*m2.in)
			view := m2.View()
			if !strings.Contains(view, "feat: a dashboard") || !strings.Contains(view, "track the dashboard") || !strings.Contains(view, "could not refresh: ") || !strings.Contains(view, "ready to merge") {
				t.Errorf("%s: a row, the forecast, or the error is missing:\n%s", part, view)
			}
		}
	}
}

func TestDashScreenFailedQueryWithNoRowsToKeep(t *testing.T) {
	m, _, fail := dashPartScreen(t, "repo:o/r")
	fail.Store(dashPRRead)
	m.Update(m.startFetch()())
	if view := m.View(); !strings.Contains(view, "could not read: ") || strings.Contains(view, "none") || !strings.Contains(view, "track the dashboard") {
		t.Errorf("view:\n%s", view)
	}
}

// The rows of the last run take the direct reads of the probe too: one that
// ends before the first read fails, and one that ends after it.
func TestDashScreenUpdatesSavedRows(t *testing.T) {
	m, env, fail := dashPartScreen(t, "repo:o/r")
	cache := openDashCache(context.Background(), env)
	m.cache = cache
	m.Update(m.startFetch()())
	for _, l := range []ghapi.DashPRList{m.in.Res.MyPRs, m.in.Res.ReviewPRs, m.in.Res.RepoOpen} {
		for i := range l.Items {
			l.Items[i].NodeID = "PR_7"
		}
	}
	if len(m.probeWatch().heads) != 1 {
		t.Fatal("the probe does not watch the head of the PR")
	}
	m.save()()
	pr, issue := m.in.Res.RepoOpen.Items[0], m.in.Res.Assigned.Items[0]

	open := func(t *testing.T, part string) *dashTUI {
		m := newDashScreen(context.Background(), env, 15*time.Second, true)
		t.Cleanup(m.cancel)
		m.goLive(env, time.Second)
		m.parts = nil
		m.width, m.vp.Width, m.vp.Height = 160, 160, 60
		m.openSaved(cache, env.prefix)
		if !m.saved {
			t.Fatal("the screen did not open with the saved rows")
		}
		fail.Store(part)
		return m
	}
	for _, tc := range []struct {
		name, part, row string
		items           func(title, state string, at time.Time) *ghapi.DashItemsResult
	}{
		{"PR", dashPRRead, pr.Title, func(title, state string, at time.Time) *ghapi.DashItemsResult {
			p := pr
			p.Title, p.State, p.UpdatedAt = title, state, at
			return &ghapi.DashItemsResult{Viewer: "me", PRs: []ghapi.DashPR{p}}
		}},
		{"issue", dashIssueRead, issue.Title, func(title, state string, at time.Time) *ghapi.DashItemsResult {
			is := issue
			is.Title, is.State, is.Assigned, is.UpdatedAt = title, state, []string{"me"}, at
			return &ghapi.DashItemsResult{Viewer: "me", Issues: []ghapi.DashIssue{is}}
		}},
	} {
		direct := func(m *dashTUI, title, state string) {
			m.probing = true
			m.Update(dashProbeMsg{at: m.now(), items: tc.items(title, state, m.now())})
		}
		t.Run(tc.name+" after the failed read", func(t *testing.T) {
			m := open(t, tc.part)
			m.Update(m.startFetch()())
			if !strings.Contains(m.View(), tc.row) {
				t.Fatalf("the saved row is missing:\n%s", m.View())
			}
			direct(m, "edited", "OPEN")
			if view := m.View(); !strings.Contains(view, "edited") || strings.Contains(view, tc.row) || !strings.Contains(view, "could not refresh: ") {
				t.Errorf("the direct read does not show:\n%s", view)
			}
			direct(m, "edited", "CLOSED")
			if strings.Contains(m.View(), "edited") {
				t.Errorf("the closed row stays:\n%s", m.View())
			}
			m.scheduled = false
			m.Update(m.startFetch()())
			if view := m.View(); strings.Contains(view, "edited") || strings.Contains(view, tc.row) {
				t.Errorf("a second failed read took the row back:\n%s", view)
			}
		})
		t.Run(tc.name+" before the failed read", func(t *testing.T) {
			m := open(t, tc.part)
			if w := m.probeWatch(); !w.shown[rowKey(pr.Repo, pr.Number)] || !w.shown[rowKey(issue.Repo, issue.Number)] || len(w.heads) != 0 {
				t.Errorf("the probe watches %+v, want the saved rows and no heads", w)
			}
			direct(m, "edited", "OPEN")
			if view := m.View(); !m.saved || !strings.Contains(view, tc.row) {
				t.Errorf("the saved snapshot changed before the first read:\n%s", view)
			}
			m.Update(m.startFetch()())
			if view := m.View(); !strings.Contains(view, "edited") || strings.Contains(view, tc.row) {
				t.Errorf("the direct read does not show:\n%s", view)
			}
		})
	}
}
