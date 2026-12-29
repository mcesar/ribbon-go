// Package model holds the line diff, change blocks, and the IntelliJ-style scroll mapping
// between the two sides.
package model

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"ribbon/internal/context"
	"ribbon/internal/edits"

	"github.com/samber/lo/it"
)

// Range is a half-open byte range `Start..End` inside a line.
type Range = edits.Range

// Block is one run of changed lines: old `[A0, A1)` against new `[B0, B1)`.
type Block struct {
	A0, A1, B0, B1 int
}

// Kind tells an insertion, a deletion, and a modification apart.
func (b Block) Kind() BlockKind {
	switch {
	case b.A0 == b.A1:
		return Insert
	case b.B0 == b.B1:
		return Delete
	default:
		return Modify
	}
}

// BlockKind is the kind of a change block.
type BlockKind int

const (
	Insert BlockKind = iota
	Delete
	Modify
)

// Model is the line diff of two files.
type Model struct {
	Old []string
	New []string
	// Changes worth showing.
	Blocks []Block
	// Changes that only touch ignored text (comments, blank lines): kept so both sides stay
	// aligned, but not highlighted or counted.
	Quiet []Block
	// Changed byte ranges per line, for word-level highlights inside modified blocks.
	OldInline [][]Range
	NewInline [][]Range
}

// NewLineOutsideChanges gives the new line paired with old line `old`, when `old` is not part
// of a shown change: the same line of an unchanged stretch, or the start of a quiet change
// that holds it. The bool is false when there is no such line.
func (m *Model) NewLineOutsideChanges(old int) (int, bool) {
	type entry struct {
		block Block
		shown bool
	}
	var all []entry
	for _, b := range m.Blocks {
		all = append(all, entry{b, true})
	}
	for _, b := range m.Quiet {
		all = append(all, entry{b, false})
	}
	slices.SortStableFunc(all, func(a, b entry) int { return cmp.Compare(a.block.A0, b.block.A0) })
	shift := 0
	for _, e := range all {
		if old < e.block.A0 {
			break
		}
		if old < e.block.A1 {
			if e.shown {
				return 0, false
			}
			return e.block.B0, true
		}
		shift = e.block.B1 - e.block.A1
	}
	if old+shift < 0 {
		return 0, false
	}
	return old + shift, true
}

// SplitLines splits text into lines, with `\r\n` read as `\n` and no empty last line after a
// final newline.
func SplitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return []string{}
	}
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// New diffs two texts by line. It is meant for tests.
func New(oldText, newText string) *Model {
	return FromLines(SplitLines(oldText), SplitLines(newText), nil)
}

// Keys are the comparison keys of the old and new lines.
type Keys struct {
	Old []string
	New []string
}

// FromLines diffs two files by line. With `keys`, lines compare by their keys instead of their
// text (whitespace or comments removed), and a change whose lines all have empty keys is quiet.
func FromLines(old, new []string, keys *Keys) *Model {
	oldKeys, newKeys := old, new
	if keys != nil {
		oldKeys, newKeys = keys.Old, keys.New
	}
	var all []Block
	for _, op := range edits.Diff(oldKeys, newKeys, 2*time.Second) {
		a, b := op.Old, op.New
		if op.Equal {
			continue
		}
		// Adjacent delete + insert ops form one block.
		if n := len(all); n > 0 && all[n-1].A1 == a.Start && all[n-1].B1 == b.Start {
			all[n-1].A1 = a.End
			all[n-1].B1 = b.End
		} else {
			all = append(all, Block{A0: a.Start, A1: a.End, B0: b.Start, B1: b.End})
		}
	}
	nonEmpty := func(k string) bool { return k != "" }
	isQuiet := func(block Block) bool {
		return keys != nil && !slices.ContainsFunc(oldKeys[block.A0:block.A1], nonEmpty) &&
			!slices.ContainsFunc(newKeys[block.B0:block.B1], nonEmpty)
	}
	quiet, blocks := []Block{}, []Block{}
	for _, block := range all {
		if isQuiet(block) {
			quiet = append(quiet, block)
		} else {
			blocks = append(blocks, block)
		}
	}

	oldInline := make([][]Range, len(old))
	newInline := make([][]Range, len(new))
	for _, block := range blocks {
		if block.Kind() != Modify {
			continue
		}
		for _, pair := range pairLines(old[block.A0:block.A1], new[block.B0:block.B1]) {
			a, b := block.A0+pair[0], block.B0+pair[1]
			oldRanges, newRanges := inlineChanges(old[a], new[b])
			oldInline[a] = oldRanges
			newInline[b] = newRanges
		}
	}

	return &Model{Old: old, New: new, Blocks: blocks, Quiet: quiet, OldInline: oldInline, NewInline: newInline}
}

