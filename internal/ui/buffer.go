package ui

import (
	"image/color"
	"slices"
	"strings"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/displaywidth"
	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/samber/lo/it"
)

// This file holds the screen model: ultraviolet cells, styles that patch them as ratatui's
// do (a style sets only the colors and attributes it names), and styled spans and lines.

// Color is a terminal color.
type Color = color.Color

// The named colors are palette indexes, as ratatui writes them.
var (
	Black    Color = ansi.IndexedColor(0)
	White    Color = ansi.IndexedColor(15)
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

// Style is optional colors and the attributes it adds. A nil color leaves the cell's color.
type Style struct {
	Fg, Bg Color
	add    uint8
}

// WithFg returns s with the text color c.
func (s Style) WithFg(c Color) Style { s.Fg = c; return s }

// WithBg returns s with the background color c.
func (s Style) WithBg(c Color) Style { s.Bg = c; return s }

// Add returns s that adds the attributes a.
func (s Style) Add(a uint8) Style { s.add |= a; return s }

// apply puts the style on a cell: its set colors, and its attributes added and removed.
func (s Style) apply(c *uv.Cell) {
	if s.Fg != nil {
		c.Style.Fg = cellColor(s.Fg)
	}
	if s.Bg != nil {
		c.Style.Bg = cellColor(s.Bg)
	}
	c.Style.Attrs |= s.add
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

// uv is the rectangle as ultraviolet's.
func (r Rect) uv() uv.Rectangle { return uv.Rect(int(r.X), int(r.Y), int(r.Width), int(r.Height)) }

// Right is the first column past the rectangle.
func (r Rect) Right() uint16 { return r.X + r.Width }

// Bottom is the first row past the rectangle.
func (r Rect) Bottom() uint16 { return r.Y + r.Height }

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

func satSub16(a, b uint16) uint16 { return max(a, b) - b }

// cellWidth is the columns a symbol fills.
func cellWidth(s string) int {
	if len(s) == 1 {
		return 1
	}
	w := displaywidth.String(s) + strings.Count(s, "\uFF9E") + strings.Count(s, "\uFF9F")
	return min(w, 0xffff)
}

// Buffer is the cells of the screen, from (0, 0).
type Buffer = uv.Buffer

// screen is a buffer as ultraviolet's drawing helpers take it: with our width method.
type screen struct{ *Buffer }

func (screen) WidthMethod() uv.WidthMethod { return widthMethod{} }

type widthMethod struct{}

func (widthMethod) StringWidth(s string) int { return cellWidth(s) }

// bounds is the rectangle a buffer covers.
func bounds(b *Buffer) Rect { return NewRect(0, 0, uint16(b.Width()), uint16(b.Height())) }

// cellAt returns the cell at (x, y), or nil outside the buffer.
func cellAt(b *Buffer, x, y uint16) *uv.Cell { return b.CellAt(int(x), int(y)) }

// setString writes the graphemes of s from (x, y) while they fit in maxWidth columns and
// inside the buffer, and returns the column after the last one written. Control characters
// and graphemes with no width are left out.
func setString(b *Buffer, x, y uint16, s string, maxWidth int, style Style) uint16 {
	end := min(b.Width(), int(x)+max(maxWidth, 0))
	g := graphemes.FromString(s)
	for g.Next() {
		symbol := g.Value()
		w := cellWidth(symbol)
		if w == 0 || strings.IndexFunc(symbol, unicode.IsControl) >= 0 {
			continue
		}
		if int(x)+w > end {
			break
		}
		put(cellAt(b, x, y), symbol, style)
		for i := 1; i < w; i++ {
			*cellAt(b, x+uint16(i), y) = uv.EmptyCell
		}
		x += uint16(w)
	}
	return x
}

// setLine writes the spans of a line from (x, y), in at most maxWidth columns, and returns
// the column after the last one written.
func setLine(b *Buffer, x, y uint16, line Line, maxWidth uint16) uint16 {
	end := int(x) + int(maxWidth)
	for _, span := range line {
		x = setString(b, x, y, span.Content, end-int(x), span.Style)
	}
	return x
}

// Span is text in one style.
type Span struct {
	Content string
	Style   Style
}

// Styled returns a span of text in style.
func Styled(text string, style Style) Span { return Span{Content: text, Style: style} }

// Line is spans drawn one after another.
type Line = []Span

// LineStyled returns a line of text in style, one span per line of text.
func LineStyled(text string, style Style) Line {
	return slices.Collect(it.Map(slices.Values(splitLines(text)), func(piece string) Span { return Styled(piece, style) }))
}

// splitLines splits s at each "\n" and drops one "\r" before it. A final "\n" gives no empty
// line.
func splitLines(s string) []string {
	return slices.Collect(it.Map(strings.Lines(s), func(line string) string {
		return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	}))
}
