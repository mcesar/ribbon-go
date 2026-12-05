package ui

import (
	uv "github.com/charmbracelet/ultraviolet"
	"slices"
	"testing"
)

// TestBorderedBlockDrawsCornersTitlesAndKeepsTheInside draws a box over text and checks the
// border, the titles in their style, and that the inside keeps its cells.
func TestBorderedBlockDrawsCornersTitlesAndKeepsTheInside(t *testing.T) {
	buf := uv.NewBuffer(8, 4)
	setString(buf, 0, 1, "abcdefgh", 8, Style{}.WithFg(Red))
	border := Style{}.WithFg(Blue)
	drawBorder(buf, NewRect(1, 0, 6, 3), border, LineStyled("top title", Style{}.Add(Bold)), LineStyled("end", Style{}))
	rows := make([]string, 4)
	for y := range 4 {
		for x := range 8 {
			rows[y] += cellAt(buf, uint16(x), uint16(y)).Content
		}
	}
	want := []string{" ┌top ┐ ", "a│cdef│h", " └end─┘ ", "        "}
	if !slices.Equal(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
	if c := cellAt(buf, 1, 1); c.Style.Fg != Blue {
		t.Errorf("border color %v", c.Style.Fg)
	}
	if c := cellAt(buf, 2, 0); c.Style.Attrs&Bold == 0 || c.Style.Fg != Blue {
		t.Errorf("title style %+v: bold over the border color", c.Style)
	}
	if c := cellAt(buf, 3, 1); c.Style.Fg != Red {
		t.Errorf("inside color %v, want the text's", c.Style.Fg)
	}
}

// TestStylesPatchCells checks that a style sets only what it names, Reset clears a color, and
// a wide character blanks the cell it covers.
func TestStylesPatchCells(t *testing.T) {
	buf := uv.NewBuffer(4, 1)
	setString(buf, 0, 0, "ab", 4, Style{}.WithFg(Red).WithBg(Blue).Add(Bold))
	setString(buf, 0, 0, "a", 1, Style{}.WithBg(Reset))
	if c := cellAt(buf, 0, 0); c.Style.Fg != Red || c.Style.Bg != nil || c.Style.Attrs&Bold == 0 {
		t.Errorf("patched cell %+v", c.Style)
	}
	if c := cellAt(buf, 1, 0); c.Style.Bg != Blue || c.Style.Attrs&Bold == 0 {
		t.Errorf("untouched cell %+v", c.Style)
	}
	x := setString(buf, 2, 0, "世", 4, Style{})
	if x != 4 || cellAt(buf, 2, 0).Width != 2 || cellAt(buf, 3, 0).Content != " " {
		t.Errorf("wide character: x %d, cells %+v %+v", x, *cellAt(buf, 2, 0), *cellAt(buf, 3, 0))
	}
}

// TestNoteEditorSitsBelowOrAboveTheLine checks noteEditorArea against values worked out from
// the Rust note_editor_area.
func TestNoteEditorSitsBelowOrAboveTheLine(t *testing.T) {
	area := NewRect(0, 0, 100, 40)
	y := uint16(10)
	if got := noteEditorArea(area, 1, &y); got != NewRect(5, 11, 90, 5) {
		t.Fatalf("below: %v", got)
	}
	y = 37
	if got := noteEditorArea(area, 1, &y); got != NewRect(5, 32, 90, 5) {
		t.Fatalf("above: %v", got)
	}
	if got := noteEditorArea(area, 40, nil); got != NewRect(5, 7, 90, 18) {
		t.Fatalf("no line: %v", got)
	}
	if got := noteEditorColumns(area); got != 86 {
		t.Fatalf("columns: %d", got)
	}
}
