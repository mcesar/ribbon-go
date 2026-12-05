package ui

import (
	"bufio"
	"context"
	"fmt"
	"image/color"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// This file drives the terminal with ultraviolet: raw mode, input events, and drawing each
// frame as the changes from the last one.

// out is the one buffered writer for everything written to the terminal, so frames, images
// and mode changes keep their order. Flush it before waiting for input.
var out = bufio.NewWriterSize(os.Stdout, 1<<16)

// writeOut queues text for the terminal.
func writeOut(s string) { _, _ = out.WriteString(s) }

// flushOut writes the queued text.
func flushOut() error { return out.Flush() }

// executeOut queues text, then flushes.
func executeOut(s string) error {
	writeOut(s)
	return flushOut()
}

const (
	enterAlternateScreen = "\x1b[?1049h"
	leaveAlternateScreen = "\x1b[?1049l"
	hideCursor           = "\x1b[?25l"
	showCursor           = "\x1b[?25h"
	clearAll             = "\x1b[2J"
)

// console is the terminal: stdin when it is one, else /dev/tty.
var console = sync.OnceValues(func() (uv.Console, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return uv.DefaultConsole(), nil
	}
	return uv.ControllingConsole()
})

func enableRawMode() error {
	con, err := console()
	if err != nil {
		return err
	}
	_, err = con.MakeRaw()
	return err
}

func disableRawMode() error {
	con, err := console()
	if err != nil {
		return err
	}
	return con.Restore()
}

// windowSize is the terminal's size in cells and pixels.
func windowSize() (*uv.Winsize, error) {
	con, err := console()
	if err != nil {
		return nil, err
	}
	return con.GetWinsize()
}

// input streams events from the terminal until stopped, so an editor started later gets
// every key.
type input struct {
	events chan uv.Event
	stop   func()
}

