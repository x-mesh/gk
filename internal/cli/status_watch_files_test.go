package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/diff"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// TestFetchHeadInfo verifies the compact-header orientation fetch resolves the
// branch and HEAD commit against a real repo (no upstream → ahead/behind 0).
func TestFetchHeadInfo(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("f.txt", "x")
	repo.RunGit("add", "f.txt")
	repo.Commit("feat: the initial thing")

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	h := fetchHeadInfo(cmd, &git.ExecRunner{Dir: repo.Dir}, headInfo{})

	if h.branch == "" {
		t.Errorf("branch should be resolved, got empty")
	}
	if h.sha == "" {
		t.Errorf("HEAD short sha should be resolved, got empty")
	}
	if !strings.Contains(h.subject, "the initial thing") {
		t.Errorf("subject = %q, want it to contain the commit message", h.subject)
	}
	// A just-created commit is under a minute old, so formatAge floors it to
	// "" — the header renders that as "now". Proves the ago field is wired
	// through fetchHeadInfo (the value used to be discarded).
	if h.ago != "" {
		t.Errorf("fresh commit age = %q, want empty (sub-minute floors to \"\")", h.ago)
	}
}

// TestChangeSnapshot_RenameKeysNewPath drives changeSnapshot against a real
// repo with a staged rename + content change, proving the porcelain path and
// the --numstat -z stat both key by the NEW path (the bug Codex/the review
// flagged: the non-z numstat keys renames as "old => new" and loses the stat).
func TestChangeSnapshot_RenameKeysNewPath(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("old.go", "l1\nl2\n")
	repo.RunGit("add", "old.go")
	repo.Commit("init")
	repo.RunGit("mv", "old.go", "new.go")
	repo.WriteFile("new.go", "l1\nl2\nl3\n") // +1 line on top of the rename
	repo.RunGit("add", "new.go")

	sigs := changeSnapshot(context.Background(), &git.ExecRunner{Dir: repo.Dir}, repo.Dir)
	s, ok := sigs["new.go"]
	if !ok {
		t.Fatalf("snapshot missing new.go: %+v", sigs)
	}
	if s.added != 1 {
		t.Errorf("new.go added = %d, want 1 — rename stat must key by the new path", s.added)
	}
	if _, ok := sigs["old.go"]; ok {
		t.Errorf("old.go must not appear as a separate entry (it is the rename source)")
	}
}

func sig(xy string, a, r int) fileSig { return fileSig{xy: xy, added: a, removed: r} }

func eventsByPath(evs []changeEvent) map[string]changeEvent {
	m := map[string]changeEvent{}
	for _, e := range evs {
		m[e.path] = e
	}
	return m
}

func TestDiffChangeSnapshots_Baseline(t *testing.T) {
	ts := time.Unix(1000, 0)
	curr := map[string]fileSig{
		"a.go": sig(".M", 3, 1),
		"b.go": sig("??", 0, 0),
	}
	evs := diffChangeSnapshots(nil, curr, ts) // prev==nil → baseline
	if len(evs) != 2 {
		t.Fatalf("baseline should seed every dirty file, got %d", len(evs))
	}
	for _, e := range evs {
		if e.note != "" {
			t.Errorf("baseline events carry no note, got %q for %s", e.note, e.path)
		}
	}
	// Sorted by path for stable batch rendering.
	if evs[0].path != "a.go" || evs[1].path != "b.go" {
		t.Errorf("events must be path-sorted, got %q then %q", evs[0].path, evs[1].path)
	}
}

func TestDiffChangeSnapshots_NewRetouchedClearedUnchanged(t *testing.T) {
	ts := time.Unix(2000, 0)
	prev := map[string]fileSig{
		"keep.go": sig(".M", 5, 0), // unchanged → no event
		"edit.go": sig(".M", 2, 0), // will change → re-touched
		"gone.go": sig("??", 0, 0), // disappears → cleared
	}
	curr := map[string]fileSig{
		"keep.go": sig(".M", 5, 0),
		"edit.go": sig(".M", 9, 1), // counts changed
		"new.go":  sig("??", 0, 0), // brand new
	}
	got := eventsByPath(diffChangeSnapshots(prev, curr, ts))

	if _, ok := got["keep.go"]; ok {
		t.Errorf("unchanged file must not emit an event")
	}
	if e := got["edit.go"]; e.note != "re-touched" || e.added != 9 || e.removed != 1 {
		t.Errorf("edit.go: want re-touched +9 -1, got %+v", e)
	}
	if e := got["new.go"]; e.note != "new" {
		t.Errorf("new.go: want note 'new', got %q", e.note)
	}
	if e, ok := got["gone.go"]; !ok || !e.cleared || e.label != "cleared" {
		t.Errorf("gone.go: want a cleared event, got %+v (present=%v)", e, ok)
	}
	if len(got) != 3 {
		t.Errorf("want exactly 3 events (edit/new/gone), got %d", len(got))
	}
}

