package ui

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ribbon/internal/config"
	"ribbon/internal/define"
	"ribbon/internal/search"
	selection "ribbon/internal/select"
)

// Section "selection": copying, the editor key, `:` go to lines, keyboard and mouse
// selection, search, and sideways scrolling.

// parseGoto reads what follows `:`: an optional path and colon, an optional `o` for the old
// side, then a line or a range of lines (1-based).
func parseGoto(text string) (path *string, oldSide bool, rng [2]int, err error) {
	text = strings.TrimSpace(text)
	lines := text
	if at := strings.LastIndex(text, ":"); at >= 0 {
		if p := strings.TrimSpace(text[:at]); p != "" {
			path = &p
		}
		lines = strings.TrimSpace(text[at+1:])
	}
	if rest, ok := strings.CutPrefix(lines, "o"); ok {
		oldSide, lines = true, strings.TrimLeftFunc(rest, unicode.IsSpace)
	}
	number := func(n string) (int, bool) {
		v, err := strconv.Atoi(strings.TrimSpace(n))
		return v, err == nil && v >= 1
	}
	var first, last int
	var found bool
	if at := strings.IndexAny(lines, "-,"); at >= 0 {
		a, okA := number(lines[:at])
		b, okB := number(lines[at+1:])
		first, last, found = a, b, okA && okB
	} else {
		n, ok := number(lines)
		first, last, found = n, n, ok
	}
	switch {
	case found && first <= last:
		return path, oldSide, [2]int{first, last}, nil
	case found:
		return nil, false, [2]int{}, errors.New("the first line comes after the last")
	default:
		return nil, false, [2]int{}, fmt.Errorf("%s: type a line (42), lines (40-52), o42 for the old side, or PATH:42", strconv.Quote(text))
	}
}

// changeText is the change that holds the selection, or else the current one, as a patch,
// and what it is. With one side alone, that side's lines.
func (a *App) changeText() (text string, what string, ok bool) {
	// The current change is looked at first, even when the selection decides.
	current := a.currentChange()
	if current == 0 {
		return "", "", false
	}
	index := -1
	if a.selection != nil {
		start, _ := a.selection.Bounds()
		row := start[0]
		for i, b := range a.stream.blocks {
			from, to := b.B0, b.B1
			if a.selection.OldSide {
				from, to = b.A0, b.A1
			}
			if from <= row && row < to {
				index = i
				break
			}
		}
	}
	if index < 0 {
		index = current - 1
	}
	if index >= len(a.stream.blocks) {
		return "", "", false
	}
	block := a.stream.blocks[index]
	type fileLine struct{ file, line int }
	// A side's lines in the change (in the unified column, the old or new ones).
	lines := func(oldSide bool, from, to int) []fileLine {
		var out []fileLine
		for r := from; r < to; r++ {
			if l, ok := a.lineOf(oldSide, r); ok && l.part == 0 && l.isOld == oldSide {
				out = append(out, fileLine{l.file, l.line})
			}
		}
		return out
	}
	oldLines, newLines := lines(true, block.A0, block.A1), lines(false, block.B0, block.B1)
	var file int
	switch {
	case len(oldLines) > 0:
		file = oldLines[0].file
	case len(newLines) > 0:
		file = newLines[0].file
	default:
		return "", "", false
	}
	m := a.files[file].diff.Model
	texts := func(oldSide bool, lines []fileLine) []string {
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			if oldSide {
				out = append(out, m.Old[l.line])
			} else {
				out = append(out, m.New[l.line])
			}
		}
		return out
	}
	if !a.unified {
		switch a.panes {
		case OldPane:
			return strings.Join(texts(true, oldLines), "\n"), "old lines", true
		case NewPane:
			return strings.Join(texts(false, newLines), "\n"), "new lines", true
		}
	}
	// Where an empty side sits: after the last line above it on that side.
	start := func(oldSide bool, lines []fileLine, firstRow int) int {
		if len(lines) > 0 {
			return lines[0].line + 1
		}
		for r := firstRow - 1; r >= 0; r-- {
			if l, ok := a.lineOf(oldSide, r); ok && l.part == 0 && l.isOld == oldSide && l.file == file {
				return l.line + 1
			}
			if a.rows(oldSide)[r].Kind == RowHeader {
				return 0
			}
		}
		return 0
	}
	diff := a.files[file].diff
	var patch strings.Builder
	fmt.Fprintf(&patch, "--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,%d @@\n",
		diff.OldName,
		diff.NewName,
		start(true, oldLines, block.A0),
		len(oldLines),
		start(false, newLines, block.B0),
		len(newLines))
	for _, line := range texts(true, oldLines) {
		fmt.Fprintf(&patch, "-%s\n", line)
	}
	for _, line := range texts(false, newLines) {
		fmt.Fprintf(&patch, "+%s\n", line)
	}
	return patch.String(), "change", true
}

