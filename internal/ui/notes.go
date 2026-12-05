package ui

// Section "notes": notes, questions, the tour, labels, the note list and the note editor.

import (
	"cmp"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"ribbon/internal/config"
	"ribbon/internal/history"
	"ribbon/internal/notes"
	"ribbon/internal/tour"
	"ribbon/internal/width"
)

// drawNoteList draws a centered list of every note; the selected one is highlighted.
func drawNoteList(buf *Buffer, area Rect, app *App, selected int) {
	theme := app.theme
	box := centeredBox(area, 110, uint16(app.labelStart)+2, 3)
	x, y, w, height := box.X, box.Y, box.Width, box.Height
	frame := overlayFrame(theme)
	clearArea(buf, box, frame)
	title := fmt.Sprintf(" %d notes  (Enter go to, x delete, F/D fix/dismiss a finding, Esc close)", app.labelStart)
	buf.SetLine(x, y, LineStyled(title, frame.Add(Bold)), w)
	rows := int(height - 2)
	first := max(selected-max(rows-1, 0), 0)
	placed := app.noteRows()
	for index := first; index < app.labelStart && index < first+rows; index++ {
		row := index - first
		note := &app.notes[index]
		style := frame
		if index == selected {
			style = frame.Add(Reversed)
		}
		rowArea := NewRect(x, y+1+uint16(row), w, 1)
		clearArea(buf, rowArea, style)
		author := "note"
		if note.Author != "" {
			author = note.Author
		}
		who := author
		if state, ok := note.State(); ok {
			who = author + " " + state
		}
		place := note.Path + " (not in this diff)"
		for _, p := range placed {
			if p.note == index {
				place = fmt.Sprintf("%s:%d", note.Path, p.line+1)
				break
			}
		}
		line := fmt.Sprintf(" %s %s  %s", padRight(who, 12), place, strings.ReplaceAll(note.Summary, "\n", " "))
		buf.SetLine(x, rowArea.Y, LineStyled(line, style), w)
	}
}

// noteEditorArea is where the note editor sits: up to 90 columns wide, tall enough for its
// text, just below the line the note is on, or above it when there is no room below.
func noteEditorArea(area Rect, textRows int, lineY *uint16) Rect {
	width := max(min(satSub16(area.Width, 4), 90), min(20, area.Width))
	height := max(min(uint16(min(max(textRows, 3), 16))+2, satSub16(area.Height, 2)), min(3, area.Height))
	// The last row is the status line.
	bottom := area.Y + satSub16(area.Height, 1)
	var y uint16
	switch {
	case lineY != nil && *lineY+1+height <= bottom:
		y = *lineY + 1
	case lineY != nil && *lineY >= area.Y+height:
		y = *lineY - height
	default:
		y = area.Y + satSub16(area.Height, height)/3
	}
	return NewRect(area.X+(area.Width-width)/2, y, width, height)
}

// noteEditorColumns is the text columns inside the note editor: its width less the border and
// a space on each side.
func noteEditorColumns(area Rect) int {
	return int(satSub16(noteEditorArea(area, 0, nil).Width, 4))
}

