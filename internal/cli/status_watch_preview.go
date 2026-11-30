package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/x-mesh/gk/internal/config"
	"github.com/x-mesh/gk/internal/diff"
	"github.com/x-mesh/gk/internal/git"
)

// --- Diff preview pane ([d] in the change feed) -------------------------------
//
// The feed names the file and the function that changed; the pane shows the
// code, as blocks. A block is ONE file: its uncommitted diff against HEAD, so a
// file that changed three times is one block and not three. The now block is
// the file of the newest feed event. The feed has a cursor while the pane is
// open, and the file under it opens as a second block in the earlier zone; the
// other changed files are one row each, from what the feed knows of them.
// `git diff` runs for the two open blocks at most, and only when the pane is
// open and the file, its signature, or HEAD moved — the feed's per-poll cost
// does not change.

const (
	// changePreviewSideMinWidth is the terminal width from which the pane sits
	// beside the feed. Under it a feed row and a diff row do not both fit, so
	// the pane goes below the feed.
	changePreviewSideMinWidth = 140
	// changePreviewMinRows is the body height (feed rows and pane rows
	// together) the pane needs. Under it the feed keeps the screen.
	changePreviewMinRows = 8
	// changePreviewMaxRows bounds the rendered diff: a generated file or a
	// lockfile can change by tens of thousands of lines, and every re-touch
	// renders the diff again.
	changePreviewMaxRows = 2000
	// changePreviewMaxBytes bounds the diff text read from git. The row limit
	// does not bound the read: git writes the whole diff of a generated file,
	// and the memory and the time to hold and parse it grow with its size.
	changePreviewMaxBytes = 1 << 20
	// changePreviewMaxCols bounds one row. A minified file is one line of
	// megabytes, and the pane measures each row on show at every redraw.
	changePreviewMaxCols = 400
	// changePreviewEditMaxCols bounds an edited line in the compact form,
	// which is laid out whole: a change far in a long line is what the form
	// is for, and the row is cut to the pane when it is drawn. Only lines of
	// pairMaxLineBytes at most are edits of one another, so this is the
	// length of the longest of them.
	changePreviewEditMaxCols = pairMaxLineBytes
	changePreviewTabWidth    = 4
	// changePreviewBlockHead is the rows of a block over its diff: the file,
	// and the summary of its change.
	changePreviewBlockHead = 2
	// changePreviewBlockIndent is the column the diff rows of a block start at.
	changePreviewBlockIndent = 4
	// changePreviewZoneMinRows is the pane height from which the now zone and
	// the earlier zone both show. Under it the pane holds one block.
	changePreviewZoneMinRows = 16
	// changePreviewMinBody is the diff rows the block under the cursor keeps
	// when the other files of its zone do not all fit.
	changePreviewMinBody = 4
)

// previewRowKind is what a pane row is filled with to the pane's width.
type previewRowKind uint8

const (
	// previewRowPlain is a line that did not change, or a row that is not a
	// line of the file.
	previewRowPlain previewRowKind = iota
	previewRowAdded
	previewRowDeleted
)

// The backgrounds of added and deleted rows, and of the words that changed in
// an edited line. A terminal of 16 colours has no background quiet enough to
// read text on: there the rows have none and the text takes the colour.
var (
	previewAddBG = lipgloss.CompleteAdaptiveColor{
		Light: lipgloss.CompleteColor{TrueColor: "#dafbe1", ANSI256: "194"},
		Dark:  lipgloss.CompleteColor{TrueColor: "#15301f", ANSI256: "22"},
	}
	previewAddWordBG = lipgloss.CompleteAdaptiveColor{
		Light: lipgloss.CompleteColor{TrueColor: "#aceebb", ANSI256: "157"},
		Dark:  lipgloss.CompleteColor{TrueColor: "#1f5a32", ANSI256: "28"},
	}
	previewDelBG = lipgloss.CompleteAdaptiveColor{
		Light: lipgloss.CompleteColor{TrueColor: "#ffebe9", ANSI256: "224"},
		Dark:  lipgloss.CompleteColor{TrueColor: "#3a1a1c", ANSI256: "52"},
	}
	previewDelWordBG = lipgloss.CompleteAdaptiveColor{
		Light: lipgloss.CompleteColor{TrueColor: "#ffc1ba", ANSI256: "217"},
		Dark:  lipgloss.CompleteColor{TrueColor: "#6a2427", ANSI256: "88"},
	}
	previewAddFG = lipgloss.CompleteColor{ANSI: "2"}
	previewDelFG = lipgloss.CompleteColor{ANSI: "1"}
)

// previewRowFill is the style of the cells after the text of a row of kind,
// and false for a row that has no background.
func previewRowFill(kind previewRowKind) (lipgloss.Style, bool) {
	switch kind {
	case previewRowAdded:
		return lipgloss.NewStyle().Background(previewAddBG), true
	case previewRowDeleted:
		return lipgloss.NewStyle().Background(previewDelBG), true
	}
	return lipgloss.Style{}, false
}

// changePreview is the diff of one file as the pane shows it.
type changePreview struct {
	path string
	// sig and head are what the diff was read at. The pane is stale when the
	// file's signature or HEAD is another one: HEAD is the base of the diff,
	// so a branch switch changes the diff of a file it leaves untouched.
	sig  fileSig
	head string
	// compact says the edited lines were laid out in the compact form (see
	// previewEdit). A read in the other form is stale when [v] changes it.
	compact bool
	// rows are the rendered diff rows, not yet cut or filled to the pane
	// width, and kinds what each row is filled with. edits has the edit of a
	// row of the compact form, which is drawn for the width of the pane: a
	// line longer than the pane starts where it changed.
	rows  []string
	kinds []previewRowKind
	edits []previewEditRow
	// hunkRows is the first row of each hunk, hunkKeys the changed lines of
	// each hunk, to find the hunk that a later read changed, and hunkFuncs the
	// function each hunk is in.
	hunkRows  []int
	hunkKeys  []string
	hunkFuncs []string
	// added and removed count lines as git does. changed is the lines among
	// them that are shown as one edited line: a deleted line and the added
	// line that replaces it.
	added   int
	removed int
	changed int
	// note is shown in place of rows: a binary file, an untracked directory,
	// a read that failed, or a file with no uncommitted change.
	note string
}

