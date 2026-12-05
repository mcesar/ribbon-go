// Package repeats finds the same edit made in many places, such as `fetch(url)` becoming
// `fetch(url, ctx)` in 30 calls: changes whose removed and added words are the same,
// wherever they are.
package repeats

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ribbon/internal/edits"
	"ribbon/internal/model"

	"github.com/samber/lo/it"
)

// Place is one change: a file and a block index in it.
type Place struct {
	File, Block int
}

// Group is one edit and every change that makes it, in stream order.
type Group struct {
	Places []Place
	// What is a short description, such as "adds `, ctx`" or "`old` → `new`".
	What string
}

// Pair is the removed and the added text of one changed line pair.
type Pair struct {
	Old, New string
}

func squash(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// slice returns `line[start:end]`, or false for a reversed or out-of-bounds range, or an end
// off a character boundary.
func slice(line string, start, end int) (string, bool) {
	if start < 0 || start > end || end > len(line) {
		return "", false
	}
	boundary := func(i int) bool { return i == 0 || i == len(line) || utf8.RuneStart(line[i]) }
	if !boundary(start) || !boundary(end) {
		return "", false
	}
	return line[start:end], true
}

// words joins the word ranges of a line. Ranges next to each other (or apart only by
// spaces) are one piece of the edit.
func words(line string, ranges []model.Range) string {
	var pieces []model.Range
	for _, r := range ranges {
		if n := len(pieces); n > 0 {
			last := &pieces[n-1]
			if gap, ok := slice(line, last.End, r.Start); ok && strings.TrimSpace(gap) == "" {
				last.End = r.End
				continue
			}
		}
		pieces = append(pieces, r)
	}
	parts := it.FilterMap(slices.Values(pieces), func(r edits.Range) (string, bool) {
		text, ok := slice(line, r.Start, r.End)
		return squash(text), ok
	})
	return strings.Join(slices.Collect(parts), " … ")
}

// signature is an edit's text: for each changed line pair, the removed and the added words
// (whole lines, without spacing, when a line has no word changes or the line counts differ).
func signature(m *model.Model, block model.Block) []Pair {
	oldCount, newCount := block.A1-block.A0, block.B1-block.B0
	if oldCount == newCount {
		// The same edit on several lines of one change is still that one edit.
		var pairs []Pair
		for i := range oldCount {
			old, new := block.A0+i, block.B0+i
			oldRanges, newRanges := m.OldInline[old], m.NewInline[new]
			var pair Pair
			if len(oldRanges) == 0 && len(newRanges) == 0 {
				pair = Pair{squash(m.Old[old]), squash(m.New[new])}
			} else {
				pair = Pair{words(m.Old[old], oldRanges), words(m.New[new], newRanges)}
			}
			if !slices.Contains(pairs, pair) {
				pairs = append(pairs, pair)
			}
		}
		return pairs
	}
	lines := func(lines []string) string {
		out := it.FilterMap(slices.Values(lines), func(l string) (string, bool) { s := squash(l); return s, s != "" })
		return strings.Join(slices.Collect(out), "\n")
	}
	return []Pair{{lines(m.Old[block.A0:block.A1]), lines(m.New[block.B0:block.B1])}}
}

func describe(signature []Pair) string {
	short := func(s string) string {
		line, _, _ := strings.Cut(s, "\n")
		line = strings.TrimSuffix(line, "\r")
		if utf8.RuneCountInString(line) > 40 {
			return string([]rune(line)[:40]) + "…"
		}
		return line
	}
	old, new := signature[0].Old, signature[0].New
	var first string
	switch {
	case old == "":
		first = fmt.Sprintf("adds `%s`", short(new))
	case new == "":
		first = fmt.Sprintf("removes `%s`", short(old))
	default:
		first = fmt.Sprintf("`%s` → `%s`", short(old), short(new))
	}
	switch n := len(signature); n {
	case 1:
		return first
	case 2:
		return first + " (and one more edit)"
	default:
		return fmt.Sprintf("%s (and %d more edits)", first, n-1)
	}
}

// mapKey encodes a signature with length prefixes, so different signatures never share a key.
func mapKey(signature []Pair) string {
	var b strings.Builder
	for _, p := range signature {
		b.WriteString(strconv.Itoa(len(p.Old)))
		b.WriteByte(':')
		b.WriteString(p.Old)
		b.WriteString(strconv.Itoa(len(p.New)))
		b.WriteByte(':')
		b.WriteString(p.New)
	}
	return b.String()
}

// Find returns the edits made in more than one place. `skip(file, block)` leaves out changes
// that are already explained, such as moved code.
func Find(models []*model.Model, skip func(file, block int) bool) []Group {
	groups := map[string][]Place{}
	type entry struct {
		key       string
		signature []Pair
	}
	var order []entry
	for file, m := range models {
		for index, block := range m.Blocks {
			if skip(file, index) {
				continue
			}
			sig := signature(m, block)
			// Too little text to tell one edit from a coincidence, like `1` → `2`.
			letters := 0
			for _, p := range sig {
				for _, c := range p.Old + p.New {
					if !unicode.IsSpace(c) {
						letters++
					}
				}
			}
			if letters < 4 {
				continue
			}
			k := mapKey(sig)
			places := groups[k]
			if len(places) == 0 {
				order = append(order, entry{k, sig})
			}
			groups[k] = append(places, Place{file, index})
		}
	}
	var out []Group
	for _, e := range order {
		if places := groups[e.key]; len(places) > 1 {
			out = append(out, Group{Places: places, What: describe(e.signature)})
		}
	}
	return out
}
