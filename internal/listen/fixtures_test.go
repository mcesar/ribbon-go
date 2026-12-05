package listen

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ribbon/internal/fixture"
)

// The fixture comes from a Rust program that runs the real listen.rs; see
// internal/notes/testdata/gen.

// commandJSON is a command as the fixtures write it.
type commandJSON struct {
	Kind      string  `json:"kind"`
	Path      string  `json:"path"`
	OldSide   bool    `json:"old_side"`
	Line      *int    `json:"line"`
	Range     *[2]int `json:"range"`
	Summary   string  `json:"summary"`
	Rationale *string `json:"rationale"`
	Author    string  `json:"author"`
	Status    *string `json:"status"`
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toJSON(c Command) commandJSON {
	kind := [...]string{"navigate", "highlight", "clear", "reload", "note", "status"}[c.Kind]
	switch c.Kind {
	case Navigate:
		return commandJSON{Kind: kind, Path: c.Path, OldSide: c.OldSide, Line: c.Line}
	case Highlight:
		return commandJSON{Kind: kind, Path: c.Path, OldSide: c.OldSide, Range: &c.Range}
	case Note:
		return commandJSON{kind, c.Path, c.OldSide, nil, &c.Range, c.Summary, nullable(c.Rationale), c.Author, nullable(c.Status)}
	}
	return commandJSON{Kind: kind}
}

func TestMatchesFixtures(t *testing.T) {
	skipped := 0
	for _, c := range fixture.Read(t, "testdata/listen_cases.jsonl") {
		switch fixture.Field[string](t, c, "kind") {
		case "parse":
			in := fixture.Field[string](t, c, "in")
			want := fixture.Field[struct {
				Err     *string      `json:"err"`
				Command *commandJSON `json:"command"`
			}](t, c, "result")
			command, err := Parse(in)
			switch {
			case err != nil && want.Err == nil:
				if _, ok := errors.AsType[*json.SemanticError](err); ok {
					// The Rust code skipped fields of the wrong type; Go refuses them.
					skipped++
				} else {
					t.Errorf("Parse(%q) error %v", in, err)
				}
			case err == nil && want.Err != nil:
				t.Errorf("Parse(%q) = %+v, want error %s", in, command, *want.Err)
			case err == nil && !reflect.DeepEqual(toJSON(command), *want.Command):
				t.Errorf("Parse(%q) = %+v, want %+v", in, toJSON(command), *want.Command)
			}
		case "socket":
			root := fixture.Field[string](t, c, "root")
			if got, want := SocketFile(root), filepath.Clean(fixture.Field[string](t, c, "socket")); got != want {
				t.Errorf("SocketFile(%q) = %s, want %s", root, got, want)
			}
		case "io":
			short := fmt.Sprintf("/tmp/rgo-%d", os.Getpid())
			os.RemoveAll(short)
			os.MkdirAll(short, 0o777)
			os.WriteFile(short+"/file", []byte("x"), 0o644)
			var err error
			setup := fixture.Field[string](t, c, "setup")
			switch setup {
			case "parent-is-file":
				_, _, err = Listen(short + "/file/s.sock")
			case "send-missing":
				_, err = Send(short+"/none.sock", Message{})
			case "send-not-socket":
				_, err = Send(short+"/file", Message{})
			case "too-long":
				_, _, err = Listen(short + "/" + strings.Repeat("z", 100))
			}
			if want := fixture.Field[*string](t, c, "error"); (err == nil) != (want == nil) {
				t.Errorf("io %s: error %v, want %v", setup, err, want)
			}
			os.RemoveAll(short)
		case "ok":
			// Ok takes a struct now, not any JSON value.
			skipped++
		}
	}
	t.Logf("%d cases skipped", skipped)
}
