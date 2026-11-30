package cli

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/x-mesh/gk/internal/diff"
)

func TestPairChangedLines(t *testing.T) {
	cases := []struct {
		name       string
		dels, adds []string
		want       []linePair
	}{
		{
			name: "an edit between two new lines",
			dels: []string{
				"\tif claims.Exp < time.Now().Unix() {",
				"\t\treturn nil, ErrExpired",
			},
			adds: []string{
				"\tnow := clock.Now()",
				"\tif claims.ExpiresAt.Before(now) {",
				"\t\treturn nil, fmt.Errorf(\"%w: expired %s ago\", ErrExpired, now.Sub(claims.ExpiresAt))",
			},
			want: []linePair{{-1, 0}, {0, 1}, {1, 2}},
		},
		{
			name: "a line is the edit of the line that holds all of it, not of the nearer look-alike",
			dels: []string{
				"\tif claims.Exp < time.Now().Unix() {",
				"\t\treturn nil, ErrExpired",
			},
			adds: []string{
				"\tnow := clock.Now()",
				"\tif claims.ExpiresAt.Before(now) {",
				"\t\treturn nil, fmt.Errorf(\"%w: expired %s ago\", ErrExpired, now.Sub(claims.ExpiresAt))",
				"\t}",
				"\tif claims.NotBefore.After(now.Add(leeway)) {",
				"\t\treturn nil, ErrNotYetValid",
			},
			want: []linePair{{-1, 0}, {0, 1}, {1, 2}, {-1, 3}, {-1, 4}, {-1, 5}},
		},
		{
			name: "lines that share punctuation only are not one edit",
			dels: []string{"\tx := foo()"},
			adds: []string{"\ty := bar()"},
			want: []linePair{{0, -1}, {-1, 0}},
		},
		{
			name: "a value changed",
			dels: []string{"\treturn 1"},
			adds: []string{"\treturn 10"},
			want: []linePair{{0, 0}},
		},
		{
			name: "an indent changed",
			dels: []string{"return s.refresh(ctx, tok)"},
			adds: []string{"\t\treturn s.refresh(ctx, tok)"},
			want: []linePair{{0, 0}},
		},
		{
			name: "lines with nothing in common keep the order of git",
			dels: []string{"\tttl := time.Hour", "\tlog.Print(name)"},
			adds: []string{"\treturn errors.New(\"closed\")"},
			want: []linePair{{0, -1}, {1, -1}, {-1, 0}},
		},
		{
			name: "the unpaired lines before a pair: deleted, then added",
			dels: []string{"\tdefer mu.Unlock()", "\tcount := len(items)"},
			adds: []string{"\tstart := time.Now()", "\tcount := len(items) + 1"},
			want: []linePair{{0, -1}, {-1, 0}, {1, 1}},
		},
		{
			name: "blank lines do not pair",
			dels: []string{"", "\tx := 1"},
			adds: []string{"", "\ty := compute(input)"},
			want: []linePair{{0, -1}, {1, -1}, {-1, 0}, {-1, 1}},
		},
		{
			name: "a word in common outweighs punctuation in common",
			dels: []string{"x +"},
			adds: []string{"+ x"},
			want: []linePair{{0, 0}},
		},
		{name: "deleted only", dels: []string{"a", "b"}, want: []linePair{{0, -1}, {1, -1}}},
		{name: "added only", adds: []string{"a"}, want: []linePair{{-1, 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pairChangedLines(tc.dels, tc.adds, nil)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("pairs = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRenderKeepsAnEditWholeAtTheRowLimit: an edited line that starts at the
// last free row is left out whole, and so is every line after it.
func TestRenderKeepsAnEditWholeAtTheRowLimit(t *testing.T) {
	p := &changePreview{rows: make([]string, changePreviewMaxRows-1), kinds: make([]previewRowKind, changePreviewMaxRows-1)}
	f := &diff.DiffFile{Hunks: []diff.Hunk{
		{Lines: []diff.DiffLine{
			{Kind: diff.LineDeleted, Content: "\treturn 1", OldNum: 1},
			{Kind: diff.LineAdded, Content: "\treturn 10", NewNum: 1},
			{Kind: diff.LineContext, Content: "\t// after the edit", OldNum: 2, NewNum: 2},
		}},
		{Lines: []diff.DiffLine{{Kind: diff.LineContext, Content: "}", OldNum: 9, NewNum: 9}}},
	}}
	p.render(f, false)
	shown := strings.Join(p.rows[changePreviewMaxRows-1:], "\n")
	if strings.Contains(shown, "return") || strings.Contains(shown, "after the edit") || strings.Contains(shown, "⋯") {
		t.Errorf("rows past the limit show part of the diff:\n%s", shown)
	}
	if len(p.rows) != changePreviewMaxRows || !strings.Contains(p.rows[len(p.rows)-1], "4 more lines not shown") {
		t.Errorf("%d rows, last %q", len(p.rows), p.rows[len(p.rows)-1])
	}
}

// TestPairChangedLinesKeepsBothOrders holds the alignment to the two files:
// every line is on one step, and the deleted lines and the added lines are
// each in the order of their file.
func TestPairChangedLinesKeepsBothOrders(t *testing.T) {
	words := []string{"alpha", "beta", "gamma", "delta", "x", "return", "nil", "err", "if", "{", "}", "(", ")"}
	line := func(seed int) string {
		var parts []string
		for k := 0; k < 1+seed%5; k++ {
			parts = append(parts, words[(seed*7+k*3)%len(words)])
		}
		return strings.Join(parts, " ")
	}
	for seed := 0; seed < 200; seed++ {
		m, n := seed%7, (seed/7)%7
		var dels, adds []string
		for i := 0; i < m; i++ {
			dels = append(dels, line(seed+i))
		}
		for j := 0; j < n; j++ {
			adds = append(adds, line(seed*3+j))
		}
		steps := pairChangedLines(dels, adds, nil)
		nextDel, nextAdd := 0, 0
		for _, s := range steps {
			if s.del >= 0 {
				if s.del != nextDel {
					t.Fatalf("seed %d: deleted line %d at the place of %d: %v", seed, s.del, nextDel, steps)
				}
				nextDel++
			}
			if s.add >= 0 {
				if s.add != nextAdd {
					t.Fatalf("seed %d: added line %d at the place of %d: %v", seed, s.add, nextAdd, steps)
				}
				nextAdd++
			}
			if s.del < 0 && s.add < 0 {
				t.Fatalf("seed %d: a step with no line: %v", seed, steps)
			}
		}
		if nextDel != m || nextAdd != n {
			t.Fatalf("seed %d: %d of %d deleted and %d of %d added lines are on a step", seed, nextDel, m, nextAdd, n)
		}
	}
}

func TestPairChangedLinesBounds(t *testing.T) {
	same := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("\tvalue_%d := compute(%d)", i, i)
		}
		return out
	}
	paired := func(steps []linePair) int {
		n := 0
		for _, s := range steps {
			if s.del >= 0 && s.add >= 0 {
				n++
			}
		}
		return n
	}

	// A run within the limit pairs; one over it keeps the order of git.
	if got := paired(pairChangedLines(same(16), same(16), nil)); got != 16 {
		t.Errorf("16×16: %d pairs, want 16", got)
	}
	if got := paired(pairChangedLines(same(17), same(16), nil)); got != 0 {
		t.Errorf("17×16 is over the limit: %d pairs, want 0", got)
	}

	// A line over the length limit is not compared, but lines that differ in
	// space only are one edit at any length.
	long := "\tdata := \"" + strings.Repeat("ab ", pairMaxLineBytes) + "\""
	if got := paired(pairChangedLines([]string{long}, []string{long + " // note"}, nil)); got != 0 {
		t.Errorf("a long line paired: %d", got)
	}
	if got := paired(pairChangedLines([]string{long}, []string{"\t" + long}, nil)); got != 1 {
		t.Errorf("a long line with another indent did not pair: %d", got)
	}

	// The work of one diff read is bounded: a run that needs more than is
	// left is not paired, and a run that fits takes its work from the budget.
	budget := 10
	if got := paired(pairChangedLines(same(4), same(4), &budget)); got != 0 || budget != 10 {
		t.Errorf("over the budget: %d pairs, budget %d", got, budget)
	}
	budget = pairWorkBudget
	if got := paired(pairChangedLines(same(4), same(4), &budget)); got != 4 || budget >= pairWorkBudget {
		t.Errorf("within the budget: %d pairs, budget %d", got, budget)
	}
}
