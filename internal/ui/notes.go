package ui

// Section "notes": notes, questions, the tour, labels, the note list and the note editor.

import (
	"cmp"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/samber/lo/it"

	"ribbon/internal/history"
	"ribbon/internal/model"
	"ribbon/internal/notes"
	"ribbon/internal/tour"
)

// drawNoteList draws a centered list of every note; the selected one is highlighted.
func drawNoteList(buf *Buffer, area Rect, app *App, selected int) {
	title := func(bold Style) Line {
		return LineStyled(fmt.Sprintf(" %d notes  (Enter go to, x delete, F/D fix/dismiss a finding, Esc close)", app.labelStart), bold)
	}
	placed := app.noteRows()
	drawList(buf, area, app.theme, 110, app.labelStart, title, app.labelStart, selected, func(index int, style Style, _ uint16) Line {
		note := &app.notes[index]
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
		return LineStyled(fmt.Sprintf(" %s %s  %s", padRight(who, 12), place, strings.ReplaceAll(note.Summary, "\n", " ")), style)
	})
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
	switch {
	case draft.followUp != "":
		what = "follow-up"
	case draft.question:
		what = "question"
	}
	drawBorder(buf, editor, frame.WithFg(Yellow),
		LineStyled(fmt.Sprintf(" %s on %s:%s%s ", what, draft.path, lines, side), frame.Add(Bold)),
		LineStyled(fmt.Sprintf(" Enter save · Shift-Enter new line%s · Esc cancel ", post), frame.WithFg(app.theme.muted())))
	cursorRow, cursorColumn := draft.text.CursorPlace(columns)
	visible := int(satSub16(editor.Height, 2))
	first := max(cursorRow-max(visible-1, 0), 0)
	x := editor.X + 2
	for i := first; i < len(rows) && i < first+visible; i++ {
		y := editor.Y + 1 + uint16(i-first)
		setLine(buf, x, y, LineStyled(draft.text.RowText(rows[i]), frame), uint16(columns))
	}
	if draft.text.IsBlank() && cursorRow == 0 {
		hint := "What should change here?"
		switch {
		case draft.followUp != "":
			hint = "Ask more. The same session answers in the thread."
		case draft.question:
			hint = "What do you want to know? The session that wrote this code answers."
		}
		setLine(buf, x+1, editor.Y+1, LineStyled(hint, frame.WithFg(app.theme.muted()).Add(Italic)), uint16(columns)-1)
	}
	// The cursor: the cell under it reversed.
	cx, cy := x+uint16(min(cursorColumn, columns)), editor.Y+1+uint16(cursorRow-first)
	if cell := cellAt(buf, cx, cy); cell != nil {
		if strings.TrimSpace(cell.Content) == "" {
			cell.Content, cell.Width = " ", 1
		}
		cell.Style.Attrs |= Reversed
	}
}

// drawBorder draws a box line around area in style, with a left-aligned title at the top and
// one at the bottom. The inside keeps its cells.
func drawBorder(buf *Buffer, area Rect, style Style, top, bottom Line) {
	area = area.Intersection(bounds(buf))
	if area.IsEmpty() {
		return
	}
	var cell uv.Cell
	style.apply(&cell)
	border := uv.NormalBorder().Style(cell.Style)
	border.Draw(screen{buf}, area.uv())
	setLine(buf, area.X+1, area.Y, top, satSub16(area.Width, 2))
	setLine(buf, area.X+1, area.Bottom()-1, bottom, satSub16(area.Width, 2))
}

