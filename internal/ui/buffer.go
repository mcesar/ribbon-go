package ui

import (
	"image/color"
	"strings"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/displaywidth"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

// This file holds the screen model: ultraviolet cells, styles that patch them as ratatui's
// do (a style sets only the colors and attributes it names), and styled spans and lines.

// Color is a terminal color.
type Color = color.Color

// The named colors are palette indexes, as ratatui writes them.
var (
	Black    Color = ansi.IndexedColor(0)
	Red      Color = ansi.IndexedColor(1)
	Green    Color = ansi.IndexedColor(2)
	Yellow   Color = ansi.IndexedColor(3)
	Blue     Color = ansi.IndexedColor(4)
	Magenta  Color = ansi.IndexedColor(5)
	Cyan     Color = ansi.IndexedColor(6)
	DarkGray Color = ansi.IndexedColor(8)
)

// Reset is the terminal's default color. In a style it differs from nil, which keeps the
// cell's color.
var Reset Color = defaultColor{}

type defaultColor struct{}

func (defaultColor) RGBA() (r, g, b, a uint32) { return 0, 0, 0, 0 }

// cellColor is a style color as a cell holds it: nil for the default.
func cellColor(c Color) Color {
	if c == Reset {
		return nil
	}
	return c
}

// Indexed returns a color of the 256-color palette.
func Indexed(i uint8) Color { return ansi.IndexedColor(i) }

// RgbColor returns a 24-bit color.
func RgbColor(r, g, b uint8) Color { return color.RGBA{r, g, b, 0xff} }

// Text attributes, as ultraviolet's bits.
const (
	Bold     = uv.AttrBold
	Italic   = uv.AttrItalic
	Reversed = uv.AttrReverse
)

// Style is optional colors, and the attributes it adds and removes. A nil color leaves the
// cell's color as it is.
type Style struct {
	Fg, Bg   Color
	add, sub uint8
}

// WithFg returns s with the text color c.
func (s Style) WithFg(c Color) Style { s.Fg = c; return s }

// WithBg returns s with the background color c.
func (s Style) WithBg(c Color) Style { s.Bg = c; return s }

// Add returns s that adds the attributes a.
func (s Style) Add(a uint8) Style {
	s.sub &^= a
	s.add |= a
	return s
}

// Remove returns s that removes the attributes a.
func (s Style) Remove(a uint8) Style {
	s.add &^= a
	s.sub |= a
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
	return s.Remove(other.sub).Add(other.add)
}

// apply puts the style on a cell: its set colors, and its attributes added and removed.
func (s Style) apply(c *uv.Cell) {
	if s.Fg != nil {
		c.Style.Fg = cellColor(s.Fg)
	}
	if s.Bg != nil {
		c.Style.Bg = cellColor(s.Bg)
	}
	c.Style.Attrs = c.Style.Attrs&^s.sub | s.add
}

// put writes a symbol in the style on a cell.
func put(c *uv.Cell, symbol string, s Style) {
	c.Content, c.Width = symbol, cellWidth(symbol)
	s.apply(c)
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
	Content []uv.Cell
}

// NewBuffer returns a buffer of empty cells.
func NewBuffer(area Rect) *Buffer {
	b := &Buffer{}
	b.Resize(area)
	return b
}

func (b *Buffer) indexOf(x, y uint16) (int, bool) {
	if !b.Area.Contains(x, y) {
		return 0, false
	}
	return int(y-b.Area.Y)*int(b.Area.Width) + int(x-b.Area.X), true
}

// Cell returns the cell at (x, y), or nil outside the buffer.
func (b *Buffer) Cell(x, y uint16) *uv.Cell {
	i, ok := b.indexOf(x, y)
	if !ok {
		return nil
	}
	return &b.Content[i]
}

// At returns the cell at (x, y). It panics outside the buffer.
func (b *Buffer) At(x, y uint16) *uv.Cell {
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
		put(b.At(x, y), symbol, style)
		next := int(x) + w
		x++
		for int(x) < next {
			*b.At(x, y) = uv.EmptyCell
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
			style.apply(b.At(x, y))
		}
	}
}

// Resize gives the buffer a new area of empty cells.
func (b *Buffer) Resize(area Rect) {
	b.Content = make([]uv.Cell, area.Area())
	b.Area = area
	b.Reset()
}

// Reset empties every cell.
func (b *Buffer) Reset() {
	for i := range b.Content {
		b.Content[i] = uv.EmptyCell
	}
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
