package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"

	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// previewRepo has a.go committed with two functions, then edited inside
// alpha. Go source is tab-indented, which is what the pane has to lay out.
func previewRepo(t *testing.T) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 1\n}\n\nfunc beta() int {\n\treturn 2\n}\n")
	repo.Commit("init")
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 10\n}\n\nfunc beta() int {\n\treturn 2\n}\n")
	return repo
}

func previewModel(t *testing.T, dir string, width, height int) *changeWatchModel {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	m := newChangeWatchModel(cmd, time.Second)
	m.runner = &git.ExecRunner{Dir: dir}
	m.root = dir
	m.width, m.height = width, height
	m.now = func() time.Time { return time.Unix(9000, 0) }
	return m
}

// drive runs cmd and every command its message leads to, as the program does.
func drive(m *changeWatchModel, cmd tea.Cmd) {
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
}

func joined(p changePreview) string { return strings.Join(p.rows, "\n") }

func TestLoadChangePreview(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	ctx := context.Background()
	load := func(repo *testutil.Repo, path, xy string) changePreview {
		return loadChangePreview(ctx, &git.ExecRunner{Dir: repo.Dir}, repo.Dir, path, fileSig{xy: xy}, "abc", false)
	}

	t.Run("a modified file shows its hunk, tabs laid out as spaces", func(t *testing.T) {
		p := load(previewRepo(t), "a.go", " M")
		if p.note != "" || p.added != 1 || p.removed != 1 || p.changed != 1 || p.head != "abc" || len(p.hunkRows) != 1 {
			t.Fatalf("preview = %+v", p)
		}
		if got := p.funcAt(0); got != "alpha" {
			t.Errorf("function of the hunk = %q, want alpha", got)
		}
		out := joined(p)
		// The edited line is two adjacent rows, tied by the rail.
		for _, want := range []string{"func alpha() int {", "   4 ┌-     return 1\n   4 └+     return 10"} {
			if !strings.Contains(out, want) {
				t.Errorf("rows miss %q:\n%s", want, out)
			}
		}
		if strings.ContainsAny(out, "\t\r") {
			t.Errorf("rows hold a tab or a carriage return:\n%q", out)
		}
	})

	t.Run("a CRLF file leaves no carriage return in a row", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("w.txt", "one\r\ntwo\r\n")
		repo.Commit("init")
		repo.WriteFile("w.txt", "one\r\nthree\r\n")
		p := load(repo, "w.txt", " M")
		if out := joined(p); !strings.Contains(out, "three") || strings.Contains(out, "\r") {
			t.Errorf("rows = %q", out)
		}
	})

	t.Run("an untracked file shows every line as added", func(t *testing.T) {
		repo := previewRepo(t)
		repo.WriteFile("new.go", "package a\n\nfunc gamma() {}\n")
		p := load(repo, "new.go", "??")
		if p.note != "" || p.added != 3 || p.changed != 0 || len(p.rows) != 3 || !strings.Contains(joined(p), "   3  + func gamma() {}") {
			t.Errorf("preview = %+v", p)
		}
	})

	t.Run("what the pane cannot show is a note", func(t *testing.T) {
		repo := previewRepo(t)
		repo.WriteFile("dir/x.txt", "x\n")
		repo.WriteFile("blob.bin", "a\x00b")
		repo.WriteFile("empty.txt", "")
		for path, want := range map[string]string{"dir/": "untracked directory", "blob.bin": "binary file", "empty.txt": "empty file", "gone.txt": "not readable"} {
			if p := load(repo, path, "??"); !strings.Contains(p.note, want) || len(p.rows) != 0 {
				t.Errorf("%s: note %q, %d rows; want note %q", path, p.note, len(p.rows), want)
			}
		}
	})

	t.Run("a tracked binary file and a file with no change are notes", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("blob.bin", "a\x00b")
		repo.WriteFile("same.txt", "same\n")
		repo.Commit("init")
		repo.WriteFile("blob.bin", "a\x00c")
		if p := load(repo, "blob.bin", " M"); p.note != "binary file" {
			t.Errorf("binary note = %q", p.note)
		}
		if p := load(repo, "same.txt", " M"); p.note != "no uncommitted change" {
			t.Errorf("unchanged note = %q", p.note)
		}
	})

	t.Run("a deleted file shows its lines as deleted", func(t *testing.T) {
		repo := previewRepo(t)
		if err := os.Remove(filepath.Join(repo.Dir, "a.go")); err != nil {
			t.Fatal(err)
		}
		p := load(repo, "a.go", " D")
		if p.note != "" || p.added != 0 || p.removed != 9 || !strings.Contains(joined(p), "func beta() int {") {
			t.Errorf("preview = %+v", p)
		}
	})

	t.Run("a file name that starts with a colon is a file, not pathspec magic", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile(":odd.txt", "one\n")
		repo.Commit("init")
		repo.WriteFile(":odd.txt", "two\n")
		if p := load(repo, ":odd.txt", " M"); p.note != "" || !strings.Contains(joined(p), "two") {
			t.Errorf("preview = %+v", p)
		}
	})

	t.Run("a diff past the row limit says how much it leaves out", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("big.txt", "start\n")
		repo.Commit("init")
		var b strings.Builder
		for i := 0; i < changePreviewMaxRows+500; i++ {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		repo.WriteFile("big.txt", b.String())
		p := load(repo, "big.txt", " M")
		if len(p.rows) != changePreviewMaxRows+1 || !strings.Contains(p.rows[len(p.rows)-1], "more lines not shown") {
			t.Errorf("%d rows, last %q", len(p.rows), p.rows[len(p.rows)-1])
		}
	})

	t.Run("a failed git diff is a note", func(t *testing.T) {
		dir := t.TempDir()
		p := loadChangePreview(ctx, &git.ExecRunner{Dir: dir}, dir, "a.go", fileSig{xy: " M"}, "", false)
		if !strings.Contains(p.note, "git diff failed") {
			t.Errorf("note = %q", p.note)
		}
	})
}

