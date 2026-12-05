package highlight

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dsnet/try"
)

// splitLines splits at "\n", drops a "\r" before it, and gives no last empty line.
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.TrimSuffix(text, "\n")
	out := strings.Split(text, "\n")
	for i, l := range out {
		out[i] = strings.TrimSuffix(l, "\r")
	}
	return out
}

type paintFile struct {
	name     string
	syntax   string
	paints   []string
	colors   []Rgb
	comments []string
}

// readPaints reads the output of `highlightgen paints` (testdata/gen).
func readPaints(t *testing.T, path string) []*paintFile {
	defer try.F(t.Fatal)
	f := try.E1(os.Open(path))
	defer f.Close()
	var files []*paintFile
	var cur *paintFile
	section := "paints"
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "== "):
			fields := strings.SplitN(line[3:], " ", 2)
			cur = &paintFile{name: fields[0], syntax: fields[1]}
			files = append(files, cur)
			section = "paints"
		case strings.HasPrefix(line, "-- colors"):
			for hex := range strings.FieldsSeq(strings.TrimPrefix(line, "-- colors")) {
				v, _ := strconv.ParseUint(hex, 16, 32)
				cur.colors = append(cur.colors, Rgb{uint8(v >> 16), uint8(v >> 8), uint8(v)})
			}
		case line == "-- comments":
			section = "comments"
		case section == "paints":
			cur.paints = append(cur.paints, line)
		default:
			cur.comments = append(cur.comments, line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return files
}

func paintCode(p Paint, colors []Rgb) string {
	switch p.Kind {
	case PaintPlain:
		return "."
	case PaintComment:
		return "c"
	case PaintAnsi:
		return strconv.Itoa(int(p.Ansi))
	default:
		for i, c := range colors {
			if c == p.Rgb {
				return string(rune('A' + i))
			}
		}
		return "?"
	}
}

// TestPaintsAgreeWithSyntect compares the paint of every byte, and the comment ranges, with
// ribbon's Rust highlighter on the sample files. They must agree exactly.
func TestPaintsAgreeWithSyntect(t *testing.T) {
	defer try.F(t.Fatal)
	samples := filepath.Join("testdata", "samples")
	themes := []struct{ name, fixture string }{{DefaultTheme, filepath.Join("testdata", "paints_terminal.txt")}, {"base16-ocean.dark", filepath.Join("testdata", "paints_ocean.txt")}}
	// RIBBON_PAINTS=file and RIBBON_SAMPLES=dir measure other files (terminal theme) without
	// keeping them in the repository.
	extra := os.Getenv("RIBBON_PAINTS") != ""
	if extra {
		samples = os.Getenv("RIBBON_SAMPLES")
		themes = themes[:1]
		themes[0].fixture = os.Getenv("RIBBON_PAINTS")
	}
	for _, theme := range themes {
		h := try.E1(New(theme.name))
		var same, total, commentSame, commentTotal int
		for _, rf := range readPaints(t, theme.fixture) {
			text := try.E1(os.ReadFile(filepath.Join(samples, rf.name)))
			lines := splitLines(string(text))
			if got := h.syntaxFor(rf.name, lines).Name; got != rf.syntax {
				t.Errorf("%s: syntax %q, want %q", rf.name, got, rf.syntax)
			}
			fileSame, fileTotal := 0, 0
			for i, tokens := range h.Highlight(rf.name, lines) {
				var b strings.Builder
				for _, tok := range tokens {
					b.WriteString(strings.Repeat(paintCode(tok.Paint, rf.colors), len(tok.Text)))
				}
				got, want := b.String(), rf.paints[i]
				for j := 0; j < len(want) && j < len(got); j++ {
					if got[j] == want[j] {
						fileSame++
					}
				}
				fileTotal += len(want)
				if len(got) != len(want) {
					// Pieces that do not cover the line count as one more difference.
					fileTotal++
				}
				if testing.Verbose() && got != want && os.Getenv("RIBBON_SHOW_DIFF") != "" {
					t.Logf("%s:%d\n  %s\n  %s\n  %s", rf.name, i+1, lines[i], want, got)
				}
			}
			wanted := make([]bool, len(lines))
			for i := range wanted {
				wanted[i] = true
			}
			for i, ranges := range h.CommentRanges(rf.name, lines, wanted) {
				var parts []string
				for _, r := range ranges {
					parts = append(parts, fmt.Sprintf("%d..%d", r.Start, r.End))
				}
				if strings.Join(parts, ",") == rf.comments[i] {
					commentSame++
				}
				commentTotal++
			}
			t.Logf("%s %s: %.1f%% of bytes", theme.name, rf.name, 100*float64(fileSame)/float64(max(fileTotal, 1)))
			same += fileSame
			total += fileTotal
		}
		bytesShare := float64(same) / float64(total)
		commentShare := float64(commentSame) / float64(commentTotal)
		t.Logf("%s: %.1f%% of bytes, %.1f%% of comment lines agree", theme.name, 100*bytesShare, 100*commentShare)
		if !extra && (same != total || commentSame != commentTotal) {
			t.Errorf("%s: paints or comment ranges differ from syntect", theme.name)
		}
	}
}
