// Package define finds where a name is defined, with `git grep -F`: for the definition box
// (`i`, or Ctrl-click or Alt-click on a word). It matches the words that start a definition
// in most languages (`interface`, `type`, `class`, `struct`, `fn`, `def`, `const`, ...)
// followed by the name, so it finds names, not meanings: a common name can have more than
// one definition.
package define

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ribbon/internal/context"
	"ribbon/internal/edits"
	"ribbon/internal/model"
	selection "ribbon/internal/select"

	"github.com/samber/lo/it"
)

// Definition is one place a name is defined, with the lines to show: the definition and the
// comment above it.
type Definition struct {
	// Path is relative to the top of the repository.
	Path string
	// Line is the 1-based line of the definition itself.
	Line int
	// First is the 1-based line of Lines[0].
	First int
	Lines []string
}

// kinds are the words that start a definition, by how likely the name is a type: types
// first, then functions, then values (a `const` or `let` is often a local).
var kinds = []struct {
	word string
	kind uint8
}{
	{"interface", 0},
	{"type", 0},
	{"class", 0},
	{"enum", 0},
	{"struct", 0},
	{"trait", 0},
	{"union", 0},
	{"protocol", 0},
	{"record", 0},
	{"typedef", 0},
	{"namespace", 0},
	{"fn", 1},
	{"func", 1},
	{"function", 1},
	{"def", 1},
	{"macro_rules!", 1},
	{"const", 2},
	{"static", 2},
	{"let", 2},
	{"var", 2},
}

// Most results kept, and most lines shown for one definition.
const (
	maxResults = 30
	maxLines   = 80
	// maxComment is the lines of a comment or attributes above a definition that are shown
	// with it.
	maxComment = 12
)

var isNameChar = context.IsNameChar

func notName(c rune) bool { return !isNameChar(c) }

// firstIsNameChar is true when the text starts with a name character.
func firstIsNameChar(s string) bool {
	c, _ := utf8.DecodeRuneInString(s)
	return isNameChar(c)
}

// lastIsNameChar is true when the text ends with a name character.
func lastIsNameChar(s string) bool {
	c, _ := utf8.DecodeLastRuneInString(s)
	return isNameChar(c)
}

func trimStart(s string) string {
	return strings.TrimLeftFunc(s, unicode.IsSpace)
}

func trimEnd(s string) string {
	return strings.TrimRightFunc(s, unicode.IsSpace)
}

// matchIndices gives the byte offsets of the matches of `needle` in `text`, without overlap,
// from left to right.
func matchIndices(text, needle string) []int {
	if needle == "" {
		return nil
	}
	var found []int
	from := 0
	for from <= len(text) {
		at := strings.Index(text[from:], needle)
		if at < 0 {
			break
		}
		found = append(found, from+at)
		from += at + len(needle)
	}
	return found
}

// IsName is true for a name that can be looked up: letters, digits, `_` and `$`, not
// starting with a digit.
func IsName(word string) bool {
	return word != "" && !strings.ContainsFunc(word, notName) && (word[0] < '0' || word[0] > '9')
}

// WordAt gives the name under display column `column` of a line, if there is one.
func WordAt(line string, column int) (string, bool) {
	at := len(selection.SliceColumns(line, 0, column))
	after := line[at:]
	if !firstIsNameChar(after) {
		return "", false
	}
	start := 0
	if i := strings.LastIndexFunc(line[:at], notName); i >= 0 {
		_, size := utf8.DecodeRuneInString(line[i:])
		start = i + size
	}
	end := at + len(after)
	if i := strings.IndexFunc(after, notName); i >= 0 {
		end = at + i
	}
	word := line[start:end]
	if !IsName(word) {
		return "", false
	}
	return word, true
}