func TestPreviewText(t *testing.T) {
	for in, want := range map[string]string{
		"plain":            "plain",
		"\treturn 1":       "    return 1",
		"ab\tc":            "ab  c",
		"한\t글":             "한  글", // a wide rune takes two columns
		"x\r":              "x",
		"\x1b[31mred\x07":  "[31mred",
		"a\tb\tc\r\x1b[0m": "a   b   c[0m",
		// U+009B is the one-rune form of ESC [ and starts an escape sequence.
		"a\u009b31mb\u007f": "a31mb",
		// A row keeps the first changePreviewMaxCols columns of a line.
		strings.Repeat("y", 3*changePreviewMaxCols): strings.Repeat("y", changePreviewMaxCols),
		strings.Repeat("한", changePreviewMaxCols):   strings.Repeat("한", changePreviewMaxCols/2),
		// A rune of two columns that starts at the last column does not fit:
		// the row ends before it, and takes nothing after it.
		strings.Repeat("y", changePreviewMaxCols-1) + "한z": strings.Repeat("y", changePreviewMaxCols-1),
		// A tab at the limit pads to the limit and no further.
		strings.Repeat("y", changePreviewMaxCols-2) + "\tz": strings.Repeat("y", changePreviewMaxCols-2) + "  ",
	} {
		if got := previewText(in); got != want {
			t.Errorf("previewText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCappedBuffer covers the bound on what the pane reads from git: the
// buffer keeps max bytes, and the write that goes over fails, which is what
// ends the git process.
func TestCappedBuffer(t *testing.T) {
	c := cappedBuffer{max: 10}
	if n, err := c.Write([]byte("123456")); n != 6 || err != nil || c.full {
		t.Fatalf("first write = %d, %v, full %v", n, err, c.full)
	}
	if n, err := c.Write([]byte("7890")); n != 4 || err != nil || c.full {
		t.Fatalf("a write that ends at the limit = %d, %v, full %v", n, err, c.full)
	}
	if n, err := c.Write([]byte("ab")); n != 0 || err == nil || !c.full {
		t.Errorf("a write over the limit = %d, %v, full %v", n, err, c.full)
	}
	c = cappedBuffer{max: 10}
	if n, err := c.Write([]byte("123456789012345")); n != 10 || err == nil || !c.full || c.buf.String() != "1234567890" {
		t.Errorf("a write across the limit = %d, %v, full %v, kept %q", n, err, c.full, c.buf.String())
	}
}

func TestPreviewTarget(t *testing.T) {
	old, last := time.Unix(1000, 0), time.Unix(2000, 0)
	m := &changeWatchModel{
		prev: map[string]fileSig{"a.go": {mtime: 1}, "b.go": {mtime: 5}, "c.go": {mtime: 9}},
		events: []changeEvent{
			{ts: old, path: "a.go"},
			{ts: last, path: "b.go"},
			{ts: last, path: "c.go"},
		},
	}
	if got := m.previewTarget(); got != "c.go" {
		t.Errorf("target = %q, want c.go: the file of the newest refresh written last", got)
	}
	// The events of one refresh are in path order, not in the order of the
	// edits: the file written last wins, wherever its row is.
	m.prev["b.go"] = fileSig{mtime: 12}
	if got := m.previewTarget(); got != "b.go" {
		t.Errorf("target = %q, want b.go", got)
	}
	m.prev["b.go"] = fileSig{mtime: 9}
	if got := m.previewTarget(); got != "c.go" {
		t.Errorf("target = %q, want c.go: the lowest row on a tie", got)
	}

	// A cleared event and a file with no change now are skipped, back to an
	// older refresh.
	m.events = append(m.events, changeEvent{ts: time.Unix(3000, 0), path: "c.go", label: "cleared", cleared: true})
	delete(m.prev, "c.go")
	delete(m.prev, "b.go")
	if got := m.previewTarget(); got != "a.go" {
		t.Errorf("target = %q, want a.go", got)
	}

	// [c] empties the feed: the file on show stays while it has a change.
	m.events = nil
	m.preview.path = "a.go"
	if got := m.previewTarget(); got != "a.go" {
		t.Errorf("target = %q, want a.go kept", got)
	}
	delete(m.prev, "a.go")
	if got := m.previewTarget(); got != "" {
		t.Errorf("target = %q, want none", got)
	}
}

// TestChangeWatchPreviewFlow drives the pane against a repository: [d] opens
// it on the changed file, an unchanged file is not read again, an edit and a
// moved HEAD are, and [d] closes it.
func TestChangeWatchPreviewFlow(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := previewRepo(t)
	m := previewModel(t, repo.Dir, 160, 30)
	drive(m, m.refreshCmd())
	if m.previewOn || m.preview.path != "" || strings.Contains(m.View(), "─── now") {
		t.Fatalf("the pane shows before [d]:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "[d] diff") {
		t.Errorf("the keybar does not offer [d]:\n%s", m.View())
	}

	_, cmd := m.handleKey(keyMsg("d"))
	if cmd == nil || !m.previewLoading {
		t.Fatalf("[d] started no read")
	}
	if m.previewCmd() != nil {
		t.Errorf("a second read started while one is in flight")
	}
	drive(m, cmd)
	v := m.View()
	if m.preview.path != "a.go" || m.previewLoading {
		t.Fatalf("preview = %+v", m.preview)
	}
	for _, want := range []string{"─── now", "⏺ Update(a.go) › alpha", "⎿  1 changed", "└+     return 10", "[d] diff off"} {
		if !strings.Contains(v, want) {
			t.Errorf("view misses %q:\n%s", want, v)
		}
	}

	// A refresh that finds the same file reads no diff.
	drive(m, m.refreshCmd())
	if m.previewCmd() != nil || m.previewLoading {
		t.Errorf("an unchanged file was read again")
	}

	// An edit of the file on show is read on the refresh that sees it.
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 100\n}\n\nfunc beta() int {\n\treturn 2\n}\n")
	drive(m, m.refreshCmd())
	if !strings.Contains(m.View(), "    return 100") {
		t.Errorf("the edit did not reach the pane:\n%s", m.View())
	}

	// HEAD is the base of the diff: a moved HEAD makes the pane stale though
	// the file's signature is the same.
	m.head.sha = "moved"
	if m.previewCmd() == nil {
		t.Errorf("a moved HEAD started no read")
	}
	m.previewLoading = false

	// A read of a file the pane does not want is dropped.
	m.preview.head = m.head.sha
	m.Update(changePreviewMsg{preview: changePreview{path: "other.go", rows: []string{"x"}}})
	if m.preview.path != "a.go" {
		t.Errorf("a read of another file replaced the pane: %q", m.preview.path)
	}

	m.handleKey(keyMsg("d"))
	if m.previewOn || m.preview.path != "" || strings.Contains(m.View(), "─── now") {
		t.Errorf("[d] did not close the pane:\n%s", m.View())
	}
}

// TestChangeWatchPreviewScrollsToTheChange covers a second read of a file on
// show: the now block moves to the hunk that changed, and the block under the
// cursor keeps the rows being read.
func TestChangeWatchPreviewScrollsToTheChange(t *testing.T) {
	sig := fileSig{xy: " M", mtime: 2}
	rows := make([]string, 60)
	next := changePreview{path: "a.go", sig: sig, rows: rows, hunkRows: []int{0, 40}, hunkKeys: []string{"+one\n", "+two\n"}}
	model := func() *changeWatchModel {
		return &changeWatchModel{
			previewOn: true, previewScroll: 5,
			prev:    map[string]fileSig{"a.go": sig},
			events:  []changeEvent{{ts: time.Unix(1000, 0), path: "a.go"}},
			preview: changePreview{path: "a.go", rows: rows, hunkRows: []int{0}, hunkKeys: []string{"+one\n"}},
		}
	}

	m := model()
	m.applyPreview(changePreviewMsg{preview: next})
	if m.previewScroll != 40 {
		t.Errorf("now block: scroll = %d, want 40, the row of the new hunk", m.previewScroll)
	}

	// A read that changed no hunk, a re-save for example, keeps the position.
	m = model()
	same := next
	same.hunkRows, same.hunkKeys = []int{0}, []string{"+one\n"}
	m.applyPreview(changePreviewMsg{preview: same})
	if m.previewScroll != 5 {
		t.Errorf("no changed hunk: scroll = %d, want 5 kept", m.previewScroll)
	}

	// Another file starts at its top.
	m = model()
	m.events = append(m.events, changeEvent{ts: time.Unix(2000, 0), path: "b.go"})
	m.prev["b.go"] = sig
	m.applyPreview(changePreviewMsg{preview: changePreview{path: "b.go", sig: sig, rows: rows}})
	if m.preview.path != "b.go" || m.previewScroll != 0 {
		t.Errorf("another file: path %q, scroll %d", m.preview.path, m.previewScroll)
	}

	// The block under the cursor is being read: a new read of its file keeps
	// the rows on show, and does not move the now block.
	m = model()
	m.preview.sig = sig
	m.events = []changeEvent{{ts: time.Unix(1000, 0), path: "b.go"}, {ts: time.Unix(2000, 0), path: "a.go"}}
	m.prev["b.go"] = sig
	m.feedCursor, m.feedSel = true, 1
	m.selPreview = changePreview{path: "b.go", rows: rows, hunkRows: []int{0}, hunkKeys: []string{"+one\n"}}
	m.selScroll = 7
	nextB := next
	nextB.path = "b.go"
	m.applyPreview(changePreviewMsg{preview: nextB})
	if len(m.selPreview.hunkRows) != 2 || m.selScroll != 7 || m.previewScroll != 5 {
		t.Errorf("block under the cursor: %d hunks, scroll %d, now scroll %d; want 2, 7, 5", len(m.selPreview.hunkRows), m.selScroll, m.previewScroll)
	}
}

func TestChangeWatchPreviewKeys(t *testing.T) {
	m := previewModel(t, t.TempDir(), 160, 30)
	sig := func(mtime int64) fileSig { return fileSig{xy: " M", mtime: mtime} }
	m.prev = map[string]fileSig{"a.go": sig(1), "b.go": sig(2), "c.go": sig(3)}
	m.events = []changeEvent{
		{ts: time.Unix(1000, 0), path: "a.go"},
		{ts: time.Unix(2000, 0), path: "b.go"},
		{ts: time.Unix(3000, 0), path: "c.go"},
		{ts: time.Unix(4000, 0), path: "c.go"},
	}
	press := func(k tea.KeyMsg) {
		t.Helper()
		m.handleKey(k)
		m.previewLoading = false // the read is not run here
	}
	at := func(step string, cursor bool, sel int, open string) {
		t.Helper()
		if m.feedCursor != cursor || m.feedSel != sel || m.expandedPath() != open {
			t.Fatalf("%s: cursor %v at %d, open block %q; want %v at %d, %q", step, m.feedCursor, m.feedSel, m.expandedPath(), cursor, sel, open)
		}
	}
	up, down := tea.KeyMsg{Type: tea.KeyUp}, tea.KeyMsg{Type: tea.KeyDown}
	tab, shiftTab := tea.KeyMsg{Type: tea.KeyTab}, tea.KeyMsg{Type: tea.KeyShiftTab}

	// While the pane is closed its keys do nothing, and the arrows scroll the
	// feed as before: no row is picked.
	press(tab)
	press(up)
	at("closed pane", false, 0, "")
	if m.previewOn {
		t.Fatalf("a pane key opened the pane")
	}

	press(keyMsg("d"))
	if !m.previewOn || m.previewTarget() != "c.go" {
		t.Fatalf("on = %v, target = %q", m.previewOn, m.previewTarget())
	}
	// A step forward from the tail has nowhere to go.
	press(down)
	at("down at the tail", false, 0, "")

	// The first step back passes the newest row: it is of the now block. A
	// row of the file of the now block opens no second block.
	press(up)
	at("first up", true, 1, "")
	press(up)
	at("second up", true, 2, "b.go")
	if v := m.View(); !strings.Contains(v, "▸") || !strings.Contains(v, "─── earlier") || !strings.Contains(v, "⏺ Update(b.go)") {
		t.Errorf("the view does not show the picked row and its block:\n%s", v)
	}

	// [tab] goes to the nearest older row that opens the block of another
	// file, [shift+tab] to the nearest newer one. The rows of the file of the
	// now block open none; with no such row the cursor stays.
	press(tab)
	at("tab", true, 3, "a.go")
	press(tab)
	at("tab at the oldest row", true, 3, "a.go")
	press(shiftTab)
	at("shift+tab", true, 2, "b.go")
	press(shiftTab)
	at("shift+tab with no newer file", true, 2, "b.go")
	press(tea.KeyMsg{Type: tea.KeyEnd})
	press(tab)
	at("tab from the tail", true, 2, "b.go")

	// Events that arrive do not move the cursor off its row.
	m.Update(changeFrameMsg{curr: m.prev, events: []changeEvent{{ts: time.Unix(5000, 0), path: "a.go"}, {ts: time.Unix(5000, 0), path: "c.go"}}})
	m.previewLoading = false
	at("two events arrived", true, 4, "b.go")

	// A step past the newest row follows the tail again, and so does [end].
	for i := 0; i < 5; i++ {
		press(down)
	}
	at("down past the newest row", false, 0, "")
	press(tea.KeyMsg{Type: tea.KeyHome})
	at("home", true, len(m.events)-1, "a.go")
	press(tea.KeyMsg{Type: tea.KeyEnd})
	at("end", false, 0, "")

	// A row of a file with no change left has no block to open, and [tab]
	// passes it.
	m.events = append(m.events, changeEvent{ts: time.Unix(6000, 0), path: "b.go", label: "cleared", cleared: true})
	delete(m.prev, "b.go")
	press(up) // the cleared row is the newest, and not of the now block
	at("on a cleared row", true, 0, "")
	press(tab)
	at("tab from a cleared row", true, 2, "a.go")
	press(tea.KeyMsg{Type: tea.KeyEnd})

	// ctrl+d and ctrl+u move the diff of the now block by half of its rows
	// and stop at its ends.
	m.preview = changePreview{path: "c.go", sig: m.prev["c.go"], rows: make([]string, 100)}
	body := m.previewZones(m.previewLayout().paneRows).nowRows - 1 - changePreviewBlockHead
	press(tea.KeyMsg{Type: tea.KeyCtrlD})
	if m.previewScroll != body/2 {
		t.Errorf("ctrl+d: scroll = %d, want %d", m.previewScroll, body/2)
	}
	for i := 0; i < 20; i++ {
		press(tea.KeyMsg{Type: tea.KeyCtrlD})
	}
	if m.previewScroll != 100-body {
		t.Errorf("ctrl+d at the end: scroll = %d, want %d", m.previewScroll, 100-body)
	}
	for i := 0; i < 20; i++ {
		press(tea.KeyMsg{Type: tea.KeyCtrlU})
	}
	if m.previewScroll != 0 {
		t.Errorf("ctrl+u at the top: scroll = %d, want 0", m.previewScroll)
	}
	// With a block open under the cursor they move that diff, not the now
	// block's.
	press(tea.KeyMsg{Type: tea.KeyHome})
	m.selPreview = changePreview{path: "a.go", sig: m.prev["a.go"], rows: make([]string, 100)}
	press(tea.KeyMsg{Type: tea.KeyCtrlD})
	if m.selScroll == 0 || m.previewScroll != 0 {
		t.Errorf("ctrl+d with a block open: its scroll %d, the now block's %d", m.selScroll, m.previewScroll)
	}

	// [c] empties the feed, and the cursor with it.
	press(keyMsg("c"))
	at("clear", false, 0, "")

	// [d] closes the pane and leaves no row picked.
	m.events = []changeEvent{{ts: time.Unix(1000, 0), path: "a.go"}, {ts: time.Unix(2000, 0), path: "c.go"}}
	press(up)
	press(up)
	at("before closing", true, 1, "a.go")
	press(keyMsg("d"))
	at("closed", false, 0, "")
	if strings.Contains(m.View(), "▸") {
		t.Errorf("a closed pane left its mark in the feed:\n%s", m.View())
	}

	// The status dashboard covers the pane: [d] waits for the feed.
	press(keyMsg("d"))
	m.showDash = true
	press(keyMsg("d"))
	if !m.previewOn {
		t.Errorf("[d] closed the pane under the status dashboard")
	}
}

// previewFrame is a model with a long feed and a long, wide diff on show.
func previewFrame(width, height int) *changeWatchModel {
	m := &changeWatchModel{
		width: width, height: height, previewOn: true,
		head: headInfo{repo: "gk", branch: "develop", upstream: "origin/develop", sha: "abc1234", ago: "3m", subject: strings.Repeat("subject ", 30)},
		now:  func() time.Time { return time.Unix(9000, 0) },
		prev: map[string]fileSig{},
	}
	for i := 0; i < 80; i++ {
		path := fmt.Sprintf("internal/some/deeply/nested/package/of/the/repository/file_%02d.go", i)
		m.events = append(m.events, changeEvent{
			ts: time.Unix(int64(1000+i), 0), path: path, label: "mod", added: 120 + i, removed: 45,
			symbols: "firstFunction, secondFunction, thirdFunction", note: "re-touched",
		})
		m.prev[path] = fileSig{xy: " M"}
	}
	p := changePreview{path: m.events[len(m.events)-1].path, sig: fileSig{xy: " M"}, added: 300, removed: 20}
	for i := 0; i < 300; i++ {
		p.rows = append(p.rows, fmt.Sprintf("%4d  ▶ ▌ %s 한글 주석 %s", i, strings.Repeat("code ", 40), strings.Repeat("넓은글자", 20)))
		// Some rows are short, so that the fill to the pane width is on show.
		if i%7 == 0 {
			p.rows[i] = fmt.Sprintf("%4d  + 짧은 줄", i)
		}
		p.kinds = append(p.kinds, previewRowKind(i%3))
	}
	m.preview = p
	return m
}

// TestChangeWatchPreviewLayout holds the frame to the terminal: never more
// rows than the height, never a row wider than the width, the pane beside the
// feed from 140 columns and below it under that.
func TestChangeWatchPreviewLayout(t *testing.T) {
	cases := []struct {
		width, height int
		side, pane    bool
	}{
		{160, 40, true, true},
		{140, 40, true, true},
		{139, 40, false, true},
		{100, 20, false, true},
		{100, 10, false, false}, // too few rows: the feed keeps the screen
		{0, 0, false, false},    // size not known yet
	}
	for _, tc := range cases {
		for _, cursor := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d cursor %v", tc.width, tc.height, cursor), func(t *testing.T) {
				m := previewFrame(tc.width, tc.height)
				if cursor {
					// A row is picked: the pane holds a second block.
					m.feedCursor, m.feedSel = true, 5
					m.selPreview = m.preview
					m.selPreview.path = m.cursorPath()
				}
				lay := m.previewLayout()
				if lay.side != tc.side || (lay.paneRows > 0) != tc.pane {
					t.Fatalf("layout = %+v, want side %v, pane %v", lay, tc.side, tc.pane)
				}
				rows := strings.Split(m.View(), "\n")
				if got := strings.Contains(m.View(), "⏺ Update("); got != tc.pane {
					t.Errorf("pane on screen = %v, want %v", got, tc.pane)
				}
				if tc.pane && cursor && !strings.Contains(m.View(), "file_74.go)") {
					t.Errorf("the block of the picked row is not on screen:\n%s", m.View())
				}
				if tc.width == 0 {
					return
				}
				if tc.pane && len(rows) != tc.height {
					t.Errorf("%d rows, want %d: the frame fills the terminal", len(rows), tc.height)
				}
				if len(rows) > tc.height {
					t.Errorf("%d rows on a terminal of %d", len(rows), tc.height)
				}
				for i, row := range rows {
					if w := lipgloss.Width(row); w > tc.width {
						t.Errorf("row %d is %d columns wide, over %d: %q", i, w, tc.width, row)
					}
				}
				if tc.side {
					// The gutter is at one column on every body row.
					col := -1
					for _, row := range rows {
						if i := strings.Index(row, changePreviewGutter); i >= 0 {
							if c := lipgloss.Width(row[:i]); col >= 0 && c != col {
								t.Errorf("gutter at column %d and at %d", col, c)
							} else {
								col = c
							}
						}
					}
					if col != lay.feedWidth {
						t.Errorf("gutter at column %d, want %d", col, lay.feedWidth)
					}
				}
			})
		}
	}

	// The feed scrolls by the rows it has on screen, not by the whole body.
	below := previewFrame(100, 30)
	if got, body := below.feedBudget(), below.bodyBudget(); got != body*2/5 {
		t.Errorf("feed budget below the feed = %d, want %d of a body of %d", got, body*2/5, body)
	}
	// A feed with few events leaves its rows to the pane.
	below.events = below.events[:2]
	if lay := below.previewLayout(); lay.feedRows != 2 || lay.paneRows != below.bodyBudget()-2 {
		t.Errorf("layout with two events = %+v", lay)
	}

	// The block names its file and says which rows are on show when the diff
	// is longer than the block; the earlier zone says how many files it does
	// not list.
	m := previewFrame(160, 40)
	m.previewScroll = 10
	pane := strings.Join(m.previewPane(80, 20), "\n")
	for _, want := range []string{"file_79.go)", "rows 11-21/300", "─── earlier", "79 files", "… 75 more files"} {
		if !strings.Contains(pane, want) {
			t.Errorf("pane misses %q:\n%s", want, pane)
		}
	}
}

func TestFleetZoomPreview(t *testing.T) {
	m := zoomTestModel()
	m.entries = append(m.entries, fleetEntryJSON{Path: "/wt/d", Branch: "feat/other", Status: "dirty"})
	model, _ := m.openZoom("/wt/b")
	fm := model.(fleetModel)

	// [d] reaches the embedded view, and the fleet remembers it.
	model, _ = fm.handleZoomKey(keyMsg("d"))
	fm = model.(fleetModel)
	if !fm.zoom.previewOn || !fm.zoomDiff {
		t.Fatalf("[d] did not open the pane in the zoom: on %v, kept %v", fm.zoom.previewOn, fm.zoomDiff)
	}
	sig := fileSig{xy: " M", mtime: 3}
	fm.zoom.prev = map[string]fileSig{"x.go": sig, "y.go": sig}
	fm.zoom.events = []changeEvent{{ts: time.Unix(1000, 0), path: "y.go"}, {ts: time.Unix(2000, 0), path: "x.go"}}

	// The pane's other keys reach it too: the cursor, and the next file.
	model, _ = fm.handleZoomKey(tea.KeyMsg{Type: tea.KeyTab})
	fm = model.(fleetModel)
	if fm.zoom.expandedPath() != "y.go" {
		t.Errorf("tab in the zoom: open block = %q, want y.go", fm.zoom.expandedPath())
	}
	fm.zoom.previewLoading = false
	model, _ = fm.handleZoomKey(tea.KeyMsg{Type: tea.KeyDown})
	fm = model.(fleetModel)
	model, _ = fm.handleZoomKey(tea.KeyMsg{Type: tea.KeyDown})
	fm = model.(fleetModel)
	if fm.zoom.feedCursor {
		t.Errorf("down in the zoom did not move the cursor back to the tail")
	}
	fm.zoom.previewLoading = false

	// A read from a replaced zoom is dropped; one from this zoom is shown.
	read := changePreview{path: "x.go", sig: sig, rows: []string{"   1  ▶ ▌ changed line"}}
	model, _ = fm.Update(changePreviewMsg{gen: fm.zoomGen - 1, preview: read})
	fm = model.(fleetModel)
	if fm.zoom.preview.path != "" {
		t.Errorf("a read of an older zoom reached the pane")
	}
	model, _ = fm.Update(changePreviewMsg{gen: fm.zoomGen, preview: read})
	fm = model.(fleetModel)
	if fm.zoom.preview.path != "x.go" || !strings.Contains(fm.View(), "changed line") {
		t.Errorf("the read did not reach the pane:\n%s", fm.View())
	}

	// The frame keeps to the terminal with the breadcrumb above it.
	fm.width, fm.height = 160, 40
	fm.zoom.width, fm.zoom.height = 160, zoomBodyHeight(40)
	rows := strings.Split(fm.View(), "\n")
	if len(rows) > 40 {
		t.Errorf("%d rows on a terminal of 40", len(rows))
	}
	for i, row := range rows {
		if w := lipgloss.Width(row); w > 160 {
			t.Errorf("row %d is %d columns wide: %q", i, w, row)
		}
	}

	// A hop to another worktree and a re-entry keep the pane open.
	model, _ = fm.handleZoomKey(keyMsg("]"))
	fm = model.(fleetModel)
	if fm.zoomPath == "/wt/b" || !fm.zoom.previewOn {
		t.Errorf("after ]: path %q, pane on %v", fm.zoomPath, fm.zoom.previewOn)
	}
	model, _ = fm.handleZoomKey(keyMsg("esc"))
	fm = model.(fleetModel)
	model, _ = fm.openZoom("/wt/b")
	fm = model.(fleetModel)
	if !fm.zoom.previewOn {
		t.Errorf("a re-entry closed the pane")
	}
	model, _ = fm.handleZoomKey(keyMsg("d"))
	fm = model.(fleetModel)
	if fm.zoom.previewOn || fm.zoomDiff {
		t.Errorf("[d] did not close the pane in the zoom")
	}
}

// TestLoadChangePreviewKinds covers the other kinds of change the feed marks:
// a conflict, a staged rename, a staged new file, and a mode change.
func TestLoadChangePreviewKinds(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("c.txt", "base\n")
	repo.WriteFile("old.txt", "one\ntwo\nthree\n")
	repo.WriteFile("mode.sh", "echo hi\n")
	repo.Commit("init")
	repo.RunGit("checkout", "-q", "-b", "side")
	repo.WriteFile("c.txt", "side\n")
	repo.Commit("side")
	repo.RunGit("checkout", "-q", "-")
	repo.WriteFile("c.txt", "main\n")
	repo.Commit("main")
	if _, err := repo.TryGit("merge", "side"); err == nil {
		t.Fatal("the merge did not conflict")
	}
	repo.RunGit("mv", "old.txt", "renamed.txt")
	repo.WriteFile("staged.go", "package a\n")
	repo.RunGit("add", "staged.go")
	if err := os.Chmod(filepath.Join(repo.Dir, "mode.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	load := func(path, xy string) changePreview {
		return loadChangePreview(context.Background(), &git.ExecRunner{Dir: repo.Dir}, repo.Dir, path, fileSig{xy: xy}, "", false)
	}

	// A conflicted file shows both sides between its markers.
	p := load("c.txt", "UU")
	for _, want := range []string{"<<<<<<< HEAD", "main", "=======", "side", ">>>>>>> side"} {
		if p.note != "" || !strings.Contains(joined(p), want) {
			t.Errorf("conflict: note %q, rows miss %q:\n%s", p.note, want, joined(p))
		}
	}
	// A staged rename shows under its new path as added lines: the diff of one
	// path cannot pair it with the old path.
	if p = load("renamed.txt", "R "); p.note != "" || p.added != 3 || !strings.Contains(joined(p), "three") {
		t.Errorf("rename: %+v", p)
	}
	if p = load("staged.go", "A "); p.note != "" || p.added != 1 || !strings.Contains(joined(p), "package a") {
		t.Errorf("staged new file: %+v", p)
	}
	// A mode change has no hunk: the pane says so, not nothing.
	if p = load("mode.sh", " M"); !strings.Contains(p.note, "no line changed") || !strings.Contains(p.note, "100755") {
		t.Errorf("mode change: note %q", p.note)
	}
}

// TestLoadChangePreviewBounds covers a diff larger than the pane reads: the
// read stops at changePreviewMaxBytes, and a row keeps the start of its line.
func TestLoadChangePreviewBounds(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	ctx := context.Background()

	t.Run("a diff past the byte limit is cut", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("big.txt", "start\n")
		repo.Commit("init")
		line := strings.Repeat("x", 199) + "\n"
		lines := 4 * changePreviewMaxBytes / len(line)
		repo.WriteFile("big.txt", strings.Repeat(line, lines))
		p := loadChangePreview(ctx, &git.ExecRunner{Dir: repo.Dir}, repo.Dir, "big.txt", fileSig{xy: " M", added: lines, removed: 1}, "", false)
		if p.note != "" || len(p.rows) != changePreviewMaxRows+1 {
			t.Fatalf("note %q, %d rows", p.note, len(p.rows))
		}
		if last := p.rows[len(p.rows)-1]; !strings.Contains(last, "1 MB") {
			t.Errorf("last row = %q, want the byte limit", last)
		}
		// The part that was read has fewer lines than the file: the counts are
		// those of the feed.
		if p.added != lines || p.removed != 1 {
			t.Errorf("counts = +%d -%d, want +%d -1 from the signature", p.added, p.removed, lines)
		}
	})

	t.Run("a row keeps the start of a long line", func(t *testing.T) {
		repo := testutil.NewRepo(t)
		repo.WriteFile("min.js", strings.Repeat("a", 3*changePreviewMaxBytes)+"\n")
		repo.Commit("init")
		repo.WriteFile("min.js", strings.Repeat("b", 3*changePreviewMaxBytes)+"\n")
		p := loadChangePreview(ctx, &git.ExecRunner{Dir: repo.Dir}, repo.Dir, "min.js", fileSig{xy: " M"}, "", false)
		if p.note != "" || len(p.rows) < 2 {
			t.Fatalf("note %q, %d rows", p.note, len(p.rows))
		}
		for i, row := range p.rows {
			if w := lipgloss.Width(row); w > changePreviewMaxCols+16 {
				t.Errorf("row %d is %d columns wide", i, w)
			}
		}
		if !strings.Contains(joined(p), strings.Repeat("a", 100)) {
			t.Errorf("the rows miss the start of the line")
		}
	})
}

// TestChangeWatchPreviewDoesNotShowAnotherFile covers the time between a new
// file to show and the end of its read: the pane names the new file and says
// that it reads, and it does not show the rows of the file before it.
func TestChangeWatchPreviewDoesNotShowAnotherFile(t *testing.T) {
	m := previewFrame(160, 40)
	before := m.preview.path
	m.events = append(m.events, changeEvent{ts: time.Unix(5000, 0), path: "next.go", label: "mod"})
	m.prev["next.go"] = fileSig{xy: " M", mtime: 9}
	m.previewLoading = true
	if m.previewTarget() != "next.go" {
		t.Fatalf("target = %q", m.previewTarget())
	}
	pane := strings.Join(m.previewPane(80, 20), "\n")
	if !strings.Contains(pane, "(next.go)") || !strings.Contains(pane, "loading…") {
		t.Errorf("the pane does not say that it reads next.go:\n%s", pane)
	}
	// The file before it is one row of the earlier zone now; its rows are not
	// in the now block.
	now, _, _ := strings.Cut(pane, "─── earlier")
	if strings.Contains(now, filepath.Base(before)) || strings.Contains(pane, "code code") || strings.Contains(pane, "300") {
		t.Errorf("the pane shows %s while it reads next.go:\n%s", before, pane)
	}

	// The same file with an older read on show keeps its rows: the name over
	// them is right, and the new read replaces them.
	m.applyPreview(changePreviewMsg{preview: changePreview{path: "next.go", sig: fileSig{xy: " M", mtime: 9}, head: m.head.sha, rows: []string{"   1  ▶ ▌ next line"}}})
	m.prev["next.go"] = fileSig{xy: " M", mtime: 10}
	m.previewLoading = true
	if pane = strings.Join(m.previewPane(80, 20), "\n"); !strings.Contains(pane, "next line") || strings.Contains(pane, "loading…") {
		t.Errorf("a new read of the file on show hid its rows:\n%s", pane)
	}
}

// TestLoadChangePreviewShowsEachLineOnce holds the pairing of edited lines to
// the diff: every added and every deleted line is on one row, and the rows of
// each file are in the order of that file.
func TestLoadChangePreviewShowsEachLineOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("t.go", "package a\n\nfunc check(c *Claims) error {\n\tif c == nil {\n\t\treturn ErrEmpty\n\t}\n\tif c.Exp < time.Now().Unix() {\n\t\treturn ErrExpired\n\t}\n\tlog.Print(c.Name)\n\treturn nil\n}\n")
	repo.Commit("init")
	repo.WriteFile("t.go", "package a\n\nfunc check(c *Claims) error {\n\tif c == nil {\n\t\treturn ErrEmpty\n\t}\n\tnow := clock.Now()\n\tif c.ExpiresAt.Before(now) {\n\t\treturn fmt.Errorf(\"%w: %s ago\", ErrExpired, now.Sub(c.ExpiresAt))\n\t}\n\tif c.NotBefore.After(now) {\n\t\treturn ErrNotYetValid\n\t}\n\treturn nil\n}\n")
	p := loadChangePreview(context.Background(), &git.ExecRunner{Dir: repo.Dir}, repo.Dir, "t.go", fileSig{xy: " M"}, "", false)
	if p.note != "" || p.changed == 0 || len(p.kinds) != len(p.rows) {
		t.Fatalf("preview = %+v", p)
	}
	added, deleted, lastNew, lastOld := 0, 0, 0, 0
	for i, row := range p.rows {
		var num int
		if _, err := fmt.Sscanf(strings.TrimSpace(row[:4]), "%d", &num); err != nil {
			t.Fatalf("row %d has no line number: %q", i, row)
		}
		if p.kind(i) == previewRowDeleted {
			deleted++
			if num <= lastOld {
				t.Errorf("row %d: old line %d after %d:\n%s", i, num, lastOld, joined(p))
			}
			lastOld = num
			continue
		}
		if p.kind(i) == previewRowAdded {
			added++
		}
		if num <= lastNew {
			t.Errorf("row %d: new line %d after %d:\n%s", i, num, lastNew, joined(p))
		}
		lastNew = num
	}
	if added != p.added || deleted != p.removed {
		t.Errorf("%d added and %d deleted rows, the diff has +%d -%d:\n%s", added, deleted, p.added, p.removed, joined(p))
	}
	if p.changed > min(p.added, p.removed) {
		t.Errorf("%d edited lines of +%d -%d", p.changed, p.added, p.removed)
	}
	// The line that still holds ErrExpired is the edit of the line that
	// returned it.
	if out := joined(p); !strings.Contains(out, "┌-         return ErrExpired\n   9 └+         return fmt.Errorf(") {
		t.Errorf("the edited return is not on adjacent rows:\n%s", out)
	}
}