// drawNoteEditor draws the note being typed, in a box over the diff, with a cursor.
func drawNoteEditor(buf *Buffer, area Rect, app *App, draft *Draft) {
	columns := noteEditorColumns(area)
	rows := draft.text.Rows(columns)
	editor := noteEditorArea(area, len(rows), draft.lineY)
	frame := overlayFrame(app.theme)
	clearArea(buf, editor, frame)
	lines := fmt.Sprintf("%d–%d", draft.rng[0], draft.rng[1])
	if draft.rng[0] == draft.rng[1] {
		lines = fmt.Sprintf("%d", draft.rng[0])
	}
	side := ""
	if draft.oldSide {
		side = " (old side)"
	}
	post := ""
	if app.pullRequest != nil {
		post = " · Ctrl-P post now"
	}
	what := "note"
	if draft.question {
		what = "question"
	}
	renderBorderedBlock(buf, editor, frame.WithFg(Yellow),
		LineStyled(fmt.Sprintf(" %s on %s:%s%s ", what, draft.path, lines, side), frame.Add(Bold)),
		LineStyled(fmt.Sprintf(" Enter save · Shift-Enter new line%s · Esc cancel ", post), frame.WithFg(app.theme.muted())))
	cursorRow, cursorColumn := draft.text.CursorPlace(columns)
	visible := int(satSub16(editor.Height, 2))
	first := max(cursorRow-max(visible-1, 0), 0)
	x := editor.X + 2
	for i := first; i < len(rows) && i < first+visible; i++ {
		y := editor.Y + 1 + uint16(i-first)
		buf.SetLine(x, y, LineStyled(draft.text.RowText(rows[i]), frame), uint16(columns))
	}
	if draft.text.IsBlank() && cursorRow == 0 {
		hint := "What should change here?"
		if draft.question {
			hint = "What do you want to know? The session that wrote this code answers."
		}
		buf.SetLine(x+1, editor.Y+1, LineStyled(hint, frame.WithFg(app.theme.muted()).Add(Italic)), uint16(columns)-1)
	}
	// The cursor: the cell under it reversed.
	cx, cy := x+uint16(min(cursorColumn, columns)), editor.Y+1+uint16(cursorRow-first)
	if cell := buf.Cell(cx, cy); cell != nil {
		if strings.TrimSpace(cell.Symbol()) == "" {
			cell.SetSymbol(" ")
		}
		cell.Modifier |= Reversed
	}
}

// renderBorderedBlock draws a box with a border style, one title at the top and one at the
// bottom (both left-aligned). The inside keeps its cells.
func renderBorderedBlock(buf *Buffer, area Rect, borderStyle Style, top, bottom Line) {
	area = area.Intersection(buf.Area)
	if area.IsEmpty() {
		return
	}
	left, upper := area.X, area.Y
	right := satSub16(area.Right(), 1)
	lower := satSub16(area.Bottom(), 1)
	// The sides are not inset: the corners go on top.
	for y := upper; y <= lower; y++ {
		buf.At(left, y).SetSymbol("│").SetStyle(borderStyle)
		buf.At(right, y).SetSymbol("│").SetStyle(borderStyle)
	}
	for x := left; x <= right; x++ {
		buf.At(x, upper).SetSymbol("─").SetStyle(borderStyle)
		buf.At(x, lower).SetSymbol("─").SetStyle(borderStyle)
	}
	buf.At(right, lower).SetSymbol("┘").SetStyle(borderStyle)
	buf.At(right, upper).SetSymbol("┐").SetStyle(borderStyle)
	buf.At(left, lower).SetSymbol("└").SetStyle(borderStyle)
	buf.At(left, upper).SetSymbol("┌").SetStyle(borderStyle)
	for i, title := range []Line{top, bottom} {
		// The titles go on one row inside the left and right borders.
		titles := Rect{X: satAdd16(area.X, 1), Y: upper, Width: satSub16(area.Width, 2), Height: 1}
		if i == 1 {
			titles.Y = lower
		}
		if titles.IsEmpty() {
			continue
		}
		titles.Width = min(lineWidth(title), titles.Width)
		renderLine(buf, titles, title)
	}
}

// spanWidth is the width of a span in columns, up to the largest uint16.
func spanWidth(span Span) uint16 {
	return uint16(min(width.String(span.Content), 0xffff))
}

// lineWidth is the width of a line in columns, up to the largest uint16.
func lineWidth(line Line) uint16 {
	w := 0
	for _, span := range line.Spans {
		w += width.String(span.Content)
	}
	return uint16(min(w, 0xffff))
}

// renderLine draws a line left-aligned, its right side cut by the area.
func renderLine(buf *Buffer, area Rect, line Line) {
	area = area.Intersection(buf.Area)
	if area.IsEmpty() {
		return
	}
	area.Height = 1
	if lineWidth(line) == 0 {
		return
	}
	buf.SetStyle(area, line.Style)
	for _, span := range line.Spans {
		w := spanWidth(span)
		// Spans with no width are left out.
		if w == 0 {
			continue
		}
		if area.IsEmpty() {
			break
		}
		renderSpan(buf, area, span)
		area.X = satAdd16(area.X, w)
		area.Width = satSub16(area.Width, w)
	}
}

