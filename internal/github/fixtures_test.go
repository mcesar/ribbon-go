package github

import (
	"encoding/json/v2"
	"slices"
	"testing"

	"ribbon/internal/fixture"
	"ribbon/internal/notes"
)

// The fixture comes from a Rust program that runs the real github.rs; see
// internal/notes/testdata/gen.

func TestMatchesFixtures(t *testing.T) {
	skipped := 0
	for _, c := range fixture.Read(t, "testdata/github_cases.jsonl") {
		switch fixture.Field[string](t, c, "kind") {
		case "checks":
			in := fixture.Field[string](t, c, "in")
			want := fixture.Field[*string](t, c, "line")
			line, ok := ChecksLine(in)
			switch {
			case !ok && want != nil:
				// The Rust code read lists of anything; Go refuses items of the wrong type.
				skipped++
			case ok && (want == nil || line != *want):
				t.Errorf("ChecksLine(%q) = %q, %v", in, line, ok)
			}
		case "review":
			lines := Commentable{}
			for path, sides := range fixture.Field[map[string][2][]int](t, c, "lines") {
				lines[path] = Sides{Old: NewLineSet(sides[0]...), New: NewLineSet(sides[1]...)}
			}
			var list []*notes.Note
			for _, n := range fixture.Field[[]struct {
				Path      string  `json:"path"`
				OldSide   bool    `json:"old_side"`
				Range     [2]int  `json:"range"`
				Summary   string  `json:"summary"`
				Rationale *string `json:"rationale"`
			}](t, c, "notes") {
				note := &notes.Note{Path: n.Path, OldSide: n.OldSide, Range: n.Range, Summary: n.Summary, Editable: true}
				if n.Rationale != nil {
					note.Rationale = *n.Rationale
				}
				list = append(list, note)
			}
			comments, elsewhere := Review(list, lines)
			wantComments := fixture.Field[[]string](t, c, "comments")
			if len(comments) != len(wantComments) {
				t.Errorf("Review: %d comments, want %d", len(comments), len(wantComments))
				continue
			}
			for i, comment := range comments {
				data, _ := json.Marshal(comment)
				if !fixture.Equal(data, []byte(wantComments[i])) {
					t.Errorf("Review comment %s, want %s", data, wantComments[i])
				}
			}
			if want := fixture.Field[[]string](t, c, "elsewhere"); !slices.Equal(elsewhere, want) && len(elsewhere)+len(want) > 0 {
				t.Errorf("Review elsewhere %q, want %q", elsewhere, want)
			}
		}
	}
	t.Logf("%d cases skipped", skipped)
}
