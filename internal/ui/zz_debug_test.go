package ui

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"testing"
)

func TestZZDebug(t *testing.T) {
	var got bytes.Buffer
	saved := out
	out = bufio.NewWriter(&got)
	defer func() { out = saved }()
	term, _ := NewTerminal()
	term.size = func() (uint16, uint16, error) { return 20, 3, nil }
	term.Autoresize()
	bg := RgbColor(0x25, 0x28, 0x34)
	frame := func(text string) {
		term.Draw(func(buf *Buffer) {
			clearArea(buf, Rect{0, 1, 20, 1}, Style{}.WithBg(bg))
			buf.SetStringn(0, 1, text, 20, Style{}.WithBg(bg))
		})
	}
	frame("hello world abcdef")
	got.WriteString("\n----\n")
	frame("llo")
	out.Flush()
	os.WriteFile("/private/tmp/claude-501/s/583826062568/scratchpad/uvtest/out.bin", got.Bytes(), 0o644)
	fmt.Printf("%q\n", got.String())
}
