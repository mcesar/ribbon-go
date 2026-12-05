// Package syntect colors code with Sublime Text syntaxes and TextMate themes: bat's syntax set
// (syntaxes.json, grammars.json.gz), the default themes (themes.json), the parser, and the
// scope-matching rules that give each piece of text its foreground. It is a port of the Rust
// syntect crate.
package syntect

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/dlclark/regexp2/v2"
)

// Color is a color as red, green and blue.
type Color [3]uint8

// scope is a TextMate scope split into its atoms, such as ["keyword", "control"].
type scope []string

func parseScope(name string) scope {
	return strings.Split(name, ".")
}

// isPrefixOf: every atom of s starts other, in order.
func (s scope) isPrefixOf(other scope) bool {
	return len(s) <= len(other) && slices.Equal(s, other[:len(s)])
}

// atomLenBits is the bits each stack level shifts the match score by.
const atomLenBits = 3

// stackMatch scores a selector path against a stack: the path's scopes must be prefixes of
// stack scopes, in order.
func stackMatch(path []scope, stack []scope) (float64, bool) {
	index := 0
	score := 0.0
	for i, s := range stack {
		sel := path[index]
		if sel.isPrefixOf(s) {
			score += float64(len(sel)) * math.Ldexp(1, atomLenBits*i)
			index++
			if index >= len(path) {
				return score, true
			}
		}
	}
	return 0, false
}

// selector is a scope path and paths to exclude.
type selector struct {
	path     []scope
	excludes [][]scope
}

func (s selector) match(stack []scope) (float64, bool) {
	for _, exclude := range s.excludes {
		if len(exclude) == 0 {
			return 0, false
		}
		if _, ok := stackMatch(exclude, stack); ok {
			return 0, false
		}
	}
	if len(s.path) == 0 {
		return 1, true
	}
	return stackMatch(s.path, stack)
}

func parseStack(text string) []scope {
	var out []scope
	for name := range strings.FieldsSeq(text) {
		out = append(out, parseScope(name))
	}
	return out
}

// parseSelectors reads selectors apart by commas or pipes,
// each one a path followed by " -" and paths to exclude.
func parseSelectors(text string) []selector {
	var out []selector
	parts := strings.SplitSeq(strings.ReplaceAll(text, "|", ","), ",")
	for part := range parts {
		pieces := strings.Split(part, " -")
		sel := selector{path: parseStack(pieces[0])}
		for _, exclude := range pieces[1:] {
			sel.excludes = append(sel.excludes, parseStack(exclude))
		}
		out = append(out, sel)
	}
	return out
}

// themeItem is one theme rule: selectors and the foreground they set, if any.
type themeItem struct {
	selectors  []selector
	foreground *Color
}

// Theme is a syntect theme reduced to the default colors and the foreground rules.
type Theme struct {
	Name       string
	Foreground *Color
	Background *Color
	items      []themeItem

	singles []singleSelector
	multis  []multiSelector

	// colors caches the foreground of each scope stack, by the stack's scope names.
	mu     sync.Mutex
	colors map[string]Color
}

// ThemeItem is one rule of a theme made with NewTheme: selectors in TextMate syntax, such
// as "keyword, string - string.quoted", and the foreground they set.
type ThemeItem struct {
	Selectors  string
	Foreground *Color
}

// NewTheme makes a theme from rules.
func NewTheme(name string, foreground, background *Color, items []ThemeItem) *Theme {
	t := &Theme{Name: name, Foreground: foreground, Background: background}
	for _, item := range items {
		t.items = append(t.items, themeItem{selectors: parseSelectors(item.Selectors), foreground: item.Foreground})
	}
	t.prepare()
	return t
}

type singleSelector struct {
	scope      scope
	foreground *Color
}

type multiSelector struct {
	selector   selector
	foreground *Color
}

// prepare splits the selectors: single-scope selectors are
// checked per stack level, deepest first; the others are matched against the whole stack.
func (t *Theme) prepare() {
	for _, item := range t.items {
		for _, sel := range item.selectors {
			if len(sel.path) == 1 && len(sel.excludes) == 0 {
				t.singles = append(t.singles, singleSelector{sel.path[0], item.foreground})
			} else {
				t.multis = append(t.multis, multiSelector{sel, item.foreground})
			}
		}
	}
	slices.SortStableFunc(t.singles, func(a, b singleSelector) int { return cmp.Compare(len(b.scope), len(a.scope)) })
}

