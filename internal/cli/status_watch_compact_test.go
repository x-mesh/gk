package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/x-mesh/gk/internal/diff"
	"github.com/x-mesh/gk/internal/git"
	"github.com/x-mesh/gk/internal/testutil"
)

// column is the display column at which sub starts in row, and -1 when row
// does not have it.
func column(row, sub string) int {
	i := strings.Index(row, sub)
	if i < 0 {
		return -1
	}
	return runewidth.StringWidth(row[:i])
}

func TestNewPreviewEdit(t *testing.T) {
	cases := []struct {
		name     string
		old, new string
		// lower is the row of the line with no limit of width. over is the
		// deleted words and what each is over in that row; with none the
		// edit has no row of deleted words.
		lower string
		over  [][2]string
	}{
		{
			name:  "a word at the end of a line",
			old:   "answers SSH in about 0.2s.",
			new:   "answers SSH in about 0.2sdsd",
			lower: "   3  ~ answers SSH in about 0.2sdsd",
			over:  [][2]string{{"0.2s.", "0.2sdsd"}},
		},
		{
			// The tab is laid out to the tab stop in the row.
			name:  "two words of one line",
			old:   "\treturn fetch(ctx, id, time.Hour)",
			new:   "\treturn load(ctx, id, cfg.TTL)",
			lower: "   3  ~     return load(ctx, id, cfg.TTL)",
			over:  [][2]string{{"fetch(ctx,", "load(ctx,"}, {"time.Hour)", "cfg.TTL)"}},
		},
		{
			name:  "words put in, none taken out: no row over the line",
			old:   "    total := a + b",
			new:   "    total := a + b + c",
			lower: "   3  ~     total := a + b + c",
		},
		{
			name:  "words taken out, none put in: a caret where they were",
			old:   "    log.Printf(\"done %s\", name) // remove me",
			new:   "    log.Printf(\"done %s\", name)",
			lower: "   3  ~     log.Printf(\"done %s\", name)" + previewCaret,
			over:  [][2]string{{"// remove me", previewCaret}},
		},
		{
			name:  "text of two columns before the change",
			old:   "// 토큰 만료 시간은 30초",
			new:   "// 토큰 만료 시간은 90초",
			lower: "   3  ~ // 토큰 만료 시간은 90초",
			over:  [][2]string{{"30초", "90초"}},
		},
		{
			// The space before the new word changed with it. The deleted
			// word goes over the word, not over the space.
			name:  "a change of the space before the word",
			old:   "run  now",
			new:   "run later",
			lower: "   3  ~ run later",
			over:  [][2]string{{"now", "later"}},
		},
		{
			// The caret is in the row and not in the line: the words after
			// it are one column further, and so are the deleted words over
			// them.
			name:  "words taken out, then a word replaced",
			old:   "call(a, x, bbbbbbbb, old)",
			new:   "call(a, bbbbbbbb, new)",
			lower: "   3  ~ call(a," + previewCaret + " bbbbbbbb, new)",
			over:  [][2]string{{"x,", previewCaret}, {"old)", "new)"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, ok := newPreviewEdit(3, tc.old, tc.new)
			if !ok {
				t.Fatalf("the edit is not shown in the compact form")
			}
			upper, lower := e.render(0)
			if lower != tc.lower {
				t.Errorf("row of the line = %q, want %q", lower, tc.lower)
			}
			if (len(tc.over) == 0) != (upper == "") || (len(tc.over) == 0) != (e.rowCount() == 1) {
				t.Fatalf("row of the deleted words = %q, %d rows; want deleted words %v", upper, e.rowCount(), tc.over)
			}
			words := strings.Fields(upper)
			for _, o := range tc.over {
				if at, over := column(lower, o[1]), column(upper, o[0]); at < 0 || over != at {
					t.Errorf("%q at column %d, %q under it at %d:\n%s\n%s", o[0], over, o[1], at, upper, lower)
				}
			}
			// The row holds the deleted words and nothing of the line.
			if want := strings.Fields(strings.Join(flatten(tc.over), " ")); len(tc.over) > 0 && len(words) != len(want) {
				t.Errorf("row of the deleted words = %q, want only %v", upper, want)
			}
		})
	}
}

// flatten is the deleted words of a case, in order.
func flatten(over [][2]string) []string {
	out := make([]string, len(over))
	for i, o := range over {
		out[i] = o[0]
	}
	return out
}

// TestNewPreviewEditFallsBack covers the edits the compact form does not
// show. They keep the pair form: a wrong picture of an edit says more than
// the two lines as they are.
func TestNewPreviewEditFallsBack(t *testing.T) {
	cases := []struct{ name, old, new string }{
		{"no word in common", "ttl := time.Hour", "return errors.New(\"closed\")"},
		{"space only", "return s.refresh(ctx, tok)", "        return s.refresh(ctx, tok)"},
		{"the same text on show", "same line", "same line"},
		// The words taken out are longer than the room over the words put
		// in, so two of them would run into one another.
		{"deleted words that would overlap", "set(alphaLongName, betaLongName, 1)", "set(a, b, 1)"},
	}
	for _, tc := range cases {
		if e, ok := newPreviewEdit(1, tc.old, tc.new); ok {
			upper, lower := e.render(0)
			t.Errorf("%s: shown in the compact form:\n%s\n%s", tc.name, upper, lower)
		}
	}
}

// TestPreviewEditFitsThePane covers a line longer than the pane with its
// change at the end: the start that did not change is left out, both the
// deleted and the new word are on screen, one over the other, at every width.
func TestPreviewEditFitsThePane(t *testing.T) {
	prefix := "vm-mesh starts Linux VMs from a memory snapshot. A new VM gets its own name, address, keys, vCPU count and memory, 한글 설명도 있고, and answers SSH in about "
	e, ok := newPreviewEdit(3, prefix+"0.2s.", prefix+"0.2sdsd")
	if !ok {
		t.Fatal("the edit is not shown in the compact form")
	}
	for _, cell := range []int{40, 60, 80, 100, 139, 200, 400} {
		upper, lower := e.render(cell)
		upper, lower = cutCell(upper, cell), cutCell(lower, cell)
		for _, row := range []string{upper, lower} {
			if w := lipgloss.Width(row); w > cell {
				t.Errorf("cell %d: a row of %d columns: %q", cell, w, row)
			}
		}
		at, over := column(lower, "0.2sdsd"), column(upper, "0.2s.")
		if at < 0 || over != at {
			t.Errorf("cell %d: the deleted word at column %d, the new word at %d:\n%s\n%s", cell, over, at, upper, lower)
		}
		long := runewidth.StringWidth(prefix)+len("0.2sdsd") > cell-previewLinePrefix
		if cut := strings.Contains(lower, "…"); cut != long {
			t.Errorf("cell %d: line cut at its start = %v, want %v:\n%s", cell, cut, long, lower)
		}
		if long && !strings.Contains(lower, "in about") {
			t.Errorf("cell %d: no text before the change is on show:\n%s", cell, lower)
		}
	}

	// A line that fits is whole, and so is a long line whose change is at its
	// start: the pane cuts its end as it cuts every row.
	short, _ := newPreviewEdit(3, "return 1", "return 10")
	if _, lower := short.render(40); strings.Contains(lower, "…") {
		t.Errorf("a line that fits is cut: %q", lower)
	}
	early, _ := newPreviewEdit(3, "old "+prefix, "new "+prefix)
	if _, lower := early.render(60); strings.Contains(lower, "…") || column(lower, "new") != previewLinePrefix {
		t.Errorf("a change at the start of a long line is not at the start of the row: %q", lower)
	}
}

func TestDropColumns(t *testing.T) {
	cases := []struct {
		s    string
		n    int
		want string
		left int
	}{
		{"abcdef", 0, "abcdef", 0},
		{"abcdef", 2, "cdef", 0},
		{"abcdef", 6, "", 0},
		{"abcdef", 9, "", 3},
		{"한글abc", 2, "글abc", 0},
		{"한글abc", 3, " abc", 0}, // the cut goes through 글
		{"한글abc", 4, "abc", 0},
		{"", 3, "", 3},
	}
	for _, tc := range cases {
		if got, left := dropColumns(tc.s, tc.n); got != tc.want || left != tc.left {
			t.Errorf("dropColumns(%q, %d) = %q, %d; want %q, %d", tc.s, tc.n, got, left, tc.want, tc.left)
		}
	}
}

// compactRepo has one file with an edited line, a line put in, a line taken
// out, and an edit the compact form does not show.
func compactRepo(t *testing.T) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t)
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn fetch(1)\n}\n\nfunc beta() int {\n\tttl := time.Hour\n\treturn 2\n}\n")
	repo.Commit("init")
	repo.WriteFile("a.go", "package a\n\nfunc alpha() int {\n\treturn fetch(10)\n}\n\nfunc beta() int {\n\treturn errors.New(\"closed\")\n\treturn 2\n}\n")
	return repo
}

