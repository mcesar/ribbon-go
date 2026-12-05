package status

import (
	"strings"
	"testing"

	"github.com/clipperhouse/displaywidth"
)

type style struct{}

func raw(text string) []Span[style] {
	return []Span[style]{{Content: text}}
}

func text(line []Span[style]) string {
	var b strings.Builder
	for _, s := range line {
		b.WriteString(s.Content)
	}
	return b.String()
}

func pieces() []Piece[style] {
	return []Piece[style]{
		Left(10, raw("main.rs 1/2")),
		Left(3, raw("+5 −2")),
		Left(6, raw("2 open notes")),
		Right(9, raw("K keys")),
		Right(4, raw("n next")),
	}
}

func TestDropsTheLeastImportantPiecesFirst(t *testing.T) {
	wide := text(Fit(pieces(), 80, style{}))
	if displaywidth.String(wide) != 80 {
		t.Errorf("wide width %d", displaywidth.String(wide))
	}
	if !strings.HasPrefix(wide, " main.rs 1/2  ·  +5 −2  ·  2 open notes") {
		t.Errorf("wide %q", wide)
	}
	if !strings.HasSuffix(wide, "K keys   n next ") {
		t.Errorf("wide %q", wide)
	}
	narrow := text(Fit(pieces(), 40, style{}))
	if displaywidth.String(narrow) != 40 {
		t.Errorf("narrow width %d", displaywidth.String(narrow))
	}
	if strings.Contains(narrow, "+5") || strings.Contains(narrow, "n next") {
		t.Errorf("narrow %q", narrow)
	}
	if !strings.Contains(narrow, "main.rs") || !strings.Contains(narrow, "open notes") || !strings.Contains(narrow, "K keys") {
		t.Errorf("narrow %q", narrow)
	}
	if got := text(Fit(pieces(), 14, style{})); !strings.Contains(got, "main.rs 1/2") {
		t.Errorf("14: %q", got)
	}
}

func TestFiltersTheKeys(t *testing.T) {
	rows := HelpRows("copy")
	has := func(key string) bool {
		for _, r := range rows {
			if r.HasKey && r.Key == key {
				return true
			}
		}
		return false
	}
	if !has("Y") {
		t.Error("no Y")
	}
	if has("q") || has("v") {
		t.Error("q or v")
	}
	if len(HelpRows("zzzz")) != 0 {
		t.Error("zzzz")
	}
	if got := Bar(1, 4, 8); got != "▰▰▱▱▱▱▱▱" {
		t.Errorf("bar %q", got)
	}
	if got := Ago(75); got != "1 min ago" {
		t.Errorf("ago %q", got)
	}
}
