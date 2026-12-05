// Package textarea is text with a cursor, for typing notes: lines break at `\n`, and long
// lines wrap at spaces to the width of the box.
package textarea

import (
	"slices"
	"strings"
	"unicode"

	"github.com/clipperhouse/displaywidth"
	"github.com/samber/lo/it"
)

// TextArea is the text and its cursor. The zero value is empty.
type TextArea struct {
	chars []rune
	// cursor is an index into `chars`: the cursor sits before this character.
	cursor int
}

var charWidth = displaywidth.Rune

// columnsOf is the display width of chars.
func columnsOf(chars []rune) int {
	return it.SumBy(slices.Values(chars), charWidth)
}

// isAlphanumeric is true for a letter or a number of any script.
func isAlphanumeric(c rune) bool {
	return unicode.IsLetter(c) || unicode.IsNumber(c)
}

// Text is the whole text.
func (t *TextArea) Text() string {
	return string(t.chars)
}

// IsBlank is true when the text is empty or only white space.
func (t *TextArea) IsBlank() bool {
	return !slices.ContainsFunc(t.chars, func(c rune) bool { return !unicode.IsSpace(c) })
}

// Insert puts c before the cursor.
func (t *TextArea) Insert(c rune) {
	t.chars = slices.Insert(t.chars, t.cursor, c)
	t.cursor++
}

// InsertString inserts pasted text; line ends become `\n`, tabs four spaces.
func (t *TextArea) InsertString(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\t", "    ")
	for _, c := range text {
		if c == '\n' || !unicode.IsControl(c) {
			t.Insert(c)
		}
	}
}

// Backspace deletes the character before the cursor.
func (t *TextArea) Backspace() {
	if t.cursor > 0 {
		t.cursor--
		t.chars = slices.Delete(t.chars, t.cursor, t.cursor+1)
	}
}

// Delete deletes the character after the cursor.
func (t *TextArea) Delete() {
	if t.cursor < len(t.chars) {
		t.chars = slices.Delete(t.chars, t.cursor, t.cursor+1)
	}
}

// DeleteWord deletes the word before the cursor (Ctrl-W, Alt-Backspace).
func (t *TextArea) DeleteWord() {
	start := t.cursor
	for start > 0 && unicode.IsSpace(t.chars[start-1]) && t.chars[start-1] != '\n' {
		start--
	}
	for start > 0 && !unicode.IsSpace(t.chars[start-1]) {
		start--
	}
	if start == t.cursor && start > 0 {
		start--
	}
	t.chars = slices.Delete(t.chars, start, t.cursor)
	t.cursor = start
}

// DeleteWordForward deletes the word after the cursor (Alt-D).
func (t *TextArea) DeleteWordForward() {
	end := t.wordEnd()
	t.chars = slices.Delete(t.chars, t.cursor, end)
}

// WordLeft goes to the start of the word before the cursor (Alt-Left).
func (t *TextArea) WordLeft() {
	for t.cursor > 0 && !isAlphanumeric(t.chars[t.cursor-1]) {
		t.cursor--
	}
	for t.cursor > 0 && isAlphanumeric(t.chars[t.cursor-1]) {
		t.cursor--
	}
}

// WordRight goes to the end of the word after the cursor (Alt-Right).
func (t *TextArea) WordRight() {
	t.cursor = t.wordEnd()
}

func (t *TextArea) wordEnd() int {
	end := t.cursor
	for end < len(t.chars) && !isAlphanumeric(t.chars[end]) {
		end++
	}
	for end < len(t.chars) && isAlphanumeric(t.chars[end]) {
		end++
	}
	return end
}

// Left moves the cursor one character back.
func (t *TextArea) Left() {
	t.cursor = max(t.cursor-1, 0)
}

// Right moves the cursor one character on.
func (t *TextArea) Right() {
	t.cursor = min(t.cursor+1, len(t.chars))
}

// Home goes to the start of the screen row the cursor is on.
func (t *TextArea) Home(columns int) {
	rows := t.Rows(columns)
	t.cursor = rows[t.CursorRow(rows)][0]
}

// End goes to the end of the screen row the cursor is on.
func (t *TextArea) End(columns int) {
	rows := t.Rows(columns)
	t.cursor = rows[t.CursorRow(rows)][1]
}

// Vertical goes to the same column on the screen row above or below, or the start or end at
// the edges.
func (t *TextArea) Vertical(columns int, down bool) {
	rows := t.Rows(columns)
	row := t.CursorRow(rows)
	target := row - 1
	if down {
		target = row + 1
	}
	if target < 0 || target >= len(rows) {
		if down {
			t.cursor = len(t.chars)
		} else {
			t.cursor = 0
		}
		return
	}
	start, end := rows[target][0], rows[target][1]
	column := columnsOf(t.chars[rows[row][0]:t.cursor])
	at, used := start, 0
	for at < end && used+charWidth(t.chars[at]) <= column {
		used += charWidth(t.chars[at])
		at++
	}
	t.cursor = at
}

// Rows gives the screen rows as ranges of `chars`, end excluded; `\n` belongs to no row.
// Long lines break after the last space that fits, or anywhere when a word is wider than the
// box.
func (t *TextArea) Rows(columns int) [][2]int {
	columns = max(columns, 4)
	var rows [][2]int
	lineStart := 0
	for lineEnd := 0; lineEnd <= len(t.chars); lineEnd++ {
		if lineEnd != len(t.chars) && t.chars[lineEnd] != '\n' {
			continue
		}
		start := lineStart
		for {
			at, used, space := start, 0, -1
			for at < lineEnd && used+charWidth(t.chars[at]) <= columns {
				if t.chars[at] == ' ' {
					space = at
				}
				used += charWidth(t.chars[at])
				at++
			}
			if at >= lineEnd {
				rows = append(rows, [2]int{start, lineEnd})
				break
			}
			// Break after the space, which ends this row; a word too wide breaks anywhere.
			end := max(at, start+1)
			if space >= 0 {
				end = space + 1
			}
			rows = append(rows, [2]int{start, end})
			start = end
		}
		lineStart = lineEnd + 1
	}
	return rows
}

// CursorRow is the row the cursor is on. At a wrap point it is the start of the next row.
func (t *TextArea) CursorRow(rows [][2]int) int {
	lastWith := 0
	for i, row := range slices.Backward(rows) {
		if row[0] <= t.cursor {
			lastWith = i
			break
		}
	}
	start, end := rows[lastWith][0], rows[lastWith][1]
	// After the last character of a row that ends a line, the cursor stays on that row.
	if t.cursor >= start && t.cursor <= end {
		return lastWith
	}
	return max(lastWith-1, 0)
}

// CursorPlace gives the cursor's row and its column on that row.
func (t *TextArea) CursorPlace(columns int) (int, int) {
	rows := t.Rows(columns)
	row := t.CursorRow(rows)
	return row, columnsOf(t.chars[rows[row][0]:t.cursor])
}

// RowText gives the text of a row.
func (t *TextArea) RowText(row [2]int) string {
	return string(t.chars[row[0]:row[1]])
}