// renderSpan draws a span from the left of the area, cut at its right side.
func renderSpan(buf *Buffer, area Rect, span Span) {
	area = area.Intersection(buf.Area)
	if area.IsEmpty() {
		return
	}
	x, y := area.X, area.Y
	i := 0
	for _, symbol := range splitGraphemes(span.Content) {
		if containsControl(symbol) {
			continue
		}
		w := uint16(cellWidth(symbol))
		next := satAdd16(x, w)
		if next > area.Right() {
			break
		}
		switch {
		case i == 0:
			buf.At(x, y).SetSymbol(symbol).SetStyle(span.Style)
		case x == area.X:
			appendSymbol(buf.At(x, y), symbol).SetStyle(span.Style)
		case w == 0:
			appendSymbol(buf.At(x-1, y), symbol).SetStyle(span.Style)
		default:
			buf.At(x, y).SetSymbol(symbol).SetStyle(span.Style)
		}
		for hidden := x + 1; hidden < next; hidden++ {
			buf.At(hidden, y).Reset()
		}
		x = next
		i++
	}
}

// appendSymbol adds s to the cell's text.
func appendSymbol(c *Cell, s string) *Cell {
	c.symbol += s
	c.hasSymbol = true
	return c
}

// loadNotes reads both notes files. A file that can't be read keeps the notes on screen and
// says why.
func (a *App) loadNotes() {
	a.notesStamp = a.notesStampNow()
	loaded, err := notes.Load(a.notesFile, true)
	if err != nil {
		a.say(err.Error())
		return
	}
	if a.agentFile != nil {
		agent, err := notes.Load(*a.agentFile, false)
		if err != nil {
			a.say(err.Error())
		} else {
			loaded = append(loaded, agent...)
		}
	}
	a.notes = loaded
	a.labelStart = len(a.notes)
	a.loadTour()
	a.addLabels()
	if a.pickedNote != nil && *a.pickedNote >= a.labelStart {
		a.pickedNote = nil
	}
}

// loadTour reads the tour file. A new tour starts before its first stop.
func (a *App) loadTour() {
	loaded, found, err := tour.Load(a.tourFile)
	switch {
	case !found:
		a.tour = nil
		a.tourStop = nil
	case err != nil:
		a.say(err.Error())
	default:
		if a.tour == nil || !tourEqual(a.tour, loaded) {
			if a.tour != nil || len(loaded.Stops) > 0 {
				a.say(fmt.Sprintf("a tour with %d stops: t starts it", len(loaded.Stops)))
			}
			a.tourStop = nil
			a.tour = loaded
		}
	}
}

// tourEqual is PartialEq for tours.
func tourEqual(x, y *tour.Tour) bool {
	if (x.Title == nil) != (y.Title == nil) || (x.Title != nil && *x.Title != *y.Title) {
		return false
	}
	return slices.Equal(x.Stops, y.Stops)
}

// stepTour is `t` and `T`: the next or previous stop of the tour, its lines selected and its
// text under them.
func (a *App) stepTour(forward bool) {
	if a.tour == nil {
		a.say("no tour: ask Claude for one (it writes .ribbon/tour.json)")
		return
	}
	t := a.tour
	count := len(t.Stops)
	var index int
	var ok bool
	switch {
	case a.tourStop == nil && forward:
		index, ok = 0, true
	case a.tourStop == nil:
		index, ok = count-1, count > 0
	case forward:
		index, ok = *a.tourStop+1, *a.tourStop+1 < count
	default:
		index, ok = *a.tourStop-1, *a.tourStop > 0
	}
	if !ok {
		if forward {
			a.say("the tour is over (T goes back)")
		} else {
			a.say("this is the first stop")
		}
		return
	}
	stop := t.Stops[index]
	file, err := a.fileNamed(stop.Path, stop.OldSide)
	last := 0
	if err == nil {
		m := a.files[file].diff.Model
		n := len(m.New)
		if stop.OldSide {
			n = len(m.Old)
		}
		last = min(stop.Range[1], n)
		if stop.Range[0] > last {
			err = fmt.Errorf("stop %d is past the end of %s", index+1, stop.Path)
		}
	}
	a.tourStop = new(index)
	a.addLabels()
	a.rebuild(a.stream.wrap)
	if err == nil {
		err = a.selectLines(file, stop.OldSide, stop.Range[0], last)
	}
	if err == nil {
		title := ""
		if t.Title != nil {
			title = *t.Title + ": "
		}
		a.say(fmt.Sprintf("%sstop %d/%d  (t next, T back)", title, index+1, count))
	} else {
		a.say(fmt.Sprintf("stop %d/%d: %s", index+1, count, err.Error()))
	}
}

