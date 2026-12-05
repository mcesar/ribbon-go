package coverage

import (
	"encoding/json"
	"maps"
	"ribbon/internal/fixture"
	"testing"
)

func linesMap(pairs [][2]uint64) map[int]uint64 {
	m := map[int]uint64{}
	for _, p := range pairs {
		m[int(p[0])] = p[1]
	}
	return m
}

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		text := fixture.Field[string](t, c, "text")
		coverage := Parse(text)
		want := map[string]map[int]uint64{}
		for _, f := range fixture.Field[[][2]json.RawMessage](t, c, "files") {
			want[decode[string](t, f[0])] = linesMap(decode[[][2]uint64](t, f[1]))
		}
		if !maps.EqualFunc(coverage.Files, want, maps.Equal) {
			t.Errorf("Parse(%q) = %v, want %v", text, coverage.Files, want)
		}
		query := fixture.Field[string](t, c, "query")
		wantLines := fixture.Field[*[][2]uint64](t, c, "out")
		got, ok := coverage.ForPath(query, "/repo")
		if ok != (wantLines != nil) || ok && !maps.Equal(got, linesMap(*wantLines)) {
			t.Errorf("ForPath(%q) on %q = %v, %v; want %v", query, text, got, ok, wantLines)
		}
	}
}

// decode reads one JSON value of a case as a T.
func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}