// FindWord gives the byte ranges of `word` in `line` as a whole word: not inside a longer
// name.
func FindWord(line, word string) []edits.Range {
	if word == "" {
		return nil
	}
	return slices.Collect(it.FilterMap(slices.Values(matchIndices(line, word)), func(at int) (edits.Range, bool) {
		return edits.Range{Start: at, End: at + len(word)}, !lastIsNameChar(line[:at]) && !firstIsNameChar(line[at+len(word):])
	}))
}

// rank tells how likely a line defines `name` (lower first), or false when it does not: the
// search also matches imports, comments, and prose.
func rank(text, name string) (uint8, bool) {
	trimmed := trimStart(text)
	skipped := []string{"import ", "from ", "use ", "//", "/*", "* ", "#", "--", "\"", "'", "`"}
	if hasAnyPrefix(trimmed, skipped) || trimmed == "*" {
		return 0, false
	}
	var best uint8
	found := false
	for _, at := range matchIndices(text, name) {
		before := text[:at]
		after := text[at+len(name):]
		if lastIsNameChar(before) || firstIsNameChar(after) {
			continue
		}
		// In a list, as in `import {\n  type Name,\n}`, it is a use, not a definition.
		if rest := trimStart(after); strings.HasPrefix(rest, ",") || strings.HasPrefix(rest, "}") || strings.HasPrefix(rest, ")") {
			continue
		}
		keyword := trimEnd(before)
		if len(keyword) == len(before) {
			continue
		}
		wordStart := 0
		if i := strings.LastIndexFunc(keyword, func(c rune) bool { return !isNameChar(c) && c != '!' }); i >= 0 {
			_, size := utf8.DecodeRuneInString(keyword[i:])
			wordStart = i + size
		}
		for _, k := range kinds {
			if k.word == keyword[wordStart:] {
				if !found || k.kind < best {
					best = k.kind
				}
				found = true
				break
			}
		}
	}
	// Go: func (r *T) Name(
	if !found && strings.HasPrefix(trimmed, "func") && strings.Contains(trimmed, ") "+name+"(") {
		best, found = 1, true
	}
	// `static name(` in a class is a method, not a C static value.
	if isMethod(trimmed, name) {
		if !found || best > 1 {
			best = 1
		}
		found = true
	}
	return best, found
}

// modifiers are the words that can come before a method's name in a class or an interface.
var modifiers = []string{"public", "private", "protected", "static", "async", "readonly", "override", "abstract", "get", "set", "declare"}

// closeIndex is the index in s where the bracket depth, starting at depth, drops to 0, or -1.
func closeIndex(s string, open, close rune, depth int) int {
	for i, c := range s {
		switch c {
		case open:
			depth++
		case close:
			depth--
		}
		if depth == 0 {
			return i
		}
	}
	return -1
}

// isMethod: a method has no word such as `function` in front: `name(a: T): R;` in an
// interface, `async name(a: T) {` in a class, or `name = async (a) => {` as a field. A call
// at the start of a line, `name(a);`, is not one.
func isMethod(trimmed, name string) bool {
	rest := trimmed
	modified := false
	for {
		rest = trimStart(strings.TrimLeft(rest, "*"))
		end := len(rest)
		if i := strings.IndexFunc(rest, notName); i >= 0 {
			end = i
		}
		word := rest[:end]
		if word != name && slices.Contains(modifiers, word) && strings.HasPrefix(rest[end:], " ") {
			rest = rest[end:]
			modified = true
		} else {
			break
		}
	}
	after, ok := strings.CutPrefix(rest, name)
	if !ok {
		return false
	}
	if firstIsNameChar(after) {
		return false
	}
	after = strings.TrimLeft(after, "?!")
	// A field that holds a function: `name = async (a) => {`, `name: Fn = (a) => {`.
	if declared, value, ok := strings.Cut(after, " = "); ok {
		declared = strings.TrimFunc(declared, unicode.IsSpace)
		value = trimStart(value)
		if (declared == "" || strings.HasPrefix(declared, ":")) && !strings.Contains(declared, "(") {
			return strings.Contains(value, "=>") || strings.HasPrefix(value, "function") || strings.HasPrefix(value, "async ")
		}
	}
	// Type parameters: `name<T>(`.
	if strings.HasPrefix(after, "<") {
		closeAt := closeIndex(after, '<', '>', 0)
		if closeAt < 0 {
			return false
		}
		after = after[closeAt+1:]
	}
	inside, ok := strings.CutPrefix(after, "(")
	if !ok {
		return false
	}
	if closeAt := closeIndex(inside, '(', ')', 1); closeAt >= 0 {
		// After the parameters: a return type or a body, not `;`, `.` or `,` as after a call.
		tail := trimStart(inside[closeAt+1:])
		return strings.HasPrefix(tail, ":") || strings.HasPrefix(tail, "{")
	}
	// The parameters go on below: a method when a modifier or a typed parameter says so.
	return modified || (strings.Contains(inside, ":") && !strings.Contains(inside, "{"))
}

