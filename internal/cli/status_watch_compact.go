package cli

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// --- Edited lines, compact (the diff pane) --------------------------------------
//
// The pair form shows an edited line twice: the old line over the new one. A
// long line with one word changed is then the same text twice, with the change
// at its far end, and past the edge of a pane that is narrower than the line.
// The compact form shows the line once, as it is now, with the new words
// marked, and puts only the deleted words on a row over it, each over the word
// that took its place, as an editor shows a change in the line. A line longer
// than the pane loses the start that did not change, so what changed is on
// screen.

// previewLinePrefix is the columns of a diff row before the text of the line:
// the number, a space, the rail, the mark, a space.
const previewLinePrefix = 8

// previewEditLead is the unchanged text kept before the first change of a
// line whose change is wider than the pane.
const previewEditLead = 24

// previewEdit is one edited line in the compact form.
type previewEdit struct {
	num int
	// text is the new line as the row shows it. Where words were deleted and
	// none took their place it has a caret, which the line itself does not.
	text string
	// marks are the parts of text that are not in the old line, in order.
	marks []previewMark
	// olds are the deleted words, in order, and the column of text each goes
	// over.
	olds []previewOldWord
	// first and last are the columns of text that hold what changed: from the
	// first mark or deleted word to the end of the last.
	first, last int
}

// previewMark is a part of an edited line by byte offset: words that are new,
// or the caret at words that were deleted.
type previewMark struct {
	start, end int
	caret      bool
}

type previewOldWord struct {
	col  int
	text string
}

// previewCaret marks the place of deleted words that no word replaced.
const previewCaret = "‸"

// newPreviewEdit lays out an edited line in the compact form, from the two
// lines as the file has them. The words are compared before the tabs are laid
// out: a tab is one byte of the line and up to changePreviewTabWidth columns
// of the row, so a line of tabs within the bytes of a line that is compared
// would be past them once laid out. ok is false for a pair of lines the form
// cannot show, which then keep the pair form: lines that differ in space only
// or have no word in common, and lines whose deleted words would run into one
// another on the row over the line.
func newPreviewEdit(num int, oldText, newText string) (*previewEdit, bool) {
	oldSpans, newSpans := changedWordSpans(oldText, newText)
	if oldSpans == nil && newSpans == nil {
		return nil, false
	}
	e := &previewEdit{num: num, first: -1}
	var b strings.Builder
	col := 0
	write := func(s string) {
		s = previewExpand(s, col)
		b.WriteString(s)
		col += runewidth.StringWidth(s)
	}
	touch := func(from, to int) {
		if e.first < 0 || from < e.first {
			e.first = from
		}
		e.last = max(e.last, to)
	}
	oi, ni, oldOff, newOff := 0, 0, 0, 0
	for oi < len(oldSpans) || ni < len(newSpans) {
		// What the old line has here and the new one does not, and the other
		// way round. A changed span is whole: the walk is inside a span only
		// when the span is common to both lines.
		gone, added := "", ""
		for oi < len(oldSpans) && oldSpans[oi].Changed {
			gone += oldText[oldSpans[oi].Start:min(oldSpans[oi].End, len(oldText))]
			oi++
		}
		for ni < len(newSpans) && newSpans[ni].Changed {
			added += newText[newSpans[ni].Start:min(newSpans[ni].End, len(newText))]
			ni++
		}
		// The deleted words are laid out where they go, once that is known:
		// their tabs reach the tab stops of the row.
		gone = strings.TrimSpace(gone)
		deleted := strings.TrimSpace(previewExpand(gone, 0)) != ""
		word := strings.TrimSpace(added)
		at := col
		switch {
		case word != "":
			// The spaces around the new words are of the line, not of the
			// change.
			lead := strings.Index(added, word)
			write(added[:lead])
			at = col
			start := b.Len()
			write(word)
			e.marks = append(e.marks, previewMark{start: start, end: b.Len()})
			touch(at, col)
			write(added[lead+len(word):])
		case deleted:
			write(added)
			at = col
			e.marks = append(e.marks, previewMark{start: b.Len(), end: b.Len() + len(previewCaret), caret: true})
			write(previewCaret)
			touch(at, col)
		default:
			write(added)
		}
		if deleted {
			gone = strings.TrimSpace(previewExpand(gone, at))
			e.olds = append(e.olds, previewOldWord{col: at, text: gone})
			touch(at, at+runewidth.StringWidth(gone))
		}

		// The text both lines have, up to the next difference of one of them.
		if oi >= len(oldSpans) || ni >= len(newSpans) {
			break
		}
		n := min(oldSpans[oi].End-oldSpans[oi].Start-oldOff, newSpans[ni].End-newSpans[ni].Start-newOff)
		if n <= 0 {
			break
		}
		from := newSpans[ni].Start + newOff
		write(newText[from:min(from+n, len(newText))])
		if oldOff += n; oldOff >= oldSpans[oi].End-oldSpans[oi].Start {
			oi, oldOff = oi+1, 0
		}
		if newOff += n; newOff >= newSpans[ni].End-newSpans[ni].Start {
			ni, newOff = ni+1, 0
		}
	}
	// The rest of the new line, when the old line ended first.
	if ni < len(newSpans) {
		if from := newSpans[ni].Start + newOff; from < len(newText) {
			write(newText[from:])
		}
	}
	e.text = b.String()

	if e.first < 0 {
		return nil, false
	}
	for i := 1; i < len(e.olds); i++ {
		prev := e.olds[i-1]
		if e.olds[i].col < prev.col+runewidth.StringWidth(prev.text)+1 {
			return nil, false
		}
	}
	return e, true
}

