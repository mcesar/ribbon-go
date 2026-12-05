package ui

import (
	"bytes"
	"errors"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"golang.org/x/sys/unix"

	"ribbon/internal/config"
)

// This file reads input events from the tty. ultraviolet decodes the escape sequences, and
// keyCode maps its keys to config.KeyCode.

// KeyEventKind tells a press from a repeat or a release.
type KeyEventKind uint8

const (
	Press KeyEventKind = iota
	Repeat
	Release
)

// KeyEvent is a key. Code and Modifiers use the config package's types, so keys from the
// config file compare with ==.
type KeyEvent struct {
	Code      config.KeyCode
	Modifiers config.KeyModifiers
	Kind      KeyEventKind
}

// NewKeyEvent is a press.
func NewKeyEvent(code config.KeyCode, modifiers config.KeyModifiers) KeyEvent {
	return KeyEvent{Code: code, Modifiers: modifiers, Kind: Press}
}

// MouseButton is a mouse button.
type MouseButton uint8

const (
	ButtonLeft MouseButton = iota
	ButtonRight
	ButtonMiddle
)

// MouseEventKind is what the mouse did; Down, Up and Drag carry a button.
type MouseEventKind uint8

const (
	MouseDown MouseEventKind = iota
	MouseUp
	MouseDrag
	MouseMoved
	ScrollDown
	ScrollUp
	ScrollLeft
	ScrollRight
)

// MouseEvent is a mouse action at a 0-based cell.
type MouseEvent struct {
	Kind      MouseEventKind
	Button    MouseButton
	Column    uint16
	Row       uint16
	Modifiers config.KeyModifiers
}

// EventKind names the kinds of Event.
type EventKind uint8

const (
	EventFocusGained EventKind = iota
	EventFocusLost
	EventKey
	EventMouse
	EventPaste
	EventResize
)

// Event is one input event. Key, Mouse, Paste and the Resize size are set for their kinds.
type Event struct {
	Kind          EventKind
	Key           KeyEvent
	Mouse         MouseEvent
	Paste         string
	Width, Height uint16
}

func keyEvent(k KeyEvent) Event { return Event{Kind: EventKey, Key: k} }

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// decode turns the start of buf into events and returns how many bytes it used. It stops at
// a sequence that may still be incomplete, unless final is set. A lone ESC is the Esc key
// when escFinal is set.
func decode(buf []byte, escFinal, final bool) ([]Event, int) {
	var d uv.EventDecoder
	var events []Event
	used := 0
	for used < len(buf) {
		rest := buf[used:]
		if bytes.HasPrefix(rest, []byte(pasteStart)) {
			end := bytes.Index(rest[len(pasteStart):], []byte(pasteEnd))
			if end < 0 {
				return events, used
			}
			text := strings.ToValidUTF8(string(rest[len(pasteStart):len(pasteStart)+end]), "�")
			events = append(events, Event{Kind: EventPaste, Paste: text})
			used += len(pasteStart) + end + len(pasteEnd)
			continue
		}
		n, e := d.Decode(rest)
		if n == len(rest) && !final {
			_, unknown := e.(uv.UnknownEvent)
			_, unknownCsi := e.(uv.UnknownCsiEvent)
			esc := rest[0] == 0x1b
			if (esc && n == 1 && !escFinal) || (unknown && rest[0] >= 0x80) ||
				(esc && n > 1 && (unknown || unknownCsi || (n == 2 && (rest[1] == '[' || rest[1] == 'O')))) {
				return events, used
			}
		}
		if event, ok := convert(e, rest[:n]); ok {
			events = append(events, event)
		}
		used += n
	}
	return events, used
}

