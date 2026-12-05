package ui

import (
	"strings"
	"unicode"

	"github.com/clipperhouse/uax29/v2/graphemes"

	"github.com/clipperhouse/displaywidth"
)

// This file holds the screen model, after ratatui-core 0.1.2: colors, styles, cells, the cell
// buffer, and styled spans and lines.

// ColorKind tells which kind of Color a value is.
type ColorKind uint8

const (
	ColorReset ColorKind = iota
	ColorBlack
	ColorRed
	ColorGreen
	ColorYellow
	ColorBlue
	ColorMagenta
	ColorCyan
	ColorGray
	ColorDarkGray
	ColorLightRed
	ColorLightGreen
	ColorLightYellow
	ColorLightBlue
	ColorLightMagenta
	ColorLightCyan
	ColorWhite
	ColorIndexed
	ColorRgb
)

// Color is a terminal color. Index holds the ColorIndexed value; R, G, B the ColorRgb one. Colors
// compare with ==.
type Color struct {
	Kind    ColorKind
	Index   uint8
	R, G, B uint8
}

var (
	Reset    = Color{Kind: ColorReset}
	Black    = Color{Kind: ColorBlack}
	Red      = Color{Kind: ColorRed}
	Green    = Color{Kind: ColorGreen}
	Yellow   = Color{Kind: ColorYellow}
	Blue     = Color{Kind: ColorBlue}
	Magenta  = Color{Kind: ColorMagenta}
	Cyan     = Color{Kind: ColorCyan}
	DarkGray = Color{Kind: ColorDarkGray}
)

// Indexed returns a color of the 256-color palette.
func Indexed(i uint8) Color { return Color{Kind: ColorIndexed, Index: i} }

// RgbColor returns a 24-bit color.
func RgbColor(r, g, b uint8) Color { return Color{Kind: ColorRgb, R: r, G: g, B: b} }

// Modifier is a bit set of text attributes.
type Modifier uint16

const (
	Bold        Modifier = 0b0000_0000_0001
	Dim         Modifier = 0b0000_0000_0010
	Italic      Modifier = 0b0000_0000_0100
	Underlined  Modifier = 0b0000_0000_1000
	SlowBlink   Modifier = 0b0000_0001_0000
	RapidBlink  Modifier = 0b0000_0010_0000
	Reversed    Modifier = 0b0000_0100_0000
	Hidden      Modifier = 0b0000_1000_0000
	CrossedOut  Modifier = 0b0001_0000_0000
	allModifier Modifier = 0b0001_1111_1111
)

// Style is optional colors, and the modifiers it adds and removes. A nil color leaves the
// cell's color as it is.
type Style struct {
	Fg, Bg, Underline *Color
	AddModifier       Modifier
	SubModifier       Modifier
}

// WithFg returns s with the text color c.
func (s Style) WithFg(c Color) Style { s.Fg = &c; return s }

// WithBg returns s with the background color c.
func (s Style) WithBg(c Color) Style { s.Bg = &c; return s }

// Add returns s that adds m.
func (s Style) Add(m Modifier) Style {
	s.SubModifier &^= m
	s.AddModifier |= m
	return s
}

// Remove returns s that removes m.
func (s Style) Remove(m Modifier) Style {
	s.AddModifier &^= m
	s.SubModifier |= m
	return s
}

// Patch returns s with other on top: the other style's set values win.
func (s Style) Patch(other Style) Style {
	if other.Fg != nil {
		s.Fg = other.Fg
	}
	if other.Bg != nil {
		s.Bg = other.Bg
	}
	if other.Underline != nil {
		s.Underline = other.Underline
	}
	s.AddModifier &^= other.SubModifier
	s.AddModifier |= other.AddModifier
	s.SubModifier &^= other.AddModifier
	s.SubModifier |= other.SubModifier
	return s
}

// Rect is a rectangle of cells.
type Rect struct {
	X, Y, Width, Height uint16
}

// NewRect returns a rectangle, with its size clipped so it stays inside uint16 space.
func NewRect(x, y, w, h uint16) Rect {
	maxWidth := uint16(0xffff) - x
	maxHeight := uint16(0xffff) - y
	return Rect{X: x, Y: y, Width: min(w, maxWidth), Height: min(h, maxHeight)}
}

