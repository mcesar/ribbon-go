package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"ribbon/internal/highlight"
)

// view is `ribbon view FILE`: show the file of an explain request, in the Rex popup ribbon
// opens. A PNG shows as a Kitty image that fits the terminal, until q, Enter or Esc; other
// files show with syntax colors in less.
func view(arguments []string) (int, error) {
	if len(arguments) != 1 {
		return 0, errors.New("usage: ribbon view FILE")
	}
	path := arguments[0]
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if strings.EqualFold(filepath.Ext(path), ".png") {
		return 0, viewImage(data)
	}
	return 0, viewText(path, string(data))
}

// viewText pages the text with syntax colors from the terminal's palette.
func viewText(path, text string) error {
	h, err := highlight.New(highlight.DefaultTheme)
	if err != nil {
		return err
	}
	var out strings.Builder
	for _, line := range h.Highlight(path, strings.Split(strings.TrimSuffix(text, "\n"), "\n")) {
		for _, token := range line {
			switch paint := token.Paint; paint.Kind {
			case highlight.PaintComment:
				fmt.Fprintf(&out, "\x1b[2;3m%s\x1b[0m", token.Text)
			case highlight.PaintAnsi:
				fmt.Fprintf(&out, "\x1b[3%dm%s\x1b[0m", paint.Ansi, token.Text)
			default:
				out.WriteString(token.Text)
			}
		}
		out.WriteByte('\n')
	}
	pager := exec.Command("less", "-R")
	// Not the person's LESS: -F would quit at once on a short file and close the popup.
	pager.Env = append(os.Environ(), "LESS=")
	pager.Stdin, pager.Stdout, pager.Stderr = strings.NewReader(out.String()), os.Stdout, os.Stderr
	return pager.Run()
}

// viewImage shows a PNG with the Kitty graphics protocol, as large as fits without growing
// past its own size, and draws it again when the terminal is resized.
func viewImage(data []byte) error {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	draw := func() {
		size, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
		if err != nil || size.Col == 0 || size.Row == 0 {
			return
		}
		cellW, cellH := 8.0, 16.0
		if size.Xpixel > 0 && size.Ypixel > 0 {
			cellW, cellH = float64(size.Xpixel)/float64(size.Col), float64(size.Ypixel)/float64(size.Row)
		}
		columns, rows := float64(size.Col-1), float64(size.Row-1)
		width, height := float64(config.Width), float64(config.Height)
		fit := min(columns, width/cellW, rows*cellH*width/height/cellW)
		var out strings.Builder
		out.WriteString("\x1b_Ga=d\x1b\\\x1b[2J\x1b[H")
		for rest, first := encoded, true; rest != ""; first = false {
			chunk := rest[:min(len(rest), 4096)]
			rest = rest[len(chunk):]
			more := 0
			if rest != "" {
				more = 1
			}
			control := fmt.Sprintf("m=%d", more)
			if first {
				control = fmt.Sprintf("a=T,f=100,q=2,c=%d,%s", max(int(fit), 1), control)
			}
			fmt.Fprintf(&out, "\x1b_G%s;%s\x1b\\", control, chunk)
		}
		os.Stdout.WriteString(out.String())
	}
	state, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return err
	}
	defer term.Restore(int(os.Stdin.Fd()), state)
	os.Stdout.WriteString("\x1b[?25l")
	defer os.Stdout.WriteString("\x1b_Ga=d\x1b\\\x1b[?25h")
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	defer signal.Stop(resized)
	keys := make(chan byte)
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				close(keys)
				return
			}
			for _, b := range buf[:n] {
				keys <- b
			}
		}
	}()
	draw()
	for {
		select {
		case <-resized:
			draw()
		case key, ok := <-keys:
			if !ok || key == 'q' || key == '\r' || key == 0x1b || key == 3 {
				return nil
			}
		}
	}
}
