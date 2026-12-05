package selection

import (
	"math"
	"ribbon/internal/fixture"
	"testing"
)

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		line := fixture.Field[string](t, c, "line")
		from, to := fixture.Field[int](t, c, "from"), fixture.Field[int](t, c, "to")
		if to < 0 {
			to = math.MaxInt
		}
		if got, want := SliceColumns(line, from, to), fixture.Field[string](t, c, "out"); got != want {
			t.Errorf("SliceColumns(%q, %d, %d) = %q, want %q", line, from, to, got, want)
		}
		if got, want := LineWidth(line), fixture.Field[int](t, c, "width"); got != want {
			t.Errorf("LineWidth(%q) = %d, want %d", line, got, want)
		}
	}
}
