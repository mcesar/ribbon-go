package notes

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ribbon/internal/fixture"
)

// The fixture comes from a Rust program that runs the real notes.rs; see testdata/gen.

// noteJSON is a note as the fixtures write it.
type noteJSON struct {
	ID        *string `json:"id"`
	Path      string  `json:"path"`
	OldSide   bool    `json:"old_side"`
	Range     [2]int  `json:"range"`
	Anchor    *string `json:"anchor"`
	Summary   string  `json:"summary"`
	Rationale *string `json:"rationale"`
	Author    *string `json:"author"`
	Status    *string `json:"status"`
	Reply     *string `json:"reply"`
	Kind      *string `json:"kind"`
	Editable  bool    `json:"editable"`
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func toJSON(n *Note) noteJSON {
	return noteJSON{nullable(n.ID), n.Path, n.OldSide, n.Range, n.Anchor, n.Summary, nullable(n.Rationale),
		nullable(n.Author), nullable(n.Status), nullable(n.Reply), nullable(n.Kind), n.Editable}
}

func (j noteJSON) note() Note {
	return Note{text(j.ID), j.Path, j.OldSide, j.Range, j.Anchor, j.Summary, text(j.Rationale),
		text(j.Author), text(j.Status), text(j.Reply), text(j.Kind), "", nil, j.Editable}
}

// stricter is true for an error the Rust code did not give: it skipped fields of the wrong
// type, and Go refuses them.
func stricter(err error) bool {
	_, ok := errors.AsType[*json.SemanticError](err)
	return ok
}

type parsed struct {
	Note        noteJSON    `json:"note"`
	IsOpen      bool        `json:"is_open"`
	IsUndecided bool        `json:"is_undecided"`
	IsQuestion  bool        `json:"is_question"`
	IsFinding   bool        `json:"is_finding"`
	State       *string     `json:"state"`
	Lines       []string    `json:"lines"`
	Place       *int        `json:"place"`
	Width       int         `json:"width"`
	Rows        [][2]string `json:"rows"`
}

var partNames = [...]string{"Title", "Summary", "Rationale", "Reply"}

type step struct {
	Op struct {
		Op     string   `json:"op"`
		Note   noteJSON `json:"note"`
		ID     string   `json:"id"`
		Status string   `json:"status"`
		Text   string   `json:"text"`
	} `json:"op"`
	Error *string `json:"error"`
	File  *string `json:"file"`
}

func TestMatchesFixtures(t *testing.T) {
	skipped := 0
	for _, c := range fixture.Read(t, "testdata/notes_cases.jsonl") {
		in := fixture.Field[string](t, c, "in")
		switch fixture.Field[string](t, c, "kind") {
		case "parse":
			want := fixture.Field[struct {
				Err   *string  `json:"err"`
				Notes []parsed `json:"notes"`
			}](t, c, "result")
			list, err := Parse(in, fixture.Field[bool](t, c, "editable"))
			if err != nil || want.Err != nil {
				if err != nil && want.Err == nil && stricter(err) {
					skipped++
				} else if (err == nil) != (want.Err == nil) {
					t.Errorf("Parse(%q) error %v, want %v", in, err, text(want.Err))
				}
				continue
			}
			if len(list) != len(want.Notes) {
				t.Errorf("Parse(%q) has %d notes, want %d", in, len(list), len(want.Notes))
				continue
			}
			for i := range list {
				note, w := &list[i], want.Notes[i]
				got := parsed{Note: toJSON(note), IsOpen: note.IsOpen(), IsUndecided: note.IsUndecided(),
					IsQuestion: note.IsQuestion(), IsFinding: note.IsFinding(), Lines: w.Lines, Width: w.Width, Rows: [][2]string{}}
				if st, ok := note.State(); ok {
					got.State = &st
				}
				if p, ok := Place(note, w.Lines); ok {
					got.Place = &p
				}
				for _, r := range Rows(note, w.Width) {
					got.Rows = append(got.Rows, [2]string{partNames[r.Part], r.Text})
				}
				if !fixture.Same(got, mustJSON(t, w)) {
					t.Errorf("Parse(%q) note %d = %+v, want %+v", in, i, got, w)
				}
			}
		case "wrap":
			got := Wrap(in, fixture.Field[int](t, c, "width"))
			if want := c["rows"]; !fixture.Same(got, want) {
				t.Errorf("Wrap(%q) = %q, want %s", in, got, want)
			}
		case "io":
			setup := fixture.Field[string](t, c, "setup")
			root := filepath.Join(t.TempDir(), "io-"+setup)
			os.MkdirAll(root, 0o777)
			path := NotesFile(root)
			switch setup {
			case "dir-is-file":
				os.WriteFile(filepath.Join(root, ".ribbon"), []byte("x"), 0o644)
			case "notes-is-dir", "load-dir":
				os.MkdirAll(path, 0o777)
			default:
				os.MkdirAll(filepath.Dir(path), 0o777)
				os.WriteFile(path, []byte("{\xff}"), 0o644)
			}
			var err error
			if strings.HasPrefix(setup, "load") {
				_, err = Load(path, true)
			} else {
				err = Add(path, &Note{ID: "n1", Path: "a", Range: [2]int{1, 1}, Summary: "s", Editable: true})
			}
			if want := fixture.Field[*string](t, c, "error"); (err == nil) != (want == nil) {
				t.Errorf("io %s: error %v, want %v", setup, err, text(want))
			}
		case "ops":
			root := filepath.Join(t.TempDir(), "notes-root")
			path := NotesFile(root)
			for _, s := range fixture.Field[[]step](t, c, "ops") {
				var err error
				var loaded *string
				switch s.Op.Op {
				case "add":
					note := s.Op.Note.note()
					err = Add(path, &note)
				case "set_status":
					err = SetStatus(path, s.Op.ID, s.Op.Status)
				case "remove":
					err = Remove(path, s.Op.ID)
				case "write":
					os.MkdirAll(filepath.Dir(path), 0o777)
					os.WriteFile(path, []byte(s.Op.Text), 0o644)
				case "delete":
					os.Remove(path)
				default:
					var list []Note
					if list, err = Load(path, true); err == nil {
						items := []noteJSON{}
						for i := range list {
							items = append(items, toJSON(&list[i]))
						}
						loaded = new(string(mustJSON(t, items)))
					}
				}
				if err != nil && stricter(err) {
					skipped++
					break
				}
				switch {
				case loaded != nil:
					if s.Error == nil || !fixture.Equal([]byte(*loaded), []byte(*s.Error)) {
						t.Errorf("%s: loaded %s, want %v", s.Op.Op, *loaded, text(s.Error))
					}
				case (err == nil) != (s.Error == nil):
					t.Errorf("%s: error %v, want %v", s.Op.Op, err, text(s.Error))
				}
				data, readErr := os.ReadFile(path)
				if (readErr == nil) != (s.File != nil) || readErr == nil && !sameFile(data, []byte(*s.File)) {
					t.Errorf("file after %s:\n%s\nwant\n%s", s.Op.Op, data, text(s.File))
				}
			}
		}
	}
	t.Logf("%d cases skipped: Go refuses fields of the wrong type", skipped)
}

func mustJSON[T any](t *testing.T, v T) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sameFile is true for notes files with the same notes: Go leaves out empty fields that the
// Rust code wrote as "".
func sameFile(a, b []byte) bool {
	var x, y document
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return fixture.Equal(a, b)
	}
	return fixture.Equal(mustJSONOr(x), mustJSONOr(y))
}

func mustJSONOr(d document) []byte {
	data, _ := json.Marshal(d)
	return data
}