// TestChangeWatchPreviewZones holds the split of the pane: the two zones take
// its rows and no more, the block under the cursor is listed, and a pane too
// small for two zones holds one block.
func TestChangeWatchPreviewZones(t *testing.T) {
	for _, files := range []int{1, 2, 3, 9, 40} {
		for _, rows := range []int{5, 9, 15, 16, 17, 24, 39, 60} {
			for _, cursor := range []bool{false, true} {
				for _, diffRows := range []int{0, 3, 200} {
					m := &changeWatchModel{previewOn: true, prev: map[string]fileSig{}}
					for i := 0; i < files; i++ {
						path := fmt.Sprintf("f%02d.go", i)
						m.prev[path] = fileSig{xy: " M", mtime: int64(i)}
						m.events = append(m.events, changeEvent{ts: time.Unix(int64(1000+i), 0), path: path})
					}
					name := fmt.Sprintf("%d files, %d rows, cursor %v, diff of %d rows", files, rows, cursor, diffRows)
					if cursor {
						m.feedCursor, m.feedSel = true, files-1 // the oldest row
						m.selPreview = changePreview{path: m.cursorPath(), rows: make([]string, diffRows)}
					}
					z := m.previewZones(rows)
					open := m.expandedPath()
					if z.nowRows+z.earlierRows != rows || z.nowRows < 0 || z.earlierRows < 0 {
						t.Errorf("%s: zones of %d and %d rows", name, z.nowRows, z.earlierRows)
					}
					if z.expanded != open && rows >= changePreviewZoneMinRows {
						t.Errorf("%s: open block %q, want %q", name, z.expanded, open)
					}
					if z.expanded != "" && !slices.Contains(z.list, z.expanded) {
						t.Errorf("%s: the open block is not in the list %v", name, z.list)
					}
					if z.earlierRows > 0 && len(z.list)+z.more != files-1 {
						t.Errorf("%s: %d listed and %d more, of %d files", name, len(z.list), z.more, files-1)
					}
					if rows < changePreviewZoneMinRows && z.nowRows > 0 && z.earlierRows > 0 {
						t.Errorf("%s: two zones in a pane of %d rows", name, rows)
					}
					if rows >= changePreviewZoneMinRows && files > 1 && (z.nowRows < rows/2 || z.earlierRows < 2) {
						t.Errorf("%s: zones of %d and %d rows", name, z.nowRows, z.earlierRows)
					}
					// The rows the zones were given are the rows the pane has.
					pane := m.previewPane(80, rows)
					if len(pane) != rows {
						t.Errorf("%s: the pane has %d rows", name, len(pane))
					}
					for i, row := range pane {
						if w := lipgloss.Width(row); w > 80 {
							t.Errorf("%s: row %d is %d columns wide", name, i, w)
						}
					}
				}
			}
		}
	}
}