// TestDiffChangeSnapshots_MtimeReTouch: a re-save that leaves the porcelain
// code and +/- counts identical but bumps mtime must still emit "re-touched".
func TestDiffChangeSnapshots_MtimeReTouch(t *testing.T) {
	ts := time.Unix(3000, 0)
	prev := map[string]fileSig{"f.go": {xy: ".M", added: 2, removed: 1, mtime: 100}}
	curr := map[string]fileSig{"f.go": {xy: ".M", added: 2, removed: 1, mtime: 200}} // only mtime changed
	evs := diffChangeSnapshots(prev, curr, ts)
	if len(evs) != 1 || evs[0].note != "re-touched" {
		t.Fatalf("an mtime-only change must emit re-touched, got %+v", evs)
	}
	// Identical signature (same mtime) stays silent.
	if evs := diffChangeSnapshots(prev, prev, ts); len(evs) != 0 {
		t.Errorf("unchanged sig must emit nothing, got %+v", evs)
	}
}

// TestChangeDiffProfile exercises the -U0 diff parse against a real repo: ±
// counts per path, the changed-function name extracted from the hunk context,
// and the staged+unstaged merge.
func TestChangeDiffProfile(t *testing.T) {
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 1\n}\n\nfunc beta() int {\n\treturn 2\n}\n")
	repo.Commit("init")

	// One-line edit inside alpha: the hunk context names alpha, beta stays
	// out of the symbol list.
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 10\n}\n\nfunc beta() int {\n\treturn 2\n}\n")
	runner := &git.ExecRunner{Dir: repo.Dir}
	ctx := context.Background()

	got := changeDiffProfile(ctx, runner, changeSnapshot(ctx, runner, ""))
	p, ok := got["a.go"]
	if !ok {
		t.Fatalf("a.go missing from profile: %v", got)
	}
	if p.added != 1 || p.removed != 1 {
		t.Errorf("a.go = {+%d -%d}, want {+1 -1}", p.added, p.removed)
	}
	if len(p.symbols) != 1 || p.symbols[0] != "alpha" {
		t.Errorf("symbols = %v, want [alpha] (hunk func context, name only)", p.symbols)
	}
}