// applyCopyMenu is the key after `y` without a selection.
func (a *App) applyCopyMenu(key KeyEvent) {
	if key.Kind == Release {
		return
	}
	a.copyMenu = false
	focusFile, focusLine, hasFocus := a.focus()
	file := a.currentFile()
	if hasFocus {
		file = focusFile
	}
	if file < 0 || file >= len(a.files) {
		return
	}
	state := a.files[file]
	name := state.diff.NewName
	var text, what string
	copied := false
	switch {
	case isChar(key, 'p'):
		text, what, copied = name, "path", true
	case isChar(key, 'a'):
		text, what, copied = name, "absolute path", true
		if state.diff.Path != "" {
			if absolute, err := filepath.Abs(state.diff.Path); err == nil {
				text = absolute
			} else {
				text = state.diff.Path
			}
		}
	case isChar(key, 'f'):
		text, what, copied = name, "file name", true
		text = filepath.Base(name)
	case isChar(key, 'l'):
		if hasFocus {
			text, what, copied = fmt.Sprintf("%s:%d", name, focusLine+1), "path:line", true
		}
	case isChar(key, 'c'):
		text, what, copied = a.changeText()
	}
	if copied {
		a.copyText(text, what)
	}
}

// requestEdit is `e`: open the focus line in the editor, after this event.
func (a *App) requestEdit() {
	file, line, ok := a.focus()
	if !ok {
		a.say("no line to open")
		return
	}
	if path := a.files[file].diff.Path; path != "" && fileExists(path) {
		a.pendingEdit = &pendingEdit{path: path, line: line}
		return
	}
	if a.pullRequest != nil {
		a.say(fmt.Sprintf("to edit, check out the pull request with no changes: gh pr checkout %d", a.pullRequest.Number))
	} else {
		a.say(fmt.Sprintf("%s is not a file on disk", a.files[file].diff.NewName))
	}
}

// applyGotoKey is typing after `:`.
func (a *App) applyGotoKey(key KeyEvent) {
	if key.Kind == Release {
		return
	}
	text := a.gotoText
	if text == nil {
		return
	}
	ctrl := key.ctrl()
	switch {
	case isCode(key, config.KeyEsc):
		a.gotoText = nil
	case isChar(key, 'c') && ctrl:
		a.gotoText = nil
	case isCode(key, config.KeyBackspace) && *text == "":
		a.gotoText = nil
	case isCode(key, config.KeyBackspace):
		*text = dropLastRune(*text)
	case isCode(key, config.KeyEnter):
		a.gotoText = nil
		if err := a.goToLines(*text); err != nil {
			a.say(err.Error())
		}
	case key.Code.Kind == config.KeyChar && !ctrl:
		*text += string(key.Code.Char)
	}
}

// goToLines is `:` then `42`, `40-52`, `o42` (old side), or `PATH:42`: select those lines of
// the current file (or of the file whose path matches), opening their folds, as `v` would.
func (a *App) goToLines(text string) error {
	path, oldSide, rng, err := parseGoto(text)
	if err != nil {
		return err
	}
	first, last := rng[0], rng[1]
	var file int
	if path == nil {
		file = a.currentFile()
	} else {
		f, exact := a.fileNamed(*path, oldSide)
		if exact != nil {
			// Words of the path in any order, as the file list matches.
			words := strings.FieldsFunc(strings.ToLower(*path), func(r rune) bool { return r == '/' || r == ' ' })
			var found []int
			for i, state := range a.files {
				if search.HasAllWords(strings.ToLower(state.diff.name(oldSide)), words) {
					found = append(found, i)
				}
			}
			switch len(found) {
			case 1:
				f = found[0]
			case 0:
				return exact
			default:
				return fmt.Errorf("%s matches %d files; give more of the path", *path, len(found))
			}
		}
		file = f
	}
	m := a.files[file].diff.Model
	count := len(m.New)
	if oldSide {
		count = len(m.Old)
	}
	if last > count {
		where := ""
		if oldSide {
			where = " on the old side"
		}
		return fmt.Errorf("%s has %d lines%s", a.files[file].diff.NewName, count, where)
	}
	return a.selectLines(file, oldSide, first, last)
}