// NearChanges marks the lines that are changed in a plain line diff, or among the `lookback`
// lines before a change. The marks are the same on both sides for lines that are equal, so
// ignored parts found in them give the same keys on both sides.
func NearChanges(old, new []string, lookback int) ([]bool, []bool) {
	oldMarks, newMarks := make([]bool, len(old)), make([]bool, len(new))
	ops := edits.Diff(old, new, 2*time.Second)
	fill := func(marks []bool, from, to int) {
		for i := from; i < to; i++ {
			marks[i] = true
		}
	}
	for index, op := range ops {
		a, b := op.Old, op.New
		if !op.Equal {
			fill(oldMarks, a.Start, a.End)
			fill(newMarks, b.Start, b.End)
		} else if index+1 < len(ops) {
			keep := min(a.Len(), lookback)
			fill(oldMarks, a.End-keep, a.End)
			fill(newMarks, b.End-keep, b.End)
		}
	}
	return oldMarks, newMarks
}

// LineKey is the comparison key of a line: without whitespace (`-w`) and/or without comments.
func LineKey(line string, comments []Range, ignoreWhitespace bool) string {
	var key strings.Builder
	key.Grow(len(line))
	last := 0
	for _, r := range comments {
		key.WriteString(line[last:min(r.Start, len(line))])
		last = min(r.End, len(line))
	}
	key.WriteString(line[min(last, len(line)):])
	if ignoreWhitespace {
		return strings.Join(strings.Fields(key.String()), "")
	}
	return strings.TrimRightFunc(key.String(), unicode.IsSpace)
}

// pairRatio is how similar (0 to 1) lines must be to be treated as edits of each other.
const pairRatio float32 = 0.5

// maxPairing is the block size above which lines are paired by position: similarity search is
// quadratic.
const maxPairing = 80

func similarity(old, new string) float32 {
	a, b := []rune(strings.TrimSpace(old)), []rune(strings.TrimSpace(new))
	return edits.Ratio(edits.Diff(a, b, 20*time.Millisecond), len(a), len(b))
}

// pairLines pairs each old line of a changed block with its most similar new line, keeping
// both orders, so word highlights compare a line with its real edit rather than with whatever
// sits at the same position.
func pairLines(old, new []string) [][2]int {
	if len(old) > maxPairing || len(new) > maxPairing {
		var pairs [][2]int
		for i := range min(len(old), len(new)) {
			if similarity(old[i], new[i]) >= pairRatio {
				pairs = append(pairs, [2]int{i, i})
			}
		}
		return pairs
	}
	// Best total similarity over ordered pairings (a small alignment table).
	n, m := len(old), len(new)
	score := make([][]float32, n+1)
	for i := range score {
		score[i] = make([]float32, m+1)
	}
	ratio := make([][]float32, n)
	for i := range n {
		ratio[i] = make([]float32, m)
		for j := range m {
			ratio[i][j] = similarity(old[i], new[j])
		}
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			var take float32
			if ratio[i][j] >= pairRatio {
				take = ratio[i][j] + score[i+1][j+1]
			}
			score[i][j] = max(take, score[i+1][j], score[i][j+1])
		}
	}
	var pairs [][2]int
	i, j := 0, 0
	for i < n && j < m {
		if ratio[i][j] >= pairRatio && score[i][j] == ratio[i][j]+score[i+1][j+1] {
			pairs = append(pairs, [2]int{i, j})
			i++
			j++
		} else if score[i][j] == score[i+1][j] {
			i++
		} else {
			j++
		}
	}
	return pairs
}

