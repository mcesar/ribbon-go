package ui

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"ribbon/internal/git"
	"ribbon/internal/model"
	"ribbon/internal/notes"
	"ribbon/internal/ribbons"
	selection "ribbon/internal/select"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/samber/lo/it"
)

// lineRef is the line of a row: whether it is an old line, its file and index, and which
// screen row of a wrapped line it is.
type lineRef struct {
	isOld            bool
	file, line, part int
}

// reload shows a new set of changed files (from `--watch`) and stays on the same file and
// line. Files whose text did not change keep their colors. Returns false when nothing is
// shown differently.
func (a *App) reload(diffs []FileDiff) bool {
	// Files and lines may have moved.
	a.clicked = nil
	if len(diffs) == 0 {
		a.say("no changes now")
		return false
	}
	a.updated = time.Now()
	// Where the view is: a file, a new-side line near the top (its index and text; -1 for the
	// file title), and its screen row.
	type anchorAt struct {
		name   string
		line   int
		text   string
		offset int
	}
	rightTop := a.sideTop(false)
	var anchor *anchorAt
	for row := rightTop; row < len(a.stream.right); row++ {
		r := a.stream.right[row]
		if r.Kind != RowLine && r.Kind != RowHeader {
			continue
		}
		diff := a.files[r.A].diff
		anchor = &anchorAt{name: diff.NewName, line: -1, offset: row - rightTop}
		if r.Kind == RowLine {
			anchor.line, anchor.text = r.B, diff.Model.New[r.B]
		}
		break
	}

	oldFiles := a.files
	a.files = nil
	for _, diff := range diffs {
		state := newFileState(diff)
		for _, f := range oldFiles {
			if f.diff.NewName == state.diff.NewName && slices.Equal(f.diff.Model.Old, state.diff.Model.Old) && slices.Equal(f.diff.Model.New, state.diff.Model.New) {
				state.tokens, f.tokens = f.tokens, state.tokens
				break
			}
		}
		a.files = append(a.files, state)
	}
	a.maxWidth, a.numberWidth = measure(a.files)
	if a.findMoves {
		a.moves = markMoves(a.files)
	}
	a.repeats = markRepeats(a.files)
	a.addLabels()
	a.markReviewed()
	a.spawnBlame()
	a.markCoverage()
	a.stream = a.buildStream(a.stream.wrap)
	a.generation++
	a.selection = nil
	a.dragging = false
	a.pickedChange = nil
	if a.picker != nil {
		a.picker = new(0)
	}

	if anchor != nil {
		file := slices.IndexFunc(a.files, func(f *FileState) bool { return f.diff.NewName == anchor.name })
		if file >= 0 {
			// Lines above may have been added or removed: look for the same text nearest
			// to the old place. Then the first shown line from there, or the file title.
			line := anchor.line
			if line >= 0 {
				best := -1
				for i, l := range a.files[file].diff.Model.New {
					if l == anchor.text && (best < 0 || absDiff(i, anchor.line) < absDiff(best, anchor.line)) {
						best = i
					}
				}
				if best >= 0 {
					line = best
				}
			}
			row := -1
			if line >= 0 {
				row = slices.IndexFunc(a.stream.right, func(r Row) bool { return r.Kind == RowLine && r.A == file && r.B >= line })
			}
			if row < 0 {
				row = a.headerRow(file, false)
			}
			a.position = max(a.stream.scroll.PositionOfRow(row, false)-anchor.offset, 0)
		}
	}
	if a.search != nil {
		a.updateMatches()
		a.currentFrom(a.position)
	}
	a.say("reloaded")
	return true
}

// contextLines is the unchanged lines shown around changes, or NoContext for whole files.
func (a *App) contextLines() int {
	if a.wholeFile {
		return model.NoContext
	}
	return a.context
}

// lineOf is the line of a row: whether it is an old line, its file and index, and which
// screen row of a wrapped line it is. In the unified layout one column holds lines of both
// versions.
func (a *App) lineOf(oldSide bool, row int) (lineRef, bool) {
	rows := a.stream.side(oldSide)
	if row < 0 || row >= len(rows) {
		return lineRef{}, false
	}
	// In the unified column, plain lines are new lines on either "side".
	sideIsOld := oldSide && !a.stream.unified
	switch r := rows[row]; r.Kind {
	case RowLine:
		return lineRef{sideIsOld, r.A, r.B, 0}, true
	case RowWrap:
		return lineRef{sideIsOld, r.A, r.B, r.C}, true
	case RowOld:
		return lineRef{true, r.A, r.B, r.C}, true
	}
	return lineRef{}, false
}

