package ribbons

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"golang.org/x/image/vector"
)

// Canvas is the image the ribbons are drawn on: RGBA with premultiplied alpha.
type Canvas struct {
	img   *image.RGBA
	shape *vector.Rasterizer
	mask  *image.Alpha
}

// Pixel is one pixel of a canvas, with premultiplied alpha.
type Pixel struct {
	R, G, B, A uint8
}

// Demultiply returns the pixel with straight alpha.
func (p Pixel) Demultiply() Pixel {
	if p.A == 255 || p.A == 0 {
		return p
	}
	a := float64(p.A) / 255
	channel := func(c uint8) uint8 { return uint8(min(255, math.Floor(float64(c)/a+0.5))) }
	return Pixel{channel(p.R), channel(p.G), channel(p.B), p.A}
}

func newCanvas(width, height uint32) (*Canvas, bool) {
	if width == 0 || height == 0 || width > 1<<15 || height > 1<<15 {
		return nil, false
	}
	return &Canvas{img: image.NewRGBA(image.Rect(0, 0, int(width), int(height)))}, true
}

// Pixel returns the pixel at (x, y), or false outside the canvas.
func (c *Canvas) Pixel(x, y uint32) (Pixel, bool) {
	if !image.Pt(int(x), int(y)).In(c.img.Rect) {
		return Pixel{}, false
	}
	p := c.img.RGBAAt(int(x), int(y))
	return Pixel{p.R, p.G, p.B, p.A}, true
}

// Data is the raw RGBA bytes, row by row.
func (c *Canvas) Data() []uint8 { return c.img.Pix }

// EncodePNG writes the canvas as an 8-bit RGBA PNG with straight alpha.
func (c *Canvas) EncodePNG() ([]byte, error) {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, c.img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (c *Canvas) fill(color color.Color) {
	draw.Draw(c.img, c.img.Rect, image.NewUniform(color), image.Point{}, draw.Src)
}

// pen traces a path into a rasterizer that covers only the rows from top down, so a shape
// costs its own height, not the whole canvas.
type pen struct {
	z   *vector.Rasterizer
	top float32
}

func (p pen) MoveTo(x, y float32)                 { p.z.MoveTo(x, y-p.top) }
func (p pen) LineTo(x, y float32)                 { p.z.LineTo(x, y-p.top) }
func (p pen) CubeTo(x1, y1, x2, y2, x, y float32) { p.z.CubeTo(x1, y1-p.top, x2, y2-p.top, x, y-p.top) }
func (p pen) ClosePath()                          { p.z.ClosePath() }

// draw fills the shape that `trace` draws between rows top and bottom, anti-aliased, over
// what is there, with paint's color at each column.
func (c *Canvas) draw(paint gradient, top, bottom float32, trace func(p pen)) {
	size := c.img.Rect.Size()
	y0 := max(int(math.Floor(float64(top))), 0)
	y1 := min(int(math.Ceil(float64(bottom))), size.Y)
	if y1 <= y0 {
		return
	}
	area := image.Rect(0, y0, size.X, y1)
	if c.shape == nil {
		c.shape = vector.NewRasterizer(size.X, y1-y0)
	} else {
		c.shape.Reset(size.X, y1-y0)
	}
	trace(pen{c.shape, float32(y0)})
	if paint.from == paint.to {
		c.shape.Draw(c.img, area, image.NewUniform(paint.from), image.Point{})
		return
	}
	// A fade has a color per column: draw the coverage into a mask, then blend each pixel.
	if c.mask == nil || c.mask.Rect.Dx() != size.X || c.mask.Rect.Dy() < y1-y0 {
		c.mask = image.NewAlpha(image.Rect(0, 0, size.X, size.Y))
	}
	mask := c.mask.SubImage(image.Rect(0, 0, size.X, y1-y0)).(*image.Alpha)
	clear(mask.Pix[:mask.Stride*(y1-y0)])
	c.shape.Draw(mask, mask.Rect, image.Opaque, image.Point{})
	colors := paint.columns(size.X)
	for y := y0; y < y1; y++ {
		row := c.img.Pix[y*c.img.Stride:]
		cover := mask.Pix[(y-y0)*mask.Stride:]
		for x, src := range colors {
			m := uint32(cover[x])
			if m == 0 {
				continue
			}
			px := row[x*4 : x*4+4 : x*4+4]
			keep := 255*255 - src[3]*m
			for i := range 4 {
				px[i] = uint8((src[i]*m + uint32(px[i])*keep/255) / 255)
			}
		}
	}
}

// cubic is a cubic Bézier curve from (x0, y0) to (x3, y3).
type cubic struct{ x0, y0, x1, y1, x2, y2, x3, y3 float32 }

func (b cubic) at(t float32) (float32, float32) {
	u := 1 - t
	p, q, r, s := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return p*b.x0 + q*b.x1 + r*b.x2 + s*b.x3, p*b.y0 + q*b.y1 + r*b.y2 + s*b.y3
}

// stroke adds the outline of a line of the given width along the curve, with butt ends. The
// ribbon curves bend gently, so offsetting points of the flattened curve is enough.
func stroke(z pen, b cubic, width float32) {
	const steps = 32
	var xs, ys [steps + 1]float32
	for i := range xs {
		xs[i], ys[i] = b.at(float32(i) / steps)
	}
	half := width / 2
	var left, right [steps + 1][2]float32
	for i := range xs {
		dx, dy := xs[min(i+1, steps)]-xs[max(i-1, 0)], ys[min(i+1, steps)]-ys[max(i-1, 0)]
		length := float32(math.Hypot(float64(dx), float64(dy)))
		if length == 0 {
			dx, dy, length = 1, 0, 1
		}
		nx, ny := -dy/length*half, dx/length*half
		left[i] = [2]float32{xs[i] + nx, ys[i] + ny}
		right[i] = [2]float32{xs[i] - nx, ys[i] - ny}
	}
	z.MoveTo(left[0][0], left[0][1])
	for _, p := range left[1:] {
		z.LineTo(p[0], p[1])
	}
	for i := steps; i >= 0; i-- {
		z.LineTo(right[i][0], right[i][1])
	}
	z.ClosePath()
}

// gradient is a horizontal fade from one color to another between two x positions, with the
// end colors kept past them.
type gradient struct {
	from, to   color.NRGBA
	start, end float32
}

// columns returns the premultiplied color of each pixel column.
func (g gradient) columns(width int) [][4]uint32 {
	out := make([][4]uint32, width)
	for x := range out {
		t := (float32(x) + 0.5 - g.start) / (g.end - g.start)
		t = min(max(t, 0), 1)
		mix := func(a, b uint8) uint32 { return uint32(float32(a) + (float32(b)-float32(a))*t + 0.5) }
		a := mix(g.from.A, g.to.A)
		out[x] = [4]uint32{mix(g.from.R, g.to.R) * a / 255, mix(g.from.G, g.to.G) * a / 255, mix(g.from.B, g.to.B) * a / 255, a}
	}
	return out
}

// solid is a paint of one color.
func solid(c color.NRGBA) gradient { return gradient{from: c, to: c} }
