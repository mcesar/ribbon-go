// Package coverage reads test coverage from an lcov file (`lcov.info`, which most test
// runners can write): which lines ran in the tests. Ribbon marks the added lines that no
// test ran.
package coverage

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Coverage is the hits per line (1-based), by the path the lcov file names.
type Coverage struct {
	Files map[string]map[int]uint64
	// Written is when the lcov file was written, to tell when it is older than the changes;
	// zero when unknown.
	Written time.Time
}

// Parse reads the text of an lcov file.
func Parse(text string) *Coverage {
	coverage := &Coverage{Files: map[string]map[int]uint64{}}
	current, inFile := "", false
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if path, ok := strings.CutPrefix(line, "SF:"); ok {
			current, inFile = strings.TrimSpace(path), true
		} else if data, ok := strings.CutPrefix(line, "DA:"); ok && inFile {
			number, hits, _ := strings.Cut(data, ",")
			n, err1 := strconv.Atoi(strings.TrimSpace(number))
			h, err2 := strconv.ParseUint(strings.TrimSpace(strings.Split(hits, ",")[0]), 10, 64)
			if err1 != nil || err2 != nil || n < 0 {
				continue
			}
			if coverage.Files[current] == nil {
				coverage.Files[current] = map[int]uint64{}
			}
			coverage.Files[current][n] = h
		} else if strings.TrimSpace(line) == "end_of_record" {
			inFile = false
		}
	}
	return coverage
}

// Load reads an lcov file.
func Load(path string) (*Coverage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read coverage %s: %w", path, err)
	}
	coverage := Parse(string(data))
	if info, err := os.Stat(path); err == nil {
		coverage.Written = info.ModTime()
	}
	return coverage, nil
}

// Find gives the lcov file to use: the one given (not ""), or `coverage/lcov.info` or
// `lcov.info` at the top of the repository when one exists.
func Find(given string, top string) (string, bool) {
	if given != "" {
		return given, true
	}
	for _, p := range []string{"coverage/lcov.info", "lcov.info"} {
		path := filepath.Join(top, p)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

// ForPath gives the lines of a file in the diff, by its path from the top of the repository.
// lcov paths can be absolute, or relative to a package folder: the longest one that ends the
// other path matches. Of two matches of the same length, the greater name wins.
func (c *Coverage) ForPath(path string, top string) (map[int]uint64, bool) {
	relative := func(name string) string {
		if n, ok := strings.CutPrefix(name, top); ok {
			name = strings.TrimLeft(n, "/")
		}
		for strings.HasPrefix(name, "./") {
			name = name[2:]
		}
		return name
	}
	best, found := "", false
	for name := range c.Files {
		r := relative(name)
		if r != path && !strings.HasSuffix(path, "/"+r) && !strings.HasSuffix(r, "/"+path) {
			continue
		}
		if !found || len(name) > len(best) || len(name) == len(best) && name > best {
			best, found = name, true
		}
	}
	if !found {
		return nil, false
	}
	return c.Files[best], true
}