// textOf is the text of a row's line.
func (a *App) textOf(oldSide bool, row int) (string, bool) {
	l, ok := a.lineOf(oldSide, row)
	if !ok {
		return "", false
	}
	return a.files[l.file].diff.lines(l.isOld)[l.line], true
}

// selectedColumns is the selected text columns of a row's line (whole line, not just the
// row), end excluded, or false when the row is outside the selection.
func (a *App) selectedColumns(oldSide bool, row int) (int, int, bool) {
	if a.selection == nil || a.selection.OldSide != oldSide {
		return 0, 0, false
	}
	start, end := a.selection.Bounds()
	if row < start[0] || row > end[0] {
		return 0, 0, false
	}
	type key struct {
		lineRef
		ok bool
	}
	line := func(r int) key {
		l, ok := a.lineOf(oldSide, r)
		if !ok {
			return key{}
		}
		l.part = 0
		return key{l, true}
	}
	from, to := 0, math.MaxInt
	if line(row) == line(start[0]) {
		from = start[1]
	}
	if line(row) == line(end[0]) {
		to = end[1] + 1
	}
	return from, to, true
}

// rebuild builds the rows again (after opening a fold or changing the wrap width), keeping
// the same line at the same place on screen.
func (a *App) rebuild(wrap int) {
	_, rightTop := a.stream.scroll.Tops(a.position)
	type anchorAt struct {
		target       Row
		part, offset int
	}
	var anchor *anchorAt
	for row := rightTop; row < len(a.stream.right); row++ {
		r := a.stream.right[row]
		switch r.Kind {
		case RowLine:
			anchor = &anchorAt{lineRow(r.A, r.B), 0, row - rightTop}
		case RowWrap:
			anchor = &anchorAt{lineRow(r.A, r.B), r.C, row - rightTop}
		case RowHeader:
			anchor = &anchorAt{r, 0, row - rightTop}
		}
		if anchor != nil {
			break
		}
	}
	// A keyboard selection (`v`, `:`) is kept by its lines, so a rebuild that comes in the
	// meantime, such as blame arriving for the file, doesn't end it.
	var kept *[2]lineRef
	if a.visual && a.selection != nil {
		from, ok1 := a.lineOf(a.visualAnchor.oldSide, a.visualAnchor.row)
		to, ok2 := a.lineOf(a.selection.OldSide, a.selection.Head[0])
		if ok1 && ok2 {
			kept = &[2]lineRef{from, to}
		}
	}
	a.stream = a.buildStream(wrap)
	a.generation++
	a.selection = nil
	if kept != nil {
		pane, from, ok1 := a.lineRow(kept[0].file, kept[0].isOld, kept[0].line)
		_, to, ok2 := a.lineRow(kept[1].file, kept[1].isOld, kept[1].line)
		if ok1 && ok2 {
			a.visualAnchor = sideRow{pane, from}
			a.setVisualHead(to)
		}
	}
	if a.selection == nil {
		a.visual = false
	}
	if anchor != nil {
		row := slices.Index(a.stream.right, anchor.target)
		if row >= 0 {
			// Stay on the same slice of a wrapped line, if it still has that many.
			last := row
			for r := row; r < row+anchor.part+1; r++ {
				if r != row && (r >= len(a.stream.right) || a.stream.right[r].Kind != RowWrap) {
					break
				}
				last = r
			}
			a.position = max(a.stream.scroll.PositionOfRow(last, false)-anchor.offset, 0)
		}
	}
	if a.search != nil {
		a.updateMatches()
		a.currentFrom(a.position)
	}
}

// openFold shows the lines of a fold.
func (a *App) openFold(file, start int) {
	a.opened[foldKey{a.files[file].diff.NewName, start}] = true
	a.rebuild(a.stream.wrap)
}

// openFoldOnScreen is `z`: open the first fold on screen.
func (a *App) openFoldOnScreen() {
	oldSide := a.panes == OldPane
	top := a.sideTop(oldSide)
	for _, row := range a.shownRows(oldSide, top, a.bodyRows) {
		if r := a.stream.side(oldSide)[row]; r.Kind == RowFold {
			a.openFold(r.A, r.C)
			return
		}
	}
	a.say("no fold on screen (c shows whole files)")
}