// changePreviewMsg carries one read of the pane's diff. gen is the producing
// model's generation, as in changeFrameMsg.
type changePreviewMsg struct {
	gen     int
	preview changePreview
}

// previewGit is the git call of the pane. The output is read as git writes
// it, so the read can stop at changePreviewMaxBytes.
type previewGit interface {
	Stream(ctx context.Context, stdin io.Reader, w io.Writer, args ...string) error
}

// cappedBuffer keeps the first max bytes written to it and fails the write
// that goes over. exec closes the pipe after a failed copy, so the process
// that writes ends there and does not produce the rest.
type cappedBuffer struct {
	buf  bytes.Buffer
	max  int
	full bool
}

var errPreviewFull = errors.New("preview byte limit reached")

func (c *cappedBuffer) Write(p []byte) (int, error) {
	room := c.max - c.buf.Len()
	if len(p) <= room {
		return c.buf.Write(p)
	}
	c.buf.Write(p[:room])
	c.full = true
	return room, errPreviewFull
}

// loadChangePreview reads the uncommitted diff of path against HEAD, up to
// changePreviewMaxBytes of it. An untracked file is not in `git diff`, so its
// content is read and shown as added lines.
func loadChangePreview(ctx context.Context, runner previewGit, root, path string, sig fileSig, head string, compact bool) changePreview {
	p := changePreview{path: path, sig: sig, head: head, compact: compact}
	if sig.xy == "??" {
		f, note := untrackedPreviewFile(root, path)
		if f == nil {
			p.note = note
			return p
		}
		p.render(f, false)
		return p
	}
	// --literal-pathspecs: a path that starts with ':' is a file name here, not
	// pathspec magic. --no-color and --no-ext-diff keep the output parseable
	// whatever color.diff and diff.external say.
	out := cappedBuffer{max: changePreviewMaxBytes}
	err := runner.Stream(ctx, nil, &out, "--no-optional-locks", "--literal-pathspecs",
		"diff", "--no-color", "--no-ext-diff", "HEAD", "--", path)
	// A full buffer ended git before it was done: that error is the limit at
	// work, not a failed diff.
	if err != nil && !out.full {
		reason := err.Error()
		var exit *git.ExitError
		if errors.As(err, &exit) && firstLine(exit.Stderr) != "" {
			reason = firstLine(exit.Stderr)
		}
		p.note = "git diff failed: " + stripControlChars(reason)
		return p
	}
	res, perr := diff.ParseUnifiedDiff(bytes.NewReader(out.buf.Bytes()))
	if perr != nil {
		p.note = "diff not readable: " + perr.Error()
		return p
	}
	if len(res.Files) == 0 {
		p.note = "no uncommitted change"
		return p
	}
	f := res.Files[0]
	if f.IsBinary {
		p.note = "binary file"
		return p
	}
	if len(f.Hunks) == 0 {
		p.note = "no line changed"
		if f.OldMode != f.NewMode && f.OldMode != "" && f.NewMode != "" {
			p.note = fmt.Sprintf("mode %s → %s, no line changed", f.OldMode, f.NewMode)
		}
		return p
	}
	p.render(&f, out.full)
	if out.full {
		// The part that was read has fewer lines than the diff. The signature
		// has the counts of the whole diff, as the feed shows them.
		p.added, p.removed = max(p.added, sig.added), max(p.removed, sig.removed)
	}
	return p
}

// untrackedPreviewFile builds a diff of an untracked file: every line added.
// It returns a note and no file for what the pane cannot show.
func untrackedPreviewFile(root, rel string) (*diff.DiffFile, string) {
	full := filepath.Join(root, rel)
	// Lstat, not Stat: the pane shows what is in the worktree, and a link is
	// there, not its target.
	fi, err := os.Lstat(full)
	switch {
	case err != nil:
		return nil, "file not readable: " + err.Error()
	case fi.IsDir():
		return nil, "untracked directory"
	case fi.Mode()&os.ModeSymlink != 0:
		// The target can be any file the user can read, outside the worktree
		// too, so it is named and not read. git shows a tracked link the same
		// way, as the path it holds.
		target, _ := os.Readlink(full)
		return nil, "symbolic link → " + previewText(target)
	case !fi.Mode().IsRegular():
		// A read of a named pipe waits for a writer, and no special file has
		// lines to show.
		kind := "special file"
		switch {
		case fi.Mode()&os.ModeNamedPipe != 0:
			kind = "named pipe"
		case fi.Mode()&os.ModeSocket != 0:
			kind = "socket"
		case fi.Mode()&os.ModeDevice != 0:
			kind = "device"
		}
		return nil, kind + ", not a regular file"
	case fi.Size() > untrackedProfileMaxBytes:
		return nil, fmt.Sprintf("untracked file too large to show (%d KB)", fi.Size()/1024)
	}
	data, err := os.ReadFile(full)
	switch {
	case err != nil:
		return nil, "file not readable: " + err.Error()
	case len(data) == 0:
		return nil, "empty file"
	case bytes.IndexByte(data, 0) >= 0:
		return nil, "binary file"
	}
	text := strings.TrimSuffix(string(data), "\n")
	lines := strings.Split(text, "\n")
	h := diff.Hunk{NewStart: 1, NewCount: len(lines), Header: fmt.Sprintf("@@ -0,0 +1,%d @@", len(lines))}
	for i, l := range lines {
		h.Lines = append(h.Lines, diff.DiffLine{Kind: diff.LineAdded, Content: l, NewNum: i + 1})
	}
	return &diff.DiffFile{NewPath: rel, Status: diff.StatusAdded, AddedLines: len(lines), Hunks: []diff.Hunk{h}}, ""
}

