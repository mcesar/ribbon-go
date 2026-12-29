// Package highlight gives syntax colors, with chroma.
//
// The default `terminal` theme colors code with the terminal's own ANSI palette, so it follows
// the terminal's color scheme. Any chroma style name gives that style's RGB colors instead.
//
// It finds a file's lexer by its name, then by its first lines.
package highlight

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"

	"ribbon/internal/edits"
)

// Rgb is a color as red, green and blue.
type Rgb [3]uint8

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

// Token is one colored piece of a line.
type Token struct {
	Paint Paint
	Text  string
}

// Tokens are the colored pieces of one line, in order, covering the line's original text.
type Tokens []Token

// Files past these sizes are drawn without syntax colors, as bat does: the lexers backtrack,
// and data files such as minified JSON or fixtures would keep the CPU busy for seconds.
const (
	maxHighlightLines = 30_000
	maxHighlightBytes = 1 << 20
	maxLineBytes      = 4096
)

// tooBig is true for a file too large to color.
func tooBig(lines []string) bool {
	if len(lines) > maxHighlightLines {
		return true
	}
	total := 0
	for _, line := range lines {
		if len(line) > maxLineBytes {
			return true
		}
		total += len(line)
	}
	return total > maxHighlightBytes
}

// DefaultTheme is the theme that uses the terminal's palette.
const DefaultTheme = "terminal"

// ANSI palette colors of the terminal theme.
const (
	red     uint8 = 1
	yellow  uint8 = 3
	blue    uint8 = 4
	magenta uint8 = 5
)

// terminalPaint is the terminal theme's paint for a token type.
func terminalPaint(t chroma.TokenType) Paint {
	switch {
	case isComment(t):
		return Comment
	case t == chroma.KeywordType, t == chroma.NameClass, t == chroma.NameException, t == chroma.NameAttribute,
		t == chroma.NameBuiltin:
		return Ansi(yellow)
	case t == chroma.KeywordConstant, t == chroma.NameConstant, t.InCategory(chroma.Literal):
		return Ansi(blue)
	case t.InCategory(chroma.Keyword), t == chroma.NameTag, t == chroma.NameBuiltinPseudo, t.InSubCategory(chroma.CommentPreproc):
		return Ansi(red)
	case t.InSubCategory(chroma.NameFunction), t == chroma.NameDecorator:
		return Ansi(magenta)
	}
	return Plain
}

func isComment(t chroma.TokenType) bool {
	return t.InCategory(chroma.Comment) && !t.InSubCategory(chroma.CommentPreproc)
}

// Highlighter colors code with one theme.
type Highlighter struct {
	// style is nil for the terminal theme.
	style *chroma.Style
}

// New loads the named theme.
func New(themeName string) (*Highlighter, error) {
	if themeName == DefaultTheme {
		return &Highlighter{}, nil
	}
	style, ok := styles.Registry[strings.ToLower(themeName)]
	if !ok {
		return nil, fmt.Errorf("unknown theme %s; available: terminal, %s", strconv.Quote(themeName), strings.Join(styles.Names(), ", "))
	}
	return &Highlighter{style: style}, nil
}

func rgb(c chroma.Colour, fallback Rgb) Rgb {
	if !c.IsSet() {
		return fallback
	}
	return Rgb{c.Red(), c.Green(), c.Blue()}
}

// Colors returns the theme's own background and text colors (RGB themes only).
func (h *Highlighter) Colors() (background, foreground Rgb, ok bool) {
	if h.style == nil {
		return Rgb{}, Rgb{}, false
	}
	b := h.style.Get(chroma.Background)
	return rgb(b.Background, Rgb{30, 30, 30}), rgb(b.Colour, Rgb{220, 220, 220}), true
}

func (h *Highlighter) paint(t chroma.TokenType) Paint {
	if h.style == nil {
		return terminalPaint(t)
	}
	fg := rgb(h.style.Get(chroma.Background).Colour, Rgb{220, 220, 220})
	return Paint{Kind: PaintRgb, Rgb: rgb(h.style.Get(t).Colour, fg)}
}

// lexerFor finds the lexer by file name, then by a `#!` line, then by the first lines.
// chroma tries every lexer's file name patterns, so each name is looked up once: both sides
// of a file share it.
var (
	matchedMu sync.Mutex
	matched   = map[string]chroma.Lexer{}
)