// newLineNear is the new-side line at, or level with, a row: the row itself on the new side;
// on the old side, the first new line of the same file from the level row down.
func (a *App) newLineNear(oldSide bool, row int) (int, int, bool) {
	l, ok := a.lineOf(oldSide, row)
	if !ok {
		rows := a.stream.side(oldSide)
		if row < 0 || row >= len(rows) || rows[row].Kind != RowHeader {
			return 0, 0, false
		}
		l, ok = lineRef{false, rows[row].A, 0, 0}, true
	}
	if !l.isOld {
		return l.file, l.line, true
	}
	file := l.file
	find := func(from, limit int) (int, int, bool) {
		for r, n := from, 0; r < len(a.stream.right) && n < limit; r, n = r+1, n+1 {
			switch x := a.stream.right[r]; {
			case x.Kind == RowLine && x.A == file:
				return x.A, x.B, true
			case x.Kind == RowHeader && x.A != file:
				return file, 0, true
			}
		}
		return 0, 0, false
	}
	// Unified: the first new line below.
	if a.stream.unified {
		return find(row, math.MaxInt)
	}
	_, rightTop := a.stream.scroll.Tops(a.stream.scroll.PositionOfRow(row, true))
	return find(rightTop, 500)
}

// focus is the line that `e` opens and `y l` copies: the start of the selection, or else the
// change picked with n/N, or else the first changed new line on screen, or else the first new
// line on screen.
func (a *App) focus() (int, int, bool) {
	if a.selection != nil {
		start, _ := a.selection.Bounds()
		return a.newLineNear(a.selection.OldSide, start[0])
	}
	// The change picked with n/N.
	if a.pickedChange != nil && a.changeOnScreen(*a.pickedChange) && *a.pickedChange < len(a.stream.blocks) {
		block := a.stream.blocks[*a.pickedChange]
		for row := block.B0; row < block.B1; row++ {
			if f, l, ok := a.newLineNear(false, row); ok {
				return f, l, true
			}
		}
		if f, l, ok := a.newLineNear(true, block.A0); ok {
			return f, l, true
		}
	}
	oldSide := a.panes == OldPane
	top := a.sideTop(oldSide)
	shown := a.shownRows(oldSide, top, max(a.bodyRows, 1))
	pick := -1
	for _, row := range shown {
		if l, ok := a.lineOf(oldSide, row); ok {
			if a.files[l.file].changed[sideOf(l.isOld)][l.line] {
				pick = row
				break
			}
		}
	}
	if pick < 0 {
		for _, row := range shown {
			if _, ok := a.lineOf(oldSide, row); ok {
				pick = row
				break
			}
		}
	}
	if pick < 0 {
		return 0, 0, false
	}
	return a.newLineNear(oldSide, pick)
}

// copyText copies text and says so.
func (a *App) copyText(text, what string) {
	lines := len(splitLines(text))
	switch err := selection.Copy(text); {
	case err != nil:
		a.fail(fmt.Sprintf("copy failed: %s", err))
	case lines > 1:
		a.say(fmt.Sprintf("copied %s (%d lines)", what, lines))
	default:
		a.say(fmt.Sprintf("copied %s: %s", what, text))
	}
}

func (a *App) buildStream(wrap int) *Stream {
	return newStream(a.files, a.contextLines(), a.opened, wrap, a.noteRows(), a.unified)
}

// noteRows is where each note shows: its file in the diff, side, and line. Notes on files
// that are not in the diff are left out (the list still shows them).
func (a *App) noteRows() []NoteRows {
	w := max(a.noteWidth, 20)
	var out []NoteRows
	for index := range a.notes {
		note := &a.notes[index]
		file := slices.IndexFunc(a.files, func(f *FileState) bool { return f.diff.name(note.OldSide) == note.Path })
		if file < 0 {
			continue
		}
		m := a.files[file].diff.Model
		line, ok := notes.Place(note, a.files[file].diff.lines(note.OldSide))
		if !ok {
			continue
		}
		// The unified column shows old lines only inside changes: a note on any other old
		// line goes under the new line paired with it. Browsing shows only the new side.
		oldSide := note.OldSide
		if (a.unified || a.browse) && note.OldSide {
			if newLine, ok := m.NewLineOutsideChanges(line); ok {
				oldSide, line = false, min(newLine, max(len(m.New)-1, 0))
			}
		}
		out = append(out, NoteRows{file: file, oldSide: oldSide, line: line, note: index, rows: len(notes.Rows(note, w))})
	}
	return out
}