// codeTokens splits code into identifier/number runs, whitespace runs, and single other
// characters, so a changed number inside `a.b(27500)` is its own token.
func codeTokens(line string) []string {
	class := func(c rune) int {
		switch {
		case context.IsAlphanumeric(c) || c == '_':
			return 1
		case unicode.IsSpace(c):
			return 2
		default:
			return 0
		}
	}
	var tokens []string
	start := 0
	previous := -1
	for index, c := range line {
		kind := class(c)
		if previous >= 0 && (kind == 0 || kind != previous) {
			tokens = append(tokens, line[start:index])
			start = index
		}
		previous = kind
	}
	if start < len(line) {
		tokens = append(tokens, line[start:])
	}
	return tokens
}

// inlineChanges gives the byte ranges that differ between two lines, by code tokens. Empty
// when most of the line changed: then the row tint says enough and word marks would cover
// everything.
func inlineChanges(old, new string) ([]Range, []Range) {
	oldTokens, newTokens := codeTokens(old), codeTokens(new)
	ops := edits.Diff(oldTokens, newTokens, 50*time.Millisecond)
	if edits.Ratio(ops, len(oldTokens), len(newTokens)) < pairRatio {
		return []Range{}, []Range{}
	}
	oldRanges, newRanges := []Range{}, []Range{}
	oldPos, newPos := 0, 0
	for _, op := range ops {
		for _, token := range oldTokens[op.Old.Start:op.Old.End] {
			if !op.Equal {
				pushRange(&oldRanges, Range{Start: oldPos, End: oldPos + len(token)}, old)
			}
			oldPos += len(token)
		}
		for _, token := range newTokens[op.New.Start:op.New.End] {
			if !op.Equal {
				pushRange(&newRanges, Range{Start: newPos, End: newPos + len(token)}, new)
			}
			newPos += len(token)
		}
	}
	changed := func(ranges []Range) int {
		total := 0
		for _, r := range ranges {
			total += r.Len()
		}
		return total
	}
	mostlyChanged := func(ranges []Range, line string) bool {
		return changed(ranges)*2 > len(strings.TrimSpace(line))
	}
	if mostlyChanged(oldRanges, old) || mostlyChanged(newRanges, new) {
		return []Range{}, []Range{}
	}
	return oldRanges, newRanges
}

// ItemKind tells the kinds of display rows apart.
type ItemKind int

const (
	// ItemLine is a source line, by zero-based index.
	ItemLine ItemKind = iota
	// ItemFold is a run of hidden unchanged lines.
	ItemFold
	// ItemBlank is filler on the shorter side, so both sides reach the next fold on the same
	// row.
	ItemBlank
)

// Item is one row of one side of the screen. N is the line index of a line, or the hidden
// line count of a fold.
type Item struct {
	Kind ItemKind
	N    int
}

// Line makes a source line row.
func Line(n int) Item { return Item{Kind: ItemLine, N: n} }

// Fold makes a fold row hiding `n` lines.
func Fold(n int) Item { return Item{Kind: ItemFold, N: n} }

// Blank is a filler row.
var Blank = Item{Kind: ItemBlank}

// FoldRow is one fold of a display: its left row, its right row, and the first new line it
// hides, which names the fold for opening it.
type FoldRow struct {
	Left, Right, NewLine int
}

// Display holds the rows each side shows, with unchanged runs folded away beyond `context`
// lines of a change. Blocks and the scroll map are in display rows, so everything that draws
// works on rows.
type Display struct {
	Left  []Item
	Right []Item
	// Shown changes, in display rows.
	Blocks []Block
	// Every row range where the two sides differ in length (shown and quiet changes), for the
	// scroll map.
	ScrollBlocks []Block
	// For each fold: its left row, its right row, and the first new line it hides, which names
	// the fold for opening it. The rows differ after an opened fold with a quiet change.
	Folds []FoldRow
}

