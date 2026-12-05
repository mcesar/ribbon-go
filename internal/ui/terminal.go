package ui

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// This file drives the terminal, after crossterm 0.29 and ratatui 0.30: raw mode, the
// terminal size, and drawing a frame as the changes from the last one.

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

// noColor is true when NO_COLOR is set and not empty: that drops the color codes from the
// output (their CSI and `m` stay).
var noColor = sync.OnceValue(func() bool { return os.Getenv("NO_COLOR") != "" })

var rawMode struct {
	sync.Mutex
	prior *term.State
}

// ttyFd is stdin when it is a terminal, else a new /dev/tty descriptor
// that the caller closes (close is true).
func ttyFd() (fd int, close bool, err error) {
	if term.IsTerminal(unix.Stdin) {
		return unix.Stdin, false, nil
	}
	fd, err = unix.Open("/dev/tty", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, false, err
	}
	return fd, true, nil
}

// enableRawMode turns on raw mode (cfmakeraw, applied now).
func enableRawMode() error {
	rawMode.Lock()
	defer rawMode.Unlock()
	if rawMode.prior != nil {
		return nil
	}
	return withTty(func(fd int) (err error) {
		rawMode.prior, err = term.MakeRaw(fd)
		return err
	})
}

// disableRawMode puts back the terminal mode from before enableRawMode.
func disableRawMode() error {
	rawMode.Lock()
	defer rawMode.Unlock()
	if rawMode.prior == nil {
		return nil
	}
	return withTty(func(fd int) error {
		if err := term.Restore(fd, rawMode.prior); err != nil {
			return err
		}
		rawMode.prior = nil
		return nil
	})
}

// withTty calls f with the terminal's descriptor.
func withTty(f func(fd int) error) error {
	fd, closeFd, err := ttyFd()
	if err != nil {
		return err
	}
	if closeFd {
		defer unix.Close(fd)
	}
	return f(fd)
}

// windowSize is columns, rows, and the size in pixels, from
// /dev/tty (or stdout when it can't be opened).
type windowSize struct {
	Columns, Rows, Width, Height uint16
}

func getWindowSize() (windowSize, error) {
	fd := unix.Stdout
	if tty, err := unix.Open("/dev/tty", unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
		defer unix.Close(tty)
		fd = tty
	}
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil {
		return windowSize{}, err
	}
	return windowSize{Columns: ws.Col, Rows: ws.Row, Width: ws.Xpixel, Height: ws.Ypixel}, nil
}

// terminalSize is the columns and rows of the terminal, from tput when the ioctl fails.
func terminalSize() (uint16, uint16, error) {
	if ws, err := getWindowSize(); err == nil {
		return ws.Columns, ws.Rows, nil
	}
	tput := func(arg string) (uint16, bool) {
		output, err := exec.Command("tput", arg).Output()
		if err != nil {
			return 0, false
		}
		n, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 16)
		return uint16(n), err == nil
	}
	cols, ok1 := tput("cols")
	lines, ok2 := tput("lines")
	if ok1 && ok2 {
		return cols, lines, nil
	}
	return 0, 0, unix.ENOTTY
}

// cellDiff is one changed cell of a frame.
type cellDiff struct {
	x, y uint16
	cell *Cell
}

const visibleOnBlank = Reversed | Underlined | SlowBlink | RapidBlink | CrossedOut

// diffBuffers is the cells of next that differ from prev.
func diffBuffers(prev, next *Buffer) []cellDiff {
	area := prev.Area
	area.Height = min(area.Height, next.Area.Height)
	w := int(area.Width)
	posOf := func(i int) (uint16, uint16) {
		return uint16(i%w + int(area.X)), uint16(i/w + int(area.Y))
	}
	n := min(len(next.Content), len(prev.Content))
	var updates []cellDiff
	pos := 0
	for pos < n {
		i := pos
		pos++
		current, previous := &next.Content[i], &prev.Content[i]
		cw := cellWidth(current.Symbol())
		if current.equal(previous) {
			pos += max(cw-1, 0)
			continue
		}
		pw := cellWidth(previous.Symbol())
		x, y := posOf(i)
		var trailing func()
		switch {
		case cw > 1 && strings.ContainsRune(current.Symbol(), 0xFE0F):
			end := min(i+cw, n)
			trailing = func() { pos = emitTrailing(prev, next, &updates, posOf, i+1, end, n, false) }
		case cw > 1:
			pos += cw - 1
		case pw > cw && (previous.Bg != Reset || previous.Modifier&visibleOnBlank != 0):
			end := i + pw
			trailing = func() { pos = emitTrailing(prev, next, &updates, posOf, i+1, end, n, true) }
		}
		updates = append(updates, cellDiff{x, y, current})
		if trailing != nil {
			trailing()
		}
	}
	return updates
}