// render fills the rows from one file's hunks, up to changePreviewMaxRows. cut
// says the read stopped at changePreviewMaxBytes, so the hunks are not all of
// the diff.
func (p *changePreview) render(f *diff.DiffFile, cut bool) {
	p.added, p.removed = f.AddedLines, f.DeletedLines
	dim := lipgloss.NewStyle().Faint(true)
	note := func(text string) {
		p.addRow(previewRowPlain, dim.Render(text), previewEditRow{})
	}
	budget := pairWorkBudget
	left := 0
	for i, h := range f.Hunks {
		// A hunk after one that the limit cut is left out too, so no line is
		// shown below a line that is not.
		if left > 0 || len(p.rows) >= changePreviewMaxRows {
			left += len(h.Lines)
			continue
		}
		p.hunkRows = append(p.hunkRows, len(p.rows))
		p.hunkKeys = append(p.hunkKeys, hunkChangeKey(h))
		p.hunkFuncs = append(p.hunkFuncs, hunkFuncName(p.path, h))
		if i > 0 {
			// The lines between two hunks did not change and are not shown.
			note("     ⋯")
		}
		left += p.renderHunk(h, &budget)
	}
	switch {
	case cut:
		// The count of the lines left out is not known: git stopped.
		note(fmt.Sprintf("… more not shown: the pane reads the first %d MB of a diff", changePreviewMaxBytes>>20))
	case left > 0:
		note(fmt.Sprintf("… %d more lines not shown", left))
	}
}

// hunkFuncName is the function a hunk changes. A definition among the lines
// before the first change is nearer than the one git names, which is above the
// hunk; a hunk with neither is named from its changed lines, as the feed does.
func hunkFuncName(path string, h diff.Hunk) string {
	pats := definitionPatternsFor(path)
	name := funcContextName(h.FuncName)
	for _, l := range h.Lines {
		if l.Kind != diff.LineContext {
			break
		}
		if n := matchDefinition(pats, l.Content); n != "" {
			name = n
		}
	}
	if name == "" {
		name = definitionNameFromHunk(path, h)
	}
	return name
}

// renderHunk appends the rows of one hunk and returns the count of its lines
// that changePreviewMaxRows left out. A run of deleted lines and the added
// lines after it are ordered by pairChangedLines, so an edited line shows as
// two adjacent rows.
func (p *changePreview) renderHunk(h diff.Hunk, budget *int) (left int) {
	add := func(kind previewRowKind, row string) {
		if left > 0 || len(p.rows) >= changePreviewMaxRows {
			left++
			return
		}
		p.addRow(kind, row, previewEditRow{})
	}
	contents := func(lines []diff.DiffLine) []string {
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = l.Content
		}
		return out
	}
	lines := h.Lines
	for i := 0; i < len(lines); {
		if lines[i].Kind == diff.LineContext {
			add(previewRowPlain, previewLine(previewRowPlain, lines[i].NewNum, " ", previewText(lines[i].Content), nil))
			i++
			continue
		}
		start := i
		for i < len(lines) && lines[i].Kind == diff.LineDeleted {
			i++
		}
		dels := lines[start:i]
		start = i
		for i < len(lines) && lines[i].Kind == diff.LineAdded {
			i++
		}
		adds := lines[start:i]
		for _, s := range pairChangedLines(contents(dels), contents(adds), budget) {
			switch {
			case s.del >= 0 && s.add >= 0:
				p.changed++
				// The spans are of the text as the row shows it, so they are
				// computed after previewText.
				oldText, newText := previewText(dels[s.del].Content), previewText(adds[s.add].Content)
				var edit *previewEdit
				if p.compact {
					// Past the columns a row keeps, too: the row is cut to
					// the pane when it is drawn, from where the line changed.
					edit, _ = newPreviewEdit(adds[s.add].NewNum,
						previewTextCols(dels[s.del].Content, changePreviewEditMaxCols),
						previewTextCols(adds[s.add].Content, changePreviewEditMaxCols))
				}
				// The rows of an edit are shown together or not at all: the
				// old row alone reads as a line that was deleted. They are two
				// lines of the diff whatever rows show them. After a line that
				// the limit left out, no line is shown.
				if rows := edit.rowCount(); left > 0 || len(p.rows)+rows > changePreviewMaxRows {
					left += 2
					continue
				}
				if edit != nil {
					upper, lower := edit.render(0)
					if upper != "" {
						p.addRow(previewRowPlain, upper, previewEditRow{edit: edit, upper: true})
					}
					p.addRow(previewRowPlain, lower, previewEditRow{edit: edit})
					continue
				}
				oldSpans, newSpans := changedWordSpans(oldText, newText)
				add(previewRowDeleted, previewLine(previewRowDeleted, dels[s.del].OldNum, "┌", oldText, oldSpans))
				add(previewRowAdded, previewLine(previewRowAdded, adds[s.add].NewNum, "└", newText, newSpans))
			case s.del >= 0:
				l := dels[s.del]
				add(previewRowDeleted, previewLine(previewRowDeleted, l.OldNum, " ", previewText(l.Content), nil))
			default:
				l := adds[s.add]
				add(previewRowAdded, previewLine(previewRowAdded, l.NewNum, " ", previewText(l.Content), nil))
			}
		}
	}
	return left
}

// changedWordSpans are the words that differ between the two rows of an edited
// line. Lines that differ in space only, and lines with no word in common,
// have none: the whole row is the change.
func changedWordSpans(oldText, newText string) (oldSpans, newSpans []diff.DiffSpan) {
	if diff.IsWhitespaceOnlyChange(oldText, newText) {
		return nil, nil
	}
	oldSpans, newSpans = diff.ComputeWordDiff(oldText, newText)
	common := false
	for _, s := range oldSpans {
		if !s.Changed && strings.TrimSpace(oldText[s.Start:min(s.End, len(oldText))]) != "" {
			common = true
			break
		}
	}
	if !common {
		return nil, nil
	}
	return oldSpans, newSpans
}

// previewLine renders one line of the file as a pane row: its number, the rail
// that ties the two rows of an edited line ("┌" over "└"), the mark, and the
// text. spans are the words of text that changed.
func previewLine(kind previewRowKind, num int, rail, text string, spans []diff.DiffSpan) string {
	number := "    "
	if num > 0 {
		number = fmt.Sprintf("%4d", num)
	}
	if kind == previewRowPlain {
		return lipgloss.NewStyle().Faint(true).Render(number + "    " + text)
	}
	bg, wordBG, fg, mark, markColor := previewAddBG, previewAddWordBG, previewAddFG, "+", lipgloss.Color("2")
	if kind == previewRowDeleted {
		bg, wordBG, fg, mark, markColor = previewDelBG, previewDelWordBG, previewDelFG, "-", lipgloss.Color("1")
	}
	base := lipgloss.NewStyle().Background(bg).Foreground(fg)
	row := lipgloss.NewStyle().Background(bg).Faint(true).Render(number+" ") +
		lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("3")).Render(rail) +
		lipgloss.NewStyle().Background(bg).Foreground(markColor).Bold(true).Render(mark) +
		base.Render(" ")
	if len(spans) == 0 {
		return row + base.Render(text)
	}
	word := base.Background(wordBG)
	for _, s := range spans {
		if s.Start >= len(text) {
			break
		}
		part := text[s.Start:min(s.End, len(text))]
		if s.Changed {
			row += word.Render(part)
		} else {
			row += base.Render(part)
		}
	}
	return row
}

