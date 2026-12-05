// Package termcolors asks the terminal for its background and palette colors (OSC 11 and
// OSC 4), so the ribbon images match the terminal's color scheme, and whether it shows Kitty
// graphics. Call in raw mode, before reading input events.
package termcolors

import (
	"bytes"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"ribbon/internal/highlight"
)

// TermColors holds the colors the terminal reported. A color it did not report is nil.
type TermColors struct {
	Foreground *highlight.Rgb
	Background *highlight.Rgb
	Red        *highlight.Rgb
	Green      *highlight.Rgb
	Blue       *highlight.Rgb
	// KittyGraphics: the terminal answered the Kitty graphics query with OK.
	KittyGraphics bool
}

const timeout = 400 * time.Millisecond

// kittyQuery is a Kitty graphics query: a 1x1 RGB image that is checked but not stored.
// Terminals that support the protocol answer `ESC _ G i=31;OK ESC \`; others ignore it.
const kittyQuery = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"

// Query asks the terminal. Every terminal answers the primary device attributes request
// (`CSI c`), so its reply marks the end of the color replies, and a terminal that ignores the
// color queries costs no waiting.
func Query() TermColors {
	// A raw descriptor, not an os.File: Go could put an os.File in non-blocking mode for its
	// poller, and the reads below expect a plain blocking descriptor.
	fd, err := unix.Open("/dev/tty", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return TermColors{}
	}
	defer unix.Close(fd)
	// Raw mode, so the replies are neither echoed nor held back until a newline.
	if state, err := term.MakeRaw(fd); err == nil {
		defer term.Restore(fd, state)
	}
	request := []byte("\x1b]10;?\x1b\\\x1b]11;?\x1b\\\x1b]4;1;?\x1b\\\x1b]4;2;?\x1b\\\x1b]4;4;?\x1b\\" + kittyQuery + "\x1b[c")
	for len(request) > 0 {
		n, err := unix.Write(fd, request)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return TermColors{}
		}
		request = request[n:]
	}

	var reply []byte
	deadline := time.Now().Add(timeout)
	for !hasDeviceAttributes(reply) {
		left := time.Until(deadline)
		if left <= 0 || !readable(fd, left) {
			break
		}
		var chunk [512]byte
		n, err := unix.Read(fd, chunk[:])
		// Go's runtime handles signals (SIGCHLD, SIGWINCH), so a system call can be
		// interrupted; it is retried.
		for err == unix.EINTR {
			n, err = unix.Read(fd, chunk[:])
		}
		if n <= 0 || err != nil {
			break
		}
		reply = append(reply, chunk[:n]...)
	}
	return parse(strings.ToValidUTF8(string(reply), "�"))
}

// readable waits until the tty has input. Uses select(): macOS poll() does not support
// /dev/tty and reports it ready at once, which would leave the read below blocked forever.
//
// An interrupted select is retried with the time that remains.
func readable(fd int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		tv := unix.NsecToTimeval(wait.Nanoseconds())
		var set unix.FdSet
		set.Zero()
		set.Set(fd)
		n, err := unix.Select(fd+1, &set, nil, nil, &tv)
		if err == unix.EINTR {
			if wait = time.Until(deadline); wait > 0 {
				continue
			}
			return false
		}
		return err == nil && n > 0 && set.IsSet(fd)
	}
}

// hasDeviceAttributes finds `ESC [ ? ... c`.
func hasDeviceAttributes(reply []byte) bool {
	i := bytes.Index(reply, []byte("\x1b[?"))
	return i >= 0 && bytes.IndexByte(reply[i:], 'c') >= 0
}

func parse(reply string) TermColors {
	colorAfter := func(prefix string) *highlight.Rgb {
		_, after, ok := strings.Cut(reply, prefix)
		if !ok {
			return nil
		}
		return parseRgb(after)
	}
	return TermColors{
		Foreground:    colorAfter("]10;rgb:"),
		Background:    colorAfter("]11;rgb:"),
		Red:           colorAfter("]4;1;rgb:"),
		Green:         colorAfter("]4;2;rgb:"),
		Blue:          colorAfter("]4;4;rgb:"),
		KittyGraphics: strings.Contains(reply, "_Gi=31;OK"),
	}
}

// parseRgb reads `rrrr/gggg/bbbb` with 1 to 4 hex digits per channel, scaled to 8 bits.
func parseRgb(text string) *highlight.Rgb {
	channels := strings.SplitN(text, "/", 3)
	if len(channels) < 3 {
		return nil
	}
	var rgb highlight.Rgb
	for i, piece := range channels {
		digits := piece[:len(piece)-len(strings.TrimLeft(piece, "0123456789abcdefABCDEF"))]
		value, err := strconv.ParseUint(digits, 16, 32)
		// No terminal sends eight or more digits.
		if err != nil || len(digits) >= 8 {
			return nil
		}
		top := uint32(1)<<(4*uint32(len(digits))) - 1
		rgb[i] = uint8(uint32(value) * 255 / top)
	}
	return &rgb
}
