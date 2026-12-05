// Package patch reads a unified diff (`git diff`, `git show`, a `.patch` file) into both
// versions of each file. With git's `index` lines, the full files come from git's object
// store; otherwise each side is built from the patch alone, with blank lines where the patch
// says nothing.
package patch

import (
	"ribbon/internal/model"
	"strconv"
	"strings"
	"unicode"
)

// Line is one line the patch shows: zero-based line number and text.
type Line struct {
	N    int
	Text string
}

// FilePatch is one file in a patch.
type FilePatch struct {
	OldName string
	NewName string
	// Object ids from an `index` line, possibly abbreviated; "" when there is none.
	OldID string
	NewID string
	// Lines the patch shows of each side.
	OldLines []Line
	NewLines []Line
	// `/dev/null` on that side: the file was added or deleted.
	OldMissing bool
	NewMissing bool
	Binary     bool
}

// Sides gives both sides from the lines the patch shows, with unknown lines left blank.
func (f *FilePatch) Sides() (string, string) {
	side := func(lines []Line) string {
		count := 0
		for _, l := range lines {
			count = max(count, l.N+1)
		}
		text := make([]string, count)
		for _, l := range lines {
			text[l.N] = l.Text
		}
		var b strings.Builder
		for _, line := range text {
			b.WriteString(line)
			b.WriteByte('\n')
		}
		return b.String()
	}
	return side(f.OldLines), side(f.NewLines)
}

// StripEscapes removes color and other escape sequences, which git adds when it writes to a
// pager.
func StripEscapes(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if c != '\x1b' {
			out.WriteRune(c)
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i++
			// Parameters and intermediates, then one final byte.
			for i+1 < len(runes) {
				i++
				if runes[i] >= '@' && runes[i] <= '~' {
					break
				}
			}
		} else if i+1 < len(runes) {
			i++
		}
	}
	return out.String()
}

func stripPrefix(name string) string {
	if i := strings.IndexByte(name, '\t'); i >= 0 {
		name = name[:i]
	}
	name = strings.TrimRightFunc(name, unicode.IsSpace)
	if len(name) >= 2 && strings.HasPrefix(name, `"`) && strings.HasSuffix(name, `"`) {
		name = name[1 : len(name)-1]
	}
	if rest, ok := strings.CutPrefix(name, "a/"); ok {
		return rest
	}
	if rest, ok := strings.CutPrefix(name, "b/"); ok {
		return rest
	}
	return name
}

// hunkHeader reads `@@ -a,b +c,d @@`: zero-based starts and counts. A count of 0 has its
// start one line before (as in `-0,0`), so it is not used.
func hunkHeader(line string) (a, b, c, d int, ok bool) {
	rest, found := strings.CutPrefix(line, "@@ ")
	if !found {
		return 0, 0, 0, 0, false
	}
	parts := strings.Split(rest, " ")
	rangeOf := func(i int, sign string) (int, int, bool) {
		if i >= len(parts) {
			return 0, 0, false
		}
		part, found := strings.CutPrefix(parts[i], sign)
		if !found {
			return 0, 0, false
		}
		start, count, found := strings.Cut(part, ",")
		if !found {
			start, count = part, "1"
		}
		s, err1 := strconv.ParseUint(start, 10, 64)
		n, err2 := strconv.ParseUint(count, 10, 64)
		if err1 != nil || err2 != nil {
			return 0, 0, false
		}
		return int(s), int(n), true
	}
	a, b, ok1 := rangeOf(0, "-")
	if !ok1 {
		return 0, 0, 0, 0, false
	}
	c, d, ok2 := rangeOf(1, "+")
	if !ok2 {
		return 0, 0, 0, 0, false
	}
	return max(a-1, 0), b, max(c-1, 0), d, true
}

func notAllZeros(id string) bool {
	return strings.ContainsFunc(id, func(c rune) bool { return c != '0' })
}