// TestChangeWatchPreviewReadsTwoBlocks drives the pane against a repository
// with two changed files: the now block is read, then the block under the
// cursor, and no other file is.
func TestChangeWatchPreviewReadsTwoBlocks(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 1\n}\n")
	repo.WriteFile("b.go", "package a\n\nfunc beta() int {\n\treturn 2\n}\n")
	repo.WriteFile("c.go", "package a\n\nfunc gamma() int {\n\treturn 3\n}\n")
	repo.Commit("init")
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn 10\n}\n")
	repo.WriteFile("b.go", "package a\n\nfunc beta() int {\n\treturn 20\n}\n")
	repo.WriteFile("c.go", "package a\n\nfunc gamma() int {\n\treturn 30\n}\n")
	m := previewModel(t, repo.Dir, 160, 40)
	drive(m, m.refreshCmd())
	_, cmd := m.handleKey(keyMsg("d"))
	drive(m, cmd)
	now := m.previewTarget()
	if m.preview.path != now || m.selPreview.path != "" {
		t.Fatalf("after [d]: now block %q of %q, block under the cursor %q", m.preview.path, now, m.selPreview.path)
	}

	// The cursor goes to a row of another file: its block is read.
	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	other := m.expandedPath()
	if other == "" || other == now || cmd == nil {
		t.Fatalf("tab: open block %q, now %q, read started %v", other, now, cmd != nil)
	}
	drive(m, cmd)
	if m.selPreview.path != other || m.selPreview.changed != 1 || m.preview.path != now {
		t.Fatalf("after the read: block under the cursor %+v", m.selPreview)
	}
	v := m.View()
	for _, want := range []string{"─── now", "⏺ Update(" + now + ")", "─── earlier", "2 files", "⏺ Update(" + other + ")"} {
		if !strings.Contains(v, want) {
			t.Errorf("view misses %q:\n%s", want, v)
		}
	}
	if strings.Count(v, "⎿  1 changed") != 2 {
		t.Errorf("the view does not show two open blocks:\n%s", v)
	}
	// Both blocks are up to date: no read is left to start.
	if m.previewCmd() != nil {
		t.Errorf("a read started with both blocks up to date")
	}

	// The file under the cursor changes and becomes the newest: it moves to
	// the now block with the read it has, and its old place is empty.
	repo.WriteFile(other, "package a\n\nfunc renamed() int {\n\treturn 99\n}\n")
	drive(m, m.refreshCmd())
	if m.previewTarget() != other || m.preview.path != other || m.selPreview.path != "" || m.expandedPath() != "" {
		t.Errorf("after an edit of %s: now block %q, block under the cursor %q, open %q", other, m.preview.path, m.selPreview.path, m.expandedPath())
	}
	if !strings.Contains(m.View(), "return 99") {
		t.Errorf("the edit did not reach the now block:\n%s", m.View())
	}

	// A row of a file with no change left starts no read.
	repo.RunGit("checkout", "--", now)
	drive(m, m.refreshCmd())
	m.feedCursor, m.feedSel = true, 0 // the "cleared" row of that file
	if m.cursorPath() != now || m.expandedPath() != "" {
		t.Fatalf("cursor on %q, open block %q", m.cursorPath(), m.expandedPath())
	}
	if c := m.previewCmd(); c != nil {
		t.Errorf("a read started for a file with no change")
	}
}

