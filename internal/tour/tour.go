// Package tour reads a guided tour of a change: stops in the order to read them, each with a
// sentence, written by Claude in `.ribbon/tour.json`:
//
//	{ "version": 1, "title": "How the retry works",
//	  "stops": [ { "path": "src/upload.rs", "newRange": [40, 52], "text": "Start here: ..." } ] }
package tour

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Stop is one stop of a tour: a range of lines and what to say about them.
type Stop struct {
	Path    string
	OldSide bool
	// Range is 1-based, inclusive.
	Range [2]int
	Text  string
}

// Tour is a guided tour of a change.
type Tour struct {
	// Title is nil when the tour has none.
	Title *string
	Stops []Stop
}

// TourFile is `.ribbon/tour.json` next to the notes file.
func TourFile(notesFile string) string {
	return filepath.Join(filepath.Dir(notesFile), "tour.json")
}

// file is the JSON of a tour file.
type file struct {
	Title *string `json:"title"`
	Stops []struct {
		Path     string  `json:"path"`
		NewRange *[2]int `json:"newRange"`
		OldRange *[2]int `json:"oldRange"`
		Text     string  `json:"text"`
	} `json:"stops"`
}

// valid is true for a 1-based range whose first line is not after its last.
func valid(r *[2]int) bool { return r != nil && r[0] >= 1 && r[0] <= r[1] }

// Parse reads the text of a tour file.
func Parse(text string) (*Tour, error) {
	var f file
	if err := json.Unmarshal([]byte(text), &f); err != nil {
		if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return nil, fmt.Errorf("not a tour: %w", err)
		}
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if f.Stops == nil {
		return nil, errors.New(`needs "stops": [...]`)
	}
	tour := &Tour{Title: f.Title}
	for number, s := range f.Stops {
		stop := Stop{Path: s.Path, Text: strings.TrimSpace(s.Text)}
		switch {
		case s.Path == "":
			return nil, fmt.Errorf("stop %d needs a path", number+1)
		case valid(s.NewRange):
			stop.Range = *s.NewRange
		case valid(s.OldRange):
			stop.OldSide, stop.Range = true, *s.OldRange
		default:
			return nil, fmt.Errorf(`stop %d needs "newRange": [first, last] (1-based) or "oldRange"`, number+1)
		}
		tour.Stops = append(tour.Stops, stop)
	}
	return tour, nil
}

// Load reads the tour in a file: found is false when there is no file.
func Load(path string) (tour *Tour, found bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, nil
	}
	tour, err = Parse(string(data))
	if err != nil {
		return nil, true, fmt.Errorf("cannot read the tour in %s: %w", path, err)
	}
	return tour, true, nil
}
