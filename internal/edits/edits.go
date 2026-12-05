// Package edits finds the differences between two sequences with the Myers algorithm of
// github.com/pkg/diff, and writes unified diffs.
package edits

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/pkg/diff/edit"
	"github.com/pkg/diff/myers"
)

// Range is the indexes from Start up to, not including, End.
type Range struct {
	Start, End int
}

// Len is the number of indexes in the range.
func (r Range) Len() int { return max(r.End-r.Start, 0) }

// IsEmpty is true when the range holds no index.
func (r Range) IsEmpty() bool { return r.End <= r.Start }

// Op is a run of equal items, or of changed ones: Old removed and New added.
type Op struct {
	Equal    bool
	Old, New Range
}

// maxEdits caps the edits searched for: pkg/diff keeps a trace that grows with the square of
// the edit count. Past it, the part between the common start and end is one change.
const maxEdits = 4000

// Diff compares old and new. When the search takes longer than timeout or needs more than
// maxEdits edits, the part between the common start and end is one change.
func Diff[T comparable](old, new []T, timeout time.Duration) []Op {
	prefix := 0
	for prefix < len(old) && prefix < len(new) && old[prefix] == new[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(old)-prefix && suffix < len(new)-prefix && old[len(old)-1-suffix] == new[len(new)-1-suffix] {
		suffix++
	}
	a, b := old[prefix:len(old)-suffix], new[prefix:len(new)-suffix]

	var ops []Op
	if prefix > 0 {
		ops = append(ops, Op{Equal: true, Old: Range{0, prefix}, New: Range{0, prefix}})
	}
	if len(a) > 0 || len(b) > 0 {
		ctx := &limit{deadline: time.Now().Add(timeout), calls: maxEdits / 16}
		script := myers.Diff(ctx, pair[T]{a, b})
		if len(script.Ranges) == 0 {
			ops = append(ops, Op{Old: Range{prefix, prefix + len(a)}, New: Range{prefix, prefix + len(b)}})
		}
		for _, r := range script.Ranges {
			op := Op{Old: Range{prefix + r.LowA, prefix + r.HighA}, New: Range{prefix + r.LowB, prefix + r.HighB}}
			switch r.Op() {
			case edit.Eq:
				op.Equal = true
			case edit.Ins:
				// pkg/diff gives a removal and the addition after it as two ranges. When nothing is
				// in common it puts the addition at the start of the removal, so only the order counts.
				if n := len(ops); n > 0 && !ops[n-1].Equal {
					ops[n-1].New.End = op.New.End
					continue
				}
			}
			ops = append(ops, op)
		}
	}
	if suffix > 0 {
		o, n := len(old)-suffix, len(new)-suffix
		ops = append(ops, Op{Equal: true, Old: Range{o, len(old)}, New: Range{n, len(new)}})
	}
	return ops
}

// Ratio is how alike the two sides are, from 0 to 1: twice the equal items over all items.
func Ratio(ops []Op, oldLen, newLen int) float32 {
	if oldLen+newLen == 0 {
		return 1
	}
	matches := 0
	for _, op := range ops {
		if op.Equal {
			matches += op.Old.Len()
		}
	}
	return 2 * float32(matches) / float32(oldLen+newLen)
}

type pair[T comparable] struct{ a, b []T }

func (p pair[T]) LenA() int           { return len(p.a) }
func (p pair[T]) LenB() int           { return len(p.b) }
func (p pair[T]) Equal(i, j int) bool { return p.a[i] == p.b[j] }

// limit is a context that pkg/diff asks every 16 edits whether to stop: it stops at a
// deadline, or after a number of asks.
type limit struct {
	context.Context
	deadline time.Time
	calls    int
}

var errLimit = errors.New("diff too large")

func (l *limit) Done() <-chan struct{} { return nil }

func (l *limit) Err() error {
	l.calls--
	if l.calls < 0 || time.Now().After(l.deadline) {
		return errLimit
	}
	return nil
}

// Lines splits text into lines that keep their "\n".
func Lines(text string) []string {
	return slices.Collect(strings.Lines(text))
}

// WriteUnified writes the unified diff of two texts, with `context` unchanged lines around
// each change, the --- and +++ header before the first hunk, and "\ No newline at end of file"
// after a last line without one. It writes nothing when the texts are equal.
func WriteUnified(w io.Writer, old, new, oldName, newName string, context int) error {
	a, b := Lines(old), Lines(new)
	var out strings.Builder
	for i, hunk := range hunks(Diff(a, b, 2*time.Second), context) {
		if i == 0 {
			fmt.Fprintf(&out, "--- %s\n+++ %s\n", oldName, newName)
		}
		first, last := hunk[0], hunk[len(hunk)-1]
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", hunkRange(first.Old.Start, last.Old.End), hunkRange(first.New.Start, last.New.End))
		write := func(mark string, lines []string) {
			for _, line := range lines {
				out.WriteString(mark)
				out.WriteString(line)
				if !strings.HasSuffix(line, "\n") {
					out.WriteString("\n\\ No newline at end of file\n")
				}
			}
		}
		for _, op := range hunk {
			if op.Equal {
				write(" ", a[op.Old.Start:op.Old.End])
				continue
			}
			write("-", a[op.Old.Start:op.Old.End])
			write("+", b[op.New.Start:op.New.End])
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// hunkRange is "start,length" of a hunk header, 1-based; an empty range starts at the line
// before it, and a length of 1 is left out.
func hunkRange(start, end int) string {
	switch end - start {
	case 1:
		return fmt.Sprint(start + 1)
	case 0:
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, end-start)
}

// hunks groups the changes with up to n equal items around each; equal runs longer than 2n
// split groups.
func hunks(ops []Op, n int) [][]Op {
	equal := func(old, new, length int) Op {
		return Op{Equal: true, Old: Range{old, old + length}, New: Range{new, new + length}}
	}
	var groups [][]Op
	var group []Op
	for i, op := range ops {
		if !op.Equal {
			group = append(group, op)
			continue
		}
		length := op.Old.Len()
		switch {
		case i == 0:
			keep := min(length, n)
			group = append(group, equal(op.Old.End-keep, op.New.End-keep, keep))
		case i == len(ops)-1:
			group = append(group, equal(op.Old.Start, op.New.Start, min(length, n)))
		case length > 2*n:
			group = append(group, equal(op.Old.Start, op.New.Start, n))
			groups = append(groups, group)
			group = []Op{equal(op.Old.End-n, op.New.End-n, n)}
		default:
			group = append(group, op)
		}
	}
	if slices.ContainsFunc(group, func(o Op) bool { return !o.Equal }) {
		groups = append(groups, group)
	}
	return groups
}