// ribbonEmphasis is how much each change's ribbon stands out: faint when reviewed or a
// repeat already seen, orange edges when it adds lines no test ran or removes recent code of
// someone else.
func (a *App) ribbonEmphasis() []ribbons.Emphasis {
	var out []ribbons.Emphasis
	for _, state := range a.files {
		for index, b := range state.diff.Model.Blocks {
			uncovered := slices.Contains(state.newUncovered[b.B0:b.B1], true)
			r := state.blockRepeat[index]
			switch {
			case state.blockRecent[index] || uncovered:
				out = append(out, ribbons.Risky)
			case state.blockReviewed[index] || (r != nil && r.place > 0):
				out = append(out, ribbons.Quiet)
			default:
				out = append(out, ribbons.Normal)
			}
		}
	}
	return out
}

// changeIndex is the index of a block in the whole stream, as n/N count changes.
func (a *App) changeIndex(file, block int) int {
	return block + it.SumBy(slices.Values(a.files[:file]), func(f *FileState) int { return len(f.diff.Model.Blocks) })
}

// changeAt is the file and block of a change in the whole stream.
func (a *App) changeAt(index int) (int, int, bool) {
	for file, state := range a.files {
		if index < len(state.diff.Model.Blocks) {
			return file, index, true
		}
		index -= len(state.diff.Model.Blocks)
	}
	return 0, 0, false
}

// isSeenRepeat is true for a change n and N skip: a repeat of an edit seen earlier, or one
// marked reviewed.
func (a *App) isSeenRepeat(index int) bool {
	file, block, ok := a.changeAt(index)
	if !ok {
		return false
	}
	state := a.files[file]
	r := state.blockRepeat[block]
	return state.blockReviewed[block] || (r != nil && r.place > 0)
}

// noteRow is the side and stream row where a note starts.
func (a *App) noteRow(note int) (bool, int, bool) {
	for _, oldSide := range []bool{false, true} {
		if i := slices.Index(a.stream.side(oldSide), noteRow(note, 0)); i >= 0 {
			return oldSide, i, true
		}
	}
	return false, 0, false
}

func (a *App) noteOnScreen(note int) bool {
	oldSide, row, ok := a.noteRow(note)
	if !ok {
		return false
	}
	top := a.sideTop(oldSide)
	return row >= top && row < top+a.bodyRows
}

// fileNamed is the file a command names: by its name on that side, or else the one file whose
// name ends with it.
func (a *App) fileNamed(path string, oldSide bool) (int, error) {
	if i := slices.IndexFunc(a.files, func(f *FileState) bool { return f.diff.name(oldSide) == path }); i >= 0 {
		return i, nil
	}
	ending := "/" + trimPrefixes(path, "./")
	found := slices.Collect(it.Filter(it.RangeFrom(0, len(a.files)), func(i int) bool {
		return strings.HasSuffix(a.files[i].diff.name(oldSide), ending)
	}))
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return 0, fmt.Errorf("%s is not in this diff", path)
	default:
		return 0, fmt.Errorf("%s names %d files in this diff; give more of the path", path, len(found))
	}
}

// trimPrefixes removes every leading copy of prefix from s.
func trimPrefixes(s, prefix string) string {
	for prefix != "" && strings.HasPrefix(s, prefix) {
		s = s[len(prefix):]
	}
	return s
}

// lineRow is the pane and stream row of a line (zero-based) of one version of a file, if
// shown.
func (a *App) lineRow(file int, oldSide bool, line int) (bool, int, bool) {
	if !a.stream.unified {
		if row := slices.Index(a.stream.side(oldSide), lineRow(file, line)); row >= 0 {
			return oldSide, row, true
		}
		return false, 0, false
	}
	// The unified column shows old lines only inside changes; others sit at their new line.
	m := a.files[file].diff.Model
	target := lineRow(file, line)
	if oldSide {
		if newLine, ok := m.NewLineOutsideChanges(line); ok {
			target = lineRow(file, newLine)
		} else {
			target = oldRow(file, line, 0)
		}
	}
	if row := slices.Index(a.stream.right, target); row >= 0 {
		return false, row, true
	}
	return false, 0, false
}