// Area is the cell count.
func (r Rect) Area() int { return int(r.Width) * int(r.Height) }

// Right is the first column past the rectangle (saturating).
func (r Rect) Right() uint16 { return satAdd16(r.X, r.Width) }

// Bottom is the first row past the rectangle (saturating).
func (r Rect) Bottom() uint16 { return satAdd16(r.Y, r.Height) }

// IsEmpty is true for a rectangle with no cells.
func (r Rect) IsEmpty() bool { return r.Width == 0 || r.Height == 0 }

// Contains is true when the cell is inside.
func (r Rect) Contains(x, y uint16) bool {
	return x >= r.X && x < r.Right() && y >= r.Y && y < r.Bottom()
}

// Intersection is the part of r inside o.
func (r Rect) Intersection(o Rect) Rect {
	x1 := max(r.X, o.X)
	y1 := max(r.Y, o.Y)
	x2 := min(r.Right(), o.Right())
	y2 := min(r.Bottom(), o.Bottom())
	return Rect{X: x1, Y: y1, Width: satSub16(x2, x1), Height: satSub16(y2, y1)}
}

func satAdd16(a, b uint16) uint16 {
	if s := uint32(a) + uint32(b); s <= 0xffff {
		return uint16(s)
	}
	return 0xffff
}

func satSub16(a, b uint16) uint16 { return max(a, b) - b }

// Cell is one cell of the buffer. A cell with no symbol shows " ".
type Cell struct {
	symbol    string
	hasSymbol bool
	Fg, Bg    Color
	Underline Color
	Modifier  Modifier
}

// Symbol is the text the cell shows.
func (c *Cell) Symbol() string {
	if !c.hasSymbol {
		return " "
	}
	return c.symbol
}

// SetSymbol replaces the cell's text.
func (c *Cell) SetSymbol(s string) *Cell {
	c.symbol = s
	c.hasSymbol = true
	return c
}

// SetChar replaces the cell's text with one character.
func (c *Cell) SetChar(r rune) *Cell { return c.SetSymbol(string(r)) }

// SetFg sets the text color.
func (c *Cell) SetFg(color Color) *Cell { c.Fg = color; return c }

// SetBg sets the background color.
func (c *Cell) SetBg(color Color) *Cell { c.Bg = color; return c }

// SetStyle applies a style: its set colors, and its modifiers added and removed.
func (c *Cell) SetStyle(s Style) *Cell {
	if s.Fg != nil {
		c.Fg = *s.Fg
	}
	if s.Bg != nil {
		c.Bg = *s.Bg
	}
	if s.Underline != nil {
		c.Underline = *s.Underline
	}
	c.Modifier |= s.AddModifier
	c.Modifier &^= s.SubModifier
	return c
}

// Reset makes the cell empty.
func (c *Cell) Reset() { *c = Cell{} }

func (c *Cell) equal(o *Cell) bool {
	return c.Symbol() == o.Symbol() && c.Underline == o.Underline &&
		c.Fg == o.Fg && c.Bg == o.Bg && c.Modifier == o.Modifier
}

// cellWidth is the columns a symbol fills.
func cellWidth(s string) int {
	if len(s) == 1 {
		return 1
	}
	w := displaywidth.String(s) + strings.Count(s, "\uFF9E") + strings.Count(s, "\uFF9F")
	return min(w, 0xffff)
}

// Buffer is the cells of an area, row by row.
type Buffer struct {
	Area    Rect
	Content []Cell
}

// NewBuffer returns a buffer of empty cells.
func NewBuffer(area Rect) *Buffer {
	return &Buffer{Area: area, Content: make([]Cell, area.Area())}
}

func (b *Buffer) indexOf(x, y uint16) (int, bool) {
	if !b.Area.Contains(x, y) {
		return 0, false
	}
	return int(y-b.Area.Y)*int(b.Area.Width) + int(x-b.Area.X), true
}