// minFold is the length up to which unchanged runs are shown rather than folded into a one-row
// marker.
const minFold = 2

// NoContext is the context value that shows every line, without folds.
const NoContext = -1

// NewDisplay builds the rows with no folds opened. A negative `context` (NoContext) shows
// every line. It is meant for tests.
func NewDisplay(m *Model, context int) *Display {
	return WithOpen(m, context, &Keep{})
}

// WithOpen is like NewDisplay, but some folds show their lines: see Keep. A negative
// `context` (NoContext) shows every line.
func WithOpen(m *Model, context int, opened *Keep) *Display {
	d := &Display{Left: []Item{}, Right: []Item{}, Blocks: []Block{}, ScrollBlocks: []Block{}, Folds: []FoldRow{}}
	a, b := 0, 0
	for index, block := range m.Blocks {
		d.quietRegion(m, a, block.A0, b, block.B0, index > 0, true, context, opened)
		a0, b0 := len(d.Left), len(d.Right)
		for i := block.A0; i < block.A1; i++ {
			d.Left = append(d.Left, Line(i))
		}
		for i := block.B0; i < block.B1; i++ {
			d.Right = append(d.Right, Line(i))
		}
		shown := Block{A0: a0, A1: len(d.Left), B0: b0, B1: len(d.Right)}
		d.Blocks = append(d.Blocks, shown)
		d.ScrollBlocks = append(d.ScrollBlocks, shown)
		a = block.A1
		b = block.B1
	}
	hasBlocks := len(m.Blocks) > 0
	d.quietRegion(m, a, len(m.Old), b, len(m.New), hasBlocks, false, context, opened)
	return d
}

// padLastChange pads the shorter side after the change just emitted, so the rows that follow
// (context and a fold) sit level on both sides. The padding scrolls with that change, not its
// ribbon.
func (d *Display) padLastChange() {
	if len(d.ScrollBlocks) == 0 {
		return
	}
	last := &d.ScrollBlocks[len(d.ScrollBlocks)-1]
	if n := len(d.Right) - len(d.Left); n > 0 {
		d.Left = append(d.Left, slices.Repeat([]Item{Blank}, n)...)
		last.A1 += n
	} else {
		d.Right = append(d.Right, slices.Repeat([]Item{Blank}, -n)...)
		last.B1 -= n
	}
}

// quietRegion emits the stretch between two shown changes: unchanged lines plus quiet changes.
// Beyond `context` lines of a shown change it folds into one row per side; otherwise every
// line shows, and each quiet change becomes a scroll block so the sides stay aligned.
func (d *Display) quietRegion(m *Model, aStart, aEnd, bStart, bEnd int, before, after bool, context int, opened *Keep) {
	la, lb := aEnd-aStart, bEnd-bStart
	if context >= 0 {
		n := context
		head, tail := 0, 0
		if before {
			head = n
		}
		if after {
			tail = n
		}
		if head+tail+minFold <= min(la, lb) {
			hidden := hiddenPart(m, Block{A0: aStart, A1: aEnd, B0: bStart, B1: bEnd}, head, tail)
			d.padLastChange()
			d.pushContext(m, Block{A0: aStart, A1: hidden.A0, B0: bStart, B1: hidden.B0})
			d.foldWithContext(m, hidden.A0, hidden.A1, hidden.B0, hidden.B1, hidden.B1, opened)
			d.pushContext(m, Block{A0: hidden.A1, A1: aEnd, B0: hidden.B1, B1: bEnd})
			return
		}
	}
	d.unfolded(m, aStart, aEnd, bStart, bEnd)
}

