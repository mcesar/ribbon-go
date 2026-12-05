package search

import (
	"slices"
	"testing"

	"ribbon/internal/edits"
)

func ranges(pairs ...int) []edits.Range {
	var out []edits.Range
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, edits.Range{Start: pairs[i], End: pairs[i+1]})
	}
	return out
}

func TestFindsEveryMatchWithSmartCase(t *testing.T) {
	check := func(line, query string, want []edits.Range) {
		t.Helper()
		if got := FindAll(line, query); !slices.Equal(got, want) {
			t.Errorf("FindAll(%q, %q) = %v, want %v", line, query, got, want)
		}
	}
	check("total = Total + total", "total", ranges(0, 5, 8, 13, 16, 21))
	check("total = Total + total", "Total", ranges(8, 13))
	check("aaaa", "aa", ranges(0, 2, 2, 4))
	check("abc", "", nil)
	check("é total", "total", ranges(3, 8))
}
