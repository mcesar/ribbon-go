package highlight

import (
	"os"
	"strings"
	"testing"
	"time"

	"ribbon/internal/model"

	"github.com/dsnet/try"
)

func TestLanguagesInUseGetARealLexer(t *testing.T) {
	for _, p := range []string{"a.ts", "a.tsx", "a.js", "a.json", "a.toml", "a.rs", "a.py", "a.sql", "a.yml", "a.md", "a.go", "Makefile"} {
		if name := lexerFor(p, nil).Config().Name; name == "plaintext" {
			t.Errorf("%s", p)
		}
	}
}

func TestFindsCommentsInAnyTheme(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New("monokai"))
	lines := []string{"let a = 1 // note", "/* block", "   still */ b()"}
	ranges := h.CommentRanges("a.ts", lines, []bool{true, true, true})
	want := []string{"// note", "/* block", "   still */"}
	for i, w := range want {
		if len(ranges[i]) == 0 {
			t.Fatalf("line %d has no comment", i)
		}
		r := ranges[i][0]
		if got := lines[i][r.Start:r.End]; got != w {
			t.Errorf("line %d: got %q, want %q", i, got, w)
		}
	}
}

func TestRustDocCommentsAreComments(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New(DefaultTheme))
	lines := []string{"/// doc", "//! doc", "/** doc", "  more */ x // note", "/* plain", " */", "//// plain"}
	for i, ranges := range h.CommentRanges("a.rs", lines, []bool{true, true, true, true, true, true, true}) {
		if len(ranges) == 0 {
			t.Errorf("line %d has no comment", i)
		}
	}
}

func TestTerminalThemeUsesThePalette(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New(DefaultTheme))
	lines := []string{"let total: number = 'a' // note"}
	tokens := h.Highlight("a.ts", lines)[0]
	paintOf := func(needle string) (Paint, bool) {
		for _, tok := range tokens {
			if strings.TrimSpace(tok.Text) == needle {
				return tok.Paint, true
			}
		}
		return Paint{}, false
	}
	check := func(needle string, want Paint) {
		t.Helper()
		got, ok := paintOf(needle)
		if !ok || got != want {
			t.Errorf("%s: got %v (%v), want %v; tokens %v", needle, got, ok, want, tokens)
		}
	}
	check("let", Ansi(red))
	check("number", Ansi(yellow))
	check("'a'", Ansi(blue))
	check("// note", Comment)
	check("total", Plain)
}

func TestUnknownThemeListsTheThemes(t *testing.T) {
	_, err := New("nope")
	if err == nil || !strings.HasPrefix(err.Error(), `unknown theme "nope"; available: terminal, `) || !strings.Contains(err.Error(), "monokai") {
		t.Fatalf("got %v", err)
	}
}

func TestThemeColors(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New("Monokai"))
	if bg, fg, ok := h.Colors(); !ok || bg != (Rgb{0x27, 0x28, 0x22}) || fg != (Rgb{0xf8, 0xf8, 0xf2}) {
		t.Errorf("got %v %v %v", bg, fg, ok)
	}
	tokens := h.Highlight("a.go", []string{"func main() {}"})[0]
	if tokens[0].Text != "func" || tokens[0].Paint.Kind != PaintRgb {
		t.Errorf("got %v", tokens)
	}
}

func TestFindsTheLexerByFirstLine(t *testing.T) {
	for line, want := range map[string]string{"#!/usr/bin/env python3": "Python", "#!/bin/bash": "Bash", "#!/usr/bin/env node": "JavaScript", "#!/bin/sh -e": "Bash"} {
		if got := lexerFor("script", []string{line}).Config().Name; got != want {
			t.Errorf("%q: got %s, want %s", line, got, want)
		}
	}
}

func TestTokensCoverEveryLine(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New(DefaultTheme))
	lines := []string{"package main", "", "\t// a \"comment\"", "func f() string { return `x` }", "\r"}
	for i, tokens := range h.Highlight("a.go", lines) {
		var b strings.Builder
		for _, tok := range tokens {
			b.WriteString(tok.Text)
		}
		if b.String() != lines[i] {
			t.Errorf("line %d: got %q", i, b.String())
		}
	}
}

func TestCommentRangesOnlyParseWantedLines(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New(DefaultTheme))
	lines := []string{"/* a", "b */", "c // d"}
	ranges := h.CommentRanges("a.c", lines, []bool{false, true, true})
	if len(ranges[0]) != 0 || len(ranges[2]) != 1 || lines[2][ranges[2][0].Start:] != "// d" {
		t.Errorf("got %v", ranges)
	}
}

// TestTimeHighlight times one file: `RIBBON_TIME=file go test -run TimeHighlight -v`.
func TestTimeHighlight(t *testing.T) {
	defer try.F(t.Fatal)
	path := os.Getenv("RIBBON_TIME")
	if path == "" {
		t.Skip("set RIBBON_TIME to a file")
	}
	text := try.E1(os.ReadFile(path))
	lines := model.SplitLines(string(text))
	start := time.Now()
	h := try.E1(New(DefaultTheme))
	t.Logf("load: %v", time.Since(start))
	start = time.Now()
	h.Highlight(path, lines)
	t.Logf("highlight %d lines: %v", len(lines), time.Since(start))
}
