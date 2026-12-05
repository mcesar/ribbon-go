// Package ribbons draws the ribbons between the two sides: it rasterizes the visible ones,
// then shows them with Kitty graphics or approximates them with half-block characters.
package ribbons

import (
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"strings"

	"golang.org/x/image/vector"

	"ribbon/internal/highlight"
	"ribbon/internal/model"
)

// ImageID is the Kitty image id ribbon reuses for every frame ("ri").
const ImageID uint32 = 0x7269

// RibbonColors are the colors of the ribbon column.
type RibbonColors struct {
	// Background is the color behind the ribbons. Nil leaves the image transparent.
	Background *highlight.Rgb
	Insert     highlight.Rgb
	Delete     highlight.Rgb
}

// Emphasis is how much a ribbon stands out.
type Emphasis int

const (
	// Normal is the default emphasis.
	Normal Emphasis = iota
	// Quiet is for code already reviewed, or a repeat of an edit seen before: faint.
	Quiet
	// Risky is for code worth a closer look (lines no test ran, recent code of someone else
	// removed): thick orange edges.
	Risky
)

var risky = highlight.Rgb{255, 165, 0}

// ribbonPaint is the fill or edge paint for one block: red for a deletion, green for an
// insertion, and a red-to-green fade for an edit, like the old side flowing into the new.
func ribbonPaint(kind model.BlockKind, colors *RibbonColors, width float32, alpha uint8, quiet bool) image.Image {
	// Faint ribbons mix halfway into the background; with no known background, they only get
	// more transparent.
	paint := func(c highlight.Rgb) color.NRGBA {
		r, g, b := c[0], c[1], c[2]
		switch {
		case quiet && colors.Background != nil:
			bg := *colors.Background
			return color.NRGBA{uint8((uint16(r) + uint16(bg[0])) / 2), uint8((uint16(g) + uint16(bg[1])) / 2), uint8((uint16(b) + uint16(bg[2])) / 2), alpha}
		case quiet:
			return color.NRGBA{r, g, b, alpha / 2}
		}
		return color.NRGBA{r, g, b, alpha}
	}
	switch kind {
	case model.Insert:
		return image.NewUniform(paint(colors.Insert))
	case model.Delete:
		return image.NewUniform(paint(colors.Delete))
	}
	return gradient{from: paint(colors.Delete), to: paint(colors.Insert), start: 0.15 * width, end: 0.85 * width}
}

// View is where the ribbon column is and what it shows. Two frames with equal views draw the
// same pixels.
type View struct {
	LeftTop    int
	RightTop   int
	Columns    uint16
	Rows       uint16
	CellWidth  uint16
	CellHeight uint16
}

// Rasterize draws every ribbon that crosses the view. With a known background the image is
// opaque: terminals show transparent image pixels over their own default background, not
// ours. It returns false for an empty view.
func Rasterize(blocks []model.Block, emphasis []Emphasis, view View, colors *RibbonColors) (*Canvas, bool) {
	w, h := uint32(view.Columns)*uint32(view.CellWidth), uint32(view.Rows)*uint32(view.CellHeight)
	width, height := float32(w), float32(h)
	canvas, ok := newCanvas(w, h)
	if !ok {
		return nil, false
	}
	if bg := colors.Background; bg != nil {
		canvas.fill(color.NRGBA{bg[0], bg[1], bg[2], 255})
	}

	cell := float32(view.CellHeight)
	rowY := func(line, top int) float32 { return (float32(line) - float32(top)) * cell }
	edgeWidth := max(cell/16, 1)

	for index, block := range blocks {
		e := Normal
		if index < len(emphasis) {
			e = emphasis[index]
		}
		quiet := e == Quiet
		l0, l1 := rowY(block.A0, view.LeftTop), rowY(block.A1, view.LeftTop)
		r0, r1 := rowY(block.B0, view.RightTop), rowY(block.B1, view.RightTop)
		if max(l1, r1) < -cell || min(l0, r0) > height+cell {
			continue
		}
		mid := width / 2

		canvas.draw(ribbonPaint(block.Kind(), colors, width, 95, quiet), func(z *vector.Rasterizer) {
			z.MoveTo(0, l0)
			z.CubeTo(mid, l0, mid, r0, width, r0)
			z.LineTo(width, r1)
			z.CubeTo(mid, r1, mid, l1, 0, l1)
			z.ClosePath()
		})

		// Thin edges keep a zero-height side (a pure insertion or deletion point) visible.
		w := edgeWidth
		edge := ribbonPaint(block.Kind(), colors, width, 200, quiet)
		if e == Risky {
			edge = image.NewUniform(color.NRGBA{risky[0], risky[1], risky[2], 255})
			w = max(edgeWidth*3, 2)
		}
		inset := edgeWidth / 2
		canvas.draw(edge, func(z *vector.Rasterizer) {
			stroke(z, cubic{0, l0 + inset, mid, l0 + inset, mid, r0 + inset, width, r0 + inset}, w)
			stroke(z, cubic{0, l1 - inset, mid, l1 - inset, mid, r1 - inset, width, r1 - inset}, w)
		})
	}
	return canvas, true
}