// hiddenPart is what a fold hides of a stretch that has `head` lines of context before the fold
// and `tail` after it. The lines at both edges pair up. For that, a quiet change with uneven
// sides is all in the context, when it fits, or all in the fold.
func hiddenPart(m *Model, s Block, head, tail int) Block {
	uneven := unevenChanges(m, s)
	hidden := s
	left := head
	for _, q := range uneven {
		before, rows := q.A0-hidden.A0, max(q.A1-q.A0, q.B1-q.B0)
		if before >= left {
			break
		}
		left -= before
		if rows > left {
			hidden.A0, hidden.B0, left = q.A0, q.B0, 0
			break
		}
		hidden.A0, hidden.B0 = q.A1, q.B1
		left -= rows
	}
	hidden.A0 += left
	hidden.B0 += left
	left = tail
	for _, q := range slices.Backward(uneven) {
		after, rows := hidden.A1-q.A1, max(q.A1-q.A0, q.B1-q.B0)
		if after >= left {
			break
		}
		left -= after
		if rows > left {
			hidden.A1, hidden.B1, left = q.A1, q.B1, 0
			break
		}
		hidden.A1, hidden.B1 = q.A0, q.B0
		left -= rows
	}
	hidden.A1 -= left
	hidden.B1 -= left
	return hidden
}

// pushContext emits the context beside a fold. A quiet change in it gets padding, so the fold
// sits level.
func (d *Display) pushContext(m *Model, s Block) {
	a, b := s.A0, s.B0
	level := func(end int) {
		for ; a < end; a, b = a+1, b+1 {
			d.Left = append(d.Left, Line(a))
			d.Right = append(d.Right, Line(b))
		}
	}
	for _, q := range unevenChanges(m, s) {
		level(q.A0)
		d.unfolded(m, q.A0, q.A1, q.B0, q.B1)
		d.padLastChange()
		a, b = q.A1, q.B1
	}
	level(s.A1)
}

// unevenChanges are the quiet changes inside a stretch whose sides differ in length.
func unevenChanges(m *Model, s Block) []Block {
	return slices.Collect(it.Filter(slices.Values(m.Quiet), func(q Block) bool {
		return q.A1-q.A0 != q.B1-q.B0 && q.A0 >= s.A0 && q.A1 <= s.A1 && q.B0 >= s.B0 && q.B1 <= s.B1
	}))
}

// unfolded emits every line of an unchanged stretch, with each quiet change in it as a scroll
// block so the sides stay aligned.
func (d *Display) unfolded(m *Model, aStart, aEnd, bStart, bEnd int) {
	a, b := aStart, bStart
	for _, quiet := range m.Quiet {
		if quiet.A0 < aStart || quiet.A1 > aEnd || quiet.B0 < bStart || quiet.B1 > bEnd {
			continue
		}
		for i := range quiet.A0 - a {
			d.Left = append(d.Left, Line(a+i))
			d.Right = append(d.Right, Line(b+i))
		}
		a0, b0 := len(d.Left), len(d.Right)
		for i := quiet.A0; i < quiet.A1; i++ {
			d.Left = append(d.Left, Line(i))
		}
		for i := quiet.B0; i < quiet.B1; i++ {
			d.Right = append(d.Right, Line(i))
		}
		d.ScrollBlocks = append(d.ScrollBlocks, Block{A0: a0, A1: len(d.Left), B0: b0, B1: len(d.Right)})
		a = quiet.A1
		b = quiet.B1
	}
	for i := range aEnd - a {
		d.Left = append(d.Left, Line(a+i))
		d.Right = append(d.Right, Line(b+i))
	}
}

// Keep says what folds must show: the folds opened by hand, named by the first new line they
// hide, and lines that must stay visible (lines with notes), on each side.
type Keep struct {
	Folds map[int]bool
	Old   map[int]bool
	New   map[int]bool
}

// anyInRange is true when the set holds a line in `from..to`.
func anyInRange(set map[int]bool, from, to int) bool {
	return it.SomeBy(maps.Keys(set), func(line int) bool { return set[line] && line >= from && line < to })
}

// inRange gives the lines of the set in `from..to`, in order.
func inRange(set map[int]bool, from, to int) []int {
	return slices.Sorted(it.Filter(maps.Keys(set), func(line int) bool { return set[line] && line >= from && line < to }))
}

// maxFoldContext is the most definitions shown inside one fold.
const maxFoldContext = 4