// loadNotes reads both notes files. A file that can't be read keeps the notes on screen and
// says why.
func (a *App) loadNotes() {
	a.notesStamp = a.notesStampNow()
	loaded, err := notes.Load(a.notesFile, true)
	if err != nil {
		a.fail(err.Error())
		return
	}
	if a.agentFile != nil {
		agent, err := notes.Load(*a.agentFile, false)
		if err != nil {
			a.fail(err.Error())
		} else {
			loaded = append(loaded, agent...)
		}
	}
	a.notes = loaded
	a.openAnswered()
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
		a.fail(err.Error())
	case a.tour != nil && sameStops(a.tour, loaded):
		// The same stops with new line ranges (the code above them moved): keep the place.
		a.tour = loaded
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

// sameStops says whether two tours have the same title and stops, but for their line ranges.
func sameStops(x, y *tour.Tour) bool {
	if (x.Title == nil) != (y.Title == nil) || (x.Title != nil && *x.Title != *y.Title) {
		return false
	}
	return slices.EqualFunc(x.Stops, y.Stops, func(a, b tour.Stop) bool {
		return a.Path == b.Path && a.OldSide == b.OldSide && a.Text == b.Text
	})
}

// tourEqual is PartialEq for tours.
func tourEqual(x, y *tour.Tour) bool {
	if (x.Title == nil) != (y.Title == nil) || (x.Title != nil && *x.Title != *y.Title) {
		return false
	}
	return slices.Equal(x.Stops, y.Stops)
}

// stepTour is `t` and `T`: the next or previous stop of the tour, its lines and its text framed
// in yellow.
func (a *App) stepTour(forward bool) {
	if a.tour == nil {
		a.say("no tour: ask Claude for one (it writes .ribbon/tour.json)")
		return
	}
	t := a.tour
	count := len(t.Stops)
	// With no stop yet, forward goes to the first stop and back to the last.
	index := -1
	switch {
	case a.tourStop != nil:
		index = *a.tourStop
	case !forward:
		index = count
	}
	if forward {
		index++
	} else {
		index--
	}
	if index < 0 || index >= count {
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
		last = min(stop.Range[1], len(a.files[file].diff.lines(stop.OldSide)))
		if stop.Range[0] > last {
			err = fmt.Errorf("stop %d is past the end of %s", index+1, stop.Path)
		}
	}
	a.tourStop = new(index)
	a.addLabels()
	a.rebuild(a.stream.wrap)
	if err == nil {
		err = a.showLines(file, stop.OldSide, stop.Range[0], last)
	}
	if err == nil {
		title := ""
		if t.Title != nil {
			title = *t.Title + ": "
		}
		a.say(fmt.Sprintf("%sstop %d/%d  (t next, T back)", title, index+1, count))
	} else {
		a.fail(fmt.Sprintf("stop %d/%d: %s", index+1, count, err.Error()))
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
			// The line above the stop's lines goes under the line before them.
			if above := stop.Range[0] - 1; above >= 1 {
				a.notes = append(a.notes, notes.Note{
					Path:    stop.Path,
					OldSide: stop.OldSide,
					Range:   [2]int{above, above},
					Kind:    notes.KindTourTop,
				})
			}
			a.notes = append(a.notes, notes.Note{
				Path:    stop.Path,
				OldSide: stop.OldSide,
				Range:   stop.Range,
				Summary: summary,
				Author:  fmt.Sprintf("tour %d/%d", index+1, len(a.tour.Stops)),
				Kind:    notes.KindTour,
			})
		}
	}
	for _, group := range a.repeats {
		if len(group.Places) == 0 {
			continue
		}
		diff := &a.files[group.Places[0].File].diff
		others := len(group.Places) - 1
		a.notes = append(a.notes, labelNote(diff, diff.Model.Blocks[group.Places[0].Block],
			fmt.Sprintf("same edit in %d places", len(group.Places)),
			fmt.Sprintf("%s. The %d other %s show dimmer; n skips them, r lists them.", group.What, others, plural(others, "place"))))
	}
	// Removed code that someone else wrote recently. Removing your own recent code is
	// normal work; removing another person's recent fix is worth a look.
	now := time.Now()
	window := time.Duration(a.recentDays) * 24 * time.Hour
	var me string
	if a.recentDays > 0 {
		output, _ := exec.Command("git", "config", "user.name").Output()
		me = strings.TrimSpace(strings.ToValidUTF8(string(output), "\uFFFD"))
	}
	for _, state := range a.files {
		clear(state.blockRecent)
		blame := state.oldBlame
		if blame == nil || a.recentDays == 0 {
			continue
		}
		for block, b := range state.diff.Model.Blocks {
			var newest *history.Commit
			for line := b.A0; line < b.A1; line++ {
				// A line not in the blame gives the zero commit, which is not committed.
				c := blame.Commits[blame.Lines[line]]
				if state.moved[sideOld][line] != -1 || !c.IsCommitted() || me == c.Author {
					continue
				}
				// Of equal times, the last commit wins.
				if newest == nil || !c.Time.Before(newest.Time) {
					newest = &c
				}
			}
			if newest == nil || now.Sub(newest.Time) >= window {
				continue
			}
			state.blockRecent[block] = true
			a.notes = append(a.notes, labelNote(&state.diff, b, "recent code removed",
				fmt.Sprintf("Removes code added %s by %s in %s: %s. B shows who wrote these lines.",
					history.Age(newest.Time, now), newest.Author, newest.ShortID(), newest.Summary)))
		}
	}
}

