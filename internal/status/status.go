// Package status builds the status line: pieces of text with a priority, fitted to the width
// by dropping the least important ones; and the table of keys that the help box (`K`, `F1`)
// lists.
//
// A span is generic over the style type, so this package does not depend on the renderer.
package status

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ribbon/internal/search"

	"github.com/clipperhouse/displaywidth"
	"github.com/samber/lo/it"
)

// Span is a piece of text with one style.
type Span[S any] struct {
	Content string
	Style   S
}

// Styled returns a span of content in style.
func Styled[S any](content string, style S) Span[S] {
	return Span[S]{Content: content, Style: style}
}

// Piece is one piece of the status line. Pieces on the left are where you are and data;
// pieces on the right are keys.
type Piece[S any] struct {
	Spans []Span[S]
	// Priority: higher stays longer when the line is too narrow.
	Priority uint8
	Right    bool
}

// Left returns a piece for the left side.
func Left[S any](priority uint8, spans []Span[S]) Piece[S] {
	return Piece[S]{Spans: spans, Priority: priority, Right: false}
}

// Right returns a piece for the right side.
func Right[S any](priority uint8, spans []Span[S]) Piece[S] {
	return Piece[S]{Spans: spans, Priority: priority, Right: true}
}

func (p Piece[S]) width() int { return spansWidth(p.Spans) }

func spansWidth[S any](spans []Span[S]) int {
	return it.SumBy(slices.Values(spans), func(s Span[S]) int { return displaywidth.String(s.Content) })
}

const (
	leftGap  = "  ·  "
	rightGap = "   "
)

// Fit fits the pieces in `width` columns: the left ones from the left, the right ones
// against the right edge. While they do not fit, the piece with the lowest priority goes
// (the later one of two with the same priority). The result is the spans of the line.
func Fit[S any](pieces []Piece[S], columns int, style S) []Span[S] {
	kept := slices.DeleteFunc(slices.Clone(pieces), func(p Piece[S]) bool { return p.width() == 0 })
	side := func(right bool, gap string) int {
		sum, count := 0, 0
		for _, p := range kept {
			if p.Right == right {
				sum += p.width()
				count++
			}
		}
		return sum + displaywidth.String(gap)*max(count-1, 0)
	}
	needed := func() int {
		left, right := side(false, leftGap), side(true, rightGap)
		// A space at each edge, and two between the sides.
		between := 0
		if left > 0 && right > 0 {
			between = 2
		}
		return 2 + left + right + between
	}
	for len(kept) > 0 && needed() > columns {
		lowest := slices.MinFunc(kept, func(a, b Piece[S]) int { return cmp.Compare(a.Priority, b.Priority) }).Priority
		last := 0
		for i, k := range slices.Backward(kept) {
			if k.Priority == lowest {
				last = i
				break
			}
		}
		kept = append(kept[:last], kept[last+1:]...)
	}
	spans := []Span[S]{Styled(" ", style)}
	join := func(spans []Span[S], right bool, gap string) []Span[S] {
		i := 0
		for _, piece := range kept {
			if piece.Right != right {
				continue
			}
			if i > 0 {
				spans = append(spans, Styled(gap, style))
			}
			spans = append(spans, piece.Spans...)
			i++
		}
		return spans
	}
	spans = join(spans, false, leftGap)
	used := spansWidth(spans)
	rightWidth := spansWidth(join(nil, true, rightGap))
	pad := max(columns-(used+rightWidth+1), 0)
	spans = append(spans, Styled(strings.Repeat(" ", pad), style))
	spans = join(spans, true, rightGap)
	spans = append(spans, Styled(" ", style))
	return spans
}

// Bar is a bar of `cells` cells, filled in proportion to `done` of `total`.
func Bar(done, total, cells int) string {
	filled := 0
	if total != 0 {
		filled = min((done*cells+total/2)/total, cells)
	}
	return strings.Repeat("▰", filled) + strings.Repeat("▱", cells-filled)
}

// Ago gives "5s ago", "3 min ago", "2 h ago".
func Ago(seconds uint64) string {
	switch {
	case seconds <= 4:
		return "just now"
	case seconds <= 59:
		return fmt.Sprintf("%ds ago", seconds)
	case seconds <= 3599:
		return fmt.Sprintf("%d min ago", seconds/60)
	default:
		return fmt.Sprintf("%d h ago", seconds/3600)
	}
}

// KeyHelp is one key of the help box and what it does.
type KeyHelp struct {
	Key  string
	Text string
}