// reveal shows a line that a fold hides. Returns false when it can't be shown.
func (a *App) reveal(file int, oldSide bool, line int) bool {
	if _, _, ok := a.lineRow(file, oldSide, line); ok {
		return true
	}
	m := a.files[file].diff.Model
	newLine := line
	if oldSide {
		var ok bool
		if newLine, ok = m.NewLineOutsideChanges(line); !ok {
			return false
		}
	}
	for _, r := range a.stream.right {
		if r.Kind == RowFold && r.A == file && r.C <= newLine && newLine < r.C+r.B {
			a.openFold(file, r.C)
			_, _, ok := a.lineRow(file, oldSide, line)
			return ok
		}
	}
	return false
}

// navigate scrolls to a file, or to a line (zero-based, -1 for none) of it, opening its fold
// and showing its side.
func (a *App) navigate(file int, oldSide bool, line int) error {
	// Browsed files are the same on both sides, and only the new side shows.
	oldSide = oldSide && !a.browse
	count := len(a.files[file].diff.lines(oldSide))
	if line >= 0 && line >= count {
		return fmt.Errorf("line %d is past the end (%d lines)", line+1, count)
	}
	// The unified column holds both versions.
	if !a.stream.unified && ((oldSide && a.panes == NewPane) || (!oldSide && a.panes == OldPane)) {
		a.panes = Both
	}
	if line >= 0 && a.reveal(file, oldSide, line) {
		if pane, row, ok := a.lineRow(file, oldSide, line); ok {
			a.position = max(a.stream.scroll.PositionOfRow(row, pane)-(a.scrollOff+1), 0)
			return nil
		}
	}
	a.position = a.stream.scroll.PositionOfRow(a.headerRow(file, oldSide), oldSide)
	return nil
}

// showLines scrolls lines first..last (1-based) into view with the notes under them, nothing
// selected.
func (a *App) showLines(file int, oldSide bool, first, last int) error {
	oldSide = oldSide && !a.browse
	for line, n := first-1, 0; line < last && n < 2000; line, n = line+1, n+1 {
		a.reveal(file, oldSide, line)
	}
	if err := a.navigate(file, oldSide, first-1); err != nil {
		return err
	}
	pane, start, ok1 := a.lineRow(file, oldSide, first-1)
	_, end, ok2 := a.lineRow(file, oldSide, last-1)
	if !ok1 || !ok2 {
		return fmt.Errorf("those lines are not shown")
	}
	// The rows after the last line: its wrapped pieces and notes, the stop's text with them.
	rows := a.stream.side(pane)
	for end+1 < len(rows) && (rows[end+1].Kind == RowNote || rows[end+1].Kind == RowWrap) {
		end++
	}
	a.followRow(pane, end)
	// The frame's top line is the row above the first line.
	a.followRow(pane, max(start-1, 0))
	return nil
}

// selectLines selects lines (1-based, inclusive) of one version of a file as `v` would,
// opening their folds and scrolling to them.
func (a *App) selectLines(file int, oldSide bool, first, last int) error {
	oldSide = oldSide && !a.browse
	for line, n := first-1, 0; line < last && n < 2000; line, n = line+1, n+1 {
		a.reveal(file, oldSide, line)
	}
	if err := a.navigate(file, oldSide, first-1); err != nil {
		return err
	}
	pane, start, ok1 := a.lineRow(file, oldSide, first-1)
	_, end, ok2 := a.lineRow(file, oldSide, last-1)
	if !ok1 || !ok2 {
		return fmt.Errorf("those lines are not shown")
	}
	a.visual = true
	a.visualAnchor = sideRow{pane, start}
	a.setVisualHead(end)
	a.followRow(pane, end)
	return nil
}

// remap makes a key from the config file's [keys] table act as the key it names.
func (a *App) remap(key uv.Key) uv.Key {
	// Shift is part of the character itself ("K"), so it is not compared.
	if k, ok := it.Find(slices.Values(a.keys), func(k [2]uv.Key) bool { return k[0].Code == key.Code && k[0].Mod == key.Mod&^uv.ModShift }); ok {
		return k[1]
	}
	return key
}

