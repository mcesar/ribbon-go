package selection

import (
	"math"
	"testing"
)

func TestSlicesByColumnsWithTabsAndWideCharacters(t *testing.T) {
	check := func(line string, from, to int, want string) {
		t.Helper()
		if got := SliceColumns(line, from, to); got != want {
			t.Errorf("SliceColumns(%q, %d, %d) = %q, want %q", line, from, to, got, want)
		}
	}
	check("const total = 1", 6, 11, "total")
	check("const", 3, math.MaxInt, "st")
	check("short", 10, 20, "")
	// A tab is four columns: column 2 is inside it.
	check("\tx = 1", 2, 5, "\tx")
	// A two-column character is kept when either of its columns is selected.
	check("a漢b", 2, 3, "漢")
	if got := LineWidth("\ta漢"); got != 7 {
		t.Errorf("LineWidth = %d", got)
	}
}

func TestSelectionColumnsCoverWholeMiddleRows(t *testing.T) {
	selection := Selection{OldSide: true, Anchor: [2]int{7, 4}, Head: [2]int{5, 2}}
	type cols struct {
		from, to int
		ok       bool
	}
	want := map[int]cols{
		4: {0, 0, false},
		5: {2, math.MaxInt, true},
		6: {0, math.MaxInt, true},
		7: {0, 5, true},
		8: {0, 0, false},
	}
	for row, w := range want {
		from, to, ok := selection.Columns(row)
		if (cols{from, to, ok}) != w {
			t.Errorf("Columns(%d) = %v, want %v", row, cols{from, to, ok}, w)
		}
	}
}