// previewEditRow is the edit a row of the compact form shows: the row of the
// deleted words (upper) or the row of the line. The zero value is a row that
// is no such row.
type previewEditRow struct {
	edit  *previewEdit
	upper bool
}

// addRow appends one row. The three slices of the rows grow together.
func (p *changePreview) addRow(kind previewRowKind, row string, edit previewEditRow) {
	p.rows = append(p.rows, row)
	p.kinds = append(p.kinds, kind)
	p.edits = append(p.edits, edit)
}

// rowCount is the rows an edited line takes: those of the compact form, and
// two for the pair form, which a nil edit stands for.
func (e *previewEdit) rowCount() int {
	if e == nil || len(e.olds) > 0 {
		return 2
	}
	return 1
}

// row is row i for a pane cell of cell columns, cut to it. A row of the
// compact form is drawn for that width.
func (p changePreview) row(i, cell int) string {
	if i < len(p.edits) && p.edits[i].edit != nil {
		upper, lower := p.edits[i].edit.render(cell)
		if p.edits[i].upper {
			return cutCell(upper, cell)
		}
		return cutCell(lower, cell)
	}
	return cutCell(p.rows[i], cell)
}

// kind is what row i is filled with. A read with no kinds, as a test builds
// one, has plain rows.
func (p changePreview) kind(i int) previewRowKind {
	if i < len(p.kinds) {
		return p.kinds[i]
	}
	return previewRowPlain
}

// funcAt is the function of the hunk that row is in.
func (p changePreview) funcAt(row int) string {
	name := ""
	for i, at := range p.hunkRows {
		if at > row || i >= len(p.hunkFuncs) {
			break
		}
		name = p.hunkFuncs[i]
	}
	return name
}

// previewText makes one line of file content safe for a pane cell and keeps
// its first changePreviewMaxCols columns. A tab has no width of its own and a
// carriage return moves the cursor back over the feed column, so tabs become
// spaces up to the next tab stop and the other control characters are
// dropped: ESC, and the C1 range, where U+009B starts an escape sequence too.
func previewText(s string) string {
	return previewTextCols(s, changePreviewMaxCols)
}

// previewTextCols is previewText with a limit of maxCols columns.
func previewTextCols(s string, maxCols int) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		if col >= maxCols {
			break
		}
		switch {
		case r == '\t':
			n := min(changePreviewTabWidth-col%changePreviewTabWidth, maxCols-col)
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case unicode.IsControl(r):
		default:
			// A rune of two columns does not fit in the last column: the row
			// ends before it.
			w := runewidth.RuneWidth(r)
			if col+w > maxCols {
				return b.String()
			}
			b.WriteRune(r)
			col += w
		}
	}
	return b.String()
}

// hunkChangeKey is the added and deleted lines of a hunk. Line numbers are
// left out: an edit above a hunk moves it and does not change it.
func hunkChangeKey(h diff.Hunk) string {
	var b strings.Builder
	for _, l := range h.Lines {
		switch l.Kind {
		case diff.LineAdded:
			b.WriteByte('+')
		case diff.LineDeleted:
			b.WriteByte('-')
		default:
			continue
		}
		b.WriteString(l.Content)
		b.WriteByte('\n')
	}
	return b.String()
}

// changedHunkRow returns the row of the first hunk of next that prev does not
// have: where the edit between the two reads is.
func changedHunkRow(prev, next changePreview) (int, bool) {
	had := make(map[string]bool, len(prev.hunkKeys))
	for _, k := range prev.hunkKeys {
		had[k] = true
	}
	for i, k := range next.hunkKeys {
		if !had[k] {
			return next.hunkRows[i], true
		}
	}
	return 0, false
}

// previewTarget is the file of the now block: the file of the newest feed
// event that still has a change. The events of one refresh share a timestamp
// and are sorted by path, so among them the file written last wins, and the
// lowest feed row on a tie. With no such event, as after [c], the file on show
// stays while it has a change.
func (m *changeWatchModel) previewTarget() string {
	best := ""
	var bestMtime int64
	var batch time.Time
	for i := len(m.events) - 1; i >= 0; i-- {
		e := m.events[i]
		if best != "" && !e.ts.Equal(batch) {
			break
		}
		if e.cleared {
			continue
		}
		sig, dirty := m.prev[e.path]
		if !dirty {
			continue
		}
		if best == "" || sig.mtime > bestMtime {
			best, bestMtime, batch = e.path, sig.mtime, e.ts
		}
	}
	if best == "" {
		if _, dirty := m.prev[m.preview.path]; dirty {
			return m.preview.path
		}
	}
	return best
}

// cursorPath is the file of the feed row the cursor is on, and "" while the
// feed follows its tail.
func (m *changeWatchModel) cursorPath() string {
	if !m.previewOn || !m.feedCursor || m.feedSel < 0 || m.feedSel >= len(m.events) {
		return ""
	}
	return m.events[len(m.events)-1-m.feedSel].path
}

// expandedPath is the file whose block is open in the earlier zone: the file
// under the cursor, when it has a change now and is not the file of the now
// block. A row of a file with no change left has no diff to show.
func (m *changeWatchModel) expandedPath() string {
	p := m.cursorPath()
	if p == "" || p == m.previewTarget() {
		return ""
	}
	if _, dirty := m.prev[p]; !dirty {
		return ""
	}
	return p
}

