package ui

import (
	"io"
	"os"
	"sync"
	"sync/atomic"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// This file drives the terminal with ultraviolet: raw mode, input events, and drawing each
// frame as the changes from the last one.

// tty is the terminal: stdin when it is one, else /dev/tty.
var tty = sync.OnceValues(func() (*uv.Terminal, error) {
	in, out := os.Stdin, os.Stdout
	if !term.IsTerminal(int(in.Fd())) {
		var err error
		if in, out, err = uv.OpenTTY(); err != nil {
			return nil, err
		}
	}
	wakeR, wakeW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	ttyInput = &input{File: in, wakeR: wakeR, wakeW: wakeW}
	return uv.NewTerminal(uv.NewConsole(ttyInput, out, os.Environ()), nil), nil
})

var ttyInput *input

// input is the terminal's input for ultraviolet. Its input loop stays blocked in a read after
// Stop and would take the next keys from the editor or the color query, so a read here waits
// with select() and gives up once the terminal is stopped.
type input struct {
	*os.File
	stopped      atomic.Bool
	wakeR, wakeW *os.File
}

func (in *input) Read(p []byte) (int, error) {
	fd, wake := int(in.Fd()), int(in.wakeR.Fd())
	for !in.stopped.Load() {
		var set unix.FdSet
		set.Set(fd)
		set.Set(wake)
		if _, err := unix.Select(max(fd, wake)+1, &set, nil, nil, nil); err == unix.EINTR {
			continue
		} else if err != nil {
			return 0, err
		}
		if set.IsSet(wake) {
			var b [1]byte
			_, _ = in.wakeR.Read(b[:])
			continue
		}
		return in.File.Read(p)
	}
	return 0, io.EOF
}

// stop makes the read in progress, and every read after it, end without reading.
func (in *input) stop() {
	in.stopped.Store(true)
	_, _ = in.wakeW.Write([]byte{0})
}

// writeOut queues text for the terminal, in order with the frames: images, the clipboard and
// mode changes go through the screen's own buffer.
func writeOut(s string) {
	if t, err := tty(); err == nil {
		_, _ = t.Screen().WriteString(s)
	}
}

// flushOut writes the queued text.
func flushOut() error {
	t, err := tty()
	if err != nil {
		return err
	}
	return t.Screen().Flush()
}

// openTerminal starts raw mode and the input events, enters the alternate screen, and turns
// on `modes`.
var inAltScreen bool

func openTerminal(modes string) (*uv.Terminal, error) {
	t, err := tty()
	if err != nil {
		return nil, err
	}
	ttyInput.stopped.Store(false)
	if err := t.Start(); err != nil {
		return nil, err
	}
	s := t.Screen()
	// After the first time, the screen keeps the alternate screen on and starting enters it
	// again before it draws.
	if !inAltScreen {
		s.EnterAltScreen()
		inAltScreen = true
	}
	_, _ = s.WriteString(modes)
	return t, s.Flush()
}

// closeTerminal turns off `modes`, leaves the alternate screen, and stops raw mode and the
// input events, so a program started next gets every key.
func closeTerminal(modes string) {
	t, err := tty()
	if err != nil {
		return
	}
	s := t.Screen()
	_, _ = s.WriteString(modes)
	// ultraviolet turns on grapheme width mode 2027 when the terminal has it, and asks again
	// at the next start.
	if s.WidthMethod() == ansi.GraphemeWidth {
		_, _ = s.WriteString(ansi.ResetModeUnicodeCore)
	}
	// Stopping leaves the alternate screen. An empty screen keeps it from moving the cursor
	// to the last row after that.
	s.Resize(0, 0)
	_ = s.Flush()
	ttyInput.stop()
	_ = t.Stop()
}

// windowSize is the terminal's size in cells and pixels.
func windowSize() (*uv.Winsize, error) {
	t, err := tty()
	if err != nil {
		return nil, err
	}
	return t.GetWinsize()
}

// Terminal is a full-screen viewport: each frame writes only what changed since the last one.
type Terminal struct {
	tty    *uv.Terminal
	screen *uv.TerminalScreen
	buf    *Buffer
}

// NewTerminal returns a terminal the size of the screen.
func NewTerminal(t *uv.Terminal) (*Terminal, error) {
	s := t.Screen()
	// NO_COLOR drops the colors and keeps the other attributes.
	s.SetColorProfile(colorprofile.TrueColor)
	if os.Getenv("NO_COLOR") != "" {
		s.SetColorProfile(colorprofile.Ascii)
	}
	tm := &Terminal{tty: t, screen: s, buf: NewBuffer(Rect{})}
	_, err := tm.Autoresize()
	return tm, err
}

// Size is the columns and rows of the terminal.
func (t *Terminal) Size() (uint16, uint16, error) {
	w, h, err := t.tty.GetSize()
	return uint16(w), uint16(h), err
}

// Autoresize resizes the buffers when the terminal size changed, and says whether it did.
func (t *Terminal) Autoresize() (bool, error) {
	w, h, err := t.Size()
	if err != nil {
		return false, err
	}
	area := Rect{Width: w, Height: h}
	if area == t.buf.Area {
		return false, nil
	}
	t.buf.Resize(area)
	t.screen.Resize(int(w), int(h))
	return true, nil
}

// Redraw makes the next frame draw every cell, as after an editor used the screen.
func (t *Terminal) Redraw() {
	w, h, _ := t.Size()
	t.buf.Resize(Rect{Width: w, Height: h})
	t.screen.Resize(int(w), int(h))
}

// Draw renders a frame and writes what changed.
func (t *Terminal) Draw(render func(buf *Buffer)) error {
	if _, err := t.Autoresize(); err != nil {
		return err
	}
	t.buf.Reset()
	render(t.buf)
	area := t.buf.Area
	for y := range int(area.Height) {
		for x := 0; x < int(area.Width); {
			cell := &t.buf.Content[y*int(area.Width)+x]
			t.screen.SetCell(x, y, cell)
			x += max(cell.Width, 1)
		}
	}
	t.screen.Render()
	// Every frame hides the cursor, as ratatui does, so each frame writes something.
	_, _ = t.screen.WriteString(ansi.HideCursor)
	return t.screen.Flush()
}

// keepCursor wraps output that moves the cursor, such as an image, so the cursor and pen are
// back where the renderer left them.
func keepCursor(s string) string { return ansi.SaveCursor + s + ansi.RestoreCursor }