// Cell returns the cell at (x, y), or nil outside the buffer.
func (b *Buffer) Cell(x, y uint16) *Cell {
	i, ok := b.indexOf(x, y)
	if !ok {
		return nil
	}
	return &b.Content[i]
}

// At returns the cell at (x, y). It panics outside the buffer.
func (b *Buffer) At(x, y uint16) *Cell {
	i, ok := b.indexOf(x, y)
	if !ok {
		panic("index outside of buffer")
	}
	return &b.Content[i]
}

func containsControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// splitGraphemes splits text into the user-perceived characters that fill one cell each,
// keeping an Indic consonant cluster (स्ते) in one cell.
func splitGraphemes(s string) []string {
	var out []string
	g := graphemes.FromString(s)
	for g.Next() {
		out = append(out, g.Value())
	}
	return out
}

// SetStringn writes graphemes from x while they fit in maxWidth
// columns and inside the buffer. Returns the column after the last one written.
func (b *Buffer) SetStringn(x, y uint16, s string, maxWidth int, style Style) (uint16, uint16) {
	mw := uint16(0xffff)
	if maxWidth >= 0 && maxWidth < 0xffff {
		mw = uint16(maxWidth)
	}
	remaining := min(satSub16(b.Area.Right(), x), mw)
	for _, symbol := range splitGraphemes(s) {
		if containsControl(symbol) {
			continue
		}
		w := cellWidth(symbol)
		if w == 0 {
			continue
		}
		if int(remaining) < w {
			break
		}
		remaining -= uint16(w)
		b.At(x, y).SetSymbol(symbol).SetStyle(style)
		next := int(x) + w
		x++
		for int(x) < next {
			b.At(x, y).Reset()
			x++
		}
	}
	return x, y
}

// SetLine writes the spans of a line from (x, y), in at most maxWidth columns.
func (b *Buffer) SetLine(x, y uint16, line Line, maxWidth uint16) (uint16, uint16) {
	remaining := maxWidth
	for _, span := range line.Spans {
		if remaining == 0 {
			break
		}
		px, _ := b.SetStringn(x, y, span.Content, int(remaining), line.Style.Patch(span.Style))
		w := satSub16(px, x)
		x = px
		remaining = satSub16(remaining, w)
	}
	return x, y
}

// SetStyle applies style to every cell of area.
func (b *Buffer) SetStyle(area Rect, style Style) {
	area = b.Area.Intersection(area)
	for y := area.Y; y < area.Bottom(); y++ {
		for x := area.X; x < area.Right(); x++ {
			b.At(x, y).SetStyle(style)
		}
	}
}

// Resize gives the buffer a new area. Cells past the old content are empty.
func (b *Buffer) Resize(area Rect) {
	n := area.Area()
	if len(b.Content) > n {
		b.Content = b.Content[:n]
	} else {
		b.Content = append(b.Content, make([]Cell, n-len(b.Content))...)
	}
	b.Area = area
}

// Reset empties every cell.
func (b *Buffer) Reset() {
	clear(b.Content)
}

// Span is text in one style.
type Span struct {
	Content string
	Style   Style
}

// Raw returns a span with no style.
func Raw(text string) Span { return Span{Content: text} }

// Styled returns a span of text in style.
func Styled(text string, style Style) Span { return Span{Content: text, Style: style} }

// Line is spans, with a style under them all.
type Line struct {
	Spans []Span
	Style Style
}

// LineFrom returns a line of spans.
func LineFrom(spans ...Span) Line { return Line{Spans: spans} }

// LineStyled returns a line of text in style: the style is the line's, and the spans are raw.
func LineStyled(text string, style Style) Line {
	return Line{Spans: lineSpans(text), Style: style}
}

// lineSpans gives one raw span per line of text, so newlines are dropped and the lines are
// drawn one after another.
func lineSpans(text string) []Span {
	var spans []Span
	for _, piece := range splitLines(text) {
		spans = append(spans, Raw(piece))
	}
	return spans
}

// splitLines splits s at each "\n" and drops one "\r" before it. A final "\n" gives no empty
// line.
func splitLines(s string) []string {
	var out []string
	for line := range strings.Lines(s) {
		out = append(out, strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"))
	}
	return out
}
