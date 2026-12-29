package model

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// covers is true when the rows of one side stand for each of its lines once, in order: shown, or
// in a fold.
func covers(rows []Item, lines int) bool {
	next := 0
	for _, row := range rows {
		switch row.Kind {
		case ItemLine:
			if row.N != next {
				return false
			}
			next++
		case ItemFold:
			next += row.N
		}
	}
	return next == lines
}

// pairsUp is true when the rows that scroll together hold lines that pair up.
func pairsUp(m *Model, d *Display) bool {
	end := Block{A0: len(d.Left), A1: len(d.Left), B0: len(d.Right), B1: len(d.Right)}
	a, b := 0, 0
	for _, block := range append(slices.Clone(d.ScrollBlocks), end) {
		if block.A0-a != block.B0-b {
			return false
		}
		for i := range block.A0 - a {
			left, right := d.Left[a+i], d.Right[b+i]
			if left.Kind != right.Kind {
				return false
			}
			if left.Kind != ItemLine {
				continue
			}
			ignored := slices.ContainsFunc(m.Quiet, func(q Block) bool {
				return left.N >= q.A0 && left.N < q.A1 && right.N >= q.B0 && right.N < q.B1 && left.N-q.A0 == right.N-q.B0
			})
			if line, ok := m.NewLineOutsideChanges(left.N); !ignored && (!ok || line != right.N) {
				return false
			}
		}
		a, b = block.A1, block.B1
	}
	return true
}

func withoutComments(lines []string) []string {
	keys := slices.Clone(lines)
	for i, line := range keys {
		if strings.HasPrefix(line, "//") {
			keys[i] = ""
		}
	}
	return keys
}

func TestEachLineShowsOnceOrIsInAFoldBesideTheLineItPairsWith(t *testing.T) {
	random := rand.New(rand.NewPCG(4, 0))
	line := func() string { return []string{"fn a() {", "  x5", "  x6", "// c"}[random.IntN(4)] }
	for range 20000 {
		var old, new []string
		for range random.IntN(20) {
			text := line()
			old = append(old, text)
			edit := random.IntN(8)
			if edit == 1 {
				new = append(new, line())
			}
			if edit != 2 {
				new = append(new, text)
			}
		}
		m := FromLines(old, new, &Keys{Old: withoutComments(old), New: withoutComments(new)})
		keep := &Keep{Folds: map[int]bool{}, Old: map[int]bool{}, New: map[int]bool{}}
		if len(new) > 0 && random.IntN(3) == 0 {
			keep.New[random.IntN(len(new))] = true
		}
		context := random.IntN(4)
		// First with every fold closed, then with one open.
		for range 2 {
			d := WithOpen(m, context, keep)
			if !covers(d.Left, len(old)) || !covers(d.Right, len(new)) || !pairsUp(m, d) {
				t.Fatalf("context %d, keep %v\nold %q\nnew %q\nleft %v\nright %v", context, keep, old, new, d.Left, d.Right)
			}
			if len(d.Folds) == 0 {
				break
			}
			keep.Folds[d.Folds[random.IntN(len(d.Folds))].NewLine] = true
		}
	}
}