func modifiers(m uv.KeyMod) config.KeyModifiers {
	var out config.KeyModifiers
	for _, p := range [...]struct {
		from uv.KeyMod
		to   config.KeyModifiers
	}{{uv.ModShift, config.ModShift}, {uv.ModCtrl, config.ModControl}, {uv.ModAlt, config.ModAlt},
		{uv.ModSuper, config.ModSuper}, {uv.ModHyper, config.ModHyper}, {uv.ModMeta, config.ModMeta}} {
		if m.Contains(p.from) {
			out |= p.to
		}
	}
	return out
}

var specialKeys = map[rune]config.KeyKind{
	uv.KeyBackspace: config.KeyBackspace, uv.KeyEnter: config.KeyEnter, uv.KeyKpEnter: config.KeyEnter,
	uv.KeyEscape: config.KeyEsc, uv.KeyTab: config.KeyTab,
	uv.KeyLeft: config.KeyLeft, uv.KeyRight: config.KeyRight, uv.KeyUp: config.KeyUp, uv.KeyDown: config.KeyDown,
	uv.KeyHome: config.KeyHome, uv.KeyEnd: config.KeyEnd, uv.KeyPgUp: config.KeyPageUp, uv.KeyPgDown: config.KeyPageDown,
	uv.KeyDelete: config.KeyDelete, uv.KeyInsert: config.KeyInsert, uv.KeyKpBegin: config.KeyKeypadBegin,
	uv.KeyKpLeft: config.KeyLeft, uv.KeyKpRight: config.KeyRight, uv.KeyKpUp: config.KeyUp, uv.KeyKpDown: config.KeyDown,
	uv.KeyKpHome: config.KeyHome, uv.KeyKpEnd: config.KeyEnd, uv.KeyKpPgUp: config.KeyPageUp,
	uv.KeyKpPgDown: config.KeyPageDown, uv.KeyKpDelete: config.KeyDelete, uv.KeyKpInsert: config.KeyInsert,
	uv.KeyCapsLock: config.KeyCapsLock, uv.KeyScrollLock: config.KeyScrollLock, uv.KeyNumLock: config.KeyNumLock,
	uv.KeyPrintScreen: config.KeyPrintScreen, uv.KeyPause: config.KeyPause, uv.KeyMenu: config.KeyMenu,
}

// keyCode maps a decoded key to a key code and modifiers. raw is the key's bytes.
func keyCode(k uv.Key, raw []byte) (config.KeyCode, config.KeyModifiers, bool) {
	mods := modifiers(k.Mod)
	if kind, ok := specialKeys[k.Code]; ok {
		switch {
		case kind == config.KeyTab && mods&config.ModShift != 0:
			kind = config.KeyBackTab
		case kind == config.KeyEsc && string(raw) == "\x1b\x1b":
			mods = 0
		}
		return config.Code(kind), mods, true
	}
	switch c := k.Code; {
	case c >= uv.KeyF1 && c <= uv.KeyF63:
		return config.KeyCode{Kind: config.KeyF, Char: c - uv.KeyF1 + 1}, mods, true
	case c >= uv.KeyKp0 && c <= uv.KeyKp9:
		return config.Char('0' + c - uv.KeyKp0), mods, true
	case c >= uv.KeyMediaPlay && c <= uv.KeyMute:
		return config.KeyCode{Kind: config.KeyMedia, Char: c - uv.KeyMediaPlay}, mods, true
	case c >= uv.KeyLeftShift && c <= uv.KeyIsoLevel5Shift:
		// config lists Control before Alt; ultraviolet lists Alt first.
		index := c - uv.KeyLeftShift
		if index < 12 && (index%6 == 1 || index%6 == 2) {
			index += 3 - 2*(index%6)
		}
		return config.KeyCode{Kind: config.KeyModifier, Char: index}, mods, true
	case c > unicode.MaxRune:
		return config.KeyCode{}, 0, false
	}
	if len(raw) == 1 && raw[0] >= 0x1c && raw[0] <= 0x1f {
		return config.Char('4' + rune(raw[0]-0x1c)), config.ModControl, true
	}
	c := k.Code
	kitty := bytes.HasPrefix(raw, []byte("\x1b[")) && raw[len(raw)-1] == 'u'
	switch {
	case kitty && k.ShiftedCode != 0 && mods&config.ModShift != 0:
		c, mods = k.ShiftedCode, mods&^config.ModShift
	case !kitty && k.ShiftedCode != 0:
		c = k.ShiftedCode
	}
	if !kitty && unicode.IsUpper(c) {
		mods |= config.ModShift
	}
	return config.Char(c), mods, true
}