// addLabels puts a label under the first place of each repeated edit, kept after the real
// notes.
func (a *App) addLabels() {
	a.notes = a.notes[:min(a.labelStart, len(a.notes))]
	a.labelStart = len(a.notes)
	// The tour's stop on screen.
	if a.tourStop != nil && a.tour != nil {
		index := *a.tourStop
		if index < len(a.tour.Stops) {
			stop := a.tour.Stops[index]
			summary := stop.Text
			if summary == "" {
				summary = "(no text)"
			}
			a.notes = append(a.notes, notes.Note{
				Path:    stop.Path,
				OldSide: stop.OldSide,
				Range:   stop.Range,
				Summary: summary,
				Author:  fmt.Sprintf("tour %d/%d", index+1, len(a.tour.Stops)),
			})
		}
	}
	for _, group := range a.repeats {
		if len(group.Places) == 0 {
			continue
		}
		file, block := group.Places[0].File, group.Places[0].Block
		diff := &a.files[file].diff
		b := diff.Model.Blocks[block]
		oldSide, path, line := true, diff.OldName, b.A1
		if b.B1 > b.B0 {
			oldSide, path, line = false, diff.NewName, b.B1
		}
		others := len(group.Places) - 1
		a.notes = append(a.notes, notes.Note{
			Path:    path,
			OldSide: oldSide,
			Range:   [2]int{line, line},
			Summary: fmt.Sprintf("%s. The %d other %s show dimmer; n skips them, r lists them.", group.What, others, plural(others, "place")),
			Author:  fmt.Sprintf("same edit in %d places", len(group.Places)),
		})
	}
	// Removed code that someone else wrote recently. Removing your own recent code is
	// normal work; removing another person's recent fix is worth a look.
	now := time.Now()
	output, _ := exec.Command("git", "config", "user.name").Output()
	me := strings.TrimSpace(strings.ToValidUTF8(string(output), "\uFFFD"))
	var recent []notes.Note
	type place struct{ file, block int }
	var recentBlocks []place
	for file, state := range a.files {
		blame := state.oldBlame
		if blame == nil {
			continue
		}
		for block, b := range state.diff.Model.Blocks {
			var newest *history.Commit
			for line := b.A0; line < b.A1; line++ {
				if state.oldMoved[line] != -1 {
					continue
				}
				id, ok := blame.Lines[line]
				if !ok {
					continue
				}
				c, ok := blame.Commits[id]
				if !ok {
					continue
				}
				if !c.IsCommitted() || me == c.Author {
					continue
				}
				// Of equal times, the last commit wins.
				if newest == nil || !c.Time.Before(newest.Time) {
					newest = &c
				}
			}
			if newest == nil || a.recentDays == 0 || now.Sub(newest.Time) >= time.Duration(a.recentDays)*24*time.Hour {
				continue
			}
			commit := newest
			recentBlocks = append(recentBlocks, place{file, block})
			// Under the change's new lines when it has some, so both sides stay level.
			oldSide, path, line := true, state.diff.OldName, b.A1
			if b.B1 > b.B0 {
				oldSide, path, line = false, state.diff.NewName, b.B1
			}
			recent = append(recent, notes.Note{
				Path:    path,
				OldSide: oldSide,
				Range:   [2]int{line, line},
				Summary: fmt.Sprintf("Removes code added %s by %s in %s: %s. B shows who wrote these lines.",
					history.Age(commit.Time, now), commit.Author, commit.ShortID(), commit.Summary),
				Author: "recent code removed",
			})
		}
	}
	a.notes = append(a.notes, recent...)
	for _, state := range a.files {
		clear(state.blockRecent)
	}
	for _, p := range recentBlocks {
		a.files[p.file].blockRecent[p.block] = true
	}
}

// refreshNotes reads the notes again when a notes file changed. Returns true when it did.
func (a *App) refreshNotes() bool {
	if a.notesStampNow() == a.notesStamp {
		return false
	}
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	return true
}

