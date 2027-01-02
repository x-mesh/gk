package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/x-mesh/gk/internal/git"
	ghapi "github.com/x-mesh/gk/internal/github"
)

// dashListServer answers as dashFake, except a request that handle takes.
func dashListServer(t *testing.T, oid string, handle func(w http.ResponseWriter, r *http.Request, body string) bool) *httptest.Server {
	inner := (&dashFake{}).server(t, oid)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if !handle(w, r, string(body)) {
			inner.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setDashReadTimeout(t *testing.T, d time.Duration) {
	prev := dashReadTimeout
	dashReadTimeout = d
	t.Cleanup(func() { dashReadTimeout = prev })
}

// within fails the test when fn does not end, so a read without a limit is a
// failure and not a hang.
func within(t *testing.T, d time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("still waiting after %s", d)
	}
}

func TestDashStopsWaitingForGitHub(t *testing.T) {
	for _, args := range [][]string{nil, {"--org", "o"}} {
		t.Run("args "+strings.Join(args, " "), func(t *testing.T) {
			setDashReadTimeout(t, 200*time.Millisecond)
			r, oid := dashCmdRepo(t)
			var silent atomic.Bool
			silent.Store(true)
			srv := dashListServer(t, oid, func(_ http.ResponseWriter, r *http.Request, _ string) bool {
				if silent.Load() {
					<-r.Context().Done()
				}
				return silent.Load()
			})
			// Lets the requests go when the command has no limit.
			t.Cleanup(srv.CloseClientConnections)
			within(t, 10*time.Second, func() {
				_, err := runDashCmd(t, r.Dir, srv, "tok", args...)
				if err == nil || !strings.Contains(err.Error(), "pr query timed out") {
					t.Errorf("err = %v, want a timeout of the pr query", err)
				}
			})
		})
	}
}

// A read that gets no answer ends, and r starts the next one.
func TestDashScreenReadsAgainAfterSilence(t *testing.T) {
	setDashReadTimeout(t, 200*time.Millisecond)
	r, oid := dashCmdRepo(t)
	var silent atomic.Bool
	silent.Store(true)
	srv := dashListServer(t, oid, func(_ http.ResponseWriter, r *http.Request, _ string) bool {
		if !silent.Load() {
			return false
		}
		<-r.Context().Done()
		return true
	})
	t.Cleanup(srv.CloseClientConnections)
	env := dashEnv{client: &ghapi.Client{Token: "tok", APIBase: srv.URL}, runner: &git.ExecRunner{Dir: r.Dir}, remote: "origin", baseBranch: "main", prefix: "repo:o/r"}
	m := newDashScreen(context.Background(), env, 15*time.Second, true)
	t.Cleanup(m.cancel)
	m.width, m.vp.Width, m.vp.Height = 160, 160, 60
	within(t, 10*time.Second, func() { m.Update(m.startFetch()()) })
	if s := m.status(); m.inFlight || !strings.Contains(s, "timed out") || strings.Contains(s, "\n") {
		t.Fatalf("inFlight = %v, status = %q, want one line with the timeout", m.inFlight, s)
	}
	silent.Store(false)
	dashReadTimeout = 30 * time.Second
	_, cmd := m.Update(key("r"))
	if cmd == nil {
		t.Fatal("r started no read")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("r started no batch of reads")
	}
	for _, c := range batch {
		if c != nil {
			m.Update(c())
		}
	}
	if !strings.Contains(m.View(), "feat: a dashboard") {
		t.Errorf("view = %q, want the PR", m.View())
	}
}

// The relay goes silent on its open connections and serves new ones, as the
// network does after a sleep.
func TestDashHTTPClientLeavesDeadConnection(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Proto) }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var epoch atomic.Int64
	go func() {
		for {
			down, err := ln.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				_ = down.Close()
				return
			}
			born := epoch.Load()
			relay := func(dst, src net.Conn) {
				defer func() { _ = dst.Close() }()
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						return
					}
					if epoch.Load() == born {
						_, _ = dst.Write(buf[:n])
					}
				}
			}
			go relay(up, down)
			go relay(down, up)
		}
	}()

	client := dashHTTPClient(200 * time.Millisecond)
	tr := client.Transport.(*http.Transport)
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tr.TLSClientConfig.NextProtos = nil
	t.Cleanup(tr.CloseIdleConnections)
	get := func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+ln.Addr().String(), nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	proto := ""
	for range 20 {
		if proto, err = get(); err == nil {
			break
		}
	}
	if proto != "HTTP/2.0" {
		t.Fatalf("first request = %q, %v, want HTTP/2.0", proto, err)
	}
	epoch.Add(1)
	for range 20 {
		if _, err = get(); err == nil {
			return
		}
	}
	t.Errorf("the client still uses the dead connection: %v", err)
}

