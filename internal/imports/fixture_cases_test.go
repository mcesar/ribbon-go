package imports

import (
	"ribbon/internal/fixture"
	"slices"
	"testing"
)

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		lines := fixture.Field[[]string](t, c, "lines")
		want := fixture.Field[[]bool](t, c, "out")
		if got := ImportLines(lines); !slices.Equal(got, want) && (len(got) != 0 || len(want) != 0) {
			t.Errorf("ImportLines(%q) = %v, want %v", lines, got, want)
		}
	}
}