// foregroundFor is the foreground of the best-scoring rule for a scope stack.
func (t *Theme) foregroundFor(stack []scope) Color {
	color := t.defaultForeground()
	score := -1.0
	apply := func(fg *Color, s float64) {
		if s > score && fg != nil {
			score = s
			color = *fg
		}
	}
	for i := range stack {
		last := stack[i]
		for _, single := range t.singles {
			if single.scope.isPrefixOf(last) {
				apply(single.foreground, float64(len(single.scope))*math.Ldexp(1, atomLenBits*i))
			}
		}
	}
	for _, multi := range t.multis {
		if s, ok := multi.selector.match(stack); ok {
			apply(multi.foreground, s)
		}
	}
	return color
}

//go:embed themes.json
var themesJSON []byte

//go:embed syntaxes.json
var syntaxesJSON []byte

type jsonSelector struct {
	Path     []string   `json:"path"`
	Excludes [][]string `json:"excludes"`
}

type jsonTheme struct {
	Name       string  `json:"name"`
	Foreground *[3]int `json:"foreground"`
	Background *[3]int `json:"background"`
	Items      []struct {
		Selectors  []jsonSelector `json:"selectors"`
		Foreground *[3]int        `json:"foreground"`
	} `json:"items"`
}

func optColor(c *[3]int) *Color {
	if c == nil {
		return nil
	}
	return &Color{uint8(c[0]), uint8(c[1]), uint8(c[2])}
}

func toStack(names []string) []scope {
	out := make([]scope, 0, len(names))
	for _, n := range names {
		out = append(out, parseScope(n))
	}
	return out
}

// DefaultThemes are the built-in themes, by name.
func DefaultThemes() map[string]*Theme {
	var list []jsonTheme
	if err := json.Unmarshal(themesJSON, &list); err != nil {
		panic(err)
	}
	out := map[string]*Theme{}
	for _, jt := range list {
		t := &Theme{Name: jt.Name, Foreground: optColor(jt.Foreground), Background: optColor(jt.Background)}
		for _, ji := range jt.Items {
			item := themeItem{foreground: optColor(ji.Foreground)}
			for _, js := range ji.Selectors {
				sel := selector{path: toStack(js.Path)}
				for _, e := range js.Excludes {
					sel.excludes = append(sel.excludes, toStack(e))
				}
				item.selectors = append(item.selectors, sel)
			}
			t.items = append(t.items, item)
		}
		t.prepare()
		out[jt.Name] = t
	}
	return out
}

// Syntax is one entry of bat's syntax set.
type Syntax struct {
	Name       string   `json:"name"`
	Scope      string   `json:"scope"`
	Extensions []string `json:"extensions"`
	FirstLine  *string  `json:"first_line"`

	firstLine *regexp2.Regexp
	// index is the syntax's position in the syntax set, which grammars.json.gz shares.
	index int
}

// syntaxes loads bat's syntax list, in syntax set order.
var syntaxes = sync.OnceValue(func() []*Syntax {
	var list []*Syntax
	if err := json.Unmarshal(syntaxesJSON, &list); err != nil {
		panic(err)
	}
	for i, s := range list {
		s.index = i
		if s.FirstLine != nil {
			if re, err := compileOnig(*s.FirstLine); err == nil {
				s.firstLine = re
			}
		}
	}
	return list
})

// FindSyntaxByExtension is the last syntax that lists the
// extension, ignoring ASCII case.
func FindSyntaxByExtension(extension string) *Syntax {
	list := syntaxes()
	for _, l := range slices.Backward(list) {
		for _, e := range l.Extensions {
			if asciiOnlyFold(e, extension) {
				return l
			}
		}
	}
	return nil
}

// asciiOnlyFold reports whether a and b are equal when ASCII letters are folded. Unlike
// strings.EqualFold, it leaves other letters as they are.
func asciiOnlyFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// FindSyntaxByFirstLine is the last syntax whose first
// line pattern matches.
func FindSyntaxByFirstLine(line string) *Syntax {
	line = strings.TrimPrefix(line, "\ufeff")
	list := syntaxes()
	for _, l := range slices.Backward(list) {
		if re := l.firstLine; re != nil {
			if ok, err := re.MatchString(line); err == nil && ok {
				return l
			}
		}
	}
	return nil
}

// FindSyntaxPlainText is the Plain Text syntax.
func FindSyntaxPlainText() *Syntax {
	for _, s := range syntaxes() {
		if s.Name == "Plain Text" {
			return s
		}
	}
	panic("All syntax sets ought to have a plain text syntax")
}