// setVisualHead selects whole lines from the anchor to `head`, which may be above it.
func (a *App) setVisualHead(head int) {
	oldSide, anchor := a.visualAnchor.oldSide, a.visualAnchor.row
	if head >= anchor {
		a.selection = &selection.Selection{OldSide: oldSide, Anchor: [2]int{anchor, 0}, Head: [2]int{head, lineEnd}}
	} else {
		a.selection = &selection.Selection{OldSide: oldSide, Anchor: [2]int{anchor, lineEnd}, Head: [2]int{head, 0}}
	}
}

// nextLineRow is the first row of the next or previous line on a side (wrapped rows and notes
// are skipped).
func (a *App) nextLineRow(oldSide bool, row int, forward bool) (int, bool) {
	startsLine := func(r int) bool {
		l, ok := a.lineOf(oldSide, r)
		return ok && l.part == 0
	}
	if forward {
		return it.Find(it.RangeWithSteps(row+1, len(a.stream.side(oldSide)), 1), startsLine)
	}
	return it.Find(it.RangeWithSteps(row-1, -1, -1), startsLine)
}

// followRow scrolls so a row of the selection has `scrollOff` rows around it.
func (a *App) followRow(oldSide bool, row int) {
	top := a.sideTop(oldSide)
	off := min(a.scrollOff, max(a.bodyRows-1, 0)/2)
	if row < top+off {
		a.position = a.stream.scroll.PositionOfRow(max(row-off, 0), oldSide)
	} else if row+off+1 > top+a.bodyRows {
		a.position = a.stream.scroll.PositionOfRow(max(row+off+1-a.bodyRows, 0), oldSide)
	}
}

// setUnified switches between the split and the unified layout, on the same line.
func (a *App) setUnified(unified bool) {
	if unified == a.unified {
		return
	}
	a.unified = unified
	if unified {
		a.splitPanes = a.panes
		// The column is drawn where the new side goes, at full width.
		a.panes = NewPane
	} else {
		a.panes = a.splitPanes
	}
	a.visual = false
	a.rebuild(a.stream.wrap)
}

func (a *App) numbersRight(oldSide bool) bool {
	return oldSide && a.panes == Both
}

// stickyFile is the file whose title is pinned over the first row, if any.
func (a *App) stickyFile() (int, bool) {
	oldSide := a.panes != NewPane
	return a.stream.stickyFile(a.sideTop(oldSide), oldSide)
}

// headerRow is the stream row of a file's title on one side.
func (a *App) headerRow(file int, oldSide bool) int {
	return max(slices.Index(a.stream.side(oldSide), headerRow(file)), 0)
}

func (a *App) isSelected(oldSide bool, row int) bool {
	if a.selection == nil || a.selection.OldSide != oldSide {
		return false
	}
	_, _, ok := a.selection.Columns(row)
	return ok
}

// shownRows is the stream rows drawn on one side, from `top`. A side alone drops the blank
// rows that keep it level with the other side.
func (a *App) shownRows(oldSide bool, top, count int) []int {
	if a.panes == Both {
		return slices.Collect(it.RangeFrom(top, count))
	}
	rows := a.stream.side(oldSide)
	shown := it.Filter(it.RangeWithSteps(top, len(rows), 1), func(r int) bool { return rows[r] != gapRow })
	return slices.Collect(it.Take(shown, count))
}

// scrolled is the scroll position `delta` rows away. With one side alone, rows of that side:
// inside a change, the shared position moves by the longer side, which can leave the shown
// side still.
func (a *App) scrolled(position, delta int) int {
	var oldSide bool
	switch a.panes {
	case Both:
		return max(position+delta, 0)
	case OldPane:
		oldSide = true
	}
	leftTop, rightTop := a.stream.scroll.Tops(position)
	top, side := [2]int{leftTop, rightTop}[sideOf(oldSide)], a.stream.side(oldSide)
	// Count only the rows drawn: blank rows are skipped.
	row := top
	left := delta
	if left < 0 {
		left = -left
	}
	for left > 0 {
		var next int
		switch {
		case delta > 0:
			next = row + 1
		case row > 0:
			next = row - 1
		default:
			next = -1
		}
		if next < 0 || next >= len(side) {
			break
		}
		row = next
		if side[row] != gapRow {
			left--
		}
	}
	if row == top {
		return position
	}
	target := a.stream.scroll.PositionOfRow(row, oldSide)
	// Keep moving when rounding lands on the same position.
	if target == position {
		if delta > 0 {
			return position + 1
		}
		return max(position-1, 0)
	}
	return target
}

func (a *App) currentFile() int {
	return a.stream.fileAt(a.position)
}