// earlierPaths are the changed files but now, newest feed event first. A file
// with no event in the feed, as after [c], is ordered by its write time.
func (m *changeWatchModel) earlierPaths(now string) []string {
	last := make(map[string]int, len(m.prev))
	for i, e := range m.events {
		if !e.cleared {
			last[e.path] = i + 1
		}
	}
	paths := make([]string, 0, len(m.prev))
	for p := range m.prev {
		if p != now {
			paths = append(paths, p)
		}
	}
	sort.Slice(paths, func(a, b int) bool {
		pa, pb := paths[a], paths[b]
		if last[pa] != last[pb] {
			return last[pa] > last[pb]
		}
		if m.prev[pa].mtime != m.prev[pb].mtime {
			return m.prev[pa].mtime > m.prev[pb].mtime
		}
		return pa < pb
	})
	return paths
}

// previewCmd reads the diff of a block when the pane is open and what the
// block shows is stale: the now block first, then the block under the cursor.
// One read runs at a time; the result asks again, so a change during a read is
// not lost and the second block is read after the first. The files of the
// collapsed rows are not read.
func (m *changeWatchModel) previewCmd() tea.Cmd {
	if !m.previewOn || m.previewLoading {
		return nil
	}
	now, sel := m.previewTarget(), m.expandedPath()
	// A file that moves from one block to the other takes its read with it.
	oldNow, oldSel := m.preview, m.selPreview
	switch {
	case now == "":
		m.preview, m.previewScroll = changePreview{}, 0
	case oldNow.path != now && oldSel.path == now:
		m.preview, m.previewScroll = oldSel, 0
	}
	switch {
	case sel == "":
		m.selPreview, m.selScroll = changePreview{}, 0
	case oldSel.path == sel:
	case oldNow.path == sel:
		m.selPreview, m.selScroll = oldNow, 0
	default:
		m.selPreview, m.selScroll = changePreview{}, 0
	}
	for _, target := range []string{now, sel} {
		if target == "" {
			continue
		}
		have := m.preview
		if target == sel {
			have = m.selPreview
		}
		sig := m.prev[target]
		if have.path == target && have.sig == sig && have.head == m.head.sha && have.compact == m.previewCompact {
			continue
		}
		m.previewLoading = true
		runner, root, head, gen, compact := m.runner, m.root, m.head.sha, m.gen, m.previewCompact
		ctx := m.cmd.Context()
		return func() tea.Msg {
			return changePreviewMsg{gen: gen, preview: loadChangePreview(ctx, runner, root, target, sig, head, compact)}
		}
	}
	return nil
}

// applyPreview takes one read. A read of a file no block wants is dropped. A
// new read of the file of the now block scrolls to the hunk that changed; the
// block under the cursor keeps the rows being read.
func (m *changeWatchModel) applyPreview(msg changePreviewMsg) tea.Cmd {
	m.previewLoading = false
	if !m.previewOn {
		return nil
	}
	switch msg.preview.path {
	case "":
	case m.previewTarget():
		old := m.preview
		m.preview = msg.preview
		if old.path != m.preview.path {
			m.previewScroll = 0
		} else if row, ok := changedHunkRow(old, m.preview); ok {
			m.previewScroll = row
		}
	case m.expandedPath():
		if m.selPreview.path != msg.preview.path {
			m.selScroll = 0
		}
		m.selPreview = msg.preview
	}
	return m.previewCmd()
}

// handlePreviewKey handles the pane's keys. ok is false for a key the pane
// does not own, which is every key but [d] while the pane is closed. With the
// pane open the feed has a cursor, and the keys that scroll the feed move it.
func (m *changeWatchModel) handlePreviewKey(key string) (cmd tea.Cmd, ok bool) {
	if key == "d" {
		m.previewAuto = false
		return m.setPreview(!m.previewOn), true
	}
	if !m.previewOn {
		return nil, false
	}
	switch key {
	case "up", "k", "shift+up":
		m.moveCursor(1)
	case "down", "j", "shift+down":
		m.moveCursor(-1)
	case "pgup":
		m.moveCursor(max(m.feedBudget(), 1))
	case "pgdown":
		m.moveCursor(-max(m.feedBudget(), 1))
	case "home":
		m.moveCursor(len(m.events))
	case "end":
		m.feedCursor, m.feedSel, m.feedOffset = false, 0, 0
	case "tab":
		m.stepCursorFile(1)
	case "shift+tab":
		m.stepCursorFile(-1)
	case "v":
		// The rows on show stay until the read in the other form is back.
		m.previewCompact = !m.previewCompact
	case "ctrl+d":
		m.scrollPreview(1)
		return nil, true
	case "ctrl+u":
		m.scrollPreview(-1)
		return nil, true
	default:
		return nil, false
	}
	return m.previewCmd(), true
}

// setPreview opens or closes the pane. A closed pane holds no read and leaves
// no row picked.
func (m *changeWatchModel) setPreview(on bool) tea.Cmd {
	m.previewOn = on
	if !on {
		m.preview, m.selPreview = changePreview{}, changePreview{}
		m.previewScroll, m.selScroll = 0, 0
		m.feedCursor, m.feedSel = false, 0
		return nil
	}
	return m.previewCmd()
}

// autoPreview opens the pane on a terminal that holds it beside the feed, and
// closes it on one that does not, while the pane follows the default
// (previewAuto). Below the feed the pane takes rows from it, which is a trade
// for the user to make with [d], not a default.
func (m *changeWatchModel) autoPreview() tea.Cmd {
	if !m.previewAuto || m.width <= 0 {
		return nil
	}
	want := m.width >= changePreviewSideMinWidth && m.bodyBudget() >= changePreviewMinRows
	if want == m.previewOn {
		return nil
	}
	return m.setPreview(want)
}

// watchDiffDefault is how the pane starts for a value of status.watch_diff:
// open ("always"), closed ("never"), or by the width of the terminal ("auto",
// and no value). The words for on and off mean always and never: a YAML
// `false` arrives here as "0", and `off` is what a user writes for a switch.
// ok is false for a value that is none of these. The pane then starts as for
// "auto", and the caller says so: a mistyped "never" must not open the pane
// with no word of why.
func watchDiffDefault(mode string) (on, auto, ok bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "auto":
		return false, true, true
	case "always", "on", "true", "yes", "1":
		return true, false, true
	case "never", "off", "false", "no", "0":
		return false, false, true
	}
	return false, true, false
}