// emitTrailing adds the trailing cells of a wide character, and returns where the main loop
// goes on.
func emitTrailing(prev, next *Buffer, updates *[]cellDiff, posOf func(int) (uint16, uint16), nextIndex, end, n int, force bool) int {
	for nextIndex < end {
		j := nextIndex
		if j >= len(next.Content) || j >= len(prev.Content) {
			break
		}
		nextIndex += max(cellWidth(next.Content[j].Symbol()), 1)
		end = min(max(end, nextIndex), n)
		if force || prev.Content[j].Symbol() != next.Content[j].Symbol() {
			x, y := posOf(j)
			*updates = append(*updates, cellDiff{x, y, &next.Content[j]})
		}
	}
	return end
}

// colorCode is the SGR parameters of a color, after prefix ("38;", "48;" or "58;").
func colorCode(prefix string, c Color) string {
	if noColor() {
		return ""
	}
	if c.Kind == ColorReset {
		switch prefix {
		case "38;":
			return "39"
		case "48;":
			return "49"
		default:
			return "59"
		}
	}
	var code string
	switch {
	case c.Kind <= ColorWhite:
		code = "5;" + strconv.Itoa(int(c.Kind-ColorBlack))
	case c.Kind == ColorIndexed:
		code = "5;" + strconv.Itoa(int(c.Index))
	case c.Kind == ColorRgb:
		code = "2;" + strconv.Itoa(int(c.R)) + ";" + strconv.Itoa(int(c.G)) + ";" + strconv.Itoa(int(c.B))
	}
	return prefix + code
}

func sgr(code string) string { return "\x1b[" + code + "m" }

func moveTo(x, y uint16) string {
	return "\x1b[" + strconv.Itoa(int(y)+1) + ";" + strconv.Itoa(int(x)+1) + "H"
}

// queueModifierDiff writes the SGR codes that change the modifiers from from to to.
func queueModifierDiff(b *strings.Builder, from, to Modifier) {
	type code struct {
		m    Modifier
		code string
	}
	removed := from &^ to
	if removed&Reversed != 0 {
		b.WriteString(sgr("27"))
	}
	resetIntensity := removed&(Bold|Dim) != 0
	if resetIntensity {
		b.WriteString(sgr("22"))
		if to&Dim != 0 {
			b.WriteString(sgr("2"))
		}
		if to&Bold != 0 {
			b.WriteString(sgr("1"))
		}
	}
	for _, c := range [...]code{{Italic, "23"}, {Underlined, "24"}, {CrossedOut, "29"}, {Hidden, "28"}, {SlowBlink | RapidBlink, "25"}} {
		if removed&c.m != 0 {
			b.WriteString(sgr(c.code))
		}
	}
	added := to &^ from
	if resetIntensity {
		added &^= Bold | Dim
	}
	for _, c := range [...]code{{Reversed, "7"}, {Bold, "1"}, {Italic, "3"}, {Underlined, "4"}, {Dim, "2"}, {CrossedOut, "9"}, {Hidden, "8"}, {SlowBlink, "5"}, {RapidBlink, "6"}} {
		if added&c.m != 0 {
			b.WriteString(sgr(c.code))
		}
	}
}

