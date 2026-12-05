package patch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"ribbon/internal/fixture"
)

// The fixture comes from a Rust program that runs the real patch.rs on real git output; see
// internal/notes/testdata/gen.

type fileJSON struct {
	OldName    string     `json:"old_name"`
	NewName    string     `json:"new_name"`
	OldID      *string    `json:"old_id"`
	NewID      *string    `json:"new_id"`
	OldLines   []lineJSON `json:"old_lines"`
	NewLines   []lineJSON `json:"new_lines"`
	OldMissing bool       `json:"old_missing"`
	NewMissing bool       `json:"new_missing"`
	Binary     bool       `json:"binary"`
	Sides      [2]string  `json:"sides"`
}

// lineJSON is [n, text].
type lineJSON struct {
	N    int
	Text string
}

func (l lineJSON) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]jsontext.Value{mustJSON(l.N), mustJSON(l.Text)})
}

func mustJSON[T any](v T) []byte {
	data, _ := json.Marshal(v)
	return data
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func TestMatchesFixtures(t *testing.T) {
	cases := fixture.Read(t, "testdata/patch_cases.jsonl")
	for i, c := range cases {
		if _, ok := c["strip_in"]; ok {
			in := fixture.Field[string](t, c, "strip_in")
			if got, want := StripEscapes(in), fixture.Field[string](t, c, "strip_out"); got != want {
				t.Errorf("StripEscapes(%q) = %q, want %q", in, got, want)
			}
			continue
		}
		files := []fileJSON{}
		for _, file := range Parse(fixture.Field[string](t, c, "in")) {
			old, new := file.Sides()
			f := fileJSON{file.OldName, file.NewName, nullable(file.OldID), nullable(file.NewID), []lineJSON{}, []lineJSON{},
				file.OldMissing, file.NewMissing, file.Binary, [2]string{old, new}}
			for _, l := range file.OldLines {
				f.OldLines = append(f.OldLines, lineJSON(l))
			}
			for _, l := range file.NewLines {
				f.NewLines = append(f.NewLines, lineJSON(l))
			}
			files = append(files, f)
		}
		if !fixture.Same(files, c["files"]) {
			t.Errorf("case %d:\n got %.2000s\nwant %.2000s", i, mustJSON(files), c["files"])
		}
	}
	if len(cases) < 50 {
		t.Errorf("only %d cases", len(cases))
	}
}
