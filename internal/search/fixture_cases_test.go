package search

import (
	"ribbon/internal/fixture"
	"slices"
	"testing"

	"ribbon/internal/edits"
)

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		line, query := fixture.Field[string](t, c, "line"), fixture.Field[string](t, c, "query")
		var want []edits.Range
		for _, r := range fixture.Field[[][2]int](t, c, "out") {
			want = append(want, edits.Range{Start: r[0], End: r[1]})
		}
		if got := FindAll(line, query); !slices.Equal(got, want) {
			t.Errorf("FindAll(%q, %q) = %v, want %v", line, query, got, want)
		}
	}
}
