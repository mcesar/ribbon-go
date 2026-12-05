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
	if err := png.Encode(&buf, c.img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (c *Canvas) fill(color color.Color) {
	draw.Draw(c.img, c.img.Rect, image.NewUniform(color), image.Point{}, draw.Src)
}

// draw fills the shape that `trace` adds to a rasterizer, anti-aliased, over what is there.
func (c *Canvas) draw(src image.Image, trace func(z *vector.Rasterizer)) {
	size := c.img.Rect.Size()
	if c.shape == nil {
		c.shape = vector.NewRasterizer(size.X, size.Y)
	} else {
		c.shape.Reset(size.X, size.Y)
	}
	trace(c.shape)
	c.shape.Draw(c.img, c.img.Rect, src, image.Point{})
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
func stroke(z *vector.Rasterizer, b cubic, width float32) {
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

func (g gradient) ColorModel() color.Model { return color.NRGBAModel }

func (g gradient) Bounds() image.Rectangle {
	return image.Rect(-1<<20, -1<<20, 1<<20, 1<<20)
}

func (g gradient) At(x, _ int) color.Color {
	t := (float32(x) + 0.5 - g.start) / (g.end - g.start)
	t = min(max(t, 0), 1)
	mix := func(a, b uint8) uint8 { return uint8(float32(a) + (float32(b)-float32(a))*t + 0.5) }
	return color.NRGBA{mix(g.from.R, g.to.R), mix(g.from.G, g.to.G), mix(g.from.B, g.to.B), mix(g.from.A, g.to.A)}
}