// foldWithContext folds the hidden lines `a0..a1` and `b0..b1`, but shows the definitions
// among them that hold `next`, the first new line after the fold (its function, class, and so
// on): "12 unchanged lines", the function line, "30 unchanged lines".
func (d *Display) foldWithContext(m *Model, a0, a1, b0, b1, next int, opened *Keep) {
	var openers []int
	if next < len(m.New) {
		openers = context.Definitions(m.New, next)
	}
	var shown [][2]int
	for _, b := range openers {
		if b >= b0 && b < b1 {
			if a, ok := oldLine(m, a0, b0, b); ok {
				shown = append(shown, [2]int{a, b})
			}
		}
	}
	if extra := len(shown) - maxFoldContext; extra > 0 {
		shown = shown[extra:]
	}
	shown = append(shown, [2]int{a1, b1})
	a, b := a0, b0
	for _, pair := range shown {
		lineA, lineB := pair[0], pair[1]
		hiddenA, hiddenB := lineA-a, lineB-b
		switch {
		case hiddenA == 0 && hiddenB == 0:
		// One hidden line is shown instead of a marker for it.
		case hiddenA == 1 && hiddenB == 1:
			d.Left = append(d.Left, Line(a))
			d.Right = append(d.Right, Line(b))
		case opened.Folds[b]:
			d.unfolded(m, a, lineA, b, lineB)
		case anyInRange(opened.New, b, lineB) || anyInRange(opened.Old, a, lineA):
			d.foldAround(m, a, lineA, b, lineB, opened)
		default:
			d.Folds = append(d.Folds, FoldRow{Left: len(d.Left), Right: len(d.Right), NewLine: b})
			d.Left = append(d.Left, Fold(hiddenA))
			d.Right = append(d.Right, Fold(hiddenB))
		}
		if lineB < b1 {
			d.Left = append(d.Left, Line(lineA))
			d.Right = append(d.Right, Line(lineB))
		}
		a, b = lineA+1, lineB+1
	}
}

// foldAround emits a hidden stretch with lines that must show (lines with notes): each of them
// shows with the lines just above it, and the rest folds. A stretch with a quiet change in it
// shows whole, since its sides do not pair line by line.
func (d *Display) foldAround(m *Model, a0, a1, b0, b1 int, opened *Keep) {
	if a1-a0 != b1-b0 {
		d.unfolded(m, a0, a1, b0, b1)
		return
	}
	for _, q := range m.Quiet {
		if q.A0 < a1 && q.A1 > a0 {
			d.unfolded(m, a0, a1, b0, b1)
			return
		}
	}
	kept := inRange(opened.New, b0, b1)
	for _, a := range inRange(opened.Old, a0, a1) {
		kept = append(kept, b0+(a-a0))
	}
	slices.Sort(kept)
	// Shown stretches, as new lines `start..end`.
	var shown [][2]int
	for _, line := range kept {
		start := max(line-keptAbove, 0, b0)
		if n := len(shown); n > 0 && start <= shown[n-1][1]+1 {
			shown[n-1][1] = max(shown[n-1][1], line+1)
		} else {
			shown = append(shown, [2]int{start, line + 1})
		}
	}
	shift := func(b int) int { return a0 + (b - b0) }
	b := b0
	shown = append(shown, [2]int{b1, b1})
	for _, stretch := range shown {
		start, end := stretch[0], stretch[1]
		switch hidden := start - b; {
		case hidden == 0:
		case hidden == 1:
			d.Left = append(d.Left, Line(shift(b)))
			d.Right = append(d.Right, Line(b))
		case opened.Folds[b]:
			d.unfolded(m, shift(b), shift(start), b, start)
		default:
			d.Folds = append(d.Folds, FoldRow{Left: len(d.Left), Right: len(d.Right), NewLine: b})
			d.Left = append(d.Left, Fold(hidden))
			d.Right = append(d.Right, Fold(hidden))
		}
		for line := start; line < end; line++ {
			d.Left = append(d.Left, Line(shift(line)))
			d.Right = append(d.Right, Line(line))
		}
		b = end
	}
}

