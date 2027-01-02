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
				if wait := time.Until(m.nextAt); wait > m.interval {
					t.Errorf("%s: next read in %s, want at most %s", when, wait, m.interval)
				}
				if !strings.Contains(m.View(), "last read "+since.Local().Format("15:04:05")) {
					t.Errorf("%s: no time of the last good read:\n%s", when, m.View())
				}
				if (&dashCache{}).encode(*m.snap) != nil {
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
	cache.store(cache.encode(*m.snap))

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
			if !strings.Contains(view, "feat: a dashboard") || !strings.Contains(view, "track the dashboard") || !strings.Contains(view, "could not refresh: ") {
				t.Errorf("%s: a row or the error is missing:\n%s", part, view)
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
