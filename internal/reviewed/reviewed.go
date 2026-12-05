// Package reviewed keeps the changes the person marked as reviewed, by a hash of their
// content in `.ribbon/reviewed.json`. A change that is the same after a new push keeps its
// mark; a change whose lines differ in any way is a new change and shows as not reviewed.
package reviewed

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"ribbon/internal/notes"

	"github.com/samber/lo/it"
)

// ReviewedFile is `.ribbon/reviewed.json` next to the notes file.
func ReviewedFile(notesFile string) string {
	return filepath.Join(filepath.Dir(notesFile), "reviewed.json")
}

// HunkHash is the hash of one change: its path, its removed lines, and its added lines.
// FNV-1a, so it is the same in every build.
func HunkHash(path string, old, new []string) string {
	h := fnv.New64a()
	feed := func(s string) { io.WriteString(h, s) }
	feed(path)
	for _, side := range []struct {
		mark  string
		lines []string
	}{{"\x00-", old}, {"\x00+", new}} {
		feed(side.mark)
		for _, line := range side.lines {
			feed(line)
			feed("\n")
		}
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

// document is the JSON of the reviewed file. Fields ribbon does not know are kept as they are.
type document struct {
	Version  int            `json:"version,omitzero"`
	Reviewed []mark         `json:"reviewed"`
	Other    jsontext.Value `json:",embed"`
}

type mark struct {
	Hash  string         `json:"hash"`
	Path  string         `json:"path,omitzero"`
	At    int64          `json:"at,omitzero"`
	Other jsontext.Value `json:",embed"`
}

// Load reads the hashes of the reviewed changes. A missing or broken file has none.
func Load(path string) map[string]bool {
	set := map[string]bool{}
	var doc document
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &doc) == nil {
		for _, m := range doc.Reviewed {
			if m.Hash != "" {
				set[m.Hash] = true
			}
		}
	}
	return set
}

// Change is one change to mark: its hash and its path.
type Change struct {
	Hash string
	Path string
}

// Set marks changes reviewed, or not. It reads the file again first, so marks made by
// another ribbon are kept.
func Set(path string, changes []Change, reviewed bool) error {
	doc := document{Version: 1}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("%s is not a reviewed file; fix it or move it away: %w", path, err)
		}
	}
	doc.Reviewed = slices.DeleteFunc(doc.Reviewed, func(m mark) bool {
		return slices.ContainsFunc(changes, func(c Change) bool { return c.Hash == m.Hash })
	})
	if reviewed {
		at := time.Now().Unix()
		doc.Reviewed = slices.AppendSeq(doc.Reviewed, it.Map(slices.Values(changes), func(c Change) mark { return mark{Hash: c.Hash, Path: c.Path, At: at} }))
	}
	return notes.WriteJSON(path, doc)
}