// goToNote scrolls to a note, showing its line above it. A note on the hidden side shows both
// sides.
func (a *App) goToNote(note int) {
	oldSide, row, ok := a.noteRow(note)
	if !ok {
		a.say(fmt.Sprintf("%s is not in this diff", a.notes[note].Path))
		return
	}
	if (oldSide && a.panes == NewPane) || (!oldSide && a.panes == OldPane) {
		a.panes = Both
	}
	a.pickedNote = new(note)
	a.position = max(a.stream.scroll.PositionOfRow(row, oldSide)-(a.scrollOff+1), 0)
}

// notePlace is a note's scroll position and index, sorted by position, then index.
type notePlace struct{ position, note int }

func sortPlaces(order []notePlace) {
	slices.SortFunc(order, func(a, b notePlace) int {
		return cmp.Or(cmp.Compare(a.position, b.position), cmp.Compare(a.note, b.note))
	})
}

// stepNote is `}` and `{`: the next or previous note in the stream.
func (a *App) stepNote(forward bool) {
	var order []notePlace
	for n := range a.labelStart {
		if oldSide, row, ok := a.noteRow(n); ok {
			order = append(order, notePlace{a.stream.scroll.PositionOfRow(row, oldSide), n})
		}
	}
	sortPlaces(order)
	if len(order) == 0 {
		a.say("no notes (a adds one)")
		return
	}
	here := -1
	if a.pickedNote != nil && a.noteOnScreen(*a.pickedNote) {
		here = slices.IndexFunc(order, func(p notePlace) bool { return p.note == *a.pickedNote })
	}
	index := -1
	switch {
	case here >= 0 && forward:
		if here+1 < len(order) {
			index = here + 1
		}
	case here >= 0:
		index = here - 1
	case forward:
		index = slices.IndexFunc(order, func(p notePlace) bool { return p.position > a.position })
	default:
		for i, o := range slices.Backward(order) {
			if o.position <= a.position {
				index = i
				break
			}
		}
	}
	switch {
	case index >= 0:
		a.goToNote(order[index].note)
	case forward:
		a.say("no more notes below")
	default:
		a.say("no more notes above")
	}
}

// deleteNote deletes the note `x` picked: the one picked last, while it is on screen.
func (a *App) deleteNote(note int) {
	if note < 0 || note >= len(a.notes) {
		return
	}
	found := &a.notes[note]
	if !found.Editable || found.ID == "" {
		a.say("notes from --agent-context can't be deleted")
		return
	}
	if err := notes.Remove(a.notesFile, found.ID); err != nil {
		a.say(err.Error())
		return
	}
	a.say("note deleted")
	a.pickedNote = nil
	a.loadNotes()
	a.rebuild(a.stream.wrap)
}

// decide is `F` and `D`: mark a finding to fix ("open") or dismiss it, then go to the next
// one.
func (a *App) decide(note int, status string, advance bool) {
	if note < 0 || note >= len(a.notes) {
		return
	}
	found := &a.notes[note]
	if !found.IsFinding() || !found.Editable || found.ID == "" {
		a.say("F and D act on findings from a code review")
		return
	}
	id := found.ID
	if err := notes.SetStatus(a.notesFile, id, status); err != nil {
		a.say(err.Error())
		return
	}
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	a.pickNoteID(id)
	left := 0
	for i := range a.notes {
		if a.notes[i].IsUndecided() {
			left++
		}
	}
	done := "dismissed"
	if status == "open" {
		done = "to fix"
	}
	if advance && left > 0 {
		a.nextFinding()
	}
	if left == 0 {
		a.say(fmt.Sprintf("finding %s; all decided: ask Claude to fix the open ones", done))
	} else {
		a.say(fmt.Sprintf("finding %s; %d left  (F fix  D dismiss)", done, left))
	}
}