// drawCells is the escape codes that put the cells on screen.
func drawCells(updates []cellDiff) string {
	var b strings.Builder
	fg, bg, underline := Reset, Reset, Reset
	var modifier Modifier
	started := false
	var lastX, lastY uint16
	for _, u := range updates {
		if !started || u.x != lastX+1 || u.y != lastY {
			b.WriteString(moveTo(u.x, u.y))
		}
		started, lastX, lastY = true, u.x, u.y
		if u.cell.Modifier != modifier {
			queueModifierDiff(&b, modifier, u.cell.Modifier)
			modifier = u.cell.Modifier
		}
		if u.cell.Fg != fg || u.cell.Bg != bg {
			fmt.Fprintf(&b, "\x1b[%s;%sm", colorCode("38;", u.cell.Fg), colorCode("48;", u.cell.Bg))
			fg, bg = u.cell.Fg, u.cell.Bg
		}
		if u.cell.Underline != underline {
			b.WriteString(sgr(colorCode("58;", u.cell.Underline)))
			underline = u.cell.Underline
		}
		b.WriteString(u.cell.Symbol())
	}
	b.WriteString(sgr(colorCode("38;", Reset)))
	b.WriteString(sgr(colorCode("48;", Reset)))
	b.WriteString(sgr(colorCode("58;", Reset)))
	b.WriteString(sgr("0"))
	return b.String()
}

// Terminal is a full-screen viewport with two buffers: each frame writes only what changed
// since the last one.
type Terminal struct {
	buffers       [2]*Buffer
	current       int
	hiddenCursor  bool
	viewportArea  Rect
	lastKnownArea Rect
	lastCursor    [2]uint16
	frameCount    int
	// size reads the terminal size; tests replace it.
	size func() (uint16, uint16, error)
}

// NewTerminal returns a terminal the size of the screen.
func NewTerminal() (*Terminal, error) {
	return newTerminalWith(terminalSize)
}

func newTerminalWith(size func() (uint16, uint16, error)) (*Terminal, error) {
	w, h, err := size()
	if err != nil {
		return nil, err
	}
	area := Rect{Width: w, Height: h}
	return &Terminal{
		buffers:       [2]*Buffer{NewBuffer(area), NewBuffer(area)},
		viewportArea:  area,
		lastKnownArea: area,
		size:          size,
	}, nil
}

// Size is the columns and rows of the terminal.
func (t *Terminal) Size() (uint16, uint16, error) { return t.size() }

// Close shows the cursor again if a frame hid it.
func (t *Terminal) Close() {
	if t.hiddenCursor {
		_ = executeOut(showCursor)
		t.hiddenCursor = false
	}
}

func (t *Terminal) resize(area Rect) error {
	next := area
	if next.Width < t.viewportArea.Width {
		next.Y = 0
		if err := executeOut(clearAll); err != nil {
			return err
		}
	}
	t.buffers[t.current].Resize(next)
	t.buffers[1-t.current].Resize(next)
	t.viewportArea = next
	if err := executeOut(clearAll); err != nil {
		return err
	}
	t.buffers[1-t.current].Reset()
	t.lastKnownArea = area
	return nil
}

// Autoresize resizes the buffers when the terminal size changed.
func (t *Terminal) Autoresize() error {
	w, h, err := t.size()
	if err != nil {
		return err
	}
	if area := (Rect{Width: w, Height: h}); area != t.lastKnownArea {
		return t.resize(area)
	}
	return nil
}

// Draw renders into the current buffer, writes the changes, hides the
// cursor, and swaps the buffers.
func (t *Terminal) Draw(render func(buf *Buffer)) error {
	if err := t.Autoresize(); err != nil {
		return err
	}
	render(t.buffers[t.current])
	updates := diffBuffers(t.buffers[1-t.current], t.buffers[t.current])
	writeOut(drawCells(updates))
	if len(updates) > 0 {
		last := updates[len(updates)-1]
		t.lastCursor = [2]uint16{last.x, last.y}
	}
	if err := executeOut(hideCursor); err != nil {
		return err
	}
	t.hiddenCursor = true
	t.buffers[1-t.current].Reset()
	t.current = 1 - t.current
	if err := flushOut(); err != nil {
		return err
	}
	t.frameCount++
	return nil
}
