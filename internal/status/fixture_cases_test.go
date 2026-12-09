package status

import (
	"encoding/json"
	"errors"
	"ribbon/internal/fixture"
	"slices"
	"testing"
)

type casePiece struct {
	Priority uint8      `json:"priority"`
	Right    bool       `json:"right"`
	Spans    []spanJSON `json:"spans"`
}

// spanJSON is a span as the fixtures write it: [content, style].
type spanJSON struct {
	Content string
	Style   int
}

func (s *spanJSON) UnmarshalJSON(data []byte) error {
	var parts [2]json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	return errors.Join(json.Unmarshal(parts[0], &s.Content), json.Unmarshal(parts[1], &s.Style))
}

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		switch fixture.Field[string](t, c, "f") {
		case "fit":
			var pieces []Piece[int]
			for _, p := range fixture.Field[[]casePiece](t, c, "pieces") {
				var spans []Span[int]
				for _, s := range p.Spans {
					spans = append(spans, Styled(s.Content, s.Style))
				}
				if p.Right {
					pieces = append(pieces, Right(p.Priority, spans))
				} else {
					pieces = append(pieces, Left(p.Priority, spans))
				}
			}
			var want []Span[int]
			for _, s := range fixture.Field[[]spanJSON](t, c, "out") {
				want = append(want, Styled(s.Content, s.Style))
			}
			columns := fixture.Field[int](t, c, "width")
			if got := Fit(pieces, columns, 1); !slices.Equal(got, want) {
				t.Errorf("Fit(%v, %d) = %v, want %v", pieces, columns, got, want)
			}
		case "help_rows":
			filter := fixture.Field[string](t, c, "filter")
			var want []HelpRow
			for _, r := range fixture.Field[[][2]*string](t, c, "out") {
				if r[0] == nil {
					want = append(want, HelpRow{Text: *r[1]})
				} else {
					want = append(want, HelpRow{Key: *r[0], HasKey: true, Text: *r[1]})
				}
			}
			want = withoutKeys(want, goChangedKeys)
			if got := withoutKeys(withoutGoOnlyKeys(HelpRows(filter)), goChangedKeys); !slices.Equal(got, want) {
				t.Errorf("HelpRows(%q) = %v, want %v", filter, got, want)
			}
		case "bar":
			done, total, cells := fixture.Field[int](t, c, "done"), fixture.Field[int](t, c, "total"), fixture.Field[int](t, c, "cells")
			if got, want := Bar(done, total, cells), fixture.Field[string](t, c, "out"); got != want {
				t.Errorf("Bar(%d, %d, %d) = %q, want %q", done, total, cells, got, want)
			}
		case "ago":
			seconds := fixture.Field[uint64](t, c, "seconds")
			if got, want := Ago(seconds), fixture.Field[string](t, c, "out"); got != want {
				t.Errorf("Ago(%d) = %q, want %q", seconds, got, want)
			}
		default:
			t.Fatalf("unknown case %s", fixture.Field[string](t, c, "f"))
		}
	}
}

// goOnlyKeys are keys the Rust ribbon, which made the fixtures, does not have.
var goOnlyKeys = []string{"E", "} then ?", "Ctrl-R", "S"}

// goChangedKeys are keys whose text differs from the Rust ribbon's, so the filters match
// them differently: the test leaves them out on both sides.
var goChangedKeys = []string{"a"}

// withoutGoOnlyKeys drops the rows of goOnlyKeys, and group titles left with no keys.
func withoutGoOnlyKeys(rows []HelpRow) []HelpRow { return withoutKeys(rows, goOnlyKeys) }

// withoutKeys drops the rows of keys, and group titles left with no keys.
func withoutKeys(rows []HelpRow, keys []string) []HelpRow {
	rows = slices.DeleteFunc(slices.Clone(rows), func(r HelpRow) bool { return r.HasKey && slices.Contains(keys, r.Key) })
	var out []HelpRow
	for i, r := range rows {
		if !r.HasKey && (i+1 == len(rows) || !rows[i+1].HasKey) {
			continue
		}
		out = append(out, r)
	}
	return out
}