func TestDashUnreadableRepoIsAnError(t *testing.T) {
	r, oid := dashCmdRepo(t)
	srv := dashListServer(t, oid, func(w http.ResponseWriter, _ *http.Request, body string) bool {
		none := map[string]any{"issueCount": 0, "nodes": []any{}}
		data := map[string]any{"repository": nil}
		switch {
		case strings.Contains(body, "mine: search"):
			data["mine"], data["review"], data["viewer"] = none, none, map[string]any{"login": "me"}
		case strings.Contains(body, "assigned: search"):
			data["assigned"], data["mentioned"], data["authored"] = none, none, none
		default:
			return false
		}
		writeDashJSON(t, w, map[string]any{"data": data, "errors": []any{
			map[string]any{"type": "NOT_FOUND", "path": []any{"repository"}, "message": "Could not resolve to a Repository with the name 'o/r'."}}})
		return true
	})
	out, err := runDashCmd(t, r.Dir, srv, "tok")
	if err == nil {
		t.Fatalf("no error, output:\n%s", out)
	}
	if msg := err.Error(); strings.Count(msg, "cannot read the repository o/r: Could not resolve") != 1 {
		t.Errorf("err = %q, want the reason one time", msg)
	}
}

func TestDashUsesTokenOfGHCredentialStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	r, oid := dashCmdRepo(t)
	var auth atomic.Value
	srv := dashListServer(t, oid, func(_ http.ResponseWriter, r *http.Request, _ string) bool {
		auth.Store(r.Header.Get("Authorization"))
		return false
	})
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n[ \"$*\" = 'auth token --hostname github.com' ] && echo from-store\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	gh := t.TempDir()
	if err := os.WriteFile(filepath.Join(gh, "hosts.yml"), []byte("github.com:\n    users:\n        me:\n    user: me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restoreGlobalFlags(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", gh)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	prev := dashAPIBase
	dashAPIBase, flagRepo = srv.URL, r.Dir
	t.Cleanup(func() { dashAPIBase = prev })
	cmd := newDashCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(nil)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := auth.Load().(string); !strings.HasSuffix(got, " from-store") {
		t.Errorf("the request did not use the token of gh")
	}
}

func TestBuildDashSnapshotListsMyPRTheSearchLacks(t *testing.T) {
	now := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	mine, other := dashPR(1, "b1", "o1", now), dashPR(2, "b2", "o2", now)
	mine.Author, other.Author = "me", "ana"
	res := &ghapi.DashResult{HasRepo: true, Viewer: "me", RepoOpen: ghapi.DashPRList{Total: 2, Items: []ghapi.DashPR{mine, other}}}
	sec := buildDashSnapshot(dashInputs{Scope: "repo:o/r", Now: now, Res: res}).PRs
	if len(sec.Items) != 2 || sec.Items[0].Number != 1 || sec.Items[0].Relation != dashRelMine {
		t.Fatalf("rows = %+v, want #1 as mine and #2", sec.Items)
	}
	if sec.Counts[0] != (dashCount{Relation: dashRelMine, Total: 1, Shown: 1}) || sec.Counts[2] != (dashCount{Relation: dashRelOthers, Total: 1, Shown: 1}) {
		t.Errorf("counts = %+v", sec.Counts)
	}
}