// startVisual is `v`: select whole lines with the keyboard, from the line `e` would open (or
// the current selection), on the side alone or the new side.
func (a *App) startVisual() {
	oldSide := a.panes == OldPane
	row, found := 0, false
	if a.selection != nil {
		start, _ := a.selection.Bounds()
		oldSide, row, found = a.selection.OldSide, start[0], true
	} else {
		leftTop, rightTop := a.stream.scroll.Tops(a.position)
		top := rightTop
		if oldSide {
			top = leftTop
		}
		shown := a.shownRows(oldSide, top, max(a.bodyRows, 1))
		for _, r := range shown {
			if l, ok := a.lineOf(oldSide, r); ok {
				state := a.files[l.file]
				changed := state.newChanged
				if l.isOld {
					changed = state.oldChanged
				}
				if changed[l.line] {
					row, found = r, true
					break
				}
			}
		}
		if !found {
			for _, r := range shown {
				if _, ok := a.lineOf(oldSide, r); ok {
					row, found = r, true
					break
				}
			}
		}
	}
	if !found {
		a.say("no line on screen to select")
		return
	}
	a.visual = true
	a.visualAnchor = sideRow{oldSide, row}
	a.setVisualHead(row)
}

// applyVisualKey is a key of a keyboard selection: j/k (and arrows) move its end by one line,
// o swaps its two ends, J/K move the whole selection by one line. The view follows the end.
// Returns false for keys that are not about the selection.
func (a *App) applyVisualKey(key KeyEvent) bool {
	if key.Kind == Release {
		return true
	}
	oldSide, anchor := a.visualAnchor.oldSide, a.visualAnchor.row
	head := anchor
	if a.selection != nil {
		head = a.selection.Head[0]
	}
	switch {
	case isChar(key, 'j') || isCode(key, config.KeyDown) || isChar(key, 'k') || isCode(key, config.KeyUp):
		forward := isChar(key, 'j') || isCode(key, config.KeyDown)
		next, ok := a.nextLineRow(oldSide, head, forward)
		if !ok {
			return true
		}
		a.setVisualHead(next)
		a.followRow(oldSide, next)
	case isChar(key, 'o'):
		a.visualAnchor = sideRow{oldSide, head}
		a.setVisualHead(anchor)
		a.followRow(oldSide, anchor)
	case isChar(key, 'J') || isChar(key, 'K'):
		forward := isChar(key, 'J')
		newAnchor, okA := a.nextLineRow(oldSide, anchor, forward)
		newHead, okH := a.nextLineRow(oldSide, head, forward)
		if !okA || !okH {
			return true
		}
		a.visualAnchor = sideRow{oldSide, newAnchor}
		a.setVisualHead(newHead)
		a.followRow(oldSide, newHead)
	default:
		return false
	}
	return true
}