// previewExpand makes a piece of a line safe for a pane cell, as previewText
// does for a line, when the piece starts at column col: a tab becomes spaces
// up to the next tab stop, and the other control characters are dropped.
func previewExpand(s string, col int) string {
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			n := changePreviewTabWidth - col%changePreviewTabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
			col += runewidth.RuneWidth(r)
		}
	}
	return b.String()
}

// shift is the columns of text left out at its start for a row of cols
// columns of text. It is zero while what changed fits in the row as it is.
// Else it is the least that puts the end of what changed on the row, so the
// row keeps as much of the text before the change as it can. When what
// changed is wider than the row, the row starts previewEditLead columns before
// the first change, or a third of the row before it on a narrow pane. The
// shift is the same for the row of the line and the row of the deleted words,
// so the two stay in line.
func (e *previewEdit) shift(cols int) int {
	if cols <= 0 || e.last <= cols {
		return 0
	}
	// One column for the "…", and one after the change so that it does not
	// end at the edge of the pane.
	if s := e.last + 2 - cols; s < e.first {
		return s
	}
	lead := max(min(previewEditLead, cols/3), 1)
	return max(e.first-lead, 0)
}

// render is the two rows of the edit for a pane cell of cell columns: the
// deleted words, and the line. upper is "" for an edit that deleted nothing.
// cell <= 0 is a cell with no limit.
func (e *previewEdit) render(cell int) (upper, lower string) {
	shift := 0
	if cell > 0 {
		shift = e.shift(cell - previewLinePrefix)
	}
	dim := lipgloss.NewStyle().Faint(true)
	added := lipgloss.NewStyle().Background(previewAddWordBG).Foreground(previewAddFG)
	gone := lipgloss.NewStyle().Background(previewDelWordBG).Foreground(previewDelFG)
	mark := lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)

	var b strings.Builder
	b.WriteString(dim.Render(fmt.Sprintf("%4d", e.num)) + "  " + mark.Render("~") + " ")
	// The text from column shift on. Its first column, when it is cut, says so.
	drop := shift
	if shift > 0 {
		b.WriteString(dim.Render("…"))
		drop++
	}
	part := func(s string, style *lipgloss.Style) {
		s, drop = dropColumns(s, drop)
		if s == "" {
			return
		}
		if style != nil {
			s = style.Render(s)
		}
		b.WriteString(s)
	}
	pos := 0
	for _, m := range e.marks {
		part(e.text[pos:m.start], nil)
		if m.caret {
			part(e.text[m.start:m.end], &mark)
		} else {
			part(e.text[m.start:m.end], &added)
		}
		pos = m.end
	}
	part(e.text[pos:], nil)
	lower = b.String()

	if len(e.olds) == 0 {
		return "", lower
	}
	b.Reset()
	b.WriteString(strings.Repeat(" ", previewLinePrefix))
	col := 0
	for _, o := range e.olds {
		at := o.col - shift
		if at < col {
			continue // cut off at the start of the row
		}
		b.WriteString(strings.Repeat(" ", at-col))
		b.WriteString(gone.Render(o.text))
		col = at + runewidth.StringWidth(o.text)
	}
	return b.String(), lower
}

// dropColumns takes n columns off the start of s and returns the rest, and
// the columns still to take when s is shorter. A character of two columns
// that the cut goes through leaves a space, so the columns after it stay where
// they are.
func dropColumns(s string, n int) (string, int) {
	if n <= 0 {
		return s, 0
	}
	for i, r := range s {
		if n == 0 {
			return s[i:], 0
		}
		w := runewidth.RuneWidth(r)
		if n < w {
			// n is 1 and the character is two columns wide.
			return " " + s[i+len(string(r)):], 0
		}
		n -= w
	}
	return "", n
}

// watchDiffLinesDefault is whether edited lines start in the compact form for
// a value of status.watch_diff_lines: "compact", and no value, or "pair". ok
// is false for a value that is neither; the lines then start compact and the
// caller says so.
func watchDiffLinesDefault(mode string) (compact, ok bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "compact":
		return true, true
	case "pair":
		return false, true
	}
	return true, false
}
