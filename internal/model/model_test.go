package model

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func model(old, new string) *Model {
	return New(old, new)
}

func lines(text string) []string {
	return SplitLines(text)
}

func scrollOf(m *Model) *ScrollMap {
	d := NewDisplay(m, NoContext)
	return NewScrollMap(d.ScrollBlocks, len(d.Left), len(d.Right))
}

func check[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func numbers(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	return b.String()
}

func TestMergesDeleteAndInsertIntoOneBlock(t *testing.T) {
	m := model("a\nb\nc\nd\n", "a\nx\ny\nd\n")
	check(t, m.Blocks, []Block{{A0: 1, A1: 3, B0: 1, B1: 3}})
	check(t, m.Blocks[0].Kind(), Modify)
}

func TestEqualLinesShareARowAfterAChange(t *testing.T) {
	m := model("a\nb\nc\nd\n", "a\nx\ny\nz\nw\nb\nc\nd\n")
	// Past the insertion the old line "b" and the new line "b" have the same top.
	start, ok := scrollOf(m).BlockStart(m.Blocks[0].A0, m.Blocks[0].B0)
	if !ok {
		t.Fatal("no block start")
	}
	left, right := scrollOf(m).Tops(start + 4)
	check(t, m.Old[left], m.New[right])
}

func TestTopsAreMonotonicAndReachBothEnds(t *testing.T) {
	m := model("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", "1\nnew\nnew\nnew\nnew\nnew\n4\n5\n9\n10\nextra\n")
	height := 4
	lastLeft, lastRight := 0, 0
	for position := 0; position <= scrollOf(m).MaxPosition(height); position++ {
		left, right := scrollOf(m).Tops(position)
		if left < lastLeft || right < lastRight {
			t.Fatalf("not monotonic at %d", position)
		}
		lastLeft, lastRight = left, right
	}
	if lastLeft+height < len(m.Old) || lastRight+height < len(m.New) {
		t.Fatal("does not reach the ends")
	}
}

func TestShortAndEmptyFiles(t *testing.T) {
	m := model("", "a\nb\n")
	check(t, m.Blocks, []Block{{A0: 0, A1: 0, B0: 0, B1: 2}})
	check(t, scrollOf(m).MaxPosition(10), 0)
	left, right := scrollOf(m).Tops(0)
	check(t, [2]int{left, right}, [2]int{0, 0})
	same := model("a\n", "a\n")
	if len(same.Blocks) != 0 {
		t.Fatal("blocks for equal files")
	}
}

func TestFoldsUnchangedRunsBeyondTheContext(t *testing.T) {
	old := numbers(1, 30)
	new := strings.ReplaceAll(old, "15\n", "fifteen\n")
	m := model(old, new)
	d := NewDisplay(m, 3)
	// 14 lines before the change: fold 11, keep 3. 15 after: keep 3, fold 12.
	check(t, d.Left[0], Fold(11))
	check(t, d.Left[1:4], []Item{Line(11), Line(12), Line(13)})
	check(t, d.Left[4], Line(14))
	check(t, d.Left[len(d.Left)-1], Fold(12))
	check(t, len(d.Left), 1+3+1+3+1)
	check(t, d.Blocks, []Block{{A0: 4, A1: 5, B0: 4, B1: 5}})

	whole := NewDisplay(m, NoContext)
	check(t, len(whole.Left), 30)
	for _, item := range whole.Left {
		if item.Kind != ItemLine {
			t.Fatal("not all lines")
		}
	}
}

func TestFoldsSitOnTheSameRowOnBothSides(t *testing.T) {
	old := numbers(1, 60)
	new := strings.ReplaceAll(strings.ReplaceAll(old, "\n10\n", "\n10\na\nb\nc\n"), "\n40\n", "\nforty\n")
	d := NewDisplay(model(old, new), 3)
	folds := func(items []Item) []int {
		var rows []int
		for r, i := range items {
			if i.Kind == ItemFold {
				rows = append(rows, r)
			}
		}
		return rows
	}
	check(t, folds(d.Left), folds(d.Right))
	check(t, len(folds(d.Left)), 3)
	// The three inserted lines are matched by blank rows on the old side, after the change.
	blanks := 0
	for _, i := range d.Left {
		if i == Blank {
			blanks++
		}
	}
	check(t, blanks, 3)
	// Ribbons still cover only the real lines.
	check(t, d.Blocks[0].A1-d.Blocks[0].A0, 0)
	check(t, d.ScrollBlocks[0].A1-d.ScrollBlocks[0].A0, 3)
}

func TestShortGapsBetweenChangesStayVisible(t *testing.T) {
	old := numbers(1, 10)
	new := strings.ReplaceAll(strings.ReplaceAll(old, "2\n", "two\n"), "9\n", "nine\n")
	d := NewDisplay(model(old, new), 3)
	// 6 unchanged lines between the changes: 3 + 3 kept, nothing left to fold.
	for _, item := range d.Left {
		if item.Kind == ItemFold {
			t.Fatal("fold")
		}
	}
	check(t, len(d.Left), 10)
}

func TestPairsEachOldLineWithItsRealEdit(t *testing.T) {
	lines := func(text string) []string { return strings.Split(text, "\n") }
	old := lines("it('keeps the local material when only the price changed', () => {\n  const change = build({ price: true })")
	new := lines("// The operator swapped the material in this tab\n// so the row keeps its own price.\nit('keeps the local material and its price when the price changed', () => {\n  const change = build({ price: true, preferred: true })")
	check(t, pairLines(old, new), [][2]int{{0, 2}, {1, 3}})
}

func TestMarksAChangedNumberInsideACallChain(t *testing.T) {
	oldLine := "expect(result.weightAndPrice?.netPrice?.amount).toBe(27500)"
	newLine := "expect(result.weightAndPrice?.netPrice?.amount).toBe(70000)"
	old, new := inlineChanges(oldLine, newLine)
	check(t, oldLine[old[0].Start:old[0].End], "27500")
	check(t, newLine[new[0].Start:new[0].End], "70000")
}

func TestNoWordMarksWhenMostOfTheLineChanged(t *testing.T) {
	old, new := inlineChanges("expect(a).toBe(1)", "// a comment about something else")
	if len(old) != 0 || len(new) != 0 {
		t.Fatal("marks")
	}
}

func TestPairsOldLinesOutsideChangesWithNewOnes(t *testing.T) {
	m := model("a\nb\nc\nd\n", "a\nX\nY\nc\nd\n")
	pair := func(old int) string {
		if n, ok := m.NewLineOutsideChanges(old); ok {
			return strconv.Itoa(n)
		}
		return "none"
	}
	check(t, pair(0), "0")
	check(t, pair(1), "none")
	check(t, pair(3), "4")
}

func TestAnOpenedFoldShowsItsLines(t *testing.T) {
	m := model(numbers(1, 30), strings.ReplaceAll(numbers(1, 30), "\n15\n", "\nfifteen\n"))
	folded := NewDisplay(m, 2)
	check(t, folded.Folds, []FoldRow{{0, 0, 0}, {6, 6, 17}})
	opened := WithOpen(m, 2, &Keep{Folds: map[int]bool{17: true}})
	// A note keeps its line and the two above it; the rest of the fold stays folded.
	noted := WithOpen(m, 2, &Keep{New: map[int]bool{25: true}})
	check(t, noted.Folds, []FoldRow{{0, 0, 0}, {6, 6, 17}, {10, 10, 26}})
	check(t, noted.Right[7:10], []Item{Line(23), Line(24), Line(25)})
	check(t, noted.Right[6], Fold(6))
	check(t, opened.Folds, []FoldRow{{0, 0, 0}})
	check(t, len(opened.Right), 1+2+1+2+13)
	check(t, opened.Right[len(opened.Right)-2:], []Item{Line(28), Line(29)})
}

func TestNearChangesMarksChangesAndTheLinesBeforeThemOnBothSides(t *testing.T) {
	lines := func(text string) []string { return strings.Split(text, " ") }
	old, new := NearChanges(lines("a b c d e f"), lines("a b c X d e f"), 2)
	check(t, old, []bool{false, true, true, false, false, false})
	check(t, new, []bool{false, true, true, true, false, false, false})
}

func TestCommentOnlyChangesAreQuietAndKeepAlignment(t *testing.T) {
	old := lines("a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\n")
	new := lines("a\n// note\n// more\nb\nc\nd\ne\nf\ng\nh\nI\nj\nk\n")
	keys := func(lines []string) []string {
		out := make([]string, len(lines))
		for i, l := range lines {
			if !strings.HasPrefix(l, "//") {
				out[i] = l
			}
		}
		return out
	}
	m := FromLines(old, new, &Keys{Old: keys(old), New: keys(new)})
	check(t, m.Blocks, []Block{{A0: 8, A1: 9, B0: 10, B1: 11}})
	check(t, m.Quiet, []Block{{A0: 1, A1: 1, B0: 1, B1: 3}})

	// Shown in full, the quiet insertion is a scroll block, so "b" still lines up with "b".
	d := NewDisplay(m, NoContext)
	scroll := NewScrollMap(d.ScrollBlocks, len(d.Left), len(d.Right))
	start, ok := scroll.BlockStart(d.Blocks[0].A0, d.Blocks[0].B0)
	if !ok {
		t.Fatal("no block start")
	}
	left, right := scroll.Tops(start)
	check(t, [2]Item{d.Left[left], d.Right[right]}, [2]Item{Line(8), Line(10)})
	check(t, len(d.Blocks), 1)
	check(t, len(d.ScrollBlocks), 2)

	// Folded, the quiet insertion disappears into the fold, with each side's own count.
	folded := NewDisplay(m, 1)
	check(t, [2]Item{folded.Left[0], folded.Right[0]}, [2]Item{Fold(7), Fold(9)})
}

func TestKeysDropCommentsAndWhitespace(t *testing.T) {
	check(t, LineKey("let a = 1 // note", []Range{{Start: 10, End: 17}}, false), "let a = 1")
	check(t, LineKey("  let  a=1", nil, true), "leta=1")
	check(t, LineKey("// only", []Range{{Start: 0, End: 7}}, false), "")
}

func TestWordRangesCoverOnlyTheChangedWord(t *testing.T) {
	old, new := inlineChanges("let total = price * qty;", "let total = cost * qty;")
	check(t, "let total = price * qty;"[old[0].Start:old[0].End], "price")
	check(t, "let total = cost * qty;"[new[0].Start:new[0].End], "cost")
}

func TestPositionOfRowShowsThatRowOnItsSide(t *testing.T) {
	// A change of 3 old lines against 10 new lines, between unchanged lines.
	blocks := []Block{{A0: 5, A1: 8, B0: 5, B1: 15}}
	scroll := NewScrollMap(blocks, 20, 27)
	for row := range 20 {
		left, _ := scroll.Tops(scroll.PositionOfRow(row, true))
		if left != row {
			t.Fatalf("old row %d: got %d", row, left)
		}
	}
	for row := range 27 {
		_, right := scroll.Tops(scroll.PositionOfRow(row, false))
		if right != row {
			t.Fatalf("new row %d: got %d", row, right)
		}
	}
}

func TestFoldsShowTheLinesThatOpenTheBlocksAroundTheNextLine(t *testing.T) {
	var b strings.Builder
	b.WriteString("class Upload {\n")
	for i := range 10 {
		fmt.Fprintf(&b, "  field%d = %d\n", i, i)
	}
	b.WriteString("  start() {\n")
	for i := range 10 {
		fmt.Fprintf(&b, "    step%d()\n", i)
	}
	b.WriteString("    done()\n  }\n}\n")
	old := b.String()
	new := strings.ReplaceAll(old, "done()", "finish()")
	m := model(old, new)
	d := NewDisplay(m, 2)
	// 0 class line; 1..11 fields; 11 start(); 12..22 steps; 22 the change.
	if want := []Item{Line(0), Fold(10), Line(11), Fold(8), Line(20)}; !reflect.DeepEqual(d.Right[:5], want) {
		t.Fatalf("got %v, want %v (all: %v)", d.Right[:5], want, d.Right)
	}
	check(t, d.Left[:5], d.Right[:5])
}
