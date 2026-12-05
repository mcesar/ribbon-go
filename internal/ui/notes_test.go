package ui

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/dsnet/try"
)

type blockCase struct {
	Buffer      [4]uint16  `json:"buffer"`
	Before      []cellJSON `json:"before"`
	Area        [4]uint16  `json:"area"`
	Border      styleJSON  `json:"border"`
	Top         string     `json:"top"`
	TopStyle    styleJSON  `json:"top_style"`
	Bottom      string     `json:"bottom"`
	BottomStyle styleJSON  `json:"bottom_style"`
	After       []cellJSON `json:"after"`
}

// cellJSON is a cell as the fixtures write it: [symbol, fg, bg, modifier].
type cellJSON struct {
	Symbol, Fg, Bg string
	Modifier       Modifier
}

func (c *cellJSON) UnmarshalJSON(data []byte) error {
	var parts [4]json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	return errors.Join(json.Unmarshal(parts[0], &c.Symbol), json.Unmarshal(parts[1], &c.Fg),
		json.Unmarshal(parts[2], &c.Bg), json.Unmarshal(parts[3], &c.Modifier))
}

func cellFromJSON(t *testing.T, v cellJSON) Cell {
	var c Cell
	c.SetSymbol(v.Symbol)
	c.Fg = parseColorName(t, v.Fg)
	c.Bg = parseColorName(t, v.Bg)
	c.Modifier = v.Modifier
	return c
}

// TestBorderedBlockMatchesFixtures replays random Block::bordered() renders with a border
// style and top and bottom titles, written by testdata/blockgen with ratatui-widgets 0.3.2.
func TestBorderedBlockMatchesFixtures(t *testing.T) {
	defer try.F(t.Fatal)
	file := try.E1(os.Open("testdata/blocks.jsonl"))
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, 1<<24)
	n, skipped := 0, 0
	for scanner.Scan() {
		var c blockCase
		try.E(json.Unmarshal(scanner.Bytes(), &c))
		symbols := []string{c.Top, c.Bottom}
		for _, v := range slices.Concat(c.Before, c.After) {
			symbols = append(symbols, v.Symbol)
		}
		buf := NewBuffer(NewRect(c.Buffer[0], c.Buffer[1], c.Buffer[2], c.Buffer[3]))
		for i, v := range c.Before {
			buf.Content[i] = cellFromJSON(t, v)
		}
		area := NewRect(c.Area[0], c.Area[1], c.Area[2], c.Area[3])
		renderBorderedBlock(buf, area, c.Border.style(t),
			LineStyled(c.Top, c.TopStyle.style(t)), LineStyled(c.Bottom, c.BottomStyle.style(t)))
		for i, v := range c.After {
			want := cellFromJSON(t, v)
			got := &buf.Content[i]
			if got.Symbol() != want.Symbol() || got.Fg != want.Fg || got.Bg != want.Bg || got.Modifier != want.Modifier {
				if rareWidth(symbols...) {
					skipped++
					break
				}
				t.Fatalf("case %d cell %d: got %q %v %v %d, want %q %v %v %d (area %v, top %q, bottom %q)", n, i,
					got.Symbol(), got.Fg, got.Bg, got.Modifier, want.Symbol(), want.Fg, want.Bg, want.Modifier, area, c.Top, c.Bottom)
			}
		}
		n++
	}
	try.E(scanner.Err())
	if n == 0 {
		t.Fatal("no cases")
	}
	t.Logf("%d of %d cases differ only where they have rare character widths", skipped, n)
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