// updateMatches finds the query in every shown line of both sides, in scroll order.
func (a *App) updateMatches() {
	if a.search == nil {
		return
	}
	query := a.search.Query
	var matches []search.Match
	// The unified column is the same on both sides: search it once.
	sides := []bool{true, false}
	if a.stream.unified {
		sides = []bool{false}
	}
	for _, oldSide := range sides {
		rows := len(a.stream.right)
		if oldSide {
			rows = len(a.stream.left)
		}
		for row := range rows {
			if line, ok := a.lineAt(oldSide, row); ok {
				for _, bytes := range search.FindAll(line, query) {
					matches = append(matches, search.Match{OldSide: oldSide, Row: row, Bytes: bytes})
				}
			}
		}
	}
	scroll := a.stream.scroll
	// The sort key is (scroll position, new side, row, byte start), with false before true.
	slices.SortStableFunc(matches, func(x, y search.Match) int {
		if c := cmp.Compare(scroll.PositionOfRow(x.Row, x.OldSide), scroll.PositionOfRow(y.Row, y.OldSide)); c != 0 {
			return c
		}
		if x.OldSide != y.OldSide {
			if x.OldSide {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(x.Row, y.Row); c != 0 {
			return c
		}
		return cmp.Compare(x.Bytes.Start, y.Bytes.Start)
	})
	a.search.Matches = matches
	a.search.Current = 0
}

// currentFrom makes the first match at or after a scroll position the current one.
func (a *App) currentFrom(position int) {
	if a.search == nil {
		return
	}
	a.search.Current = max(slices.IndexFunc(a.search.Matches, func(m search.Match) bool {
		return a.stream.scroll.PositionOfRow(m.Row, m.OldSide) >= position
	}), 0)
}

// sideArea is the screen area of one side.
func (a *App) sideArea(oldSide bool) Rect {
	if oldSide {
		return a.sides[0]
	}
	return a.sides[1]
}

// showMatch scrolls so the current match is on screen, when it is not already.
func (a *App) showMatch() {
	if a.search == nil || a.search.Current < 0 || a.search.Current >= len(a.search.Matches) {
		return
	}
	m := a.search.Matches[a.search.Current]
	leftTop, rightTop := a.stream.scroll.Tops(a.position)
	top := rightTop
	if m.OldSide {
		top = leftTop
	}
	line, ok := a.lineAt(m.OldSide, m.Row)
	if !ok {
		return
	}
	from, to := selection.LineWidth(line[:m.Bytes.Start]), selection.LineWidth(line[:m.Bytes.End])
	// A wrapped line shows the match on a later row.
	row := m.Row
	if a.stream.wrap > 0 {
		row += from / max(a.stream.wrap, 1)
	}
	// Keep `scrollOff` rows around the match (the first row can be under the sticky title).
	off := min(a.scrollOff, max(a.bodyRows-1, 0)/2)
	if row <= top+off || row+off >= top+a.bodyRows {
		a.position = max(a.stream.scroll.PositionOfRow(row, m.OldSide)-off, 0)
	}
	if a.wrap {
		return
	}
	// Prefer the line start; scroll sideways only for a match past the right edge.
	if to <= a.codeWidth {
		a.hscroll = 0
	} else if from < a.hscroll || to > a.hscroll+a.codeWidth {
		a.hscroll = max(from-a.codeWidth/4, 0)
	}
}

// stepMatch goes to the next or previous match.
func (a *App) stepMatch(forward bool) {
	if a.search == nil {
		return
	}
	count := len(a.search.Matches)
	if count == 0 {
		return
	}
	if forward {
		a.search.Current = (a.search.Current + 1) % count
	} else {
		a.search.Current = (a.search.Current + count - 1) % count
	}
	a.showMatch()
}

// applySearchKey is typing the query: the view follows the first match after where the
// search started.
func (a *App) applySearchKey(key KeyEvent) {
	found := a.search
	if found == nil {
		return
	}
	if key.Kind == Release {
		return
	}
	ctrl := key.ctrl()
	origin := found.Origin
	var cancel bool
	switch {
	case isCode(key, config.KeyEsc):
		cancel = true
	case isChar(key, 'c') && ctrl:
		cancel = true
	case isCode(key, config.KeyBackspace) && found.Query == "":
		cancel = true
	case isCode(key, config.KeyEnter):
		found.Editing = false
		if found.Query == "" {
			a.search = nil
		} else if len(found.Matches) == 0 {
			hint := " (folded lines are not searched; c shows the whole file)"
			if a.wholeFile {
				hint = ""
			}
			a.say(fmt.Sprintf("no match for /%s%s", found.Query, hint))
			a.search = nil
		}
		return
	case isCode(key, config.KeyBackspace):
		found.Query = dropLastRune(found.Query)
	case key.Code.Kind == config.KeyChar && !ctrl && !key.alt():
		found.Query += string(key.Code.Char)
	default:
		return
	}
	a.position, a.hscroll = origin[0], origin[1]
	if cancel {
		a.search = nil
		return
	}
	a.updateMatches()
	a.currentFrom(origin[0])
	a.showMatch()
}

// cellAt is the (stream row, text column) under a screen cell on one side. Cells past an edge
// count as the nearest cell inside the side.
func (a *App) cellAt(oldSide bool, x, y uint16) (int, int) {
	area := a.sideArea(oldSide)
	codeX, codeWidth := codeArea(area, a.numberWidth, a.numbersRight(oldSide))
	leftTop, rightTop := a.stream.scroll.Tops(a.position)
	top := rightTop
	if oldSide {
		top = leftTop
	}
	row := int(min(satSub16(y, area.Y), satSub16(area.Height, 1)))
	column := int(min(satSub16(x, codeX), satSub16(codeWidth, 1)))
	// The pinned title stands for the file's own title row.
	if row == 0 {
		if file, ok := a.stickyFile(); ok {
			return a.headerRow(file, oldSide), column + a.hscroll
		}
	}
	shown := a.shownRows(oldSide, top, row+1)
	at := top
	if row < len(shown) {
		at = shown[row]
	} else if len(shown) > 0 {
		at = shown[len(shown)-1]
	}
	// On a wrapped line, the column counts from the line start.
	skip := a.hscroll
	if a.stream.wrap > 0 {
		skip = 0
		if l, ok := a.lineOf(oldSide, at); ok {
			skip = l.part * a.stream.wrap
		}
	}
	return at, column + skip
}

// onLineNumber is true when column `x` of a side is on its line numbers, not its code.
func (a *App) onLineNumber(oldSide bool, x uint16) bool {
	area := a.sideArea(oldSide)
	codeX, codeWidth := codeArea(area, a.numberWidth, a.numbersRight(oldSide))
	return int(x) < int(codeX) || int(x) >= int(codeX)+int(codeWidth)
}

// selectWithMouse starts, extends, or finishes a selection with the left button. It returns
// true when the event was used.
func (a *App) selectWithMouse(mouse MouseEvent) bool {
	x, y := int(mouse.Column), int(mouse.Row)
	inside := func(r Rect) bool {
		return x >= int(r.X) && x < int(r.X)+int(r.Width) && y >= int(r.Y) && y < int(r.Y)+int(r.Height)
	}
	left := mouse.Button == ButtonLeft
	switch {
	case mouse.Kind == MouseDown && left:
		var oldSide, hasSide bool
		if inside(a.sides[0]) {
			oldSide, hasSide = true, true
		} else if inside(a.sides[1]) {
			oldSide, hasSide = false, true
		}
		// A click on a line number picks that whole line; Shift extends the lines picked
		// before, and a drag on the numbers picks more.
		if hasSide && a.onLineNumber(oldSide, mouse.Column) {
			row, _ := a.cellAt(oldSide, mouse.Column, mouse.Row)
			if _, ok := a.lineOf(oldSide, row); ok {
				extend := mouse.Modifiers&config.ModShift != 0 && a.gutter && a.selection != nil && a.selection.OldSide == oldSide
				if !extend {
					a.visualAnchor = sideRow{oldSide, row}
				}
				a.setVisualHead(row)
				a.gutter = true
				a.dragging = true
				return true
			}
		}
		// Remember the word clicked, for `i`; Ctrl-click or Alt-click looks it up at once.
		if hasSide {
			row, column := a.cellAt(oldSide, mouse.Column, mouse.Row)
			a.clicked = nil
			if l, ok := a.lineOf(oldSide, row); ok {
				a.clicked = &clickedPlace{l.isOld, l.file, l.line, column}
			}
			if a.clicked != nil && mouse.Modifiers&(config.ModControl|config.ModAlt) != 0 {
				a.selection = nil
				a.dragging = false
				a.showDefinition()
				return true
			}
		}
		a.gutter = false
		a.selection = nil
		if hasSide {
			row, column := a.cellAt(oldSide, mouse.Column, mouse.Row)
			cell := [2]int{row, column}
			a.selection = &selection.Selection{OldSide: oldSide, Anchor: cell, Head: cell}
		}
		a.dragging = a.selection != nil
		return true
	case mouse.Kind == MouseDrag && left && a.dragging:
		if a.selection == nil {
			return true
		}
		sel := *a.selection
		// Dragging onto the top or bottom row scrolls, to select more than one screen.
		area := a.sideArea(sel.OldSide)
		if y <= int(area.Y) {
			a.position = max(a.position-1, 0)
		} else if y+1 >= int(area.Y)+int(area.Height) {
			a.position++
		}
		row, column := a.cellAt(sel.OldSide, mouse.Column, mouse.Row)
		if a.gutter {
			if _, ok := a.lineOf(sel.OldSide, row); ok {
				a.setVisualHead(row)
			}
		} else {
			sel.Head = [2]int{row, column}
			a.selection = &sel
		}
		return true
	case mouse.Kind == MouseUp && left && a.dragging:
		a.dragging = false
		if a.gutter || a.selection == nil {
			return true
		}
		s := *a.selection
		rows := a.rows(s.OldSide)
		atFold := s.Anchor[0] >= 0 && s.Anchor[0] < len(rows) && rows[s.Anchor[0]].Kind == RowFold
		switch {
		// A click on a fold opens it.
		case s.Anchor == s.Head && atFold:
			a.selection = nil
			fold := rows[s.Anchor[0]]
			a.openFold(fold.A, fold.C)
		// A click without a drag clears the old selection, and highlights the word clicked
		// (again: no longer).
		case s.Anchor == s.Head:
			a.selection = nil
			a.highlightClickedWord()
		default:
			a.copySelection()
		}
		return true
	}
	return false
}

// clickedWord is the name under the last click, if there is one.
func (a *App) clickedWord() (string, bool) {
	c := a.clicked
	if c == nil || c.file < 0 || c.file >= len(a.files) {
		return "", false
	}
	m := a.files[c.file].diff.Model
	lines := m.New
	if c.oldSide {
		lines = m.Old
	}
	if c.line < 0 || c.line >= len(lines) {
		return "", false
	}
	return define.WordAt(lines[c.line], c.column)
}

// highlightClickedWord highlights every use of the clicked word; a click on the same word, or
// off any word, clears it.
func (a *App) highlightClickedWord() {
	word, found := a.clickedWord()
	switch {
	case found && a.word != nil && a.word.word == word:
		a.word = nil
	case found:
		count := func(lines []string) int {
			n := 0
			for _, l := range lines {
				n += len(define.FindWord(l, word))
			}
			return n
		}
		oldUses, newUses := 0, 0
		for _, f := range a.files {
			oldUses += count(f.diff.Model.Old)
			newUses += count(f.diff.Model.New)
		}
		a.word = &wordUses{word: word, old: oldUses, new: newUses}
	default:
		a.word = nil
	}
}

// selectedText is the selected source text, one line per selected source row, and the line
// count. A file title gives its whole path; folds and blank rows are skipped.
func (a *App) selectedText(s selection.Selection) (string, int) {
	rows := a.stream.right
	if s.OldSide {
		rows = a.stream.left
	}
	start, end := s.Bounds()
	type lineKey struct {
		valid      bool
		isOld      bool
		file, line int
	}
	keyOf := func(row int) lineKey {
		l, ok := a.lineOf(s.OldSide, row)
		if !ok {
			return lineKey{}
		}
		return lineKey{true, l.isOld, l.file, l.line}
	}
	var lines []string
	var lastLine lineKey
	for row := start[0]; row <= end[0]; row++ {
		if row < 0 || row >= len(rows) {
			continue
		}
		r := rows[row]
		switch {
		// A wrapped line counts once.
		case (r.Kind == RowLine || r.Kind == RowWrap || r.Kind == RowOld) && lastLine != keyOf(row):
			lastLine = keyOf(row)
			line, _ := a.textOf(s.OldSide, row)
			from, to, ok := a.selectedColumns(s.OldSide, row)
			if !ok {
				from, to = 0, 0
			}
			lines = append(lines, selection.SliceColumns(line, from, to))
		case r.Kind == RowHeader:
			diff := a.files[r.A].diff
			if s.OldSide {
				lines = append(lines, diff.OldName)
			} else {
				lines = append(lines, diff.NewName)
			}
		}
	}
	return strings.Join(lines, "\n"), len(lines)
}

// copySelection copies the selection.
func (a *App) copySelection() {
	if a.selection == nil {
		return
	}
	text, count := a.selectedText(*a.selection)
	if count == 0 {
		return
	}
	if err := selection.Copy(text); err != nil {
		a.say(fmt.Sprintf("copy failed: %s", err))
	} else {
		a.say(fmt.Sprintf("copied %d %s (%d characters)", count, plural(count, "line"), utf8.RuneCountInString(text)))
	}
}

// horizontal is the new horizontal scroll for a sideways key or wheel event, if it is one.
func (a *App) horizontal(event Event) (int, bool) {
	if a.wrap {
		return 0, false
	}
	step, half := 8, max(a.codeWidth/2, 1)
	now := a.hscroll
	back := func(by int) int { return max(a.hscroll-by, 0) }
	switch event.Kind {
	case EventKey:
		key := event.Key
		if key.Kind == Release {
			return 0, false
		}
		switch {
		case isChar(key, 'l') || isCode(key, config.KeyRight):
			return now + step, true
		case isChar(key, 'h') || isCode(key, config.KeyLeft):
			return back(step), true
		case isChar(key, 'L'):
			return now + half, true
		case isChar(key, 'H'):
			return back(half), true
		case isChar(key, '0'):
			return 0, true
		}
	case EventMouse:
		mouse := event.Mouse
		shift := mouse.Modifiers&config.ModShift != 0
		switch {
		case mouse.Kind == ScrollRight:
			return now + step, true
		case mouse.Kind == ScrollLeft:
			return back(step), true
		case mouse.Kind == ScrollDown && shift:
			return now + step, true
		case mouse.Kind == ScrollUp && shift:
			return back(step), true
		}
	}
	return 0, false
}