// labelNote is a label under a change's new lines when it has some, so both sides stay level,
// else under its old lines.
func labelNote(d *FileDiff, b model.Block, author, summary string) notes.Note {
	oldSide, line := true, b.A1
	if b.B1 > b.B0 {
		oldSide, line = false, b.B1
	}
	return notes.Note{Path: d.name(oldSide), OldSide: oldSide, Range: [2]int{line, line}, Summary: summary, Author: author}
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
		a.fail("notes from --agent-context can't be deleted")
		return
	}
	if err := notes.Remove(a.notesFile, found.ID); err != nil {
		a.fail(err.Error())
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
		a.fail(err.Error())
		return
	}
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	a.pickNoteID(id)
	left := it.CountBy(it.RangeFrom(0, len(a.notes)), func(i int) bool { return a.notes[i].IsUndecided() })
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

// startNote is `a`: start a note where draftTarget says.
func (a *App) startNote() { a.startDraft(false) }

// startDraft: `a` writes a note; `?` asks a question.
func (a *App) startDraft(question bool) {
	// `?` with nothing selected, on an answered question or explain request picked with } / {:
	// a follow-up in its thread.
	if question && a.selection == nil && a.pickedNote != nil && *a.pickedNote < a.labelStart && a.noteOnScreen(*a.pickedNote) {
		if note := &a.notes[*a.pickedNote]; note.IsAsk() && note.Editable && note.ID != "" && (note.Reply != "" || len(note.Thread) > 0) {
			a.noteDraft = &Draft{path: note.Path, oldSide: note.OldSide, rng: note.Range, question: true, followUp: note.ID}
			writeOut(keysTyping)
			return
		}
	}
	draft, ok := a.draftTarget()
	if !ok {
		a.say("select lines, or scroll to a change, to add a note")
		return
	}
	draft.question = question
	a.noteDraft = draft
	writeOut(keysTyping)
}

// draftTarget is where a note goes: the selected lines; else the lines of the note picked with
// } / { (saving a note or question picks it), while it is on screen; else the line `e` would
// open. False when there is no such line.
func (a *App) draftTarget() (*Draft, bool) {
	var file, first, last int
	var oldSide, ok bool
	if a.selection != nil {
		start, end := a.selection.Bounds()
		lines := slices.Collect(it.FilterMap(it.RangeWithSteps(start[0], end[0]+1, 1), func(row int) (lineRef, bool) {
			return a.lineOf(a.selection.OldSide, row)
		}))
		// The note goes on the last line's file and version (unified columns mix both).
		if len(lines) > 0 {
			l := lines[len(lines)-1]
			// Found at the latest on the last line itself.
			i := slices.IndexFunc(lines, func(m lineRef) bool { return m.isOld == l.isOld && m.file == l.file })
			file, oldSide, first, last, ok = l.file, l.isOld, lines[i].line, l.line, true
		}
	} else if f, side, from, to, found := a.pickedNoteLines(); found {
		file, oldSide, first, last, ok = f, side, from, to, true
	} else if f, side, from, to, found := a.tourLines(); found {
		file, oldSide, first, last, ok = f, side, from, to, true
	} else if f, line, found := a.focus(); found {
		file, oldSide, first, last, ok = f, false, line, line, true
	}
	if !ok {
		return nil, false
	}
	diff := &a.files[file].diff
	lines := diff.lines(oldSide)
	if last >= len(lines) {
		return nil, false
	}
	// The screen row of the last line, so the editor does not cover it.
	var lineY *uint16
	if pane, row, found := a.lineRow(file, oldSide, last); found {
		if top := a.sideTop(pane); row >= top && row < top+a.bodyRows {
			lineY = new(a.sideArea(pane).Y + uint16(row-top))
		}
	}
	return &Draft{path: diff.name(oldSide), oldSide: oldSide, rng: [2]int{first + 1, last + 1}, anchor: lines[last], lineY: lineY}, true
}