// nextFinding goes to the next finding that waits for a decision, after the picked note; at
// the end, the first one.
func (a *App) nextFinding() {
	var order []notePlace
	for n := range a.notes {
		if !a.notes[n].IsUndecided() {
			continue
		}
		if oldSide, row, ok := a.noteRow(n); ok {
			order = append(order, notePlace{a.stream.scroll.PositionOfRow(row, oldSide), n})
		}
	}
	sortPlaces(order)
	here := a.position
	if a.pickedNote != nil {
		if oldSide, row, ok := a.noteRow(*a.pickedNote); ok {
			here = a.stream.scroll.PositionOfRow(row, oldSide)
		}
	}
	found := -1
	for i, p := range order {
		if p.position > here || (p.position == here && (a.pickedNote == nil || p.note != *a.pickedNote)) {
			found = i
			break
		}
	}
	if found < 0 && len(order) > 0 {
		found = 0
	}
	if found >= 0 {
		a.goToNote(order[found].note)
		a.say("finding:  F fix (Claude does it)  D dismiss")
		return
	}
	if anyUndecided(a.notes) {
		a.say("the findings are on files not in this diff (A lists them)")
		return
	}
	a.say("no findings to decide")
}

// anyUndecided is true when a finding in list waits for a decision.
func anyUndecided(list []notes.Note) bool {
	return slices.ContainsFunc(list, func(n notes.Note) bool { return n.IsUndecided() })
}

// startNote is `a`: start a note on the selected lines, or on the line `e` would open.
func (a *App) startNote() { a.startDraft(false) }

// startDraft: `a` writes a note; `?` asks a question.
func (a *App) startDraft(question bool) {
	var file, first, last int
	var oldSide, ok bool
	if a.selection != nil {
		start, end := a.selection.Bounds()
		var lines []lineRef
		for row := start[0]; row <= end[0]; row++ {
			if l, found := a.lineOf(a.selection.OldSide, row); found {
				lines = append(lines, l)
			}
		}
		// The note goes on the last line's file and version (unified columns mix both).
		if len(lines) > 0 {
			l := lines[len(lines)-1]
			file, oldSide, first, last, ok = l.file, l.isOld, l.line, l.line, true
			for _, m := range lines {
				if m.isOld == l.isOld && m.file == l.file {
					first = m.line
					break
				}
			}
		}
	} else if f, line, found := a.focus(); found {
		file, oldSide, first, last, ok = f, false, line, line, true
	}
	if !ok {
		a.say("select lines, or scroll to a change, to add a note")
		return
	}
	diff := &a.files[file].diff
	lines := diff.Model.New
	if oldSide {
		lines = diff.Model.Old
	}
	if last >= len(lines) {
		a.say("no line here for a note")
		return
	}
	anchor := lines[last]
	path := diff.name(oldSide)
	// The screen row of the last line, so the editor does not cover it.
	var lineY *uint16
	if pane, row, found := a.lineRow(file, oldSide, last); found {
		leftTop, rightTop := a.stream.scroll.Tops(a.position)
		top, area := rightTop, a.sides[1]
		if pane {
			top, area = leftTop, a.sides[0]
		}
		if row >= top && row < top+a.bodyRows {
			y := area.Y + uint16(row-top)
			lineY = &y
		}
	}
	a.noteDraft = &Draft{path: path, oldSide: oldSide, rng: [2]int{first + 1, last + 1}, anchor: anchor, lineY: lineY, question: question}
	writeOut(keysTyping)
}