// TestFuncContextName locks the name extraction across the common language
// shapes git's funcname heuristics emit.
func TestFuncContextName(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"func gatherFleet(ctx context.Context) error", "gatherFleet"},
		{"func (m fleetModel) openZoom(path string) (tea.Model, tea.Cmd)", "openZoom"},
		{"def submit_order(self, order):", "submit_order"},
		{"function handleClick(e)", "handleClick"},
		{"public static void main(String[] args)", "main"},
		{"fn gather_fleet(&self) -> Result<()>", "gather_fleet"},
		{"static int parse_line(char *s)", "parse_line"},
		{"type fleetModel struct", "struct"},          // no "(": last token, better than nothing
		{"class TestScanHandler:", "TestScanHandler"}, // Python paren-less class: colon stripped
		{"class WebAPIServer(unittest.TestCase):", "WebAPIServer"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := funcContextName(tc.raw); got != tc.want {
			t.Errorf("funcContextName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// TestDefinitionNameFromHunk covers the fallback for hunks git gave no
// context for: new-file/top-of-file additions and languages the default
// funcname heuristic can't read (CSS selectors). Deleted definitions are
// found when nothing was added.
func TestDefinitionNameFromHunk(t *testing.T) {
	added := func(lines ...string) diff.Hunk {
		h := diff.Hunk{}
		for _, l := range lines {
			h.Lines = append(h.Lines, diff.DiffLine{Kind: diff.LineAdded, Content: l})
		}
		return h
	}
	cases := []struct {
		name string
		path string
		h    diff.Hunk
		want string
	}{
		{"python def", "a.py", added("import os", "", "def submit_order(self):"), "submit_order"},
		{"python class", "a.py", added("class TestScanHandler:"), "TestScanHandler"},
		{"css selector", "cost.css", added(".credit-expiry {", "  color: red;"), ".credit-expiry"},
		{"js arrow const", "cost.js", added("const renderCreditExpiry = async (el) => {"), "renderCreditExpiry"},
		{"go func generic ext", "x.zig", added("func helper() {"), "helper"},
		{"go brace not css", "a.go", added("if x > 0 {"), ""},
		{"no definition", "a.py", added("x = 1"), ""},
		{"deleted def found", "a.py", diff.Hunk{Lines: []diff.DiffLine{
			{Kind: diff.LineDeleted, Content: "def gone_function():"},
		}}, "gone_function"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := definitionNameFromHunk(tc.path, tc.h); got != tc.want {
				t.Errorf("definitionNameFromHunk(%s) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

// TestUntrackedChangeProfile: a brand-new (untracked) file gets +N from its
// line count and symbols from the content scan — git diff never sees it.
func TestUntrackedChangeProfile(t *testing.T) {
	dir := t.TempDir()
	body := "import os\n\nclass TestScanHandler:\n    def test_scan(self):\n        pass\n"
	if err := os.WriteFile(filepath.Join(dir, "new_test.py"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p, ok := untrackedChangeProfile(dir, "new_test.py")
	if !ok {
		t.Fatal("profile not derived for a readable text file")
	}
	if p.added != 5 {
		t.Errorf("added = %d, want 5", p.added)
	}
	if len(p.symbols) < 2 || p.symbols[0] != "TestScanHandler" || p.symbols[1] != "test_scan" {
		t.Errorf("symbols = %v, want [TestScanHandler test_scan ...]", p.symbols)
	}

	// Binary content (NUL byte) is refused rather than mis-counted.
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{1, 0, 2}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := untrackedChangeProfile(dir, "blob.bin"); ok {
		t.Error("binary-looking file must not get a profile")
	}
}

// TestChangeWatchView_CompactHeaderAndFeed locks the unified split layout:
// a compact status header (orientation + HEAD commit + dirty rollup), the
// "live changes" divider, then the feed. Asserts on literal text, which
// survives the ANSI styling lipgloss wraps around it.
func TestChangeWatchView_CompactHeaderAndFeed(t *testing.T) {
	m := &changeWatchModel{
		interval: 2 * time.Second,
		width:    100,
		height:   20,
		head: headInfo{
			repo: "gk", branch: "develop", upstream: "origin/develop",
			ahead: 8, sha: "0dbe763d", ago: "12m", subject: "chore(scripts): add embedding probe",
		},
		files: 5, added: 228, removed: 79,
		events: []changeEvent{
			{ts: time.Unix(1000, 0), path: "app/core/database/base.py", label: "mod", added: 72, removed: 11},
			{ts: time.Unix(1001, 0), path: "tests/test_blue_green.py", label: "new", note: "new"},
		},
		now: func() time.Time { return time.Unix(2000, 0) },
	}
	v := m.View()
	for _, want := range []string{
		"WATCHING", "develop", "origin/develop", "↑8", // orientation line
		"5 files", "0dbe763d", "12m", "embedding probe", // rollup + HEAD commit + age chip
		"live changes",                                // divider
		"base.py", "+72", "test_blue_green.py", "new", // feed
	} {
		if !strings.Contains(v, want) {
			t.Errorf("View missing %q\n---\n%s", want, v)
		}
	}
	// The divider carries the live wall-clock (m.now is injected), with a
	// green live-dot — the only `●` in this fixtured frame.
	if clock := m.nowFn().Format("15:04:05"); !strings.Contains(v, clock) {
		t.Errorf("divider must show the live clock %q\n%s", clock, v)
	}
	if !strings.Contains(v, "●") {
		t.Errorf("divider must show the live dot\n%s", v)
	}
	t.Logf("rendered frame:\n%s", v) // visible with `go test -v`
}

// TestCompactHeader_AgeNowFallback proves a commit that landed under a minute
// ago (ago == "") renders as "now" rather than leaving a blank gap — the
// mid-watch commit case the age chip exists for.
func TestCompactHeader_AgeNowFallback(t *testing.T) {
	m := &changeWatchModel{
		width: 100, height: 20,
		head: headInfo{
			branch: "develop", sha: "abc1234", ago: "", subject: "feat: just landed",
		},
		now: func() time.Time { return time.Unix(2000, 0) },
	}
	hdr := m.compactHeader()
	if !strings.Contains(hdr, "now") {
		t.Errorf("sub-minute HEAD commit should show a \"now\" age chip\n%s", hdr)
	}
	if !strings.Contains(hdr, "abc1234") || !strings.Contains(hdr, "just landed") {
		t.Errorf("header missing sha/subject\n%s", hdr)
	}
}

// TestChangeWatchView_DashboardToggle verifies the [s] toggle swaps the feed
// for the captured full-status frame (and back).
func TestChangeWatchView_DashboardToggle(t *testing.T) {
	m := &changeWatchModel{
		width: 100, height: 30, showDash: true,
		dashFrame: "█  BRANCH\n   develop\n█  WORKING TREE\n   5 files",
		head:      headInfo{branch: "develop", sha: "abc1234", subject: "x"},
		events:    []changeEvent{{ts: time.Unix(1, 0), path: "x.go", label: "mod", added: 1}},
		now:       func() time.Time { return time.Unix(2, 0) },
	}
	v := m.View()
	if !strings.Contains(v, "BRANCH") || !strings.Contains(v, "WORKING TREE") {
		t.Errorf("dashboard view must show the captured status frame:\n%s", v)
	}
	if !strings.Contains(v, "back to live feed") {
		t.Errorf("dashboard view must show the toggle hint:\n%s", v)
	}
	if strings.Contains(v, "live changes") {
		t.Errorf("dashboard view must not render the feed divider:\n%s", v)
	}
}

func TestChangeGlyph(t *testing.T) {
	cases := []struct {
		e    changeEvent
		want string
	}{
		{changeEvent{label: "new"}, "+"},
		{changeEvent{label: "added"}, "+"}, // staged-add (xyLabel "A ") is also "+"
		{changeEvent{label: "deleted"}, "−"},
		{changeEvent{label: "conflict"}, "⚔"},
		{changeEvent{label: "renamed"}, "→"},
		{changeEvent{label: "mod"}, "~"},
		{changeEvent{label: "staged"}, "~"},
		{changeEvent{cleared: true, label: "cleared"}, "✓"},
	}
	for _, c := range cases {
		if got := changeGlyph(c.e); got != c.want {
			t.Errorf("changeGlyph(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
}

func TestRollupSnapshot(t *testing.T) {
	curr := map[string]fileSig{
		"a": sig(".M", 10, 2),
		"b": sig(".M", 5, 3),
		"c": sig("??", 0, 0),
	}
	files, added, removed := rollupSnapshot(curr)
	if files != 3 || added != 15 || removed != 5 {
		t.Errorf("rollup = (%d files, +%d -%d), want (3, +15 -5)", files, added, removed)
	}
}

func TestPlainEventLine(t *testing.T) {
	ts := time.Date(2026, 6, 15, 12, 4, 33, 110000000, time.UTC) // .11s
	line := plainEventLine(changeEvent{
		ts: ts, path: "internal/cli/switch.go", label: "mod",
		added: 37, removed: 4, note: "re-touched",
	})
	for _, want := range []string{"12:04:33.11", "~", "internal/cli/switch.go", "+37 -4", "re-touched"} {
		if !strings.Contains(line, want) {
			t.Errorf("plain line %q missing %q", line, want)
		}
	}
	// A clean stat (no diff) omits the +/- segment.
	clean := plainEventLine(changeEvent{ts: ts, path: "x", label: "new", note: "new"})
	if strings.Contains(clean, "+0") {
		t.Errorf("zero-stat line must not print +0 -0: %q", clean)
	}
}

// TestChangeWatchFeedScroll walks the feed's scroll contract: paging back
// leaves the live tail, an arriving event does NOT yank the view out from
// under the reader, and [end] goes home.
func TestChangeWatchFeedScroll(t *testing.T) {
	var evs []changeEvent
	for i := 0; i < 60; i++ {
		evs = append(evs, changeEvent{
			ts: time.Unix(int64(1000+i), 0), path: fmt.Sprintf("f%02d.go", i),
			label: "mod", added: 1,
		})
	}
	m := &changeWatchModel{
		width: 100, height: 20, events: evs,
		head: headInfo{branch: "develop", sha: "abc1234", subject: "x"},
		now:  func() time.Time { return time.Unix(9000, 0) },
	}
	page := m.feedBudget()
	if page <= 0 {
		t.Fatalf("feed budget = %d, want a positive page size", page)
	}
	if v := m.View(); !strings.Contains(v, "f59.go") {
		t.Fatalf("a live feed must show the newest event\n%s", v)
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyPgUp})
	v := m.View()
	if strings.Contains(v, "f59.go") {
		t.Errorf("pgup must leave the live tail\n%s", v)
	}
	if !strings.Contains(v, "↓") || !strings.Contains(v, "[end] live") {
		t.Errorf("a scrolled feed must say so on the divider\n%s", v)
	}
	held := firstFeedPath(t, v)

	// An arrival while scrolled: the position tracks the end, so the same
	// lines stay on screen and the new event waits below.
	m.Update(changeFrameMsg{
		curr:   map[string]fileSig{},
		head:   m.head, // an unchanged header keeps the pane the same height
		events: []changeEvent{{ts: time.Unix(2000, 0), path: "arrived.go", label: "new", note: "new"}},
		ts:     time.Unix(2000, 0),
	})
	v = m.View()
	if strings.Contains(v, "arrived.go") {
		t.Errorf("an arrival must not scroll a held view\n%s", v)
	}
	if got := firstFeedPath(t, v); got != held {
		t.Errorf("held view drifted: top row %q → %q", held, got)
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEnd})
	v = m.View()
	if !strings.Contains(v, "arrived.go") {
		t.Errorf("[end] must return to the live tail\n%s", v)
	}
	if strings.Contains(v, "[end] live") {
		t.Errorf("a live divider must not advertise the way back\n%s", v)
	}
}

// firstFeedPath returns the *.go path on the first feed row of a rendered
// frame — the anchor a held view must not lose.
func firstFeedPath(t *testing.T, view string) string {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		for _, f := range strings.Fields(line) {
			if strings.HasSuffix(f, ".go") {
				return f
			}
		}
	}
	t.Fatalf("no feed row found in frame:\n%s", view)
	return ""
}

func TestIsEditorTempPath(t *testing.T) {
	temp := []string{
		".AGENTS.md.swp", "docs/.commands.md.swo", "internal/cli/.watch.go.swn", ".swp", // vim swap files
		"notes.md~", "internal/cli/watch.go~", // backup copies
		".#watch.go", "internal/cli/#watch.go#", // Emacs lock and autosave
		"watch.go___jb_tmp___", "internal/watch.go___jb_old___", // JetBrains safe write
	}
	for _, p := range temp {
		if !isEditorTempPath(p) {
			t.Errorf("%q is a file of an editor, and is not taken for one", p)
		}
	}
	source := []string{
		"AGENTS.md", "main.swp.go", "notes.swp", "a.swift", ".swiftlint.yml", ".env.sw", ".x.swq",
		"~", "~/notes.md", "#", "##", "a#b#c", ".#", "x.go.jb_tmp", "docs/.swp/readme.md",
	}
	for _, p := range source {
		if isEditorTempPath(p) {
			t.Errorf("%q is taken for a file of an editor", p)
		}
	}
}

// TestChangeSnapshotLeavesOutEditorFiles covers a repository that does not
// ignore the files an editor keeps beside the one on edit: they are not
// changes to show. A tracked file with such a name is one.
func TestChangeSnapshotLeavesOutEditorFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("AGENTS.md", "one\n")
	repo.WriteFile(".tracked.swp", "kept in the repository\n")
	repo.Commit("init")
	repo.WriteFile("AGENTS.md", "one\ntwo\n")
	repo.WriteFile(".AGENTS.md.swp", "b0VIM 9.1\x00\x00")
	repo.WriteFile("AGENTS.md~", "one\n")
	repo.WriteFile("new.md", "new\n")
	repo.WriteFile(".tracked.swp", "changed\n")

	sigs := changeSnapshot(context.Background(), &git.ExecRunner{Dir: repo.Dir}, repo.Dir)
	var got []string
	for p := range sigs {
		got = append(got, p)
	}
	sort.Strings(got)
	if want := []string{".tracked.swp", "AGENTS.md", "new.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("changed files = %v, want %v", got, want)
	}
}
