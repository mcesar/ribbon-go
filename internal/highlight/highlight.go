// Package highlight gives syntax colors.
//
// The default `terminal` theme colors code with the terminal's own ANSI palette, so it follows
// the terminal's color scheme. Any syntect theme name gives that theme's RGB colors instead.
//
// It finds a file's syntax by extension, then file name, then first line, and colors with
// ribbon/syntect and bat's syntax set and themes.
package highlight

import (
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"ribbon/internal/edits"
	"ribbon/syntect"
)

// Rgb is a color as red, green and blue.
type Rgb = syntect.Color

// PaintKind tells which kind of Paint a value is.
type PaintKind uint8

const (
	// PaintPlain is the terminal default color.
	PaintPlain PaintKind = iota
	// PaintComment is for comments: dimmed and italic.
	PaintComment
	// PaintAnsi is an ANSI palette color, 1 to 7, in Paint.Ansi.
	PaintAnsi
	// PaintRgb is a theme color, in Paint.Rgb.
	PaintRgb
)

// Paint tells how one piece of text is drawn. Values compare with ==.
type Paint struct {
	Kind PaintKind
	Ansi uint8
	Rgb  Rgb
}

// Plain is the terminal default color.
var Plain = Paint{Kind: PaintPlain}

// Comment is the paint for comments.
var Comment = Paint{Kind: PaintComment}

// Ansi returns the paint for an ANSI palette color, 1 to 7.
func Ansi(index uint8) Paint { return Paint{Kind: PaintAnsi, Ansi: index} }

// RgbPaint returns the paint for a theme color.
func RgbPaint(c Rgb) Paint { return Paint{Kind: PaintRgb, Rgb: c} }

// Token is one colored piece of a line.
type Token struct {
	Paint Paint
	Text  string
}

// Tokens are the colored pieces of one line, in order, covering the line's original text.
type Tokens []Token

const maxHighlightLines = 30_000

// DefaultTheme is the theme that uses the terminal's palette.
const DefaultTheme = "terminal"

// Category markers for the terminal theme, carried in the red channel: 0 plain, 1 to 7 an ANSI
// palette color, 8 a comment.
const (
	plainMarker   uint8 = 0
	redMarker     uint8 = 1
	yellowMarker  uint8 = 3
	blueMarker    uint8 = 4
	magentaMarker uint8 = 5
	commentMarker uint8 = 8
)

func terminalTheme() *syntect.Theme {
	item := func(sel string, marker uint8) syntect.ThemeItem {
		return syntect.ThemeItem{Selectors: sel, Foreground: &Rgb{marker, 0, 0}}
	}
	return syntect.NewTheme("terminal", &Rgb{plainMarker, 0, 0}, nil,
		[]syntect.ThemeItem{
			item("keyword, storage, variable.language, entity.name.tag", redMarker),
			item("entity.name.type, support.type, support.class, entity.name.class, entity.other.inherited-class, entity.other.attribute-name, storage.type.primitive", yellowMarker),
			item("constant, variable.other.constant, support.constant, string, meta.attribute-with-value string", blueMarker),
			item("entity.name.function, support.function, variable.function, meta.function-call.generic", magentaMarker),
			item("comment, punctuation.definition.comment", commentMarker),
		})
}

// fileName is the last element of p, or "" when p ends in "." or ".." or has none.
func fileName(p string) string {
	name := path.Base(p)
	if name == "." || name == ".." || name == "/" {
		return ""
	}
	return name
}

// extension is the text after the last dot of the file name, without the dot. A name whose
// only dot is its first character, such as ".bashrc", has none.
func extension(p string) string {
	name := fileName(p)
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return ""
	}
	return name[i+1:]
}

// Highlighter colors code with one theme.
type Highlighter struct {
	theme    *syntect.Theme
	terminal bool
	// markers is the category theme, also used to find comments whatever theme draws the
	// screen.
	markers *syntect.Theme
}