func startInput() (*input, error) {
	con, err := console()
	if err != nil {
		return nil, err
	}
	reader, err := uv.NewCancelReader(con.Reader())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	in := &input{events: make(chan uv.Event, 64)}
	done := make(chan struct{})
	go func() {
		_ = uv.NewTerminalReader(reader, con.Getenv("TERM")).StreamEvents(ctx, in.events)
		close(done)
	}()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for {
			select {
			case <-winch:
				select {
				case in.events <- uv.WindowSizeEvent{}:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	in.stop = func() {
		signal.Stop(winch)
		cancel()
		reader.Cancel()
		for {
			select {
			case <-in.events:
			case <-done:
				return
			}
		}
	}
	return in, nil
}

// Terminal is a full-screen viewport: each frame writes only what changed since the last one.
type Terminal struct {
	render *uv.TerminalRenderer
	screen *uv.RenderBuffer
	buf    *Buffer
	// size reads the terminal size; tests replace it.
	size func() (uint16, uint16, error)
}

func terminalSize() (uint16, uint16, error) {
	ws, err := windowSize()
	if err != nil {
		return 0, 0, err
	}
	return ws.Col, ws.Row, nil
}

// NewTerminal returns a terminal the size of the screen.
func NewTerminal() (*Terminal, error) {
	r := uv.NewTerminalRenderer(out, os.Environ())
	r.SetFullscreen(true)
	r.SetRelativeCursor(false)
	// NO_COLOR drops the colors and keeps the other attributes.
	r.SetColorProfile(colorprofile.TrueColor)
	if os.Getenv("NO_COLOR") != "" {
		r.SetColorProfile(colorprofile.Ascii)
	}
	t := &Terminal{render: r, screen: uv.NewRenderBuffer(0, 0), buf: NewBuffer(Rect{}), size: terminalSize}
	return t, t.Autoresize()
}

// Size is the columns and rows of the terminal.
func (t *Terminal) Size() (uint16, uint16, error) { return t.size() }

// Autoresize resizes the buffers when the terminal size changed.
func (t *Terminal) Autoresize() error {
	w, h, err := t.size()
	if err != nil {
		return err
	}
	if area := (Rect{Width: w, Height: h}); area != t.buf.Area {
		t.buf.Resize(area)
		t.screen.Resize(int(w), int(h))
		t.render.Resize(int(w), int(h))
		t.render.Erase()
	}
	return nil
}

// Draw renders a frame and writes what changed.
func (t *Terminal) Draw(render func(buf *Buffer)) error {
	if err := t.Autoresize(); err != nil {
		return err
	}
	t.buf.Reset()
	render(t.buf)
	area := t.buf.Area
	for y := range int(area.Height) {
		for x := 0; x < int(area.Width); {
			cell := uvCell(&t.buf.Content[y*int(area.Width)+x])
			t.screen.SetCell(x, y, &cell)
			x += max(cell.Width, 1)
		}
	}
	t.render.Render(t.screen)
	t.reanchor()
	if err := t.render.Flush(); err != nil {
		return err
	}
	// Every frame hides the cursor, as ratatui does, so each frame writes something.
	return executeOut(hideCursor)
}

// reanchor rewrites the rest of a row after each wide cell that a terminal may draw at another
// width, such as an emoji sequence on a terminal that measures each code point. ultraviolet
// writes such a row in one run, so the rest would land off its columns; ratatui moves the
// cursor after every wide cell, and so does this. A cell drawn narrower leaves blanks.
func (t *Terminal) reanchor() {
	width := t.screen.Width()
	var b strings.Builder
	var pen uv.Style
	drifts := func(c *uv.Cell) (int, bool) {
		drawn := ansi.WcWidth.StringWidth(c.Content)
		return drawn, c.Width > 1 && drawn != c.Width
	}
	for y := range t.screen.Height() {
		for x := range width {
			c := t.screen.CellAt(x, y)
			if c == nil {
				continue
			}
			drawn, ok := drifts(c)
			if !ok {
				continue
			}
			from := x + min(drawn, c.Width)
			fmt.Fprint(&b, ansi.CursorPosition(from+1, y+1), ansi.ResetStyle, strings.Repeat(" ", x+c.Width-from))
			pen = uv.Style{}
			for cx := x + c.Width; cx < width; cx++ {
				cell := t.screen.CellAt(cx, y)
				if cell == nil || cell.Width < 1 {
					continue
				}
				fmt.Fprint(&b, cell.Style.Diff(&pen), cell.Content)
				pen = cell.Style
				if _, ok := drifts(cell); ok {
					break
				}
			}
		}
	}
	if b.Len() > 0 {
		_, _ = t.render.WriteString(ansi.ResetModeAutoWrap + b.String() + ansi.ResetStyle + ansi.SetModeAutoWrap)
		t.render.SetPosition(-1, -1)
	}
}

// Moved tells the renderer that something else moved the cursor, such as an image.
func (t *Terminal) Moved() { t.render.SetPosition(-1, -1) }

var attrs = [...]struct {
	m Modifier
	a uint8
}{{Bold, uv.AttrBold}, {Dim, uv.AttrFaint}, {Italic, uv.AttrItalic}, {SlowBlink, uv.AttrBlink},
	{RapidBlink, uv.AttrRapidBlink}, {Reversed, uv.AttrReverse}, {Hidden, uv.AttrConceal}, {CrossedOut, uv.AttrStrikethrough}}

// uvCell is a buffer cell as ultraviolet draws it.
func uvCell(c *Cell) uv.Cell {
	s := uv.Style{Fg: uvColor(c.Fg), Bg: uvColor(c.Bg), UnderlineColor: uvColor(c.Underline)}
	for _, p := range attrs {
		if c.Modifier&p.m != 0 {
			s.Attrs |= p.a
		}
	}
	if c.Modifier&Underlined != 0 {
		s.Underline = uv.UnderlineSingle
	}
	symbol := c.Symbol()
	return uv.Cell{Content: symbol, Style: s, Width: cellWidth(symbol)}
}

// uvColor is a color as ultraviolet writes it: named colors are palette indexes, as ratatui
// writes them.
func uvColor(c Color) color.Color {
	switch {
	case c.Kind == ColorReset:
		return nil
	case c.Kind <= ColorWhite:
		return ansi.IndexedColor(c.Kind - ColorBlack)
	case c.Kind == ColorIndexed:
		return ansi.IndexedColor(c.Index)
	}
	return color.RGBA{c.R, c.G, c.B, 0xff}
}