var mouseButtons = map[uv.MouseButton]MouseButton{uv.MouseLeft: ButtonLeft, uv.MouseRight: ButtonRight, uv.MouseMiddle: ButtonMiddle}

var wheels = map[uv.MouseButton]MouseEventKind{
	uv.MouseWheelUp: ScrollUp, uv.MouseWheelDown: ScrollDown, uv.MouseWheelLeft: ScrollLeft, uv.MouseWheelRight: ScrollRight,
}

func mouse(kind MouseEventKind, m uv.Mouse) (Event, bool) {
	button, ok := mouseButtons[m.Button]
	switch {
	case kind == MouseDrag && !ok:
		kind = MouseMoved
	case kind == ScrollDown:
		if kind, ok = wheels[m.Button]; !ok {
			return Event{}, false
		}
	case !ok:
		return Event{}, false
	}
	return Event{Kind: EventMouse, Mouse: MouseEvent{Kind: kind, Button: button, Column: uint16(m.X), Row: uint16(m.Y), Modifiers: modifiers(m.Mod)}}, true
}

// convert maps a decoded event; replies to terminal queries and unknown input give false.
func convert(e uv.Event, raw []byte) (Event, bool) {
	key := func(k uv.Key, kind KeyEventKind) (Event, bool) {
		code, mods, ok := keyCode(k, raw)
		if kind == Press && k.IsRepeat {
			kind = Repeat
		}
		return keyEvent(KeyEvent{Code: code, Modifiers: mods, Kind: kind}), ok
	}
	switch e := e.(type) {
	case uv.KeyPressEvent:
		return key(uv.Key(e), Press)
	case uv.KeyReleaseEvent:
		return key(uv.Key(e), Release)
	case uv.MouseClickEvent:
		return mouse(MouseDown, uv.Mouse(e))
	case uv.MouseReleaseEvent:
		return mouse(MouseUp, uv.Mouse(e))
	case uv.MouseMotionEvent:
		return mouse(MouseDrag, uv.Mouse(e))
	case uv.MouseWheelEvent:
		return mouse(ScrollDown, uv.Mouse(e))
	case uv.FocusEvent:
		return Event{Kind: EventFocusGained}, true
	case uv.BlurEvent:
		return Event{Kind: EventFocusLost}, true
	}
	return Event{}, false
}

const ttyBufferSize = 1024

// partialWait is how long an incomplete escape sequence waits for the rest of its bytes.
const partialWait = 100 * time.Millisecond

// eventSource reads the tty, and a pipe the resize signal writes to. It reads only when
// asked, so an editor started on the same tty gets every key.
type eventSource struct {
	tty, winchR int
	pending     []byte
	more        bool
	lastRead    time.Time
	events      []Event
}

func newEventSource() (*eventSource, error) {
	fd, _, err := ttyFd()
	if err != nil {
		return nil, err
	}
	var pipe [2]int
	if err := unix.Pipe(pipe[:]); err != nil {
		return nil, err
	}
	for _, p := range pipe {
		_ = unix.SetNonblock(p, true)
		unix.CloseOnExec(p)
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGWINCH)
	go func() {
		for range signals {
			_, _ = unix.Write(pipe[1], []byte{0})
		}
	}()
	return &eventSource{tty: fd, winchR: pipe[0]}, nil
}

