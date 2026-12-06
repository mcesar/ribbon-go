package history

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ribbon/internal/fixture"
)

// The fixture comes from a Rust program that runs the real history.rs; see
// internal/notes/testdata/gen. The cases that run git need the ribbon-diff checkout at
// ../ribbon-diff (or $RIBBON_DIFF) with the commits it names; without it they are
// skipped.

type commitJSON struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Time      uint64 `json:"time"`
	Summary   string `json:"summary"`
	Short     string `json:"short"`
	Committed bool   `json:"committed"`
}

// lineJSON is [n, text].
type lineJSON struct {
	N    int
	Text string
}

func (l lineJSON) MarshalJSON() ([]byte, error) {
	n, _ := json.Marshal(l.N)
	text, _ := json.Marshal(l.Text)
	return json.Marshal([2]jsontext.Value{n, text})
}

type blameJSON struct {
	Lines   []lineJSON   `json:"lines"`
	Commits []commitJSON `json:"commits"`
}

func toJSON(b Blame) blameJSON {
	out := blameJSON{Lines: []lineJSON{}, Commits: []commitJSON{}}
	for _, n := range slices.Sorted(maps.Keys(b.Lines)) {
		out.Lines = append(out.Lines, lineJSON{n, b.Lines[n]})
	}
	for _, id := range slices.Sorted(maps.Keys(b.Commits)) {
		c := b.Commits[id]
		out.Commits = append(out.Commits, commitJSON{c.ID, c.Author, uint64(c.Time.Unix()), c.Summary, c.ShortID(), c.IsCommitted()})
	}
	return out
}

func ribbonDiff(revision string) string {
	dir := os.Getenv("RIBBON_DIFF")
	if dir == "" {
		// The checkout next to this one.
		dir, _ = filepath.Abs("../../../ribbon-diff")
	}
	if exec.Command("git", "-C", dir, "cat-file", "-e", revision+"^{commit}").Run() != nil {
		return ""
	}
	return dir
}

func TestMatchesFixtures(t *testing.T) {
	for _, c := range fixture.Read(t, "testdata/history_cases.jsonl") {
		str := func(name string) string { return fixture.Field[string](t, c, name) }
		switch str("kind") {
		case "porcelain":
			if got := toJSON(ParsePorcelain(str("in"))); !fixture.Same(got, c["blame"]) {
				t.Errorf("porcelain:\n got %+v\nwant %.1000s", got, c["blame"])
			}
		case "age":
			then, now := fixture.Field[int64](t, c, "time"), fixture.Field[int64](t, c, "now")
			if got := Age(time.Unix(then, 0), time.Unix(now, 0)); got != str("age") {
				t.Errorf("Age(%d, %d) = %q, want %q", then, now, got, str("age"))
			}
		case "blame":
			dir := ribbonDiff(str("revision"))
			if dir == "" {
				continue
			}
			t.Chdir(dir)
			file, revision := str("file"), str("revision")
			text, _ := exec.Command("git", "show", revision+":"+file).Output()
			var ranges []Range
			for _, r := range fixture.Field[[][2]int](t, c, "ranges") {
				ranges = append(ranges, Range{r[0], r[1]})
			}
			var got *blameJSON
			if b, ok := BlameLines(file, string(text), revision, ranges); ok {
				got = new(toJSON(b))
			}
			if !fixture.Same(got, c["blame"]) {
				t.Errorf("blame %s:\n got %+v\nwant %.1000s", file, got, c["blame"])
			}
		case "last_change":
			dir := ribbonDiff(str("revision"))
			if dir == "" {
				continue
			}
			var got *string
			if commit, ok := LastChange(dir, str("file"), str("revision"), fixture.Field[int](t, c, "first"), fixture.Field[int](t, c, "last")); ok {
				got = &commit.ID
			}
			if want := fixture.Field[*string](t, c, "commit"); !fixture.Same(got, c["commit"]) {
				t.Errorf("last change %s: got %v, want %v", str("file"), got, want)
			}
		}
	}
}