// applyDraftKey is typing a note. Enter saves; Shift-Enter (or Alt-Enter, or Ctrl-J, for
// terminals that don't tell Shift-Enter apart) starts a new line; Ctrl-P saves and posts it at
// once in `ribbon pr`; Esc cancels.
func (a *App) applyDraftKey(key KeyEvent, columns int) {
	if key.Kind == Release {
		return
	}
	draft := a.noteDraft
	if draft == nil {
		return
	}
	ctrl, alt, shift := key.ctrl(), key.alt(), key.shift()
	text := &draft.text
	code := key.Code
	isEnter := code.Kind == config.KeyEnter
	char := func(c rune) bool { return code == config.Char(c) }
	switch {
	case code.Kind == config.KeyEsc, char('c') && ctrl:
		a.closeDraft()
	case isEnter && (shift || alt), char('j') && ctrl:
		text.Insert('\n')
	case (isEnter || char('p')) && text.IsBlank():
	case isEnter && !ctrl:
		a.saveDraft(false)
	// Ctrl-P (or Ctrl-Enter, where the terminal sends it) posts at once.
	case (isEnter || char('p')) && ctrl && a.pullRequest != nil:
		a.saveDraft(true)
	case isEnter:
		a.saveDraft(false)
	case code.Kind == config.KeyBackspace && (ctrl || alt), char('w') && ctrl:
		text.DeleteWord()
	case code.Kind == config.KeyBackspace:
		text.Backspace()
	case code.Kind == config.KeyDelete:
		text.Delete()
	// Alt-Left and Alt-Right: terminals send them as Alt-B and Alt-F (Esc b, Esc f).
	case code.Kind == config.KeyLeft && (ctrl || alt), char('b') && alt:
		text.WordLeft()
	case code.Kind == config.KeyRight && (ctrl || alt), char('f') && alt:
		text.WordRight()
	case char('d') && alt:
		text.DeleteWordForward()
	case code.Kind == config.KeyLeft:
		text.Left()
	case code.Kind == config.KeyRight:
		text.Right()
	case code.Kind == config.KeyUp:
		text.Vertical(columns, false)
	case code.Kind == config.KeyDown:
		text.Vertical(columns, true)
	case code.Kind == config.KeyHome, char('a') && ctrl:
		text.Home(columns)
	case code.Kind == config.KeyEnd, char('e') && ctrl:
		text.End(columns)
	case code.Kind == config.KeyTab:
		text.InsertString("\t")
	// Other Alt letters are not text (Option-letter for accents arrives without Alt).
	case code.Kind == config.KeyChar && !ctrl && !alt:
		text.Insert(code.Char)
	}
}

// closeDraft ends typing.
func (a *App) closeDraft() {
	a.noteDraft = nil
	writeOut(keysTyped)
}

// saveDraft saves the note being typed, and with postNow posts it to the pull request too.
func (a *App) saveDraft(postNow bool) {
	draft := a.noteDraft
	if draft == nil {
		return
	}
	a.noteDraft = nil
	note := notes.Note{
		ID:       notes.NewID(),
		Path:     draft.path,
		OldSide:  draft.oldSide,
		Range:    draft.rng,
		Anchor:   new(draft.anchor),
		Summary:  strings.TrimSpace(draft.text.Text()),
		Author:   "you",
		Status:   "open",
		Editable: true,
	}
	if draft.question {
		note.Kind = "question"
	}
	if err := notes.Add(a.notesFile, &note); err != nil {
		// Keep the text, so nothing typed is lost.
		a.noteDraft = draft
		a.say(err.Error())
		return
	}
	a.closeDraft()
	if draft.question {
		a.say("question saved: a Claude session that runs `ribbon wait` answers it under the lines")
	} else {
		a.say(fmt.Sprintf("note saved in %s", a.notesFile))
	}
	a.selection = nil
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	a.pickNoteID(note.ID)
	if a.pickedNote != nil && postNow {
		a.postNow(*a.pickedNote)
	}
}

// pickNoteID picks the note with the id, or none when there is no such note.
func (a *App) pickNoteID(id string) {
	a.pickedNote = nil
	if i := slices.IndexFunc(a.notes, func(n notes.Note) bool { return n.ID == id }); i >= 0 {
		a.pickedNote = new(i)
	}
}

// applyNoteList is a key in the note list.
func (a *App) applyNoteList(key KeyEvent, selected int) {
	if key.Kind == Release {
		return
	}
	last := max(a.labelStart-1, 0)
	code := key.Code
	switch {
	case code.Kind == config.KeyEsc || isChar(key, 'A') || isChar(key, 'q'):
		a.noteList = nil
	case code.Kind == config.KeyEnter:
		a.goToNote(selected)
		a.noteList = nil
	case isChar(key, 'x'):
		a.deleteNote(selected)
		if a.labelStart > 0 {
			a.noteList = new(min(selected, a.labelStart-1))
		} else {
			a.noteList = nil
		}
	case isChar(key, 'F') || isChar(key, 'D'):
		status := "dismissed"
		if isChar(key, 'F') {
			status = "open"
		}
		a.decide(selected, status, false)
		a.noteList = new(selected)
	case isChar(key, 'j') || code.Kind == config.KeyDown:
		a.noteList = new(min(selected+1, last))
	case isChar(key, 'k') || code.Kind == config.KeyUp:
		a.noteList = new(max(selected-1, 0))
	default:
		a.noteList = new(selected)
	}
}