// currentChange is the one-based index of the change at the top of the view. Changes too
// close to the start to scroll to count as current from the start.
func (a *App) currentChange() int {
	// n/N pick a change even when the view can't scroll to it (all of it fits on screen).
	if a.pickedChange != nil && a.changeOnScreen(*a.pickedChange) {
		return *a.pickedChange + 1
	}
	passed := it.CountBy(slices.Values(a.stream.changeStarts(a.scrollOff)), func(s int) bool { return s <= a.position })
	if len(a.stream.blocks) == 0 {
		return 0
	}
	return max(passed, 1)
}

func (a *App) changeOnScreen(index int) bool {
	if index < 0 || index >= len(a.stream.blocks) {
		return false
	}
	block := a.stream.blocks[index]
	leftTop, rightTop := a.stream.scroll.Tops(a.position)
	rows := a.bodyRows
	return (block.A0 < leftTop+rows && max(block.A1, block.A0+1) > leftTop) || (block.B0 < rightTop+rows && max(block.B1, block.B0+1) > rightTop)
}

func (a *App) toggleWholeFile() {
	change := a.currentChange()
	file := a.currentFile()
	a.wholeFile = !a.wholeFile
	a.selection = nil
	// Changes-only view starts again with every fold closed.
	clear(a.opened)
	hadSearch := a.search != nil
	a.stream = a.buildStream(a.stream.wrap)
	a.generation++
	starts := a.stream.changeStarts(a.scrollOff)
	// Stay on the same change, or on the same file when it has none above the view.
	if i := max(change-1, 0); i < len(starts) && a.stream.fileAt(starts[i]) == file {
		a.position = starts[i]
	} else {
		a.position = a.stream.headerPosition(file)
	}
	// Folded lines are not searched, so the matches change with the folds.
	if hadSearch {
		a.updateMatches()
		a.currentFrom(a.position)
	}
}

// lineAt is the text of the line that starts at a row (not the later rows of a wrapped line).
func (a *App) lineAt(oldSide bool, row int) (string, bool) {
	l, ok := a.lineOf(oldSide, row)
	if !ok || l.part != 0 {
		return "", false
	}
	return a.textOf(oldSide, row)
}

// selectedLines is the lines of code in the selection (not note rows or headers).
func (a *App) selectedLines() int {
	if a.selection == nil {
		return 0
	}
	start, end := a.selection.Bounds()
	return it.CountBy(it.RangeWithSteps(start[0], end[0]+1, 1), func(row int) bool {
		_, ok := a.lineOf(a.selection.OldSide, row)
		return ok
	})
}

// startJob runs slow work in a goroutine; `work` returns what to do with its result. One job
// at a time.
func (a *App) startJob(label string, work func() Finish) {
	if a.job != nil {
		a.say(fmt.Sprintf("still %s; Esc stops waiting", a.job.label))
		return
	}
	done := make(chan Finish, 1)
	go func() {
		// A panic closes the channel with nothing in it. Nobody reads it when the person
		// stopped waiting (Esc).
		defer close(done)
		defer func() { _ = recover() }()
		done <- work()
	}()
	a.notice = nil
	a.job = &Job{label: label, done: done}
}

// spinning is true when something on screen moves: a job runs, or Claude answers a note.
func (a *App) spinning() bool {
	agePending := false
	if v := a.definition; v != nil {
		d := v.results[v.current]
		_, known := a.definitionAges[newAgeKey(v.revision, d.Path, d.Line)]
		agePending = !known
	}
	if a.job != nil || agePending {
		return true
	}
	return slices.ContainsFunc(a.notes, func(n notes.Note) bool { return n.IsOpen() && a.answered(&n) })
}

// answered is true when Claude took this request and works on the answer.
func (a *App) answered(note *notes.Note) bool {
	return note.ID != "" && a.answering[note.ID]
}

// notesStampNow is the times and sizes of the notes files.
func (a *App) notesStampNow() string {
	agent := ""
	if a.agentFile != nil {
		agent = git.Stamp(*a.agentFile)
	}
	return fmt.Sprintf("%s|%s|%s", git.Stamp(a.notesFile), agent, git.Stamp(a.tourFile))
}

func elapsedSeconds(since time.Time) uint64 {
	return uint64(max(time.Since(since), 0) / time.Second)
}

// fileExists is true when path exists, after symlinks.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