// TestChangeWatchFeedMarks covers the marks that tie the pane to the feed:
// the picked row and the newest row of the file of the now block.
func TestChangeWatchFeedMarks(t *testing.T) {
	m := previewFrame(160, 40)
	m.previewOn = false
	if strings.ContainsAny(m.View(), "▸") || strings.Contains(m.feedBody(10, 80), "●") {
		t.Errorf("a closed pane has marks in the feed:\n%s", m.View())
	}
	m.previewOn = true
	feed := strings.Split(m.feedBody(10, 160), "\n")
	if last := feed[len(feed)-1]; !strings.HasPrefix(last, " ● ") {
		t.Errorf("the newest row of the now block is not marked: %q", last)
	}
	m.feedCursor, m.feedSel = true, 3
	feed = strings.Split(m.feedBody(10, 160), "\n")
	if row := feed[len(feed)-1-3]; !strings.HasPrefix(row, " ▸ ") || !strings.Contains(row, "file_76.go") {
		t.Errorf("the picked row is not marked: %q", row)
	}
	for i, row := range feed {
		if w := lipgloss.Width(row); !strings.HasPrefix(row, "   ") && i != len(feed)-1 && i != len(feed)-4 {
			t.Errorf("row %d has a mark and is neither: %q (%d columns)", i, row, w)
		}
	}

	// The cursor stays on screen: a row picked above the window scrolls the
	// feed to it, and the view does not lose it when events arrive.
	m.feedSel = 60
	m.keepCursorOnScreen()
	rows := m.feedBudget()
	if m.feedOffset != 60-rows+1 {
		t.Errorf("offset = %d, want %d: the picked row at the top of a feed of %d rows", m.feedOffset, 60-rows+1, rows)
	}
	if !strings.Contains(m.View(), " ▸ ") {
		t.Errorf("the picked row is off screen:\n%s", m.View())
	}
	m.events = append(m.events, changeEvent{ts: time.Unix(9000, 0), path: m.events[0].path}, changeEvent{ts: time.Unix(9000, 0), path: m.events[1].path})
	m.feedOffset = holdFeedScroll(m.feedOffset, 2)
	m.holdCursor(2)
	if m.feedSel != 62 || m.cursorPath() != "internal/some/deeply/nested/package/of/the/repository/file_19.go" {
		t.Errorf("after two events: cursor at %d on %q", m.feedSel, m.cursorPath())
	}
}