func TestLoadChangePreviewCompact(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := compactRepo(t)
	load := func(compact bool) changePreview {
		return loadChangePreview(context.Background(), &git.ExecRunner{Dir: repo.Dir}, repo.Dir, "a.go", fileSig{xy: " M"}, "", compact)
	}
	pair, compact := load(false), load(true)
	if !compact.compact || pair.compact {
		t.Fatalf("the reads do not say their form: compact %v, pair %v", compact.compact, pair.compact)
	}
	// The counts are of the diff, whatever rows show it.
	if compact.added != pair.added || compact.removed != pair.removed || compact.changed != pair.changed || compact.changed != 1 {
		t.Errorf("counts differ: compact +%d -%d ~%d, pair +%d -%d ~%d", compact.added, compact.removed, compact.changed, pair.added, pair.removed, pair.changed)
	}
	out := joined(compact)
	// The edited line is on show once, with the deleted word over the new one.
	for _, want := range []string{"   4  ~     return fetch(10)", "            fetch(1)\n   4  ~"} {
		if !strings.Contains(out, want) {
			t.Errorf("compact rows miss %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "┌-") {
		t.Errorf("compact rows hold a pair:\n%s", out)
	}
	if !strings.Contains(joined(pair), "   4 ┌-     return fetch(1)\n   4 └+     return fetch(10)") {
		t.Errorf("pair rows miss the pair:\n%s", joined(pair))
	}
	// Lines that are no edit of one another are a deleted and an added row in
	// both forms.
	for _, want := range []string{"   8  -     ttl := time.Hour", "   8  +     return errors.New(\"closed\")"} {
		if !strings.Contains(out, want) {
			t.Errorf("compact rows miss %q:\n%s", want, out)
		}
	}
	if len(compact.edits) != len(compact.rows) || len(compact.kinds) != len(compact.rows) {
		t.Errorf("%d rows, %d kinds, %d edits", len(compact.rows), len(compact.kinds), len(compact.edits))
	}
}

// TestRenderKeepsACompactEditWhole covers an edited line at the row limit in
// the compact form: the row of the deleted words does not go in without the
// line under it.
func TestRenderKeepsACompactEditWhole(t *testing.T) {
	h := diff.Hunk{OldStart: 1, NewStart: 1}
	for i := 1; i < changePreviewMaxRows; i++ {
		h.Lines = append(h.Lines, diff.DiffLine{Kind: diff.LineContext, Content: "same", OldNum: i, NewNum: i})
	}
	n := changePreviewMaxRows
	h.Lines = append(h.Lines,
		diff.DiffLine{Kind: diff.LineDeleted, Content: "\treturn count + 1", OldNum: n},
		diff.DiffLine{Kind: diff.LineAdded, Content: "\treturn count + 2", NewNum: n},
	)
	p := changePreview{path: "a.go", compact: true}
	p.render(&diff.DiffFile{NewPath: "a.go", AddedLines: 1, DeletedLines: 1, Hunks: []diff.Hunk{h}}, false)
	if len(p.rows) != changePreviewMaxRows || strings.Contains(joined(p), " ~ ") {
		t.Fatalf("%d rows, the last:\n%s", len(p.rows), strings.Join(p.rows[len(p.rows)-3:], "\n"))
	}
	if last := p.rows[len(p.rows)-1]; !strings.Contains(last, "2 more lines not shown") {
		t.Errorf("last row = %q, want the two lines of the edit counted as left out", last)
	}

	// An edit that deleted nothing is one row, and one row is left: it goes in.
	h.Lines[len(h.Lines)-2].Content = "\treturn count"
	h.Lines[len(h.Lines)-1].Content = "\treturn count + extra"
	p = changePreview{path: "a.go", compact: true}
	p.render(&diff.DiffFile{NewPath: "a.go", AddedLines: 1, DeletedLines: 1, Hunks: []diff.Hunk{h}}, false)
	if len(p.rows) != changePreviewMaxRows || !strings.Contains(p.rows[len(p.rows)-1], "~     return count + extra") {
		t.Errorf("%d rows, last %q: want the edit of one row as the last row", len(p.rows), p.rows[len(p.rows)-1])
	}
}

// TestChangeWatchCompactKey covers [v]: the read on show is stale in the other
// form, the next read is in it, and the rows on show stay until it is back.
func TestChangeWatchCompactKey(t *testing.T) {
	if testing.Short() {
		t.Skip("skip integration test in short mode")
	}
	repo := compactRepo(t)
	m := previewModel(t, repo.Dir, 160, 40)
	m.previewCompact = true
	drive(m, m.refreshCmd())
	_, cmd := m.handleKey(keyMsg("d"))
	drive(m, cmd)
	if v := m.View(); !m.preview.compact || !strings.Contains(v, "  ~     return fetch(10)") || !strings.Contains(v, "[v] pairs") {
		t.Fatalf("the pane does not start in the compact form:\n%s", v)
	}
	if m.previewCmd() != nil {
		t.Fatalf("a read started with the block up to date")
	}

	// [v] while the pane is closed is not the pane's key.
	closed := previewModel(t, repo.Dir, 160, 40)
	if closed.handleKey(keyMsg("v")); closed.previewCompact {
		t.Errorf("[v] changed the form of a closed pane")
	}

	_, cmd = m.handleKey(keyMsg("v"))
	if m.previewCompact || cmd == nil {
		t.Fatalf("[v]: compact %v, read started %v", m.previewCompact, cmd != nil)
	}
	if !strings.Contains(m.View(), "  ~     return fetch(10)") {
		t.Errorf("the rows on show went before the read in the other form was back:\n%s", m.View())
	}
	drive(m, cmd)
	if v := m.View(); m.preview.compact || !strings.Contains(v, "└+     return fetch(10)") || !strings.Contains(v, "[v] compact") {
		t.Errorf("the pane did not change to pairs:\n%s", v)
	}

	// The scroll is of the rows on show: a form with fewer rows does not
	// leave it past their end.
	m.previewScroll = len(m.preview.rows) + 50
	_, cmd = m.handleKey(keyMsg("v"))
	drive(m, cmd)
	_ = m.View()
	if m.previewScroll != 0 || !m.preview.compact {
		t.Errorf("after [v] back: scroll %d of %d rows, compact %v", m.previewScroll, len(m.preview.rows), m.preview.compact)
	}
}

// TestFleetZoomCompact covers the zoom of `gk watch`: [v] reaches the pane,
// and the form is kept from one zoom to the next.
func TestFleetZoomCompact(t *testing.T) {
	m := zoomTestModel()
	m.zoomDiff, m.zoomDiffCompact = true, true
	model, _ := m.openZoom("/wt/b")
	fm := model.(fleetModel)
	if !fm.zoom.previewCompact {
		t.Fatalf("the zoom does not start in the compact form")
	}
	model, _ = fm.handleZoomKey(keyMsg("v"))
	fm = model.(fleetModel)
	if fm.zoom.previewCompact || fm.zoomDiffCompact {
		t.Fatalf("[v] in the zoom: pane compact %v, kept %v", fm.zoom.previewCompact, fm.zoomDiffCompact)
	}
	model, _ = fm.handleZoomKey(keyMsg("]"))
	fm = model.(fleetModel)
	if fm.zoomPath == "/wt/b" || fm.zoom.previewCompact {
		t.Errorf("after ]: path %q, compact %v", fm.zoomPath, fm.zoom.previewCompact)
	}
}

// TestChangeWatchCompactFrame holds the frame to the terminal with edits in
// the compact form on show: long lines, text of two columns, a second block.
func TestChangeWatchCompactFrame(t *testing.T) {
	long := strings.Repeat("넓은 글자와 code ", 14)
	h := diff.Hunk{OldStart: 1, NewStart: 1}
	for i := 1; i <= 60; i++ {
		switch i % 3 {
		case 0:
			h.Lines = append(h.Lines, diff.DiffLine{Kind: diff.LineContext, Content: long, OldNum: i, NewNum: i})
		case 1:
			h.Lines = append(h.Lines,
				diff.DiffLine{Kind: diff.LineDeleted, Content: long + fmt.Sprintf("value_%d := before", i), OldNum: i},
				diff.DiffLine{Kind: diff.LineAdded, Content: long + fmt.Sprintf("value_%d := after", i), NewNum: i})
		default:
			h.Lines = append(h.Lines,
				diff.DiffLine{Kind: diff.LineDeleted, Content: fmt.Sprintf("short(%d, old)", i), OldNum: i},
				diff.DiffLine{Kind: diff.LineAdded, Content: fmt.Sprintf("short(%d)", i), NewNum: i})
		}
	}
	for _, size := range [][2]int{{160, 40}, {140, 40}, {139, 40}, {100, 20}, {60, 30}} {
		for _, cursor := range []bool{false, true} {
			m := previewFrame(size[0], size[1])
			m.previewCompact = true
			p := changePreview{path: m.preview.path, sig: m.preview.sig, compact: true}
			p.render(&diff.DiffFile{NewPath: p.path, AddedLines: 40, DeletedLines: 40, Hunks: []diff.Hunk{h}}, false)
			m.preview = p
			if cursor {
				m.feedCursor, m.feedSel = true, 5
				m.selPreview = p
				m.selPreview.path = m.cursorPath()
			}
			name := fmt.Sprintf("%dx%d cursor %v", size[0], size[1], cursor)
			v := m.View()
			rows := strings.Split(v, "\n")
			if len(rows) > size[1] {
				t.Errorf("%s: %d rows on a terminal of %d", name, len(rows), size[1])
			}
			for i, row := range rows {
				if w := lipgloss.Width(row); w > size[0] {
					t.Errorf("%s: row %d is %d columns wide: %q", name, i, w, row)
				}
			}
			// What changed is on screen, though the lines are longer than the
			// pane: the new word, and the deleted word over it.
			lay := m.previewLayout()
			if lay.paneRows == 0 {
				continue
			}
			pane := m.previewPane(lay.paneWidth, lay.paneRows)
			found := false
			for i := 1; i < len(pane); i++ {
				if at := column(pane[i], "after"); at >= 0 {
					found = true
					if over := column(pane[i-1], "before"); over != at {
						t.Errorf("%s: \"before\" at column %d over \"after\" at %d:\n%s\n%s", name, over, at, pane[i-1], pane[i])
					}
				}
			}
			if !found {
				t.Errorf("%s: no changed word of a long line is on screen:\n%s", name, strings.Join(pane, "\n"))
			}
		}
	}
}

// TestRenderCompactShowsAChangeFarInALine covers a line much longer than the
// columns a row of the pane keeps (changePreviewMaxCols), changed at its end:
// a bullet of a changelog is one such line. The compact form lays the line out
// whole, so the change is on screen and not cut off with the end of the row.
func TestRenderCompactShowsAChangeFarInALine(t *testing.T) {
	prefix := strings.Repeat("A sentence of a long paragraph, 한글도 섞인 문장. ", 14) // about 700 columns
	if w := runewidth.StringWidth(prefix); w < changePreviewMaxCols+200 {
		t.Fatalf("the line is %d columns, not past the row limit of %d", w, changePreviewMaxCols)
	}
	h := diff.Hunk{OldStart: 1, NewStart: 1, Lines: []diff.DiffLine{
		{Kind: diff.LineContext, Content: "# Title", OldNum: 1, NewNum: 1},
		{Kind: diff.LineDeleted, Content: prefix + "It takes about 0.2s.", OldNum: 2},
		{Kind: diff.LineAdded, Content: prefix + "It takes about 0.3s.", NewNum: 2},
	}}
	p := changePreview{path: "CHANGELOG.md", compact: true}
	p.render(&diff.DiffFile{NewPath: p.path, AddedLines: 1, DeletedLines: 1, Hunks: []diff.Hunk{h}}, false)
	if p.changed != 1 || len(p.rows) != 3 {
		t.Fatalf("%d rows, %d edited lines:\n%s", len(p.rows), p.changed, joined(p))
	}
	for _, cell := range []int{60, 80, 120, 200} {
		upper, lower := p.row(1, cell), p.row(2, cell)
		at, over := column(lower, "0.3s."), column(upper, "0.2s.")
		if at < 0 || over != at || !strings.Contains(lower, "…") || !strings.Contains(lower, "takes about") {
			t.Errorf("cell %d: the deleted word at column %d, the new word at %d:\n%s\n%s", cell, over, at, upper, lower)
		}
		for _, row := range []string{upper, lower} {
			if w := lipgloss.Width(row); w > cell {
				t.Errorf("cell %d: a row of %d columns", cell, w)
			}
		}
	}
}

// TestRenderCompactKeepsALineOfTabsWhole covers a line that is within the
// bytes of a line that is compared and far wider on screen: a tab is one byte
// and up to four columns. The compact form is laid out from the whole of such
// a line, so a change at its end is on show.
func TestRenderCompactKeepsALineOfTabsWhole(t *testing.T) {
	prefix := strings.Repeat("\t", 1024) // 1 KB, 4096 columns
	if len(prefix)+len("value := before") > pairMaxLineBytes {
		t.Fatalf("the line is over the bytes of a line that is compared")
	}
	h := diff.Hunk{OldStart: 1, NewStart: 1, Lines: []diff.DiffLine{
		{Kind: diff.LineDeleted, Content: prefix + "value := before", OldNum: 1},
		{Kind: diff.LineAdded, Content: prefix + "value := after", NewNum: 1},
	}}
	p := changePreview{path: "a.go", compact: true}
	p.render(&diff.DiffFile{NewPath: p.path, AddedLines: 1, DeletedLines: 1, Hunks: []diff.Hunk{h}}, false)
	if p.changed != 1 || len(p.rows) != 2 || p.edits[1].edit == nil {
		t.Fatalf("%d rows, %d edited lines: the edit is not in the compact form", len(p.rows), p.changed)
	}
	upper, lower := p.row(0, 100), p.row(1, 100)
	if at, over := column(lower, "after"), column(upper, "before"); at < 0 || over != at {
		t.Errorf("the deleted word at column %d, the new word at %d:\n%q\n%q", over, at, upper, lower)
	}
}

func TestPreviewExpand(t *testing.T) {
	cases := []struct {
		s    string
		col  int
		want string
	}{
		{"plain text", 3, "plain text"},
		{"\tx", 0, "    x"},
		{"\tx", 1, "   x"},  // to the next tab stop, from where the piece starts
		{"\tx", 4, "    x"}, // on a tab stop: a whole tab
		{"a\tb\tc", 0, "a   b   c"},
		{"한\tx", 0, "한  x"}, // a character of two columns before the tab
		{"line\r", 0, "line"},
		{"a\x1b[31mb", 0, "a[31mb"}, // no escape sequence reaches the terminal
		{"a\u009b31mb", 0, "a31mb"}, // the C1 CSI starts one too
	}
	for _, tc := range cases {
		if got := previewExpand(tc.s, tc.col); got != tc.want {
			t.Errorf("previewExpand(%q, %d) = %q, want %q", tc.s, tc.col, got, tc.want)
		}
	}
}

// TestPreviewEditDeletedTabsAtTheirColumn: the tabs of deleted words are laid
// out from the column the words go over, as the row shows them.
func TestPreviewEditDeletedTabsAtTheirColumn(t *testing.T) {
	e, ok := newPreviewEdit(1, "x a\tb y", "x c y")
	if !ok || len(e.olds) != 1 {
		t.Fatalf("edit = %+v, ok %v", e, ok)
	}
	if o := e.olds[0]; o.col != 2 || o.text != "a b" {
		t.Errorf("deleted words = %+v, want %q at column 2", o, "a b")
	}
}

// TestRenderCompactLeavesAHugeLineAsAPair covers lines over the bytes of a
// line that is compared. They are one edit only when they differ in space, at
// any length, and such a line is not laid out for the compact form: it keeps
// the two rows, each with the columns a row keeps.
func TestRenderCompactLeavesAHugeLineAsAPair(t *testing.T) {
	long := strings.Repeat("min.js();", pairMaxLineBytes) // 9 times the limit
	h := diff.Hunk{OldStart: 1, NewStart: 1, Lines: []diff.DiffLine{
		{Kind: diff.LineDeleted, Content: long, OldNum: 1},
		{Kind: diff.LineAdded, Content: "  " + long, NewNum: 1},
	}}
	p := changePreview{path: "min.js", compact: true}
	p.render(&diff.DiffFile{NewPath: p.path, AddedLines: 1, DeletedLines: 1, Hunks: []diff.Hunk{h}}, false)
	if p.changed != 1 || len(p.rows) != 2 || p.edits[0].edit != nil || !strings.Contains(p.rows[0], "┌-") {
		t.Fatalf("%d rows, %d edited lines, first row %.40q", len(p.rows), p.changed, p.rows[0])
	}
	for i, row := range p.rows {
		if w := lipgloss.Width(row); w > changePreviewMaxCols+16 {
			t.Errorf("row %d is %d columns wide", i, w)
		}
	}
}