// match is one line that `git grep -n` found.
type match struct {
	path string
	line int
	text string
}

// parse reads the matches of `git grep -n` as (path, 1-based line, text). With a revision,
// each line starts with `revision:`.
func parse(output string, revision *string) []match {
	var found []match
	for _, line := range model.SplitLines(output) {
		if revision != nil {
			rest, ok := strings.CutPrefix(line, *revision)
			if !ok {
				continue
			}
			if line, ok = strings.CutPrefix(rest, ":"); !ok {
				continue
			}
		}
		path, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		number, text, ok := strings.Cut(rest, ":")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(number)
		if err != nil || n < 0 {
			continue
		}
		found = append(found, match{path, n, text})
	}
	return found
}

func hasAnySuffix(s string, suffixes []string) bool {
	return slices.ContainsFunc(suffixes, func(t string) bool { return strings.HasSuffix(s, t) })
}

func hasAnyPrefix(s string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(t string) bool { return strings.HasPrefix(s, t) })
}

// extent gives the lines of a definition that starts at `index`: the comment above it, and
// down to where its brackets close, its statement ends, or (Python) its indented body ends.
// Returns the first and last index.
func extent(lines []string, index int) (int, int) {
	first := index
	for first > 0 && index-(first-1) <= maxComment {
		above := trimStart(lines[first-1])
		comment := hasAnyPrefix(above, []string{"///", "//", "/*", "*", "#[", "@", "#"})
		if !comment || above == "" {
			break
		}
		first--
	}
	start := lines[index]
	indent := func(line string) int { return len(line) - len(trimStart(line)) }
	lastAllowed := min(index+maxLines-1, len(lines)-1)
	// Python: `def name(...):` or `class Name:` and an indented body.
	if strings.HasSuffix(trimEnd(start), ":") && !strings.Contains(start, "{") {
		last := index
		for i := index + 1; i <= lastAllowed; i++ {
			line := lines[i]
			if strings.TrimFunc(line, unicode.IsSpace) == "" {
				continue
			}
			if indent(line) <= indent(start) {
				break
			}
			last = i
		}
		return first, last
	}
	continues := func(line string) bool {
		return hasAnySuffix(trimEnd(line), []string{"=", "(", ",", "<", "|", "&", "=>", "->", "extends", "implements", "where"})
	}
	nextContinues := func(i int) bool {
		if i+1 >= len(lines) {
			return false
		}
		next := trimStart(lines[i+1])
		return hasAnyPrefix(next, []string{"{", "|", "&", "=", ".", ")", "]", ">", "?", "where", "extends", "implements"})
	}
	depth := 0
	braces := false
	for i := index; i <= lastAllowed; i++ {
		line := lines[i]
		for _, c := range line {
			switch c {
			case '{':
				depth++
				braces = true
			case '(', '[':
				depth++
			case '}', ')', ']':
				depth--
			}
		}
		if depth > 0 {
			continue
		}
		closedBlock := braces
		statementEnd := strings.HasSuffix(trimEnd(line), ";")
		if closedBlock || statementEnd || (!continues(line) && !nextContinues(i)) {
			return first, i
		}
	}
	return first, lastAllowed
}