// TestChangeWatchPreviewBlockTakesItsRead covers a file that moves from one
// block to the other: it keeps the rows that were read for it while the new
// read is on its way, and the block does not say "loading…".
func TestChangeWatchPreviewBlockTakesItsRead(t *testing.T) {
	sig := fileSig{xy: " M", mtime: 1}
	model := func() *changeWatchModel {
		m := previewModel(t, t.TempDir(), 160, 40)
		m.previewOn = true
		m.prev = map[string]fileSig{"a.go": sig, "b.go": sig}
		m.events = []changeEvent{{ts: time.Unix(1000, 0), path: "b.go"}, {ts: time.Unix(2000, 0), path: "a.go"}}
		m.preview = changePreview{path: "a.go", sig: sig, rows: []string{"   1    line of a"}}
		m.selPreview = changePreview{path: "b.go", sig: sig, rows: []string{"   1    line of b"}}
		m.feedCursor, m.feedSel = true, 1
		m.previewScroll, m.selScroll = 3, 4
		return m
	}

	// The file under the cursor changes: it is the newest now.
	m := model()
	m.events = append(m.events, changeEvent{ts: time.Unix(3000, 0), path: "b.go"})
	m.prev["b.go"] = fileSig{xy: " M", mtime: 2}
	m.holdCursor(1)
	if cmd := m.previewCmd(); cmd == nil {
		t.Fatalf("the changed file started no read")
	}
	if m.preview.path != "b.go" || m.previewScroll != 0 || m.selPreview.path != "" {
		t.Errorf("now block %q at %d, block under the cursor %q", m.preview.path, m.previewScroll, m.selPreview.path)
	}
	if pane := strings.Join(m.previewPane(80, 30), "\n"); !strings.Contains(pane, "line of b") || strings.Contains(pane, "loading…") {
		t.Errorf("the now block does not keep the rows of b.go:\n%s", pane)
	}

	// Another file is the newest, and the cursor is on a row of the file that
	// was: its read goes to the block under the cursor.
	m = model()
	m.events = append(m.events, changeEvent{ts: time.Unix(3000, 0), path: "c.go"})
	m.prev["c.go"] = fileSig{xy: " M", mtime: 3}
	m.feedSel = 1 // the row of a.go
	if cmd := m.previewCmd(); cmd == nil {
		t.Fatalf("the new file started no read")
	}
	if m.selPreview.path != "a.go" || m.selScroll != 0 {
		t.Errorf("block under the cursor %q at %d, want a.go at 0", m.selPreview.path, m.selScroll)
	}
	pane := strings.Join(m.previewPane(80, 30), "\n")
	now, earlier, _ := strings.Cut(pane, "─── earlier")
	if !strings.Contains(now, "(c.go)") || !strings.Contains(now, "loading…") || strings.Contains(now, "line of a") {
		t.Errorf("the now block does not wait for c.go:\n%s", pane)
	}
	if !strings.Contains(earlier, "line of a") {
		t.Errorf("the block under the cursor lost the rows of a.go:\n%s", pane)
	}
}

