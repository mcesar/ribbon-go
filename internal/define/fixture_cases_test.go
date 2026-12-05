package define

import (
	"encoding/json"
	"fmt"
	"ribbon/internal/fixture"
	"slices"
	"testing"

	"ribbon/internal/edits"
)

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		switch fixture.Field[string](t, c, "f") {
		case "rank":
			text, name := fixture.Field[string](t, c, "text"), fixture.Field[string](t, c, "name")
			want := fixture.Field[*uint8](t, c, "out")
			got, ok := rank(text, name)
			if ok != (want != nil) || ok && got != *want {
				t.Errorf("rank(%q, %q) = %d, %v; want %v", text, name, got, ok, want)
			}
		case "is_method":
			text, name := fixture.Field[string](t, c, "text"), fixture.Field[string](t, c, "name")
			if got, want := isMethod(text, name), fixture.Field[bool](t, c, "out"); got != want {
				t.Errorf("isMethod(%q, %q) = %v, want %v", text, name, got, want)
			}
		case "word_at":
			line, column := fixture.Field[string](t, c, "line"), fixture.Field[int](t, c, "column")
			want := fixture.Field[*string](t, c, "out")
			got, ok := WordAt(line, column)
			if ok != (want != nil) || ok && got != *want {
				t.Errorf("WordAt(%q, %d) = %q, %v; want %v", line, column, got, ok, want)
			}
		case "find_word":
			line, word := fixture.Field[string](t, c, "line"), fixture.Field[string](t, c, "word")
			var want []edits.Range
			for _, r := range fixture.Field[[][2]int](t, c, "out") {
				want = append(want, edits.Range{Start: r[0], End: r[1]})
			}
			if got := FindWord(line, word); !slices.Equal(got, want) {
				t.Errorf("FindWord(%q, %q) = %v, want %v", line, word, got, want)
			}
		case "is_name":
			word := fixture.Field[string](t, c, "word")
			if got, want := IsName(word), fixture.Field[bool](t, c, "out"); got != want {
				t.Errorf("IsName(%q) = %v, want %v", word, got, want)
			}
		case "parse":
			output := fixture.Field[string](t, c, "output")
			revision := fixture.Field[*string](t, c, "revision")
			var want []match
			for _, m := range fixture.Field[[][3]json.RawMessage](t, c, "out") {
				want = append(want, match{decode[string](t, m[0]), decode[int](t, m[1]), decode[string](t, m[2])})
			}
			if got := parse(output, revision); !slices.Equal(got, want) {
				t.Errorf("parse(%q, %v) = %v, want %v", output, revision, got, want)
			}
		case "extent":
			lines, index := fixture.Field[[]string](t, c, "lines"), fixture.Field[int](t, c, "index")
			want := fixture.Field[[2]int](t, c, "out")
			first, last := extent(lines, index)
			if [2]int{first, last} != want {
				t.Errorf("extent(%q, %d) = %v, want %v", lines, index, [2]int{first, last}, want)
			}
		default:
			t.Fatalf("unknown case %s", fmt.Sprint(fixture.Field[string](t, c, "f")))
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
