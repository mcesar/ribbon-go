// Package search is text search over the shown rows of both sides.
package search

import (
	"slices"
	"strings"
	"unicode"

	"ribbon/internal/edits"
)

// Match is one match: the side, the stream row, and the byte range in that row's line.
type Match struct {
	OldSide bool
	Row     int
	Bytes   edits.Range
}

// Search is a search of the diff: the query and its matches.
type Search struct {
	Query string
	// Editing is true while the query is being typed.
	Editing bool
	// Matches in scroll order.
	Matches []Match
	Current int
	// Origin is the scroll position and sideways scroll when the search started, for Esc
	// while typing.
	Origin [2]int
}

// HasAllWords is true when text contains every word.
func HasAllWords(text string, words []string) bool {
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}

// asciiLower lower-cases ASCII letters only, so byte offsets stay the same.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// isUppercase is true for a character with the Unicode Uppercase property, which also holds
// letters such as Ⓐ that unicode.IsUpper leaves out.
func isUppercase(c rune) bool {
	return unicode.IsUpper(c) || unicode.Is(unicode.Other_Uppercase, c)
}

// FindAll gives byte ranges of every match of `query` in `line`. A query with no capital
// letters ignores case (ASCII only, so byte offsets stay the same).
func FindAll(line, query string) []edits.Range {
	if query == "" {
		return nil
	}
	ignoreCase := !strings.ContainsFunc(query, isUppercase)
	haystack, needle := line, query
	if ignoreCase {
		haystack, needle = asciiLower(line), asciiLower(query)
	}
	var found []edits.Range
	from := 0
	for {
		at := strings.Index(haystack[from:], needle)
		if at < 0 {
			break
		}
		start := from + at
		found = append(found, edits.Range{Start: start, End: start + len(needle)})
		from = start + len(needle)
	}
	return found
}