func TestWatchDiffDefault(t *testing.T) {
	cases := []struct {
		mode         string
		on, auto, ok bool
	}{
		{"", false, true, true},
		{"auto", false, true, true},
		{" Auto ", false, true, true},
		{"always", true, false, true},
		{"ALWAYS", true, false, true},
		{"never", false, false, true},
		// The words for a switch. A YAML `true` and `false` arrive as "1"
		// and "0".
		{"on", true, false, true},
		{"yes", true, false, true},
		{"true", true, false, true},
		{"1", true, false, true},
		{"off", false, false, true},
		{"no", false, false, true},
		{"false", false, false, true},
		{"0", false, false, true},
		// Not a mode: the default, and the caller is told.
		{"sometimes", false, true, false},
		{"nevr", false, true, false},
	}
	for _, tc := range cases {
		if on, auto, ok := watchDiffDefault(tc.mode); on != tc.on || auto != tc.auto || ok != tc.ok {
			t.Errorf("watchDiffDefault(%q) = on %v, auto %v, ok %v; want on %v, auto %v, ok %v", tc.mode, on, auto, ok, tc.on, tc.auto, tc.ok)
		}
	}
}

// TestWatchDiffStartReadsTheConfig covers the way from a config file to the
// start of the pane: the values as a user writes them in YAML, and the error
// that the header shows for a value that is not a mode.
func TestWatchDiffStartReadsTheConfig(t *testing.T) {
	cases := []struct {
		yaml              string
		on, auto, compact bool
		bad               []string // what the error names
	}{
		{"", false, true, true, nil},
		{"status:\n  watch_diff: auto\n", false, true, true, nil},
		{"status:\n  watch_diff: always\n", true, false, true, nil},
		{"status:\n  watch_diff: never\n", false, false, true, nil},
		{"status:\n  watch_diff: off\n", false, false, true, nil},
		{"status:\n  watch_diff: false\n", false, false, true, nil},
		{"status:\n  watch_diff: on\n", true, false, true, nil},
		{"status:\n  watch_diff: true\n", true, false, true, nil},
		{"status:\n  watch_diff: nevr\n", false, true, true, []string{`watch_diff "nevr"`}},
		{"status:\n  watch_diff_lines: compact\n", false, true, true, nil},
		{"status:\n  watch_diff_lines: pair\n", false, true, false, nil},
		{"status:\n  watch_diff_lines: Pair\n  watch_diff: always\n", true, false, false, nil},
		{"status:\n  watch_diff_lines: full\n", false, true, true, []string{`watch_diff_lines "full"`}},
		// Two keys with a value that is none of their own: the error names both.
		{"status:\n  watch_diff: nevr\n  watch_diff_lines: full\n", false, true, true, []string{`watch_diff "nevr"`, `watch_diff_lines "full"`}},
	}
	for _, tc := range cases {
		t.Run(tc.yaml, func(t *testing.T) {
			// The global config of a home of its own, read from a directory
			// that is no repository: nothing of this machine is in the load.
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
			t.Chdir(dir)
			if tc.yaml != "" {
				cfgDir := filepath.Join(dir, "xdg", "gk")
				if err := os.MkdirAll(cfgDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cfgDir, "config.yaml"), []byte(tc.yaml), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			on, auto, compact, err := watchDiffStart()
			if on != tc.on || auto != tc.auto || compact != tc.compact || (err != nil) != (len(tc.bad) > 0) {
				t.Fatalf("start = on %v, auto %v, compact %v, err %v; want on %v, auto %v, compact %v, error for %v", on, auto, compact, err, tc.on, tc.auto, tc.compact, tc.bad)
			}
			for _, want := range tc.bad {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error does not name %s: %v", want, err)
				}
			}
			if len(tc.bad) == 2 {
				// Both names are in the header of a terminal wide enough to
				// show the header.
				m := previewModel(t, dir, 160, 40)
				m.err = err
				if h := m.compactHeader(); !strings.Contains(h, tc.bad[0]) || !strings.Contains(h, tc.bad[1]) {
					t.Errorf("the header does not name both keys: %q", h)
				}
			}
		})
	}
}