// Parse reads every file in a patch. Text before and between files (commit messages) is
// skipped.
func Parse(text string) []*FilePatch {
	var files []*FilePatch
	lines := model.SplitLines(text)
	// Lines left in the current hunk: old, new.
	leftOld, leftNew := 0, 0
	oldAt, newAt := 0, 0
	for li := 0; li < len(lines); li++ {
		line := lines[li]
		if leftOld > 0 || leftNew > 0 {
			if len(files) == 0 {
				break
			}
			file := files[len(files)-1]
			var first byte
			if line != "" {
				first = line[0]
			}
			switch first {
			case '-':
				file.OldLines = append(file.OldLines, Line{oldAt, line[1:]})
				oldAt++
				leftOld = max(leftOld-1, 0)
			case '+':
				file.NewLines = append(file.NewLines, Line{newAt, line[1:]})
				newAt++
				leftNew = max(leftNew-1, 0)
			case '\\':
			default:
				// Context: a space, or an empty line from a tool that trims it.
				text := strings.TrimPrefix(line, " ")
				file.OldLines = append(file.OldLines, Line{oldAt, text})
				file.NewLines = append(file.NewLines, Line{newAt, text})
				oldAt++
				newAt++
				leftOld = max(leftOld-1, 0)
				leftNew = max(leftNew-1, 0)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "diff --git "); ok {
			// Names come from ---/+++ or rename lines; this is a fallback for files without hunks.
			old, new, found := strings.Cut(rest, " b/")
			if !found {
				old, new = rest, rest
			}
			files = append(files, &FilePatch{OldName: stripPrefix(old), NewName: stripPrefix(new)})
		} else if strings.HasPrefix(line, "--- ") && li+1 < len(lines) && strings.HasPrefix(lines[li+1], "+++ ") {
			old := line[4:]
			li++
			new := lines[li][4:]
			// A plain unified diff has no `diff --git` line before.
			startsFile := true
			if len(files) > 0 {
				f := files[len(files)-1]
				startsFile = len(f.OldLines) > 0 || len(f.NewLines) > 0 || f.Binary
			}
			if startsFile {
				files = append(files, &FilePatch{})
			}
			file := files[len(files)-1]
			file.OldMissing = strings.HasPrefix(old, "/dev/null")
			file.NewMissing = strings.HasPrefix(new, "/dev/null")
			if !file.OldMissing {
				file.OldName = stripPrefix(old)
			}
			if !file.NewMissing {
				file.NewName = stripPrefix(new)
			}
			if file.OldMissing {
				file.OldName = file.NewName
			}
			if file.NewMissing {
				file.NewName = file.OldName
			}
		} else if a, b, c, d, ok := hunkHeader(line); ok && len(files) > 0 {
			oldAt, newAt = a, c
			leftOld, leftNew = b, d
			// `-0,0` and `+0,0` sides are empty.
			if b == 0 {
				oldAt = 0
			}
			if d == 0 {
				newAt = 0
			}
		} else if len(files) > 0 {
			file := files[len(files)-1]
			if ids, ok := strings.CutPrefix(line, "index "); ok {
				ids, _, _ = strings.Cut(ids, " ")
				if old, new, found := strings.Cut(ids, ".."); found {
					file.OldID, file.NewID = "", ""
					if notAllZeros(old) {
						file.OldID = old
					}
					if notAllZeros(new) {
						file.NewID = new
					}
				}
			} else if name, ok := strings.CutPrefix(line, "rename from "); ok {
				file.OldName = name
			} else if name, ok := strings.CutPrefix(line, "rename to "); ok {
				file.NewName = name
			} else if strings.HasPrefix(line, "new file mode") {
				file.OldMissing = true
			} else if strings.HasPrefix(line, "deleted file mode") {
				file.NewMissing = true
			} else if strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch" {
				file.Binary = true
			}
		}
	}
	return files
}
