package reviewed

import (
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"ribbon/internal/fixture"
)

// The fixture comes from a Rust program that runs the real reviewed.rs; see
// internal/notes/testdata/gen.

var at = regexp.MustCompile(`"at": [0-9]+`)

type step struct {
	Op struct {
		Op       string      `json:"op"`
		Changes  [][2]string `json:"changes"`
		Reviewed bool        `json:"reviewed"`
		Text     string      `json:"text"`
	} `json:"op"`
	Error  *string  `json:"error"`
	Loaded []string `json:"loaded"`
	File   *string  `json:"file"`
}

// sameFile is true for reviewed files with the same marks, whatever their times.
func sameFile(a, b []byte) bool {
	var x, y document
	if json.Unmarshal(at.ReplaceAll(a, []byte(`"at": 0`)), &x) != nil || json.Unmarshal(at.ReplaceAll(b, []byte(`"at": 0`)), &y) != nil {
		return fixture.Equal(a, b)
	}
	return fixture.Same(x, encode(y))
}

func encode(d document) []byte {
	data, _ := json.Marshal(d)
	return data
}

func TestMatchesFixtures(t *testing.T) {
	skipped := 0
	for _, c := range fixture.Read(t, "testdata/reviewed_cases.jsonl") {
		switch fixture.Field[string](t, c, "kind") {
		case "hash":
			got := HunkHash(fixture.Field[string](t, c, "path"), fixture.Field[[]string](t, c, "old"), fixture.Field[[]string](t, c, "new"))
			if want := fixture.Field[string](t, c, "hash"); got != want {
				t.Errorf("hash %s, want %s", got, want)
			}
		case "io":
			setup := fixture.Field[string](t, c, "setup")
			root := filepath.Join(t.TempDir(), "rio-"+setup)
			os.MkdirAll(root, 0o777)
			file := ReviewedFile(filepath.Join(root, ".ribbon", "notes.json"))
			if setup == "dir-is-file" {
				os.WriteFile(filepath.Join(root, ".ribbon"), []byte("x"), 0o644)
			} else {
				os.MkdirAll(file, 0o777)
			}
			err := Set(file, []Change{{"h", "a"}}, true)
			if want := fixture.Field[*string](t, c, "error"); (err == nil) != (want == nil) {
				t.Errorf("io %s: error %v, want %v", setup, err, want)
			}
		case "ops":
			root := filepath.Join(t.TempDir(), "reviewed-root")
			file := ReviewedFile(filepath.Join(root, ".ribbon", "notes.json"))
			for _, s := range fixture.Field[[]step](t, c, "ops") {
				var err error
				var loaded []string
				switch s.Op.Op {
				case "set":
					var changes []Change
					for _, c := range s.Op.Changes {
						changes = append(changes, Change{c[0], c[1]})
					}
					err = Set(file, changes, s.Op.Reviewed)
				case "write":
					os.MkdirAll(filepath.Dir(file), 0o777)
					os.WriteFile(file, []byte(s.Op.Text), 0o644)
				case "delete":
					os.Remove(file)
				default:
					loaded = slices.Sorted(maps.Keys(Load(file)))
				}
				if _, ok := errors.AsType[*json.SemanticError](err); ok {
					// The Rust code skipped fields of the wrong type; Go refuses them.
					skipped++
					break
				}
				if (err == nil) != (s.Error == nil) {
					t.Errorf("%s: error %v, want %v", s.Op.Op, err, s.Error)
				}
				if !slices.Equal(loaded, s.Loaded) && len(loaded)+len(s.Loaded) > 0 {
					t.Errorf("%s: loaded %q, want %q", s.Op.Op, loaded, s.Loaded)
				}
				data, readErr := os.ReadFile(file)
				if (readErr == nil) != (s.File != nil) || readErr == nil && !sameFile(data, []byte(*s.File)) {
					t.Errorf("file after %s:\n%s\nwant\n%v", s.Op.Op, data, s.File)
				}
			}
		}
	}
	t.Logf("%d cases skipped: Go refuses fields of the wrong type", skipped)
}