// TestChangeWatchAutoPreview covers status.watch_diff "auto": the pane is
// open on a terminal that holds it beside the feed and closed on one that
// does not, until [d] makes the choice the user's.
func TestChangeWatchAutoPreview(t *testing.T) {
	m := previewModel(t, t.TempDir(), 0, 0)
	m.previewAuto = true
	sig := fileSig{xy: " M", mtime: 1}
	m.prev = map[string]fileSig{"a.go": sig, "b.go": sig}
	m.events = []changeEvent{{ts: time.Unix(1000, 0), path: "a.go"}, {ts: time.Unix(2000, 0), path: "b.go"}}
	size := func(w, h int) {
		t.Helper()
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		m.previewLoading = false // the read is not run here
	}
	want := func(step string, on, auto bool) {
		t.Helper()
		if m.previewOn != on || m.previewAuto != auto {
			t.Fatalf("%s: pane on %v, auto %v; want on %v, auto %v", step, m.previewOn, m.previewAuto, on, auto)
		}
	}

	want("size not known", false, true)
	size(160, 40)
	want("160 columns", true, true)
	size(139, 40)
	want("139 columns", false, true)
	size(140, 40)
	want("140 columns", true, true)
	size(160, 9)
	want("too few rows for the pane", false, true)

	// A pane that closes for the width leaves no row picked: the arrows are
	// the feed's again.
	size(160, 40)
	m.handleKey(tea.KeyMsg{Type: tea.KeyUp})
	m.previewLoading = false
	if !m.feedCursor {
		t.Fatalf("the open pane has no cursor")
	}
	size(120, 40)
	want("120 columns", false, true)
	if m.feedCursor || m.preview.path != "" {
		t.Errorf("the closed pane left a picked row or a read")
	}

	// [d] is the user's choice: the width does not undo it, either way.
	m.handleKey(keyMsg("d"))
	m.previewLoading = false
	want("[d] on a narrow terminal", true, false)
	size(100, 30)
	want("narrower still", true, false)
	m.handleKey(keyMsg("d"))
	want("[d] again", false, false)
	size(200, 50)
	want("a wide terminal after [d]", false, false)

	// The other modes do not follow the width.
	m.previewOn, m.previewAuto, _ = watchDiffDefault("never")
	size(200, 50)
	want("never", false, false)
	m.previewOn, m.previewAuto, _ = watchDiffDefault("always")
	size(100, 30)
	m.previewLoading = false
	want("always", true, false)
}

// TestFleetZoomAutoPreview covers the default in the zoom of `gk watch`: the
// fleet keeps it from one zoom to the next, a resize applies it, and [d] ends
// it for the zooms that follow.
func TestFleetZoomAutoPreview(t *testing.T) {
	m := zoomTestModel() // 100 columns
	m.zoomDiff, m.zoomDiffAuto, _ = watchDiffDefault("auto")
	model, _ := m.openZoom("/wt/b")
	fm := model.(fleetModel)
	if fm.zoom.previewOn || !fm.zoom.previewAuto {
		t.Fatalf("zoom at 100 columns: pane on %v, auto %v", fm.zoom.previewOn, fm.zoom.previewAuto)
	}

	model, _ = fm.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	fm = model.(fleetModel)
	if !fm.zoom.previewOn || !fm.zoomDiff || !fm.zoomDiffAuto {
		t.Fatalf("after a resize to 160 columns: pane on %v, kept %v, auto %v", fm.zoom.previewOn, fm.zoomDiff, fm.zoomDiffAuto)
	}

	// A hop to another worktree opens on the same default.
	model, _ = fm.handleZoomKey(keyMsg("]"))
	fm = model.(fleetModel)
	if fm.zoomPath == "/wt/b" || !fm.zoom.previewOn || !fm.zoom.previewAuto {
		t.Errorf("after ]: path %q, pane on %v, auto %v", fm.zoomPath, fm.zoom.previewOn, fm.zoom.previewAuto)
	}

	// [d] closes the pane, and the width does not open it again: not on a
	// resize, not on a hop, not on a re-entry.
	model, _ = fm.handleZoomKey(keyMsg("d"))
	fm = model.(fleetModel)
	if fm.zoom.previewOn || fm.zoomDiff || fm.zoomDiffAuto {
		t.Fatalf("after [d]: pane on %v, kept %v, auto %v", fm.zoom.previewOn, fm.zoomDiff, fm.zoomDiffAuto)
	}
	model, _ = fm.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	fm = model.(fleetModel)
	model, _ = fm.handleZoomKey(keyMsg("]"))
	fm = model.(fleetModel)
	if fm.zoom.previewOn || fm.zoom.previewAuto {
		t.Errorf("after [d], a resize and a hop: pane on %v, auto %v", fm.zoom.previewOn, fm.zoom.previewAuto)
	}
	model, _ = fm.handleZoomKey(keyMsg("esc"))
	fm = model.(fleetModel)
	model, _ = fm.openZoom("/wt/b")
	fm = model.(fleetModel)
	if fm.zoom.previewOn || fm.zoom.previewAuto {
		t.Errorf("a re-entry after [d]: pane on %v, auto %v", fm.zoom.previewOn, fm.zoom.previewAuto)
	}

	// "always" opens the zoom's pane on a narrow terminal too.
	m = zoomTestModel()
	m.zoomDiff, m.zoomDiffAuto, _ = watchDiffDefault("always")
	model, _ = m.openZoom("/wt/b")
	if fm = model.(fleetModel); !fm.zoom.previewOn || fm.zoom.previewAuto {
		t.Errorf("always at 100 columns: pane on %v, auto %v", fm.zoom.previewOn, fm.zoom.previewAuto)
	}

	// A value of the config that is not a mode shows in the header of the
	// zoom.
	m = zoomTestModel()
	m.zoomDiffErr = fmt.Errorf("status.watch_diff: unknown value %q", "nevr")
	model, _ = m.openZoom("/wt/b")
	if fm = model.(fleetModel); !strings.Contains(fm.View(), `unknown value "nevr"`) {
		t.Errorf("the zoom does not show the error of the config:\n%s", fm.View())
	}
}
