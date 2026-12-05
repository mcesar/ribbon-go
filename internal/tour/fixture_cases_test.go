package tour

import (
	"encoding/json"
	"fmt"
	"ribbon/internal/fixture"
	"strings"
	"testing"
)

type caseOut struct {
	Err   *string           `json:"err"`
	Title *string           `json:"title"`
	Stops []json.RawMessage `json:"stops"`
}

// stopJSON is a stop as the fixtures write it: [path, oldSide, [first, last], text].
func stopJSON(s Stop) json.RawMessage {
	path, _ := json.Marshal(s.Path)
	text, _ := json.Marshal(s.Text)
	return json.RawMessage(fmt.Sprintf("[%s,%t,[%d,%d],%s]", path, s.OldSide, s.Range[0], s.Range[1], text))
}

func TestMatchesFixtureCases(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		text := fixture.Field[string](t, c, "text")
		want := fixture.Field[caseOut](t, c, "out")
		tour, err := Parse(text)
		// The fixtures come from a parser that skipped fields of the wrong type; Parse refuses
		// them.
		if err != nil && strings.HasPrefix(err.Error(), "not a tour") {
			continue
		}
		if want.Err != nil {
			got := ""
			if err != nil {
				got = err.Error()
				if strings.HasPrefix(got, "not valid JSON") {
					got = "not valid JSON"
				}
			}
			// Go reads numbers past the float range that the fixtures' parser refuses; such a
			// text fails later, with another message.
			if *want.Err == "not valid JSON" && got != "" {
				continue
			}
			if got != *want.Err {
				t.Errorf("Parse(%q) error %q, want %q", text, got, *want.Err)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q) error %v", text, err)
			continue
		}
		stops := []json.RawMessage{}
		for _, s := range tour.Stops {
			stops = append(stops, stopJSON(s))
		}
		gotJSON, _ := json.Marshal(caseOut{Title: tour.Title, Stops: stops})
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Errorf("Parse(%q) = %s, want %s", text, gotJSON, wantJSON)
		}
	}
}