// KittyPlace returns the Kitty graphics command that transmits a PNG and places it over the
// ribbon column in one command. PNG keeps each frame small (the ribbon column is mostly flat
// color). The same image id is reused, so each frame replaces the last one.
func KittyPlace(pixmap *Canvas, column, row uint16, view View) string {
	png, _ := pixmap.EncodePNG()
	data := base64.StdEncoding.EncodeToString(png)
	var out strings.Builder
	fmt.Fprintf(&out, "\x1b[%d;%dH", uint32(row)+1, uint32(column)+1)
	for start := 0; start < len(data); start += 4096 {
		chunk := data[start:min(start+4096, len(data))]
		more := 0
		if start+4096 < len(data) {
			more = 1
		}
		if start == 0 {
			fmt.Fprintf(&out, "\x1b_Ga=T,f=100,i=%d,p=1,c=%d,r=%d,C=1,q=2,m=%d;%s\x1b\\", ImageID, view.Columns, view.Rows, more, chunk)
		} else {
			// Every chunk says q=2: some terminals reply per chunk, and unread replies can
			// stall us.
			fmt.Fprintf(&out, "\x1b_Gm=%d,q=2;%s\x1b\\", more, chunk)
		}
	}
	return out.String()
}

// KittyDelete returns the Kitty graphics command that deletes the ribbon image.
func KittyDelete() string {
	return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", ImageID)
}

// HalfCell is the color of the top and bottom halves of one cell; nil is the terminal
// background.
type HalfCell struct {
	Top, Bottom *highlight.Rgb
}

// HalfBlocks is the half-block fallback: one pixel column per cell, two pixel rows per cell.
// It returns the (top, bottom) colors of each cell, row by row.
func HalfBlocks(blocks []model.Block, emphasis []Emphasis, view View, colors *RibbonColors) [][]HalfCell {
	small := view
	small.CellWidth = 1
	small.CellHeight = 2
	pixmap, ok := Rasterize(blocks, emphasis, small, colors)
	if !ok {
		return [][]HalfCell{}
	}
	pixel := func(x, y uint32) *highlight.Rgb {
		p, ok := pixmap.Pixel(x, y)
		if !ok {
			return nil
		}
		c := p.Demultiply()
		rgb := highlight.Rgb{c.R, c.G, c.B}
		// Without a known background the translucent fill can't be blended, so keep only
		// edges.
		if (colors.Background != nil && *colors.Background == rgb) || c.A < 200 {
			return nil
		}
		return &rgb
	}
	out := make([][]HalfCell, view.Rows)
	for row := uint32(0); row < uint32(view.Rows); row++ {
		cells := make([]HalfCell, view.Columns)
		for col := uint32(0); col < uint32(view.Columns); col++ {
			cells[col] = HalfCell{pixel(col, row*2), pixel(col, row*2+1)}
		}
		out[row] = cells
	}
	return out
}
