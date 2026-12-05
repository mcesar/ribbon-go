// Package selection is text selection on one side of the view, and copying it to the
// clipboard. It lives in internal/select, but `select` is a Go keyword, so the package has
// another name.
package selection

import (
	"encoding/base64"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/clipperhouse/displaywidth"
)

// TabWidth is the screen columns of a tab, as drawn.
const TabWidth = 4

// Selection is a selection on one side, in that side's stream rows and text columns. The
// text column counts from the start of the line, so the selection stays on the same text
// when the view scrolls. Anchor and Head are (row, column).
type Selection struct {
	OldSide bool
	Anchor  [2]int
	Head    [2]int
}

func lessOrEqual(a, b [2]int) bool {
	return slices.Compare(a[:], b[:]) <= 0
}

// Bounds gives the first and last cell, in reading order. Both are selected.
func (s Selection) Bounds() ([2]int, [2]int) {
	if lessOrEqual(s.Anchor, s.Head) {
		return s.Anchor, s.Head
	}
	return s.Head, s.Anchor
}

// Columns gives the selected columns of one row, end excluded, or false when the row is
// outside. An open end is math.MaxInt.
func (s Selection) Columns(row int) (int, int, bool) {
	start, end := s.Bounds()
	if row < start[0] || row > end[0] {
		return 0, 0, false
	}
	from := 0
	if row == start[0] {
		from = start[1]
	}
	to := math.MaxInt
	if row == end[0] {
		to = end[1] + 1
	}
	return from, to, true
}

func charWidth(c rune) int {
	if c == '\t' {
		return TabWidth
	}
	return displaywidth.Rune(c)
}

// LineWidth is the display width of a line, with tabs drawn as spaces.
func LineWidth(line string) int {
	sum := 0
	for _, c := range line {
		sum += charWidth(c)
	}
	return sum
}

// SliceColumns gives the characters of `line` that are drawn in columns `from..to`. A
// character that is only partly inside counts as inside.
func SliceColumns(line string, from, to int) string {
	start, end := -1, len(line)
	column := 0
	for b, c := range line {
		next := column + charWidth(c)
		if start < 0 && next > from {
			start = b
		}
		if column >= to {
			end = b
			break
		}
		column = next
	}
	if start >= 0 && start < end {
		return line[start:end]
	}
	return ""
}

// Copy copies text to the system clipboard. OSC 52 asks the terminal to do it, which also
// works over ssh; on a local Mac, pbcopy does it too, for terminals that do not allow OSC 52.
func Copy(text string) error {
	if _, ssh := os.LookupEnv("SSH_TTY"); runtime.GOOS == "darwin" && !ssh {
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(text)
		_ = cmd.Run()
	}
	data := base64.StdEncoding.EncodeToString([]byte(text))
	_, err := os.Stdout.Write([]byte("\x1b]52;c;" + data + "\x07"))
	return err
}