// New loads the named theme.
func New(themeName string) (*Highlighter, error) {
	syntect.FindSyntaxPlainText()
	if themeName == DefaultTheme {
		return &Highlighter{theme: terminalTheme(), terminal: true, markers: terminalTheme()}, nil
	}
	themes := syntect.DefaultThemes()
	theme, ok := themes[themeName]
	if !ok {
		names := slices.Sorted(maps.Keys(themes))
		return nil, fmt.Errorf("unknown theme %s; available: terminal, %s", strconv.Quote(themeName), strings.Join(names, ", "))
	}
	return &Highlighter{theme: theme, markers: terminalTheme()}, nil
}

// Colors returns the theme's own background and text colors (RGB themes only).
func (h *Highlighter) Colors() (background, foreground Rgb, ok bool) {
	if h.terminal {
		return Rgb{}, Rgb{}, false
	}
	rgb := func(c *Rgb, fallback Rgb) Rgb {
		if c != nil {
			return *c
		}
		return fallback
	}
	return rgb(h.theme.Background, Rgb{30, 30, 30}), rgb(h.theme.Foreground, Rgb{220, 220, 220}), true
}

func (h *Highlighter) syntaxFor(p string, lines []string) *syntect.Syntax {
	if s := syntect.FindSyntaxByExtension(extension(p)); s != nil {
		return s
	}
	if s := syntect.FindSyntaxByExtension(fileName(p)); s != nil {
		return s
	}
	if len(lines) > 0 {
		if s := syntect.FindSyntaxByFirstLine(lines[0]); s != nil {
			return s
		}
	}
	return syntect.FindSyntaxPlainText()
}

func (h *Highlighter) paint(color Rgb) Paint {
	if !h.terminal {
		return RgbPaint(color)
	}
	switch r := color[0]; {
	case r == commentMarker:
		return Comment
	case 1 <= r && r <= 7:
		return Ansi(r)
	default:
		return Plain
	}
}

// CommentRanges returns the byte ranges of comments in each line, for `--ignore-comments`.
// Only the lines marked in `wanted` are parsed; each run of them starts from a fresh parse
// state, and the other lines get no ranges. Parsing whole files is slow (seconds for a large
// TypeScript file).
func (h *Highlighter) CommentRanges(p string, lines []string, wanted []bool) [][]edits.Range {
	all := make([][]edits.Range, len(lines))
	if len(lines) > maxHighlightLines {
		return all
	}
	s := h.syntaxFor(p, lines)
	var state *syntect.HighlightLines
	for index, line := range lines {
		if index >= len(wanted) || !wanted[index] {
			state = nil
			continue
		}
		if state == nil {
			var ok bool
			if state, ok = syntect.NewHighlightLines(s, h.markers); !ok {
				return all
			}
		}
		ranges := &all[index]
		offset := 0
		pieces, _ := state.HighlightLine(line)
		for _, pc := range pieces {
			end := offset + len(pc.Text)
			if pc.Foreground[0] == commentMarker {
				if n := len(*ranges); n > 0 && (*ranges)[n-1].End == offset {
					(*ranges)[n-1].End = end
				} else {
					*ranges = append(*ranges, edits.Range{Start: offset, End: end})
				}
			}
			offset = end
		}
	}
	return all
}

// Highlight colors every line of a file.
func (h *Highlighter) Highlight(p string, lines []string) []Tokens {
	plain := func(line string) Tokens { return Tokens{{Plain, line}} }
	out := make([]Tokens, len(lines))
	// RIBBON_NO_SYNTAX draws code without syntax colors, so screen tests can compare the rest.
	_, noSyntax := os.LookupEnv("RIBBON_NO_SYNTAX")
	if len(lines) > maxHighlightLines || noSyntax {
		for i, line := range lines {
			out[i] = plain(line)
		}
		return out
	}
	s := h.syntaxFor(p, lines)
	state, ok := syntect.NewHighlightLines(s, h.theme)
	for i, line := range lines {
		if !ok {
			out[i] = plain(line)
			continue
		}
		pieces, err := state.HighlightLine(line)
		if err != nil {
			out[i] = plain(line)
			continue
		}
		tokens := make(Tokens, 0, len(pieces))
		for _, pc := range pieces {
			tokens = append(tokens, Token{h.paint(pc.Foreground), pc.Text})
		}
		out[i] = tokens
	}
	return out
}
