package cli

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// --- Changed-line pairing (the diff pane) --------------------------------------
//
// git shows an edited line as a deleted line and an added line, and puts every
// deleted line of a run before every added line. The pane puts the two halves
// of an edit on adjacent rows. Which deleted line an added line replaces is a
// guess from how much the two have in common, so a run that is too large to
// compare, or whose lines have too little in common, keeps git's order: a
// wrong pair says more than no pair.

const (
	// pairMaxCells bounds the lines compared in one run (deleted × added).
	pairMaxCells = 256
	// pairMaxLineBytes bounds a line that is compared. A longer line is
	// generated text, and the comparison is quadratic in its tokens. It is
	// the limit of the word diff too (wordDiffMaxLineBytes in internal/diff):
	// a paragraph of a README is one line of some hundred bytes, and the
	// change in it is what the pane is for. pairWorkBudget bounds what many
	// long lines cost together.
	pairMaxLineBytes = 4 * 1024
	// pairMinScore is how much of two lines must be common (lineSimilarity)
	// for them to be one edit.
	pairMinScore = 0.35
	// pairWorkBudget bounds the token comparisons of one diff read, so a file
	// of many large runs does not hold the read.
	pairWorkBudget = 4_000_000
)

// linePair is one step through a run of deleted lines and the run of added
// lines after it. del and add index the two runs; -1 means the step has no
// line of that side. A step with both is an edited line.
type linePair struct {
	del, add int
}

// pairChangedLines orders the lines of one run for the pane. The deleted lines
// keep their order and so do the added lines, so the old file and the new file
// both read top to bottom. budget is the comparison work left for the diff
// read; a run that needs more than is left is not paired.
func pairChangedLines(dels, adds []string, budget *int) []linePair {
	m, n := len(dels), len(adds)
	plain := func() []linePair {
		out := make([]linePair, 0, m+n)
		for i := range dels {
			out = append(out, linePair{i, -1})
		}
		for j := range adds {
			out = append(out, linePair{-1, j})
		}
		return out
	}
	if m == 0 || n == 0 || m*n > pairMaxCells {
		return plain()
	}

	delTok, addTok := make([][]pairToken, m), make([][]pairToken, n)
	work := 0
	for i, l := range dels {
		delTok[i] = pairTokens(l)
	}
	for j, l := range adds {
		addTok[j] = pairTokens(l)
		for i := range dels {
			work += (len(delTok[i]) + 1) * (len(addTok[j]) + 1)
		}
	}
	if budget != nil {
		if work > *budget {
			return plain()
		}
		*budget -= work
	}

	score := make([][]float64, m)
	for i := range dels {
		score[i] = make([]float64, n)
		for j := range adds {
			if s := lineSimilarity(dels[i], adds[j], delTok[i], addTok[j]); s >= pairMinScore {
				score[i][j] = s
			}
		}
	}
	// best[i][j] is the highest total score of dels[i:] against adds[j:].
	best := make([][]float64, m+1)
	for i := range best {
		best[i] = make([]float64, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			b := max(best[i+1][j], best[i][j+1])
			if score[i][j] > 0 {
				b = max(b, score[i][j]+best[i+1][j+1])
			}
			best[i][j] = b
		}
	}

	out := make([]linePair, 0, m+n)
	// flush writes the unpaired lines before a pair: deleted, then added, as
	// git orders them.
	di, ai := 0, 0
	flush := func(toDel, toAdd int) {
		for ; di < toDel; di++ {
			out = append(out, linePair{di, -1})
		}
		for ; ai < toAdd; ai++ {
			out = append(out, linePair{-1, ai})
		}
	}
	for i, j := 0, 0; i < m && j < n; {
		switch {
		case score[i][j] > 0 && best[i][j] == score[i][j]+best[i+1][j+1]:
			flush(i, j)
			out = append(out, linePair{i, j})
			di, ai = i+1, j+1
			i, j = i+1, j+1
		case best[i][j] == best[i+1][j]:
			i++
		default:
			j++
		}
	}
	flush(m, n)
	return out
}

// pairToken is a word (a run of letters, digits and underscores) or one other
// character. Spaces are not tokens: an indent change is not a difference.
type pairToken struct {
	text   string
	weight int
	word   bool
}

func pairTokens(line string) []pairToken {
	if len(line) > pairMaxLineBytes {
		return nil
	}
	var out []pairToken
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		switch {
		case unicode.IsSpace(r):
			i += size
		case isPairWordRune(r):
			start, runes := i, 0
			for i < len(line) {
				r, size = utf8.DecodeRuneInString(line[i:])
				if !isPairWordRune(r) {
					break
				}
				i += size
				runes++
			}
			out = append(out, pairToken{text: line[start:i], weight: runes, word: true})
		default:
			// One character of punctuation counts as much as one letter of a
			// word: brackets and dots are on every line of code, and two lines
			// are not one edit because both have them.
			out = append(out, pairToken{text: line[i : i+size], weight: 1})
			i += size
		}
	}
	return out
}

func isPairWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// lineSimilarity is how much of two lines is common, from 0 to 1. It is the
// mean of two shares of the longest common token sequence: of both lines
// together, and of the shorter line. The second keeps a short line with the
// longer line that still holds all of it ("return nil, ErrExpired" and the
// fmt.Errorf call that wraps ErrExpired). Lines that differ in space only are
// 1. A blank line is like no line: runs are not tied together by the blank
// lines in them. Lines that have words but no word in common are 0, whatever
// punctuation they share.
func lineSimilarity(a, b string, ta, tb []pairToken) float64 {
	sa, sb := strings.TrimSpace(a), strings.TrimSpace(b)
	if sa == "" || sb == "" {
		return 0
	}
	if sa == sb {
		return 1
	}
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	weigh := func(ts []pairToken) (total, words int) {
		for _, t := range ts {
			total += t.weight
			if t.word {
				words += t.weight
			}
		}
		return total, words
	}
	wa, wordsA := weigh(ta)
	wb, wordsB := weigh(tb)
	// Longest common subsequence by weight, one row at a time. The word rows
	// hold the part of that weight that is words. Of two sequences of one
	// weight, the one with more words is kept: "x +" and "+ x" have x in
	// common, not +.
	prev, cur := make([]int, len(tb)+1), make([]int, len(tb)+1)
	prevWord, curWord := make([]int, len(tb)+1), make([]int, len(tb)+1)
	for i := len(ta) - 1; i >= 0; i-- {
		for j := len(tb) - 1; j >= 0; j-- {
			w, word := prev[j], prevWord[j]
			if cur[j+1] > w || cur[j+1] == w && curWord[j+1] > word {
				w, word = cur[j+1], curWord[j+1]
			}
			if ta[i].text == tb[j].text {
				mw, mword := prev[j+1]+ta[i].weight, prevWord[j+1]
				if ta[i].word {
					mword += ta[i].weight
				}
				if mw > w || mw == w && mword > word {
					w, word = mw, mword
				}
			}
			cur[j], curWord[j] = w, word
		}
		prev, cur = cur, prev
		prevWord, curWord = curWord, prevWord
	}
	common, commonWords := prev[0], prevWord[0]
	if commonWords == 0 && (wordsA > 0 || wordsB > 0) {
		return 0
	}
	both := 2 * float64(common) / float64(wa+wb)
	shorter := float64(common) / float64(min(wa, wb))
	return (both + shorter) / 2
}
