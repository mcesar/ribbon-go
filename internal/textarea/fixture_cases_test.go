package textarea

import (
	"ribbon/internal/fixture"
	"slices"
	"testing"
	"unicode/utf8"
)

type caseStep struct {
	Op       string   `json:"op"`
	Arg      string   `json:"arg"`
	Text     string   `json:"text"`
	Cursor   int      `json:"cursor"`
	Rows     [][2]int `json:"rows"`
	RowsText []string `json:"rows_text"`
	Place    [2]int   `json:"place"`
	Blank    bool     `json:"blank"`
}

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		columns := fixture.Field[int](t, c, "columns")
		area := &TextArea{}
		var done []string
		for _, step := range fixture.Field[[]caseStep](t, c, "steps") {
			switch step.Op {
			case "insert":
				r := 'x'
				if step.Arg != "" {
					r, _ = utf8.DecodeRuneInString(step.Arg)
				}
				area.Insert(r)
			case "insert_str":
				area.InsertString(step.Arg)
			case "backspace":
				area.Backspace()
			case "delete":
				area.Delete()
			case "delete_word":
				area.DeleteWord()
			case "delete_word_forward":
				area.DeleteWordForward()
			case "word_left":
				area.WordLeft()
			case "word_right":
				area.WordRight()
			case "left":
				area.Left()
			case "right":
				area.Right()
			case "home":
				area.Home(columns)
			case "end":
				area.End(columns)
			case "up":
				area.Vertical(columns, false)
			case "down":
				area.Vertical(columns, true)
			default:
				t.Fatalf("unknown op %s", step.Op)
			}
			done = append(done, step.Op+" "+step.Arg)
			rows := area.Rows(columns)
			var texts []string
			for _, r := range rows {
				texts = append(texts, area.RowText(r))
			}
			row, column := area.CursorPlace(columns)
			if area.Text() != step.Text || area.cursor != step.Cursor || !slices.Equal(rows, step.Rows) || !slices.Equal(texts, step.RowsText) || [2]int{row, column} != step.Place || area.IsBlank() != step.Blank {
				t.Fatalf("after %q (columns %d): text %q cursor %d rows %v place %v blank %v; want %+v", done, columns, area.Text(), area.cursor, rows, [2]int{row, column}, area.IsBlank(), step)
			}
		}
	}
}
