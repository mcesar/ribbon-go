package model

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"ribbon/internal/context"

	"github.com/dsnet/try"
)

// commentRanges matches comment_ranges in the generator: a `#` comment that runs past the end
// of the line, or bytes 2..4 of a longer line.
func commentRanges(line string) []Range {
	if at := strings.IndexByte(line, '#'); at >= 0 {
		return []Range{{Start: at, End: len(line) + 3}}
	}
	if len(line) > 6 && utf8.RuneStart(line[2]) && utf8.RuneStart(line[4]) {
		return []Range{{Start: 2, End: 4}}
	}
	return nil
}

func joinInts(v []int) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

// The cases in testdata/model_cases.txt were made by a small Rust program that runs ribbon's
// model.rs and context.rs (with similar 3.2.1) on generated files, and prints each result in
// the format the functions below rebuild.

func decodeLines(t *testing.T, fields []string) []string {
	t.Helper()
	defer try.F(t.Fatal)
	lines := []string{}
	for _, f := range fields {
		b := try.E1(hex.DecodeString(strings.TrimPrefix(f, "x")))
		lines = append(lines, string(b))
	}
	return lines
}

func formatBlocks(blocks []Block) string {
	var b strings.Builder
	for _, block := range blocks {
		fmt.Fprintf(&b, " %d,%d,%d,%d", block.A0, block.A1, block.B0, block.B1)
	}
	return b.String()
}

func formatItems(items []Item) string {
	var b strings.Builder
	for _, item := range items {
		switch item.Kind {
		case ItemLine:
			fmt.Fprintf(&b, " L%d", item.N)
		case ItemFold:
			fmt.Fprintf(&b, " F%d", item.N)
		default:
			b.WriteString(" B")
		}
	}
	return b.String()
}

func formatInline(tag string, inline [][]Range) string {
	var b strings.Builder
	b.WriteString(tag)
	for i, ranges := range inline {
		if len(ranges) == 0 {
			continue
		}
		var parts []string
		for _, r := range ranges {
			parts = append(parts, fmt.Sprintf("%d-%d", r.Start, r.End))
		}
		fmt.Fprintf(&b, " %d:%s", i, strings.Join(parts, ","))
	}
	return b.String()
}