// KeyGroup is a titled group of keys.
type KeyGroup struct {
	Title string
	Keys  []KeyHelp
}

// Keys is every key, by group, for the help box.
var Keys = []KeyGroup{
	{"Move", []KeyHelp{
		{"j / k, arrows, wheel", "scroll"},
		{"space / Shift-space, PgDn / PgUp", "page down / up"},
		{"d / u", "half page down / up"},
		{"g / G", "top / end"},
		{"h / l, H / L, 0", "scroll sideways"},
		{":", "go to lines by number: 42, 40-52, o42 (old side), main.rs:42"},
		{"/", "search; then n / N for the next / previous match, Esc clears"},
	}},
	{"Changes and files", []KeyHelp{
		{"n / N", "next / previous change"},
		{"] / [", "next / previous file"},
		{"f, Tab", "file list (type to filter)"},
		{"m", "on moved code: go to the other end of the move"},
		{"r", "on a repeated edit: list every place it is made"},
		{"B", "who wrote the lines the change removes"},
		{"U", "next changed lines no test ran"},
		{"t / T", "next / previous stop of the guided tour"},
	}},
	{"View", []KeyHelp{
		{"c", "whole file / changes only"},
		{"z / Z", "open the fold on screen / close every opened fold"},
		{"w", "wrap long lines"},
		{"s", "split / unified layout"},
		{"< / >", "old side alone / new side alone"},
	}},
	{"Select and copy", []KeyHelp{
		{"v", "select lines with the keyboard: j/k extend, o other end, J/K move"},
		{"click the line numbers", "select whole lines"},
		{"y", "copy the selection; with none, a menu: path, file name, path:line, change"},
		{"Y", "copy the change as a patch"},
		{"e", "open the editor at the line"},
		{"click a word", "highlight its uses; click it again or Esc to clear"},
		{"i, Ctrl-click, Alt-click", "where the clicked (or selected) name is defined; in the box, click a name to go on, Backspace back"},
		{"Esc", "clear the selection"},
	}},
	{"Notes and Claude", []KeyHelp{
		{"a", "add a note for Claude on the selected lines; with none, on the lines of the note picked with } / { (the last one saved)"},
		{"?", "ask Claude about the selected lines"},
		{"} then ?", "on an answered question or explain request: ask a follow-up, which the same Claude session answers in its thread"},
		{"E", "pseudo code or a diagram of the selected lines, from Claude, in a Rex popup (a headless Claude writes pseudo code when the claude command is installed); with no selection, on a request picked with } / {, open it again"},
		{"} / {", "next / previous note"},
		{"A", "list of all notes"},
		{"x", "delete the note picked with } / {"},
		{"S", "send the open notes to Claude's pane in Rex (the same Rex session); questions and E requests go on their own"},
		{"F / D", "on a finding: fix it (Claude does) / dismiss it"},
	}},
	{"Review", []KeyHelp{
		{"R", "mark the change reviewed, and go to the next one"},
		{"P", "in ribbon pr: post a review (comment, approve, request changes)"},
		{"Ctrl-P", "in the note box, in ribbon pr: post the note as a comment"},
		{"Ctrl-R", "restart ribbon where it is, to run a new build; the status line says when there is one"},
	}},
	{"Quit", []KeyHelp{
		{"q", "quit"},
		{"Q", "quit, and stop git difftool's file loop"},
		{"K, F1", "this list"},
	}},
}

// HelpRow is a row of the help box: a group title (HasKey false, the title in Text) or a key.
type HelpRow struct {
	Key    string
	HasKey bool
	Text   string
}

// HelpRows gives the rows of the help box for a filter: group titles and keys. A filter
// keeps the keys whose words all appear in the key or its text.
func HelpRows(filter string) []HelpRow {
	var words []string
	for w := range strings.FieldsSeq(filter) {
		words = append(words, strings.ToLower(w))
	}
	var rows []HelpRow
	for _, group := range Keys {
		var matching []KeyHelp
		for _, key := range group.Keys {
			if search.HasAllWords(strings.ToLower(key.Key+" "+key.Text), words) {
				matching = append(matching, key)
			}
		}
		if len(matching) == 0 {
			continue
		}
		rows = append(rows, HelpRow{Text: group.Title})
		for _, key := range matching {
			rows = append(rows, HelpRow{Key: key.Key, HasKey: true, Text: key.Text})
		}
	}
	return rows
}