func matchName(path string) chroma.Lexer {
	matchedMu.Lock()
	defer matchedMu.Unlock()
	lexer, ok := matched[path]
	if !ok {
		lexer = lexers.Match(path)
		matched[path] = lexer
	}
	return lexer
}

func lexerFor(path string, lines []string) chroma.Lexer {
	lexer := matchName(path)
	if lexer == nil && len(lines) > 0 && strings.HasPrefix(lines[0], "#!") {
		args := strings.Fields(lines[0][2:])
		if len(args) > 1 && filepath.Base(args[0]) == "env" {
			args = args[1:]
		}
		if len(args) > 0 {
			name := filepath.Base(args[0])
			if name == "node" {
				name = "javascript"
			}
			lexer = cmp.Or(lexers.Get(name), lexers.Get(strings.TrimRight(name, "0123456789.")))
		}
	}
	if lexer == nil {
		lexer = lexers.Analyse(strings.Join(lines[:min(len(lines), 20)], "\n"))
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	return chroma.Coalesce(lexer)
}

// tokenise splits lines into chroma tokens, line by line, or false when the tokens do not
// cover the lines' text.
func tokenise(lexer chroma.Lexer, lines []string) ([][]chroma.Token, bool) {
	it, err := lexer.Tokenise(nil, strings.Join(lines, "\n")+"\n")
	if err != nil {
		return nil, false
	}
	out := make([][]chroma.Token, len(lines))
	i := 0
	rust := lexer.Config().Name == "Rust"
	for tok := it(); tok != chroma.EOF; tok = it() {
		// Chroma calls Rust's doc comments strings.
		if rust && tok.Type == chroma.LiteralStringDoc {
			tok.Type = chroma.Comment
		}
		for part := range strings.SplitAfterSeq(tok.Value, "\n") {
			text := strings.TrimSuffix(part, "\n")
			if text != "" && i < len(lines) {
				out[i] = append(out[i], chroma.Token{Type: tok.Type, Value: text})
			}
			if text != part {
				i++
			}
		}
	}
	for n, line := range lines {
		var b strings.Builder
		for _, tok := range out[n] {
			b.WriteString(tok.Value)
		}
		if b.String() != line {
			return nil, false
		}
	}
	return out, true
}

// CommentRanges returns the byte ranges of comments in each line, for `--ignore-comments`.
// Only the lines marked in `wanted` are parsed; each run of them is parsed on its own, and the
// other lines get no ranges.
func (h *Highlighter) CommentRanges(path string, lines []string, wanted []bool) [][]edits.Range {
	all := make([][]edits.Range, len(lines))
	if tooBig(lines) {
		return all
	}
	lexer := lexerFor(path, lines)
	for start := 0; start < len(lines); {
		if start >= len(wanted) || !wanted[start] {
			start++
			continue
		}
		end := start
		for end < len(lines) && end < len(wanted) && wanted[end] {
			end++
		}
		run, ok := tokenise(lexer, lines[start:end])
		for i, toks := range run {
			if !ok {
				break
			}
			offset := 0
			for _, tok := range toks {
				next := offset + len(tok.Value)
				ranges := &all[start+i]
				switch n := len(*ranges); {
				case !isComment(tok.Type):
				case n > 0 && (*ranges)[n-1].End == offset:
					(*ranges)[n-1].End = next
				default:
					*ranges = append(*ranges, edits.Range{Start: offset, End: next})
				}
				offset = next
			}
		}
		start = end
	}
	return all
}

// Highlight colors every line of a file.
func (h *Highlighter) Highlight(path string, lines []string) []Tokens {
	out := make([]Tokens, len(lines))
	// RIBBON_NO_SYNTAX draws code without syntax colors, so screen tests can compare the rest.
	_, noSyntax := os.LookupEnv("RIBBON_NO_SYNTAX")
	var toks [][]chroma.Token
	ok := false
	if !tooBig(lines) && !noSyntax {
		toks, ok = tokenise(lexerFor(path, lines), lines)
	}
	for i, line := range lines {
		if !ok {
			out[i] = Tokens{{Plain, line}}
			continue
		}
		for _, tok := range toks[i] {
			out[i] = append(out[i], Token{h.paint(tok.Type), tok.Value})
		}
		if out[i] == nil {
			out[i] = Tokens{}
		}
	}
	return out
}