// pickedNoteLines is the file, side, and 0-based first and last line of the note picked with
// } / {, when it is on screen and its file is in the diff.
func (a *App) pickedNoteLines() (file int, oldSide bool, first, last int, ok bool) {
	if a.pickedNote == nil || *a.pickedNote >= a.labelStart || !a.noteOnScreen(*a.pickedNote) {
		return 0, false, 0, 0, false
	}
	note := &a.notes[*a.pickedNote]
	file, err := a.fileNamed(note.Path, note.OldSide)
	if err != nil {
		return 0, false, 0, 0, false
	}
	return file, note.OldSide, note.Range[0] - 1, note.Range[1] - 1, true
}

// applyDraftKey is typing a note. Enter saves; Shift-Enter (or Alt-Enter, or Ctrl-J, for
// terminals that don't tell Shift-Enter apart) starts a new line; Ctrl-P saves and posts it at
// once in `ribbon pr`; Esc cancels.
func (a *App) applyDraftKey(key uv.Key, columns int) {
	draft := a.noteDraft
	if draft == nil {
		return
	}
	ctrl, alt, shift := ctrl(key), alt(key), shift(key)
	text := &draft.text
	code := key.Code
	isEnter := code == uv.KeyEnter
	char := func(c rune) bool { return code == c }
	switch {
	case code == uv.KeyEscape, char('c') && ctrl:
		a.closeDraft()
	case isEnter && (shift || alt), char('j') && ctrl:
		text.Insert('\n')
	case (isEnter || char('p')) && text.IsBlank():
	// Ctrl-P (or Ctrl-Enter, where the terminal sends it) posts at once.
	case (isEnter || char('p')) && ctrl && a.pullRequest != nil:
		a.saveDraft(true)
	case isEnter:
		a.saveDraft(false)
	case code == uv.KeyBackspace && (ctrl || alt), char('w') && ctrl:
		text.DeleteWord()
	case code == uv.KeyBackspace:
		text.Backspace()
	case code == uv.KeyDelete:
		text.Delete()
	// Alt-Left and Alt-Right: terminals send them as Alt-B and Alt-F (Esc b, Esc f).
	case code == uv.KeyLeft && (ctrl || alt), char('b') && alt:
		text.WordLeft()
	case code == uv.KeyRight && (ctrl || alt), char('f') && alt:
		text.WordRight()
	case char('d') && alt:
		text.DeleteWordForward()
	case code == uv.KeyLeft:
		text.Left()
	case code == uv.KeyRight:
		text.Right()
	case code == uv.KeyUp:
		text.Vertical(columns, false)
	case code == uv.KeyDown:
		text.Vertical(columns, true)
	case code == uv.KeyHome, char('a') && ctrl:
		text.Home(columns)
	case code == uv.KeyEnd, char('e') && ctrl:
		text.End(columns)
	case plainTab(key):
		text.InsertString("\t")
	// Other Alt letters are not text (Option-letter for accents arrives without Alt).
	case key.Text != "" && !alt:
		text.InsertString(key.Text)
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
	if draft.followUp != "" {
		a.saveFollowUp(draft)
		return
	}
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
	viaPane := draft.question && a.viaPane()
	if viaPane {
		a.takeForPane(note.ID)
	}
	if err := a.addNote(&note); err != nil {
		if viaPane {
			notes.Untake(a.notesFile, note.ID)
		}
		// Keep the text, so nothing typed is lost.
		a.noteDraft = draft
		a.fail(err.Error())
		return
	}
	writeOut(keysTyped)
	switch {
	case viaPane:
		a.handOff(note.ID)
	case draft.question:
		a.say("question saved: no Claude pane in this Rex session, so ask Claude to answer it")
	default:
		a.say(fmt.Sprintf("note saved in %s", a.notesFile))
	}
	if a.pickedNote != nil && postNow {
		a.postNow(*a.pickedNote)
	}
}

// saveFollowUp adds the draft to its note's thread.
func (a *App) saveFollowUp(draft *Draft) {
	text := strings.TrimSpace(draft.text.Text())
	if text == "" {
		return
	}
	viaPane := a.viaPane()
	if viaPane {
		a.takeForPane(draft.followUp)
	}
	if err := notes.FollowUp(a.notesFile, draft.followUp, text); err != nil {
		if viaPane {
			notes.Untake(a.notesFile, draft.followUp)
		}
		a.noteDraft = draft
		a.fail(err.Error())
		return
	}
	a.selection = nil
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	a.pickNoteID(draft.followUp)
	if a.pickedNote != nil && a.notes[*a.pickedNote].IsExplain() {
		// Its file opens again once Claude writes it.
		a.asked[draft.followUp] = true
	}
	writeOut(keysTyped)
	if viaPane {
		a.handOff(draft.followUp)
		return
	}
	a.say("follow-up saved: no Claude pane in this Rex session, so ask Claude to answer it")
}

// addNote writes a note to the notes file, shows it, and picks it.
func (a *App) addNote(note *notes.Note) error {
	if err := notes.Add(a.notesFile, note); err != nil {
		return err
	}
	a.selection = nil
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	a.pickNoteID(note.ID)
	return nil
}

// pickNoteID picks the note with the id, or none when there is no such note.
func (a *App) pickNoteID(id string) {
	a.pickedNote = nil
	if i := slices.IndexFunc(a.notes, func(n notes.Note) bool { return n.ID == id }); i >= 0 {
		a.pickedNote = new(i)
	}
}

// applyNoteList is a key in the note list.
func (a *App) applyNoteList(key uv.Key, selected int) {
	if s, ok := listMove(key, selected, a.labelStart, false); ok {
		*a.noteList = s
		return
	}
	code := key.Code
	switch {
	case code == uv.KeyEscape || key.Code == 'A' || key.Code == 'q':
		a.noteList = nil
	case code == uv.KeyEnter:
		a.goToNote(selected)
		a.noteList = nil
	case key.Code == 'x':
		a.deleteNote(selected)
		if a.labelStart > 0 {
			a.noteList = new(min(selected, a.labelStart-1))
		} else {
			a.noteList = nil
		}
	case key.Code == 'F' || key.Code == 'D':
		status := "dismissed"
		if key.Code == 'F' {
			status = "open"
		}
		a.decide(selected, status, false)
		a.noteList = new(selected)
	}
}

// tourLines is the tour stop on screen, so `a`, `?` and `E` act on it with nothing selected:
// its file, side, and zero-based first and last lines.
func (a *App) tourLines() (file int, oldSide bool, first, last int, ok bool) {
	if a.tour == nil || a.tourStop == nil || *a.tourStop >= len(a.tour.Stops) {
		return 0, false, 0, 0, false
	}
	stop := a.tour.Stops[*a.tourStop]
	file, err := a.fileNamed(stop.Path, stop.OldSide)
	if err != nil {
		return 0, false, 0, 0, false
	}
	oldSide = stop.OldSide && !a.browse
	last = min(stop.Range[1], len(a.files[file].diff.lines(oldSide))) - 1
	first = stop.Range[0] - 1
	if first < 0 || first > last {
		return 0, false, 0, 0, false
	}
	// Any of its lines on screen: a long stop is taller than the screen.
	pane, from, found := a.lineRow(file, oldSide, first)
	_, to, foundLast := a.lineRow(file, oldSide, last)
	if !found || !foundLast {
		return 0, false, 0, 0, false
	}
	if top := a.sideTop(pane); to < top || from >= top+a.bodyRows {
		return 0, false, 0, 0, false
	}
	return file, oldSide, first, last, true
}

// inTourStop says whether a line is one of the lines of the tour stop on screen.
func (a *App) inTourStop(path string, oldSide bool, index int) bool {
	if a.tour == nil || a.tourStop == nil || *a.tourStop >= len(a.tour.Stops) {
		return false
	}
	stop := a.tour.Stops[*a.tourStop]
	return stop.Path == path && (stop.OldSide && !a.browse) == oldSide && stop.Range[0] <= index+1 && index+1 <= stop.Range[1]
}