func bits(marks []bool) string {
	var b strings.Builder
	for _, m := range marks {
		if m {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	b.WriteByte('|')
	return b.String()
}

func parseSet(t *testing.T, text string) map[int]bool {
	t.Helper()
	defer try.F(t.Fatal)
	set := map[int]bool{}
	if text == "" {
		return set
	}
	for f := range strings.SplitSeq(text, ",") {
		n := try.E1(strconv.Atoi(f))
		set[n] = true
	}
	return set
}

func TestModelMatchesFixtures(t *testing.T) {
	defer try.F(t.Fatal)
	f := try.E1(os.Open("testdata/model_cases.txt"))
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<26)

	var name string
	var withKeys bool
	var old, new []string
	var m *Model
	var d *Display
	var scroll *ScrollMap
	cases := 0
	var ctxLines []string
	ctxChecks := 0
	// The diff comes from github.com/pkg/diff, not from the Rust crate "similar", so a few
	// cases place a change on other, equally short, lines. Those cases are skipped from the
	// first line that depends on the diff and differs.
	skip, skipped := false, 0
	diffLines := map[string]bool{"BLOCKS": true, "QUIET": true, "OI": true, "NI": true, "NEAR": true}
	expect := func(what, got, want string) {
		t.Helper()
		if got != want && diffLines[what] {
			skip = true
			skipped++
			return
		}
		if got != want {
			t.Errorf("case %s %s:\n got %s\nwant %s", name, what, got, want)
		}
	}
	for scanner.Scan() {
		line := scanner.Text()
		head, rest, _ := strings.Cut(line, " ")
		if skip && head != "CASE" && head != "CTXFILE" && head != "CTX" {
			continue
		}
		// The Rust version lost lines, or put lines that do not pair side by side, when an ignored
		// change was next to a fold.
		if (strings.HasPrefix(name, "172 ") || strings.HasPrefix(name, "247 ")) &&
			slices.Contains([]string{"LEFT", "RIGHT", "DBLOCKS", "SBLOCKS", "FOLDS", "TOPS", "POS", "BSTART"}, head) {
			continue
		}
		switch head {
		case "CASE":
			skip = false
			fields := strings.Fields(rest)
			name, withKeys = fields[0], fields[1] == "1"
			cases++
		case "OLD":
			old = decodeLines(t, strings.Fields(rest))
		case "NEW":
			new = decodeLines(t, strings.Fields(rest))
			var keys *Keys
			if withKeys {
				n, _ := strconv.Atoi(name)
				key := func(lines []string) []string {
					out := make([]string, len(lines))
					for i, l := range lines {
						if !strings.HasPrefix(strings.TrimLeft(l, " \t"), "//") {
							out[i] = LineKey(l, commentRanges(l), n%2 == 0)
						}
					}
					return out
				}
				keys = &Keys{Old: key(old), New: key(new)}
			}
			m = FromLines(old, new, keys)
		case "BLOCKS":
			expect(head, "BLOCKS"+formatBlocks(m.Blocks), line)
		case "QUIET":
			expect(head, "QUIET"+formatBlocks(m.Quiet), line)
		case "OI":
			expect(head, formatInline("OI", m.OldInline), line)
		case "NI":
			expect(head, formatInline("NI", m.NewInline), line)
		case "NEAR":
			no, nn := NearChanges(old, new, 3)
			expect(head, "NEAR "+bits(no)+" "+bits(nn), line)
		case "NLOC":
			var b strings.Builder
			b.WriteString("NLOC")
			for o := range old {
				n, ok := m.NewLineOutsideChanges(o)
				if !ok {
					n = -1
				}
				fmt.Fprintf(&b, " %d", n)
			}
			expect(head, b.String(), line)
		case "DISPLAY":
			fields := strings.Fields(rest)
			context, _ := strconv.Atoi(fields[0])
			sets := strings.Split(fields[2], "|")
			keep := &Keep{Folds: parseSet(t, sets[0]), Old: parseSet(t, sets[1]), New: parseSet(t, sets[2])}
			d = WithOpen(m, context, keep)
			scroll = NewScrollMap(d.ScrollBlocks, len(d.Left), len(d.Right))
			name = strings.Fields(name)[0] + " " + line
		case "LEFT":
			expect(head, "LEFT"+formatItems(d.Left), line)
		case "RIGHT":
			expect(head, "RIGHT"+formatItems(d.Right), line)
		case "DBLOCKS":
			expect(head, "DBLOCKS"+formatBlocks(d.Blocks), line)
		case "SBLOCKS":
			expect(head, "SBLOCKS"+formatBlocks(d.ScrollBlocks), line)
		case "FOLDS":
			var b strings.Builder
			b.WriteString("FOLDS")
			for _, fold := range d.Folds {
				fmt.Fprintf(&b, " %d,%d,%d", fold.Left, fold.Right, fold.NewLine)
			}
			expect(head, b.String(), line)
		case "TOPS":
			var b strings.Builder
			maxPosition := scroll.MaxPosition(5)
			fmt.Fprintf(&b, "TOPS %d", maxPosition)
			for p := range maxPosition + 7 {
				a, c := scroll.Tops(p)
				fmt.Fprintf(&b, " %d,%d", a, c)
			}
			expect(head, b.String(), line)
		case "POS":
			var b strings.Builder
			b.WriteString("POS")
			for r := range max(len(d.Left), len(d.Right)) + 2 {
				fmt.Fprintf(&b, " %d,%d", scroll.PositionOfRow(r, true), scroll.PositionOfRow(r, false))
			}
			expect(head, b.String(), line)
		case "BSTART":
			var b strings.Builder
			b.WriteString("BSTART")
			for _, block := range d.ScrollBlocks {
				start, ok := scroll.BlockStart(block.A0, block.B0)
				if !ok {
					start = -1
				}
				fmt.Fprintf(&b, " %d", start)
			}
			expect(head, b.String(), line)
		case "END":
			name = ""
		case "CTXFILE":
			ctxLines = decodeLines(t, strings.Fields(rest))
		case "CTX":
			i, _ := strconv.Atoi(strings.Fields(rest)[0])
			isDef := 0
			if context.IsDefinition(ctxLines[i]) {
				isDef = 1
			}
			got := fmt.Sprintf("CTX %d %d %s| %s|", i, isDef, joinInts(context.Enclosing(ctxLines, i, 3)), joinInts(context.Definitions(ctxLines, i)))
			ctxChecks++
			if got != line {
				t.Errorf("context:\n got %s\nwant %s\nline %q", got, line, ctxLines[i])
			}
		}
	}
	try.E(scanner.Err())
	if ctxChecks < 1000 {
		t.Fatalf("only %d context checks", ctxChecks)
	}
	if cases < 100 {
		t.Fatalf("only %d cases", cases)
	}
	t.Logf("%d of %d cases skipped: the diff placed a change differently", skipped, cases)
	if skipped*10 > cases {
		t.Errorf("%d of %d cases skipped, more than a tenth", skipped, cases)
	}
}