// readComplete reads what is there; a would-block read counts as nothing read.
func readComplete(fd int, buf []byte) (int, error) {
	for {
		n, err := unix.Read(fd, buf)
		switch {
		case err == unix.EAGAIN:
			return 0, nil
		case err == unix.EINTR:
			continue
		case err != nil:
			return 0, err
		}
		return n, nil
	}
}

// waitReadable waits for either descriptor, with select (macOS poll does not work on ttys).
// A nil timeout waits forever. Returns which are readable.
func waitReadable(a, b int, timeout time.Duration) (bool, bool, error) {
	var set unix.FdSet
	set.Set(a)
	set.Set(b)
	var tv *unix.Timeval
	if timeout >= 0 {
		tv = new(unix.NsecToTimeval(timeout.Nanoseconds()))
	}
	n, err := unix.Select(max(a, b)+1, &set, nil, nil, tv)
	if err != nil || n <= 0 {
		return false, false, err
	}
	return set.IsSet(a), set.IsSet(b), nil
}

func (s *eventSource) decode(final bool) {
	events, used := decode(s.pending, !s.more, final)
	s.events = append(s.events, events...)
	s.pending = s.pending[used:]
}

// poll waits up to timeout (nil: forever) for an event and queues it.
func (s *eventSource) poll(timeout time.Duration) (bool, error) {
	start := time.Now()
	for len(s.events) == 0 {
		wait := forever
		if timeout >= 0 {
			wait = max(timeout-time.Since(start), 0)
		}
		// An unfinished paste waits for its end marker; other partial sequences expire.
		partial := len(s.pending) > 0 && !bytes.HasPrefix(s.pending, []byte(pasteStart))
		if expire := max(partialWait-time.Since(s.lastRead), 0); partial && (wait < 0 || wait > expire) {
			wait = expire
		}
		ttyReady, winchReady, err := waitReadable(s.tty, s.winchR, wait)
		switch {
		case err == unix.EINTR:
			continue
		case err != nil:
			return false, err
		}
		if ttyReady {
			var buf [ttyBufferSize]byte
			n, err := readComplete(s.tty, buf[:])
			if err != nil {
				return false, err
			}
			s.pending = append(s.pending, buf[:n]...)
			s.more, s.lastRead = n == ttyBufferSize, time.Now()
			s.decode(false)
		} else if partial && time.Since(s.lastRead) >= partialWait {
			s.decode(true)
		}
		if winchReady {
			var buf [64]byte
			for n, _ := readComplete(s.winchR, buf[:]); n > 0; n, _ = readComplete(s.winchR, buf[:]) {
			}
			w, h, err := terminalSize()
			if err != nil {
				return false, err
			}
			s.events = append(s.events, Event{Kind: EventResize, Width: w, Height: h})
		}
		if len(s.events) == 0 && timeout >= 0 && time.Since(start) >= timeout {
			return false, nil
		}
	}
	return true, nil
}

// forever is a timeout that never ends.
const forever time.Duration = -1

// reader serializes the reads of the one event source.
var reader sync.Mutex

var theSource = sync.OnceValues(func() (*eventSource, error) {
	s, err := newEventSource()
	if err != nil {
		return nil, errors.New("failed to initialize input reader")
	}
	return s, nil
})

// pollEvent tells whether an event is ready within the timeout.
func pollEvent(timeout time.Duration) (bool, error) {
	reader.Lock()
	defer reader.Unlock()
	s, err := theSource()
	if err != nil {
		return false, err
	}
	return s.poll(timeout)
}

// readEvent returns the next event, waiting as long as it takes.
func readEvent() (Event, error) {
	reader.Lock()
	defer reader.Unlock()
	s, err := theSource()
	if err != nil {
		return Event{}, err
	}
	if _, err := s.poll(forever); err != nil {
		return Event{}, err
	}
	e := s.events[0]
	s.events = s.events[1:]
	return e, nil
}
