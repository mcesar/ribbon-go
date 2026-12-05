// Package moves finds moved code: removed lines that come back, the same apart from
// indentation and spaces, as added lines elsewhere in the diff (in the same file or another
// one), like `git diff --color-moved`.
package moves

import (
	"strings"
	"unicode"
)

// Range is a half-open line range `Start..End`.
type Range struct {
	Start, End int
}

// Move is a block of lines moved from one place to another. Line ranges are zero-based, end
// excluded.
type Move struct {
	OldFile int
	Old     Range
	NewFile int
	New     Range
}

// Side is one file's lines, and which of them the diff changed.
type Side struct {
	Lines   []string
	Changed []bool
}

// FilePair is one file's old side and new side.
type FilePair struct {
	Old, New Side
}

// minAlnum: fewer letters and digits than this in a whole block is too little to call a
// move: a lone `}` or `return;` shows up everywhere. Git uses the same number.
const minAlnum = 20

// key is a line's text without its spacing, so a block moved into a deeper indentation still
// matches.
func key(line string) string {
	return strings.Join(strings.Fields(line), " ")
}

func alnum(line string) int {
	count := 0
	for _, c := range line {
		if unicode.IsLetter(c) || unicode.IsNumber(c) {
			count++
		}
	}
	return count
}

type place struct {
	file, line int
}

// Find returns the moved blocks among the changed lines of all files: `files[i]` is (old
// side, new side). Each removed block is matched with the longest run of added lines that
// has the same text.
func Find(files []FilePair) []Move {
	oldKeys := make([][]string, len(files))
	newKeys := make([][]string, len(files))
	for i, f := range files {
		oldKeys[i] = make([]string, len(f.Old.Lines))
		for j, l := range f.Old.Lines {
			oldKeys[i][j] = key(l)
		}
		newKeys[i] = make([]string, len(f.New.Lines))
		for j, l := range f.New.Lines {
			newKeys[i][j] = key(l)
		}
	}
	// Where each added line's text is. Lines with almost no letters (`}`, `*/`) start no
	// match, which keeps this fast; they still join a run that started elsewhere.
	added := map[string][]place{}
	for file, f := range files {
		for line, text := range newKeys[file] {
			if f.New.Changed[line] && alnum(text) >= 3 {
				places := added[text]
				// A line found everywhere (a common call) is no help in finding moves.
				if len(places) < 64 {
					added[text] = append(places, place{file, line})
				}
			}
		}
	}
	used := make([][]bool, len(files))
	for i, f := range files {
		used[i] = make([]bool, len(f.New.Lines))
	}
	var moves []Move
	for oldFile, f := range files {
		old := f.Old
		line := 0
		for line < len(old.Lines) {
			startKey := oldKeys[oldFile][line]
			var candidates []place
			if old.Changed[line] {
				candidates = added[startKey]
			}
			var bestFile, bestLine, bestLength int
			for _, c := range candidates {
				newFile, newLine := c.file, c.line
				new := files[newFile].New
				length := 0
				for line+length < len(old.Lines) &&
					newLine+length < len(new.Lines) &&
					old.Changed[line+length] &&
					new.Changed[newLine+length] &&
					!used[newFile][newLine+length] &&
					oldKeys[oldFile][line+length] == newKeys[newFile][newLine+length] {
					length++
				}
				// Blank lines at the end belong to no move.
				for length > 0 && oldKeys[oldFile][line+length-1] == "" {
					length--
				}
				if length > bestLength {
					bestFile, bestLine, bestLength = newFile, newLine, length
				}
			}
			if bestLength > 0 {
				sum := 0
				for _, k := range oldKeys[oldFile][line : line+bestLength] {
					sum += alnum(k)
				}
				if sum >= minAlnum {
					for i := bestLine; i < bestLine+bestLength; i++ {
						used[bestFile][i] = true
					}
					moves = append(moves, Move{OldFile: oldFile, Old: Range{line, line + bestLength}, NewFile: bestFile, New: Range{bestLine, bestLine + bestLength}})
					line += bestLength
					continue
				}
			}
			line++
		}
	}
	return moves
}
