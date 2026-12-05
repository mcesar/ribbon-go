// Package context finds the lines that open the blocks around a line (function, class, `if`),
// by indentation, for the context rows pinned under the file title.
package context

import (
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/samber/lo/it"
)

const tabWidth = 4

func indent(line string) int {
	width := 0
	for _, c := range line {
		if !unicode.IsSpace(c) {
			break
		}
		if c == '\t' {
			width += tabWidth
		} else {
			width++
		}
	}
	return width
}

func trimStart(s string) string {
	return strings.TrimLeftFunc(s, unicode.IsSpace)
}

// opensBlock is true for a line that starts a block: it ends with an opening bracket, `=>`,
// `->`, or `:`, or it starts with a definition keyword.
func opensBlock(line string) bool {
	text := strings.TrimSpace(line)
	endings := [...]string{"{", "(", "[", "=>", "->", ":"}
	keywords := [...]string{"function ", "fn ", "def ", "class ", "impl ", "struct ", "enum ", "interface ", "trait ", "mod ", "async ", "export "}
	defines := slices.ContainsFunc(keywords[:], func(k string) bool { return strings.HasPrefix(text, k) }) ||
		strings.HasPrefix(text, "pub ") && strings.Contains(text, "fn ")
	if slices.ContainsFunc(endings[:], func(e string) bool { return strings.HasSuffix(text, e) }) {
		return true
	}
	return defines && !strings.HasSuffix(text, ";")
}

func closesFirst(line string) bool {
	text := trimStart(line)
	return strings.HasPrefix(text, ")") || strings.HasPrefix(text, "]") || strings.HasPrefix(text, "}")
}

// IsNameChar is true for a character of a name: a letter or a number of any script, `_`
// or `$`.
func IsNameChar(c rune) bool {
	return IsAlphanumeric(c) || c == '_' || c == '$'
}

// IsAlphanumeric is true for a letter or a number of any script.
func IsAlphanumeric(c rune) bool {
	return unicode.IsLetter(c) || unicode.IsNumber(c)
}

// IsDefinition is true for a line that starts a function, method, or type definition, as
// opposed to an `if`, a loop, or an object literal.
func IsDefinition(line string) bool {
	text := strings.TrimSpace(line)
	for _, prefix := range [...]string{"export ", "default ", "pub(crate) ", "pub ", "public ", "private ", "protected ", "static ", "async ", "unsafe ", "const fn "} {
		if rest, ok := strings.CutPrefix(text, prefix); ok {
			text = trimStart(rest)
		}
	}
	keywords := [...]string{"function", "fn ", "def ", "class ", "impl", "struct ", "enum ", "interface ", "trait ", "mod ", "type "}
	if slices.ContainsFunc(keywords[:], func(k string) bool { return strings.HasPrefix(text, k) }) {
		return true
	}
	// `const load = async (id) => {`, `const View = ({`, `handler = function () {`
	if _, value, ok := strings.Cut(text, " = "); ok {
		for strings.HasPrefix(value, "async ") {
			value = value[len("async "):]
		}
		value = trimStart(value)
		return strings.HasPrefix(value, "(") && (strings.Contains(text, "=>") || strings.HasSuffix(text, "(") || strings.HasSuffix(text, "({")) || strings.HasPrefix(value, "function")
	}
	// A method: `name(args) {`, but not `if (a) {` or a call with a callback, `run(async () => {`.
	control := [...]string{"if", "for", "while", "switch", "catch", "return", "else"}
	nameEnd := max(strings.IndexByte(text, '('), 0)
	name := text[:nameEnd]
	if nameEnd == 0 {
		return false
	}
	if strings.ContainsFunc(name, func(c rune) bool { return !IsNameChar(c) }) || slices.Contains(control[:], name) {
		return false
	}
	return !strings.Contains(text, "=>") && strings.HasSuffix(text, "{")
}

// Definitions gives the indexes of the definitions (functions, methods, classes) around
// `line`, outermost first.
func Definitions(lines []string, line int) []int {
	return slices.Collect(it.Filter(slices.Values(Enclosing(lines, line, math.MaxInt)), func(i int) bool { return IsDefinition(lines[i]) }))
}

// Enclosing gives the indexes of the lines that open the blocks around `line`, outermost
// first, at most `limit` (the innermost ones).
func Enclosing(lines []string, line int, limit int) []int {
	start := -1
	last := min(line, len(lines)-1)
	for i := last; i >= 0 && i < len(lines); i-- {
		if strings.TrimSpace(lines[i]) != "" {
			start = i
			break
		}
	}
	if start < 0 {
		return []int{}
	}
	level := indent(lines[start])
	found := []int{}
	i := start
	for i > 0 && level > 0 {
		i--
		text := lines[i]
		if strings.TrimSpace(text) == "" || indent(text) >= level || !opensBlock(text) {
			continue
		}
		level = indent(text)
		// `) {` ends a signature that started higher up, at the same indentation.
		opener := i
		if closesFirst(text) {
			for j := i - 1; j >= 0; j-- {
				if strings.TrimSpace(lines[j]) != "" && indent(lines[j]) <= level && !closesFirst(lines[j]) {
					opener = j
					i = j
					break
				}
			}
		}
		found = append(found, opener)
	}
	slices.Reverse(found)
	return found[max(len(found)-limit, 0):]
}