// keptAbove is the number of lines shown above a line with a note, inside a fold.
const keptAbove = 2

// oldLine gives the old line paired with unchanged new line `b`, counting from a point where
// both sides are level. False inside a quiet change (one whose differences are ignored).
func oldLine(m *Model, a0, b0, b int) (int, bool) {
	shift := a0 - b0
	for _, quiet := range m.Quiet {
		if quiet.A0 < a0 || quiet.B0 < b0 || quiet.B0 > b {
			continue
		}
		if b < quiet.B1 {
			return 0, false
		}
		shift += (quiet.A1 - quiet.A0) - (quiet.B1 - quiet.B0)
	}
	if b+shift < 0 {
		return 0, false
	}
	return b + shift, true
}

func pushRange(ranges *[]Range, r Range, text string) {
	// Indentation and spacing changes are noise next to real word changes.
	if strings.TrimSpace(text[r.Start:r.End]) == "" {
		return
	}
	if n := len(*ranges); n > 0 && (*ranges)[n-1].End == r.Start {
		(*ranges)[n-1].End = r.End
		return
	}
	*ranges = append(*ranges, r)
}

// segment is one stretch of the shared scroll axis.
type segment struct {
	start, len, a0, la, b0, lb int
}

// ScrollMap maps one shared scroll position onto both sides. Equal lines advance both sides
// together; inside a change the longer side advances one line per step and the shorter side
// follows proportionally, so unchanged lines on both sides always sit on the same row.
type ScrollMap struct {
	segments []segment
	total    int
}

// NewScrollMap builds the scroll map of two sides with the given scroll blocks.
func NewScrollMap(blocks []Block, oldLen, newLen int) *ScrollMap {
	var segments []segment
	a, b, start := 0, 0, 0
	push := func(a0, la, b0, lb int) {
		length := max(la, lb)
		if length > 0 {
			segments = append(segments, segment{start: start, len: length, a0: a0, la: la, b0: b0, lb: lb})
			start += length
		}
	}
	for _, block := range blocks {
		push(a, block.A0-a, b, block.B0-b)
		push(block.A0, block.A1-block.A0, block.B0, block.B1-block.B0)
		a = block.A1
		b = block.B1
	}
	push(a, oldLen-a, b, newLen-b)
	return &ScrollMap{segments: segments, total: start}
}

// MaxPosition is the last scroll position for a view of `height` rows.
func (s *ScrollMap) MaxPosition(height int) int {
	return max(s.total-height, 0)
}

// Tops gives the first visible old and new line for a scroll position.
func (s *ScrollMap) Tops(position int) (int, int) {
	for _, seg := range slices.Backward(s.segments) {

		if seg.start <= position {
			k := min(position-seg.start, seg.len)
			return seg.a0 + seg.la*k/seg.len, seg.b0 + seg.lb*k/seg.len
		}
	}
	return 0, 0
}

// PositionOfLeftRow gives the scroll position that puts a row of the old side at the top.
// Meant for rows outside changes (file headers), where both sides move together.
func (s *ScrollMap) PositionOfLeftRow(row int) int {
	return s.PositionOfRow(row, true)
}

// PositionOfRow gives the scroll position that puts a row of one side at the top, or about
// there inside a change.
func (s *ScrollMap) PositionOfRow(row int, oldSide bool) int {
	for _, seg := range s.segments {
		first, count := seg.b0, seg.lb
		if oldSide {
			first, count = seg.a0, seg.la
		}
		if row >= first && row < first+count {
			// Rounded up, so Tops at this position gives back this row.
			return seg.start + ((row-first)*seg.len+count-1)/count
		}
	}
	return s.total
}

// BlockStart gives the scroll position where the scroll block starting at old row `a0` and new
// row `b0` begins.
func (s *ScrollMap) BlockStart(a0, b0 int) (int, bool) {
	seg, ok := it.Find(slices.Values(s.segments), func(seg segment) bool { return seg.a0 == a0 && seg.b0 == b0 })
	return seg.start, ok
}
