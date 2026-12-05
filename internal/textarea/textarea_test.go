package textarea

import (
	"slices"
	"testing"
)

func typed(text string) *TextArea {
	area := &TextArea{}
	area.InsertString(text)
	return area
}

func rowTexts(area *TextArea, columns int) []string {
	var out []string
	for _, r := range area.Rows(columns) {
		out = append(out, area.RowText(r))
	}
	return out
}

func TestMovesAndDeletesByWords(t *testing.T) {
	text := typed("word1 word2  bb")
	text.WordLeft()
	if text.cursor != 13 {
		t.Fatalf("cursor %d", text.cursor)
	}
	text.WordLeft()
	if text.cursor != 6 {
		t.Fatalf("cursor %d", text.cursor)
	}
	text.WordRight()
	if text.cursor != 11 {
		t.Fatalf("cursor %d", text.cursor)
	}
	text.WordLeft()
	text.DeleteWordForward()
	if text.Text() != "word1   bb" {
		t.Fatalf("text %q", text.Text())
	}
	text.WordLeft()
	text.WordLeft()
	if text.cursor != 0 {
		t.Fatalf("cursor %d", text.cursor)
	}
}

func TestWrapsAtSpacesAndBreaksLines(t *testing.T) {
	area := typed("one two three\n\nfour")
	if got := rowTexts(area, 8); !slices.Equal(got, []string{"one two ", "three", "", "four"}) {
		t.Errorf("rows %q", got)
	}
	long := typed("abcdefghij")
	if got := rowTexts(long, 4); !slices.Equal(got, []string{"abcd", "efgh", "ij"}) {
		t.Errorf("rows %q", got)
	}
	if got := typed("a\r\nb\tc").Text(); got != "a\nb    c" {
		t.Errorf("text %q", got)
	}
}

func TestMovesTheCursorByRows(t *testing.T) {
	place := func(area *TextArea, columns, row, column int) {
		t.Helper()
		r, c := area.CursorPlace(columns)
		if r != row || c != column {
			t.Fatalf("CursorPlace(%d) = (%d, %d), want (%d, %d)", columns, r, c, row, column)
		}
	}
	area := typed("one two three\nfour")
	// At the end: row 2 ("four"), column 4.
	place(area, 8, 2, 4)
	area.Vertical(8, false)
	place(area, 8, 1, 4)
	area.Vertical(8, false)
	area.Home(8)
	place(area, 8, 0, 0)
	area.End(8)
	area.Insert('!')
	if area.Text() != "one two !three\nfour" {
		t.Fatalf("text %q", area.Text())
	}
	// The cursor is at column 1 of "!three": one row up is column 1 of "one two ".
	area.Vertical(8, false)
	place(area, 8, 0, 1)
	area.Vertical(80, true)
	area.Vertical(80, true)
	place(area, 80, 1, 4)
	area.DeleteWord()
	if area.Text() != "one two !three\n" {
		t.Fatalf("text %q", area.Text())
	}
	area.Backspace()
	area.Insert('\n')
	if area.Text() != "one two !three\n" {
		t.Fatalf("text %q", area.Text())
	}
	if area.IsBlank() {
		t.Fatal("blank")
	}
	if !typed(" \n ").IsBlank() {
		t.Fatal("not blank")
	}
}