// watchDiffStart is how the pane starts from the config: open or closed, by
// the width of the terminal or not, and its edited lines compact or as pairs.
// err names each of status.watch_diff and status.watch_diff_lines that holds
// a value that is none of its own; the pane then starts as for no value.
func watchDiffStart() (on, auto, compact bool, err error) {
	mode, lines := "", ""
	if cfg, lerr := config.Load(nil); lerr == nil && cfg != nil {
		mode, lines = cfg.Status.WatchDiff, cfg.Status.WatchDiffLines
	}
	var bad []string
	on, auto, ok := watchDiffDefault(mode)
	if !ok {
		bad = append(bad, fmt.Sprintf("watch_diff %q", strings.TrimSpace(mode)))
	}
	if compact, ok = watchDiffLinesDefault(lines); !ok {
		bad = append(bad, fmt.Sprintf("watch_diff_lines %q", strings.TrimSpace(lines)))
	}
	if len(bad) > 0 {
		err = fmt.Errorf("status: unknown %s", strings.Join(bad, ", "))
	}
	return on, auto, compact, err
}

// moveCursor moves the feed cursor by n rows: positive to older events. The
// cursor is counted from the newest event, as the feed scroll is, so events
// that arrive do not move it off its row. The first step back leaves the tail
// at the newest row that is not of the now block, which the pane shows
// already; a step past the newest row follows the tail again.
func (m *changeWatchModel) moveCursor(n int) {
	if len(m.events) == 0 {
		return
	}
	sel := m.feedSel + n
	if !m.feedCursor {
		if n <= 0 {
			return
		}
		sel = n - 1
		if len(m.events) > 1 && m.events[len(m.events)-1].path == m.previewTarget() {
			sel = n
		}
	}
	if sel < 0 {
		m.feedCursor, m.feedSel, m.feedOffset = false, 0, 0
		return
	}
	m.feedCursor, m.feedSel = true, min(sel, len(m.events)-1)
	m.keepCursorOnScreen()
}

// keepCursorOnScreen scrolls the feed so that the cursor row is on show.
func (m *changeWatchModel) keepCursorOnScreen() {
	rows := m.feedBudget()
	if !m.feedCursor || rows <= 0 {
		return
	}
	if m.feedSel < m.feedOffset {
		m.feedOffset = m.feedSel
	}
	if m.feedSel > m.feedOffset+rows-1 {
		m.feedOffset = m.feedSel - rows + 1
	}
}

// holdCursor keeps the cursor on its event when grew events arrive, and in
// the feed when the oldest events leave it.
func (m *changeWatchModel) holdCursor(grew int) {
	if !m.feedCursor {
		return
	}
	m.feedSel = min(m.feedSel+grew, len(m.events)-1)
	m.keepCursorOnScreen()
}

// stepCursorFile moves the cursor to the nearest feed row that opens the block
// of another file: an older row (+1) or a newer one (-1). A row of the file of
// the now block opens none, and neither does a row of a file with no change
// left. With no such row the cursor stays.
func (m *changeWatchModel) stepCursorFile(dir int) {
	now := m.previewTarget()
	from, cur := -1, now
	if m.feedCursor {
		from, cur = m.feedSel, m.cursorPath()
	}
	for sel := from + dir; sel >= 0 && sel < len(m.events); sel += dir {
		e := m.events[len(m.events)-1-sel]
		if _, dirty := m.prev[e.path]; !dirty || e.cleared || e.path == cur || e.path == now {
			continue
		}
		m.feedCursor, m.feedSel = true, sel
		m.keepCursorOnScreen()
		return
	}
}

// scrollPreview moves a diff by half of its rows on show (dir -1 or +1): the
// diff of the block under the cursor when one is open, the now block's if not.
func (m *changeWatchModel) scrollPreview(dir int) {
	z := m.previewZones(m.previewLayout().paneRows)
	p, scroll, body := &m.preview, &m.previewScroll, z.nowRows-changePreviewBlockHead-1
	if z.expanded != "" {
		p, scroll, body = &m.selPreview, &m.selScroll, z.selBody
	}
	*scroll = clampPreviewScroll(*scroll+dir*max(body/2, 1), len(p.rows), body)
}

func clampPreviewScroll(scroll, rows, body int) int {
	if last := rows - body; scroll > last {
		scroll = last
	}
	if scroll < 0 {
		scroll = 0
	}
	return scroll
}

// changePreviewLayout is where the feed and the pane go. paneRows counts the
// pane's first rule and is zero when the pane does not show.
type changePreviewLayout struct {
	side      bool
	feedWidth int
	feedRows  int
	paneWidth int
	paneRows  int
}

// previewLayout puts the pane beside the feed on a wide terminal and below it
// on a narrow one. Below, the feed takes the rows its events need, up to two
// fifths of the body, and the pane takes the rest.
func (m *changeWatchModel) previewLayout() changePreviewLayout {
	body := m.bodyBudget()
	l := changePreviewLayout{feedWidth: m.width, feedRows: body}
	if !m.previewOn || m.width <= 0 || body < changePreviewMinRows {
		return l
	}
	if m.width >= changePreviewSideMinWidth {
		l.side = true
		l.feedWidth = m.width * 45 / 100
		if l.feedWidth > 80 {
			l.feedWidth = 80
		}
		l.paneWidth = m.width - l.feedWidth - lipgloss.Width(changePreviewGutter)
		l.paneRows = body + 1 // the first rule is on the row of the feed divider
		return l
	}
	l.paneWidth = m.width
	l.feedRows = body * 2 / 5
	if n := len(m.events); n < l.feedRows {
		l.feedRows = n
	}
	if l.feedRows < 1 {
		l.feedRows = 1
	}
	l.paneRows = body - l.feedRows
	return l
}

const changePreviewGutter = " │ "

// joinPreview puts the pane beside or below the feed block (the divider and
// the feed rows).
func (m *changeWatchModel) joinPreview(feed string, l changePreviewLayout) string {
	pane := m.previewPane(l.paneWidth, l.paneRows)
	if !l.side {
		return feed + "\n" + strings.Join(pane, "\n")
	}
	left := strings.Split(feed, "\n")
	gutter := lipgloss.NewStyle().Faint(true).Render(changePreviewGutter)
	rows := make([]string, len(pane))
	for i := range pane {
		cell := ""
		if i < len(left) {
			cell = left[i]
		}
		rows[i] = fitCell(cell, l.feedWidth) + gutter + pane[i]
	}
	return strings.Join(rows, "\n")
}