// git runs git in `top`: its output, or false when git grep found no match.
func git(top string, args ...string) (string, bool, error) {
	cmd := exec.Command("git", append([]string{"-C", top}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return "", false, fmt.Errorf("cannot run git: %s", err)
	}
	code := cmd.ProcessState.ExitCode()
	switch {
	case code == 0:
		return strings.ToValidUTF8(stdout.String(), "\uFFFD"), true, nil
	// git grep: no match.
	case code == 1 && stderr.Len() == 0:
		return "", false, nil
	default:
		return "", false, errors.New(strings.TrimFunc(strings.ToValidUTF8(stderr.String(), "\uFFFD"), unicode.IsSpace))
	}
}

func isTest(path string) bool {
	return slices.ContainsFunc([]string{".test.", ".spec.", "_test.", "/tests/", "/test/", "__tests__"},
		func(t string) bool { return strings.Contains(path, t) })
}

// found is a ranked match, sorted by its fields in order, false before true.
type found struct {
	kind    uint8
	far     bool
	outside bool
	test    bool
	path    string
	line    int
}

func boolCompare(a, b bool) int {
	switch {
	case a == b:
		return 0
	case !a:
		return -1
	default:
		return 1
	}
}

func compareFound(a, b found) int {
	return cmp.Or(cmp.Compare(a.kind, b.kind), boolCompare(a.far, b.far), boolCompare(a.outside, b.outside),
		boolCompare(a.test, b.test), strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line))
}

// Find gives the definitions of `name` in the working tree (revision nil) or in a commit,
// best first: types before functions before values, then the file `near` (the one the name
// was found in), then the files `inDiff` says are in the diff, and tests last.
func Find(top string, revision *string, name, near string, inDiff func(string) bool) ([]Definition, error) {
	if !IsName(name) {
		return nil, fmt.Errorf("%s is not a name", strconv.Quote(name))
	}
	// A fixed string is fast even in a large repository; `rank` then keeps the definitions.
	args := []string{"grep", "-n", "-I", "-w", "-F", "--no-color"}
	if revision == nil {
		// New files are the ones most likely looked up while reviewing.
		args = append(args, "--untracked")
	}
	args = append(args, "-e", name)
	if revision != nil {
		args = append(args, *revision)
	}
	output, _, err := git(top, args...)
	if err != nil {
		return nil, err
	}
	var all []found
	for _, m := range parse(output, revision) {
		kind, ok := rank(m.text, name)
		if !ok {
			continue
		}
		all = append(all, found{kind, m.path != near, !inDiff(m.path), isTest(m.path), m.path, m.line})
	}
	slices.SortFunc(all, compareFound)
	if len(all) > maxResults {
		all = all[:maxResults]
	}

	files := map[string][]string{}
	var definitions []Definition
	for _, f := range all {
		if _, ok := files[f.path]; !ok {
			var text string
			if revision != nil {
				text, _, err = git(top, "show", *revision+":"+f.path)
				if err != nil {
					return nil, err
				}
			} else if data, err := os.ReadFile(filepath.Join(top, f.path)); err == nil {
				text = strings.ToValidUTF8(string(data), "\uFFFD")
			}
			files[f.path] = slices.Collect(it.Map(slices.Values(model.SplitLines(text)), func(l string) string { return strings.ReplaceAll(l, "\t", "    ") }))
		}
		fileLines := files[f.path]
		if f.line == 0 || f.line > len(fileLines) {
			continue
		}
		first, last := extent(fileLines, f.line-1)
		definitions = append(definitions, Definition{Path: f.path, Line: f.line, First: first + 1, Lines: slices.Clone(fileLines[first : last+1])})
	}
	return definitions, nil
}
