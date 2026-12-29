package git

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ribbon/internal/fixture"
)

// The fixture comes from a Rust program that runs the real git.rs in the ribbon-diff
// checkout; see internal/notes/testdata/gen. It needs that checkout at ../ribbon-diff
// (or $RIBBON_DIFF) with the commits it names; without it the test is skipped.

func fnv(b []byte) string {
	h := uint64(0xcbf29ce484222325)
	for _, c := range b {
		h = (h ^ uint64(c)) * 0x100000001b3
	}
	return fmt.Sprintf("%d:%016x", len(b), h)
}

type changeJSON struct {
	OldName string  `json:"old_name"`
	NewName string  `json:"new_name"`
	Old     string  `json:"old"`
	New     string  `json:"new"`
	Path    *string `json:"path"`
}

func toJSON(changes []Change, top string) []changeJSON {
	out := []changeJSON{}
	for _, ch := range changes {
		c := changeJSON{OldName: ch.OldName, NewName: ch.NewName, Old: fnv(ch.Old), New: fnv(ch.New)}
		if ch.Path != "" {
			c.Path = new(strings.TrimPrefix(strings.TrimPrefix(ch.Path, top), "/"))
		}
		out = append(out, c)
	}
	return out
}

// result is {"err": ...} for an error, else {key: value}.
func result[T any](key string, value T, err error) []byte {
	data, _ := json.Marshal(value)
	if err != nil {
		key = "err"
		data, _ = json.Marshal(err.Error())
	}
	name, _ := json.Marshal(key)
	return []byte("{" + string(name) + ":" + string(data) + "}")
}

func TestMatchesFixtures(t *testing.T) {
	dir := os.Getenv("RIBBON_DIFF")
	if dir == "" {
		// The checkout next to this one.
		dir, _ = filepath.Abs("../../../ribbon-diff")
	}
	if exec.Command("git", "-C", dir, "cat-file", "-e", "8a5c5c4d2d0b4e5070f4e14a0b203092416f4e89^{commit}").Run() != nil {
		t.Skip("no ribbon-diff checkout with the fixture's commits")
	}
	cases := fixture.Read(t, "testdata/git_cases.jsonl")
	t.Chdir(dir)
	top, err := TopLevel()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		switch fixture.Field[string](t, c, "kind") {
		case "changes":
			args := fixture.Field[[]string](t, c, "args")
			var changes []Change
			listing, err := List(args, false)
			if err == nil {
				changes, err = listing.Changes()
			}
			if got := result("changes", toJSON(changes, top), err); !fixture.Equal(got, c["result"]) {
				t.Errorf("changes %q:\n got %.1500s\nwant %.1500s", args, got, c["result"])
			}
		case "blobs":
			blobs, err := ReadBlobs(fixture.Field[[]string](t, c, "ids"))
			if err != nil {
				t.Fatal(err)
			}
			got := [][2]string{}
			for _, k := range slices.Sorted(maps.Keys(blobs)) {
				got = append(got, [2]string{k, fnv(blobs[k])})
			}
			if !fixture.Same(got, c["blobs"]) {
				t.Errorf("blobs:\n got %q\nwant %s", got, c["blobs"])
			}
		}
	}
}