// fitCell cuts s to w columns and pads it to w, so the cell beside it starts
// at the same column on every row.
func fitCell(s string, w int) string {
	s = cutCell(s, w)
	if pad := w - lipgloss.Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

func cutCell(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(w).Render(s)
}

// shownPreview is the read the now block can show, and the file the block
// wants. The read on hand shows when it is of that file. While the read of
// another file is on its way, the block has nothing of it yet: the rows of one
// file never show under the name of another.
func (m *changeWatchModel) shownPreview() (p changePreview, target string) {
	target = m.previewTarget()
	if m.preview.path == target {
		return m.preview, target
	}
	return changePreview{}, target
}

// previewZones is how the pane's rows are shared. The now zone holds the block
// of the newest changed file and follows the feed. The earlier zone lists the
// other changed files, one row each, and opens the block of the file under the
// feed cursor. Reading an earlier change does not take the newest one off the
// screen.
type previewZones struct {
	// nowRows and earlierRows count the rule of the zone. A zone with zero
	// rows does not show.
	nowRows     int
	earlierRows int
	// list is the files of the earlier zone on show, newest first, and more
	// the count of those that do not fit.
	list []string
	more int
	// expanded is the file of list whose block is open, and selBody the diff
	// rows of that block.
	expanded string
	selBody  int
}

func (m *changeWatchModel) previewZones(rows int) previewZones {
	now := m.previewTarget()
	z := previewZones{nowRows: rows}
	earlier := m.earlierPaths(now)
	if len(earlier) == 0 {
		return z
	}
	exp := m.expandedPath()
	if rows < changePreviewZoneMinRows {
		// One block fits: the one under the cursor, or the newest.
		if exp != "" {
			z.nowRows, z.earlierRows = 0, rows
			z.list, z.more = []string{exp}, len(earlier)-1
			z.expanded, z.selBody = exp, max(rows-1-changePreviewBlockHead, 0)
		}
		return z
	}
	if exp == "" {
		room := rows/3 - 1
		z.list = earlier
		if len(earlier) > room {
			// The last row says how many files are not listed.
			z.list, z.more = earlier[:room-1], len(earlier)-(room-1)
			z.earlierRows = room + 1
		} else {
			z.earlierRows = len(earlier) + 1
		}
		z.nowRows = rows - z.earlierRows
		return z
	}

	// The open block takes the rows its diff needs, up to half of the pane;
	// the other files take one row each of what is left, and the block keeps
	// changePreviewMinBody rows when they do not all fit.
	room := rows/2 - 1 - changePreviewBlockHead
	want := 1
	if m.selPreview.path == exp && m.selPreview.note == "" {
		want = len(m.selPreview.rows)
	}
	others := len(earlier) - 1
	z.expanded = exp
	z.selBody = min(want, max(room-others, changePreviewMinBody))
	listRoom := room - z.selBody
	used := changePreviewBlockHead + z.selBody
	if others <= listRoom {
		z.list = earlier
		used += others
	} else {
		keep := max(listRoom-1, 0)
		for _, p := range earlier {
			if p == exp {
				z.list = append(z.list, p)
			} else if keep > 0 {
				z.list = append(z.list, p)
				keep--
			}
		}
		z.more = len(earlier) - len(z.list)
		used += len(z.list) - 1
		if listRoom > 0 {
			used++
		}
	}
	z.earlierRows = used + 1
	z.nowRows = rows - z.earlierRows
	return z
}

// previewPane renders the pane as exactly rows rows of at most w columns: the
// now zone, then the earlier zone.
func (m *changeWatchModel) previewPane(w, rows int) []string {
	z := m.previewZones(rows)
	out := make([]string, 0, rows)
	if z.nowRows > 0 {
		out = append(out, m.nowZone(w, z.nowRows)...)
	}
	if z.earlierRows > 0 {
		out = append(out, m.earlierZone(w, z)...)
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out[:rows]
}

// nowZone is the rule and the block of the newest changed file, as exactly
// rows rows.
func (m *changeWatchModel) nowZone(w, rows int) []string {
	out := make([]string, 0, rows)
	out = append(out, zoneRule("now", "", w))
	dim := lipgloss.NewStyle().Faint(true)
	p, target := m.shownPreview()
	if target == "" {
		out = append(out, cutCell("   "+dim.Render("no changed file to show"), w))
	} else {
		loaded := p.path == target
		p.path = target
		live := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Bold(true)
		out = append(out, m.blockRows(p, loaded, &m.previewScroll, w, rows-1, live)...)
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out[:rows]
}

// earlierZone is the rule and the rows of the other changed files, as exactly
// z.earlierRows rows. The file under the cursor shows as a block.
func (m *changeWatchModel) earlierZone(w int, z previewZones) []string {
	out := make([]string, 0, z.earlierRows)
	n := len(z.list) + z.more
	tail := fmt.Sprintf("%d files", n)
	if n == 1 {
		tail = "1 file"
	}
	out = append(out, zoneRule("earlier", tail, w))
	for _, path := range z.list {
		if path != z.expanded {
			out = append(out, m.collapsedRow(path, w))
			continue
		}
		p, loaded := m.selPreview, m.selPreview.path == path
		if !loaded {
			p = changePreview{path: path}
		}
		cursor := lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
		out = append(out, m.blockRows(p, loaded, &m.selScroll, w, changePreviewBlockHead+z.selBody, cursor)...)
	}
	if z.more > 0 && len(out) < z.earlierRows {
		out = append(out, cutCell("   "+lipgloss.NewStyle().Faint(true).Render(fmt.Sprintf("… %d more files", z.more)), w))
	}
	for len(out) < z.earlierRows {
		out = append(out, "")
	}
	return out[:z.earlierRows]
}

// zoneRule is the rule over a zone: its name, and a note at the right end.
func zoneRule(label, tail string, w int) string {
	left := "─── " + label + " "
	fill := w - runewidth.StringWidth(left) - runewidth.StringWidth(tail)
	if tail != "" {
		fill--
		tail = " " + tail
	}
	if fill < 0 {
		fill = 0
	}
	return cutCell(lipgloss.NewStyle().Faint(true).Render(left+strings.Repeat("─", fill)+tail), w)
}

// blockVerb says what the change is to the file, from its status code.
func blockVerb(sig fileSig) string {
	switch changeGlyph(changeEvent{label: xyLabel(sig.xy)}) {
	case "+":
		return "Create"
	case "−":
		return "Delete"
	case "→":
		return "Rename"
	case "⚔":
		return "Conflict"
	}
	return "Update"
}

// lastEventTime is the time of the newest feed event of path that is a change.
func (m *changeWatchModel) lastEventTime(path string) (time.Time, bool) {
	for i := len(m.events) - 1; i >= 0; i-- {
		if e := m.events[i]; e.path == path && !e.cleared {
			return e.ts, true
		}
	}
	return time.Time{}, false
}

// blockHeadParts are the pieces of the first row of a block or of a collapsed
// row, cut to share w columns: the path gives way first, from its left end,
// then the function name.
func (m *changeWatchModel) blockHeadParts(path, fn, stat string, w int) (verb, name, sym, when string) {
	verb = blockVerb(m.prev[path])
	if ts, ok := m.lastEventTime(path); ok {
		when = ts.Format("15:04:05")
	}
	// "● " + verb + "(" + name + ")" + " › " + sym + stat + "   " + when
	room := w - 2 - runewidth.StringWidth(verb) - 2 - runewidth.StringWidth(stat)
	if when != "" {
		room -= 3 + runewidth.StringWidth(when)
	}
	name, sym = previewText(path), previewText(fn)
	if sym != "" && runewidth.StringWidth(name)+3+runewidth.StringWidth(sym) > room {
		sym = runewidth.Truncate(sym, max(room-3-runewidth.StringWidth(name), 0), "…")
		if runewidth.StringWidth(sym) < 4 {
			sym = ""
		}
	}
	if sym != "" {
		room -= 3 + runewidth.StringWidth(sym)
	}
	return verb, cutPathLeft(name, room), sym, when
}

// collapsedRow is one changed file as one row: what the feed knows of it, with
// no read of its diff.
func (m *changeWatchModel) collapsedRow(path string, w int) string {
	dim := lipgloss.NewStyle().Faint(true)
	green := lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	red := lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	sig := m.prev[path]
	stat, plain := "", ""
	if sig.added > 0 {
		s := fmt.Sprintf("  +%d", sig.added)
		stat, plain = stat+green.Render(s), plain+s
	}
	if sig.removed > 0 {
		s := fmt.Sprintf(" −%d", sig.removed)
		if plain == "" {
			s = " " + s
		}
		stat, plain = stat+red.Render(s), plain+s
	}
	verb, name, sym, when := m.blockHeadParts(path, sig.symbols, plain, w)
	row := dim.Render("⏺ " + verb + "(" + name + ")")
	if sym != "" {
		row += dim.Render(" › " + sym)
	}
	row += stat
	if when != "" {
		row += dim.Render("   " + when)
	}
	return cutCell(row, w)
}

// blockRows renders one block as exactly rows rows of at most w columns: the
// file, a summary of its change, then the diff rows from the scroll position.
// loaded is false while the read of the file is on its way. dot is the style
// of the block's mark.
func (m *changeWatchModel) blockRows(p changePreview, loaded bool, scroll *int, w, rows int, dot lipgloss.Style) []string {
	dim := lipgloss.NewStyle().Faint(true)
	bold := lipgloss.NewStyle().Bold(true)
	cyan := lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	body := max(rows-changePreviewBlockHead, 0)
	*scroll = clampPreviewScroll(*scroll, len(p.rows), body)

	// The function of the hunk on show, and what the feed has for a file
	// whose hunks name none.
	fn := p.funcAt(*scroll)
	if fn == "" {
		fn = m.prev[p.path].symbols
	}
	verb, name, sym, when := m.blockHeadParts(p.path, fn, "", w)
	head := dot.Render("⏺") + " " + bold.Render(verb) + "(" + name + ")"
	if sym != "" {
		head += dim.Render(" › ") + cyan.Render(sym)
	}
	if when != "" {
		head += dim.Render("   " + when)
	}
	out := make([]string, 0, rows)
	out = append(out, cutCell(head, w))

	lead := dim.Render("  ⎿  ")
	switch {
	case !loaded:
		out = append(out, cutCell(lead+dim.Render("loading…"), w))
	case p.note != "":
		out = append(out, cutCell(lead+dim.Render(p.note), w))
	default:
		out = append(out, cutCell(lead+p.summary(*scroll, body), w))
		end := min(*scroll+body, len(p.rows))
		cell := w - changePreviewBlockIndent
		for i := *scroll; i < end && cell > 0; i++ {
			row := p.row(i, cell)
			if bg, ok := previewRowFill(p.kind(i)); ok {
				if pad := cell - lipgloss.Width(row); pad > 0 {
					row += bg.Render(strings.Repeat(" ", pad))
				}
			}
			out = append(out, strings.Repeat(" ", changePreviewBlockIndent)+row)
		}
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out[:rows]
}

// summary is the second row of a block: the lines edited, added and removed,
// and the rows on show when the diff is longer than the block.
func (p changePreview) summary(scroll, body int) string {
	dim := lipgloss.NewStyle().Faint(true)
	var parts []string
	count := func(n int, word string, color lipgloss.Color) {
		if n > 0 {
			parts = append(parts, lipgloss.NewStyle().Foreground(color).Render(fmt.Sprintf("%d %s", n, word)))
		}
	}
	count(p.changed, "changed", "3")
	count(p.added-p.changed, "added", "2")
	count(p.removed-p.changed, "removed", "1")
	if n := len(p.rows); n > body && body > 0 {
		parts = append(parts, dim.Render(fmt.Sprintf("rows %d-%d/%d", scroll+1, min(scroll+body, n), n)))
	}
	return strings.Join(parts, dim.Render(" · "))
}

// cutPathLeft cuts a path to w columns from the left: the file name at the
// end says more than the directories at the start.
func cutPathLeft(p string, w int) string {
	if runewidth.StringWidth(p) <= w {
		return p
	}
	if w < 2 {
		return ""
	}
	r := []rune(p)
	for len(r) > 0 && runewidth.StringWidth(string(r))+1 > w {
		r = r[1:]
	}
	return "…" + string(r)
}
