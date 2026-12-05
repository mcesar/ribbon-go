package highlight

import (
	"os"
	"strings"
	"testing"
	"time"

	"ribbon/internal/model"

	"github.com/dsnet/try"
)

func TestLanguagesInUseGetARealSyntax(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New(DefaultTheme))
	for _, p := range []string{"a.ts", "a.tsx", "a.js", "a.json", "a.toml", "a.rs", "a.py", "a.sql", "a.yml", "a.md"} {
		if name := h.syntaxFor(p, nil).Name; name == "Plain Text" {
			t.Errorf("%s", p)
		}
	}
}

func TestFindsCommentsInAnyTheme(t *testing.T) {
	defer try.F(t.Fatal)
	h := try.E1(New("base16-ocean.dark"))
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
	check("let", Ansi(redMarker))
	check("number", Ansi(yellowMarker))
	check("a", Ansi(blueMarker))
	check("note", Comment)
	check("total", Plain)
}

func TestUnknownThemeListsTheThemes(t *testing.T) {
	_, err := New("nope")
	want := `unknown theme "nope"; available: terminal, InspiredGitHub, Solarized (dark), Solarized (light), base16-eighties.dark, base16-mocha.dark, base16-ocean.dark, base16-ocean.light`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestFindsTheSyntaxByFirstLine(t *testing.T) {
	h, _ := New(DefaultTheme)
	for line, want := range map[string]string{"#!/usr/bin/env python3": "Python", "#!/bin/bash": "Bourne Again Shell (bash)", "#!/usr/bin/env node": "JavaScript (Babel)", "commit 0123abcd": "Git Log"} {
		if got := h.syntaxFor("script", []string{line}).Name; got != want {
			t.Errorf("%q: got %s, want %s", line, got, want)
		}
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
