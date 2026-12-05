package ui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"ribbon/internal/config"
	"ribbon/internal/coverage"
	"ribbon/internal/history"
	"ribbon/internal/reviewed"
)

// Section "marks": coverage, blame and the history list, reviewed changes, repeated edits,
// and moved code.

// drawHistoryList draws the commits that wrote a change's removed lines; the selected one is
// highlighted.
func drawHistoryList(buf *Buffer, area Rect, app *App, rows []historyRow, selected int) {
	box := centeredBox(area, 120, uint16(len(rows))+2, 3)
	x, y, width, height := box.X, box.Y, box.Width, box.Height
	frame := overlayFrame(app.theme)
	clearArea(buf, box, frame)
	title := " who wrote the removed lines  (Enter copies the commit id, Esc close)"
	buf.SetLine(x, y, LineStyled(title, frame.Add(Bold)), width)
	now := time.Now()
	shown := int(height - 2)
	first := max(selected-max(shown-1, 0), 0)
	for row, index := 0, first; index < len(rows) && row < shown; row, index = row+1, index+1 {
		commit, lines := rows[index].commit, rows[index].lines
		style := frame
		if index == selected {
			style = frame.Add(Reversed)
		}
		rowArea := NewRect(x, y+1+uint16(row), width, 1)
		clearArea(buf, rowArea, style)
		var text string
		if commit.IsCommitted() {
			text = fmt.Sprintf(" %s  %s %s %s  (%s)", commit.ShortID(), padRight(history.Age(commit.Time, now), 14), padRight(commit.Author, 18), commit.Summary, lines)
		} else {
			text = fmt.Sprintf(" not committed yet  (%s)", lines)
		}
		buf.SetLine(x, rowArea.Y, LineStyled(text, style), width)
	}
}

// drawRepeatList draws the places of one repeated edit; the selected one is highlighted.
func drawRepeatList(buf *Buffer, area Rect, app *App, group, selected int) {
	found := &app.repeats[group]
	box := centeredBox(area, 110, uint16(len(found.Places))+2, 3)
	x, y, width, height := box.X, box.Y, box.Width, box.Height
	frame := overlayFrame(app.theme)
	clearArea(buf, box, frame)
	title := fmt.Sprintf(" %s in %d places  (Enter go to, Esc close)", found.What, len(found.Places))
	buf.SetLine(x, y, LineStyled(title, frame.Add(Bold)), width)
	rows := int(height - 2)
	first := max(selected-max(rows-1, 0), 0)
	for row, index := 0, first; index < len(found.Places) && row < rows; row, index = row+1, index+1 {
		p := found.Places[index]
		style := frame
		if index == selected {
			style = frame.Add(Reversed)
		}
		rowArea := NewRect(x, y+1+uint16(row), width, 1)
		clearArea(buf, rowArea, style)
		diff := &app.files[p.File].diff
		b := diff.Model.Blocks[p.Block]
		var line int
		var text string
		if b.B1 > b.B0 {
			line, text = b.B0+1, strings.TrimSpace(diff.Model.New[b.B0])
		} else {
			line, text = b.A0+1, strings.TrimSpace(diff.Model.Old[b.A0])
		}
		place := fmt.Sprintf("%s:%d", diff.NewName, line)
		buf.SetLine(x, rowArea.Y, LineStyled(fmt.Sprintf(" %s %s", padRight(place, 40), text), style), width)
	}
}

// markCoverage reads the coverage file and marks the changed lines no test ran.
func (a *App) markCoverage() {
	if a.coverageFile == nil {
		return
	}
	cov, err := coverage.Load(*a.coverageFile)
	if err != nil {
		a.coverageError = new(err.Error())
		return
	}
	a.coverageError = nil
	a.coverageStale = false
	for _, state := range a.files {
		clear(state.newUncovered)
		state.coverable = 0
		lines, ok := cov.ForPath(state.diff.NewName, a.top)
		if !ok {
			continue
		}
		for index, changed := range state.newChanged {
			// Lines with no entry are not code (blank, comments, declarations).
			hits, has := lines[index+1]
			if changed && has {
				state.coverable++
				state.newUncovered[index] = hits == 0
			}
		}
		if state.diff.Path == "" || cov.Written.IsZero() {
			continue
		}
		if info, err := os.Stat(state.diff.Path); err == nil {
			a.coverageStale = a.coverageStale || info.ModTime().After(cov.Written)
		}
	}
}

// nextUncovered is `U`: select the next added line no test ran, after the current one.
func (a *App) nextUncovered() {
	var places [][2]int
	for file, state := range a.files {
		for line, u := range state.newUncovered {
			if u {
				places = append(places, [2]int{file, line})
			}
		}
	}
	if len(places) == 0 {
		switch {
		case a.coverageFile == nil:
			a.say("no coverage file: give one with --coverage lcov.info")
		case a.coverageError != nil:
			a.say(*a.coverageError)
		default:
			a.say("every changed line ran in the tests")
		}
		return
	}
	next := places[0]
	if a.selection != nil {
		start, _ := a.selection.Bounds()
		if l, ok := a.lineOf(a.selection.OldSide, start[0]); ok {
			if i := slices.IndexFunc(places, func(p [2]int) bool { return p[0] > l.file || p[0] == l.file && p[1] > l.line }); i >= 0 {
				next = places[i]
			}
		}
	}
	// A run of uncovered lines is selected together.
	file, first := next[0], next[1]
	last := first
	for u := a.files[file].newUncovered; last+1 < len(u) && u[last+1]; {
		last++
	}
	count := len(places)
	if err := a.selectLines(file, false, first+1, last+1); err != nil {
		a.say(err.Error())
		return
	}
	stale := ""
	if a.coverageStale {
		stale = "  (the coverage file is older than the changes)"
	}
	a.say(fmt.Sprintf("no test ran these lines  ·  %d changed lines not covered%s", count, stale))
}

// spawnBlame blames the removed lines of every file on a background goroutine; labels appear
// as the answers come.
func (a *App) spawnBlame() {
	if a.oldRevision == nil {
		return
	}
	revision := *a.oldRevision
	type job struct {
		name, text string
		ranges     []history.Range
	}
	var jobs []job
	for _, state := range a.files {
		removed := func(line int) bool { return state.oldChanged[line] && state.oldMoved[line] < 0 }
		var ranges []history.Range
		for line := range state.diff.Model.Old {
			if !removed(line) {
				continue
			}
			if n := len(ranges); n > 0 && ranges[n-1].End == line {
				ranges[n-1].End = line + 1
			} else {
				ranges = append(ranges, history.Range{Start: line, End: line + 1})
			}
		}
		if len(ranges) > 0 {
			jobs = append(jobs, job{state.diff.OldName, strings.Join(state.diff.Model.Old, "\n") + "\n", ranges})
		}
	}
	if len(jobs) == 0 {
		return
	}
	blames := make(chan blameResult, len(jobs))
	go func() {
		defer close(blames)
		for _, j := range jobs {
			if blame, ok := history.BlameLines(j.name, j.text, revision, j.ranges); ok {
				blames <- blameResult{j.name, blame}
			}
		}
	}()
	a.blames = blames
}

// takeBlame takes a blame answer from the background.
func (a *App) takeBlame(name string, blame history.Blame) {
	for _, state := range a.files {
		if state.diff.OldName == name {
			state.oldBlame = &blame
			a.addLabels()
			a.rebuild(a.stream.wrap)
			return
		}
	}
}

// currentChangeAt is the file and block of the current change, if there is one.
func (a *App) currentChangeAt() (int, int, bool) {
	current := a.currentChange()
	if current == 0 {
		return 0, 0, false
	}
	return a.changeAt(current - 1)
}

// openHistory is `B`: list the commits that wrote the current change's removed lines, newest
// first.
func (a *App) openHistory() {
	file, block, ok := a.currentChangeAt()
	if !ok {
		a.say("no change here")
		return
	}
	state := a.files[file]
	b := state.diff.Model.Blocks[block]
	if b.A0 == b.A1 {
		a.say("this change removes no lines")
		return
	}
	blame := state.oldBlame
	if blame == nil {
		if a.oldRevision == nil {
			a.say("no history: this diff does not come from git")
		} else {
			a.say("still reading the history; try again in a moment")
		}
		return
	}
	type commitLines struct {
		commit history.Commit
		lines  []int
	}
	var found []commitLines
	for line := b.A0; line < b.A1; line++ {
		id, ok := blame.Lines[line]
		if !ok {
			continue
		}
		commit, ok := blame.Commits[id]
		if !ok {
			continue
		}
		if i := slices.IndexFunc(found, func(c commitLines) bool { return c.commit.ID == commit.ID }); i >= 0 {
			found[i].lines = append(found[i].lines, line+1)
		} else {
			found = append(found, commitLines{commit, []int{line + 1}})
		}
	}
	slices.SortStableFunc(found, func(a, b commitLines) int { return b.commit.Time.Compare(a.commit.Time) })
	rows := make([]historyRow, 0, len(found))
	for _, f := range found {
		first, last := f.lines[0], f.lines[len(f.lines)-1]
		var lines string
		if first == last {
			lines = fmt.Sprintf("line %d", first)
		} else {
			lines = fmt.Sprintf("%d lines, %d–%d", len(f.lines), first, last)
		}
		rows = append(rows, historyRow{f.commit, lines})
	}
	if len(rows) == 0 {
		a.say("no history for these lines")
	} else {
		a.historyList = &historyList{rows: rows, selected: 0}
	}
}

// applyHistoryList is a key in the history list.
func (a *App) applyHistoryList(key KeyEvent) {
	if key.Kind == Release {
		return
	}
	list := a.historyList
	if list == nil {
		return
	}
	switch {
	case isCode(key, config.KeyEsc) || isChar(key, 'B') || isChar(key, 'q'):
		a.historyList = nil
	case isChar(key, 'j') || isCode(key, config.KeyDown):
		list.selected = min(list.selected+1, len(list.rows)-1)
	case isChar(key, 'k') || isCode(key, config.KeyUp):
		list.selected = max(list.selected-1, 0)
	case isCode(key, config.KeyEnter):
		id := list.rows[list.selected].commit.ID
		a.historyList = nil
		a.copyText(id, "commit id")
	}
}

// markReviewed sets each block's reviewed flag, and its lines', from the hashes marked
// reviewed.
func (a *App) markReviewed() {
	for _, state := range a.files {
		clear(state.oldReviewed)
		clear(state.newReviewed)
		for index, hash := range state.blockHash {
			r := a.reviewed[hash]
			state.blockReviewed[index] = r
			if r {
				b := state.diff.Model.Blocks[index]
				for i := b.A0; i < b.A1; i++ {
					state.oldReviewed[i] = true
				}
				for i := b.B0; i < b.B1; i++ {
					state.newReviewed[i] = true
				}
			}
		}
	}
}

// blocksInSelection is the blocks a selection covers, as (file, block).
func (a *App) blocksInSelection() [][2]int {
	if a.selection == nil {
		return nil
	}
	sel := *a.selection
	start, end := sel.Bounds()
	var found [][2]int
	for row := start[0]; row <= end[0]; row++ {
		l, ok := a.lineOf(sel.OldSide, row)
		if !ok {
			continue
		}
		for block, b := range a.files[l.file].diff.Model.Blocks {
			in := b.B0 <= l.line && l.line < b.B1
			if l.isOld {
				in = b.A0 <= l.line && l.line < b.A1
			}
			if in {
				if p := [2]int{l.file, block}; !slices.Contains(found, p) {
					found = append(found, p)
				}
				break
			}
		}
	}
	return found
}

// toggleReviewed is `R`: mark the current change reviewed (or the changes the selection
// covers), with every other place of a repeated edit, then go to the next change to review.
// On reviewed changes it takes the mark away.
func (a *App) toggleReviewed() {
	targets := a.blocksInSelection()
	if len(targets) == 0 {
		file, block, ok := a.currentChangeAt()
		if !ok {
			a.say("no change here to mark")
			return
		}
		targets = append(targets, [2]int{file, block})
	}
	// Reviewing an edit once reviews all its places.
	for _, t := range slices.Clone(targets) {
		if r := a.files[t[0]].blockRepeat[t[1]]; r != nil {
			for _, p := range a.repeats[r.group].Places {
				if q := [2]int{p.File, p.Block}; q != t {
					targets = append(targets, q)
				}
			}
		}
	}
	slices.SortFunc(targets, func(x, y [2]int) int { return slices.Compare(x[:], y[:]) })
	targets = slices.Compact(targets)
	mark := slices.ContainsFunc(targets, func(t [2]int) bool { return !a.files[t[0]].blockReviewed[t[1]] })
	changes := make([]reviewed.Change, len(targets))
	for i, t := range targets {
		changes[i] = reviewed.Change{Hash: a.files[t[0]].blockHash[t[1]], Path: a.files[t[0]].diff.NewName}
	}
	if err := reviewed.Set(a.reviewedFile, changes, mark); err != nil {
		a.say(err.Error())
		return
	}
	for _, c := range changes {
		if mark {
			a.reviewed[c.Hash] = true
		} else {
			delete(a.reviewed, c.Hash)
		}
	}
	a.markReviewed()
	a.generation++
	a.selection = nil
	a.visual = false
	total := len(a.stream.blocks)
	done := a.reviewedCount()
	if !mark {
		a.say(fmt.Sprintf("not reviewed any more  ·  %d/%d reviewed", done, total))
		return
	}
	// On to the next change that is not reviewed (and not a repeat already seen).
	here := 0
	for i, t := range targets {
		if c := a.changeIndex(t[0], t[1]); i == 0 || c < here {
			here = c
		}
	}
	starts := a.stream.changeStarts(a.scrollOff)
	next := -1
	for i := here + 1; i < len(starts); i++ {
		if !a.isSeenRepeat(i) {
			next = i
			break
		}
	}
	if next < 0 {
		for i := range here {
			if !a.isSeenRepeat(i) {
				next = i
				break
			}
		}
	}
	places := "change"
	if len(changes) > 1 {
		places = fmt.Sprintf("%d changes", len(changes))
	}
	if next >= 0 {
		a.position = starts[next]
		a.pickedChange = new(next)
		a.say(fmt.Sprintf("%s reviewed  ·  %d/%d reviewed  (R on a reviewed change takes the mark away)", places, done, total))
	} else {
		a.say(fmt.Sprintf("%s reviewed  ·  all %d changes reviewed", places, total))
	}
}

// openRepeatList is `r`: list the places of the repeated edit at the current change.
func (a *App) openRepeatList() {
	var here *repeatAt
	if file, block, ok := a.currentChangeAt(); ok {
		here = a.files[file].blockRepeat[block]
	}
	switch {
	case here != nil:
		a.repeatList = &repeatList{group: here.group, selected: here.place}
	case len(a.repeats) == 0:
		a.say("no edit is repeated in this diff")
	default:
		a.say(fmt.Sprintf("this change is not repeated; %d edits are (n goes to them)", len(a.repeats)))
	}
}

// applyRepeatList is a key in the repeat list.
func (a *App) applyRepeatList(key KeyEvent, group, selected int) {
	if key.Kind == Release {
		return
	}
	last := max(len(a.repeats[group].Places)-1, 0)
	switch {
	case isCode(key, config.KeyEsc) || isChar(key, 'r') || isChar(key, 'q'):
		a.repeatList = nil
	case isCode(key, config.KeyEnter):
		p := a.repeats[group].Places[selected]
		index := a.changeIndex(p.File, p.Block)
		if starts := a.stream.changeStarts(a.scrollOff); index < len(starts) {
			a.position = starts[index]
			a.pickedChange = new(index)
		}
		a.repeatList = nil
	case isChar(key, 'j') || isCode(key, config.KeyDown):
		a.repeatList = &repeatList{group, min(selected+1, last)}
	case isChar(key, 'k') || isCode(key, config.KeyUp):
		a.repeatList = &repeatList{group, max(selected-1, 0)}
	default:
		a.repeatList = &repeatList{group, selected}
	}
}

// moveHere is the moved block at the selection, or else the first one on screen: its index
// and whether it was found from the old side.
func (a *App) moveHere() (index int, fromOld bool, ok bool) {
	movedAt := func(oldSide bool, row int) (int, bool, bool) {
		l, ok := a.lineOf(oldSide, row)
		if !ok {
			return 0, false, false
		}
		state := a.files[l.file]
		moved := state.newMoved
		if l.isOld {
			moved = state.oldMoved
		}
		if m := moved[l.line]; m >= 0 {
			return m, l.isOld, true
		}
		return 0, false, false
	}
	if a.selection != nil {
		start, end := a.selection.Bounds()
		for row := start[0]; row <= end[0]; row++ {
			if m, isOld, ok := movedAt(a.selection.OldSide, row); ok {
				return m, isOld, true
			}
		}
	}
	leftTop, rightTop := a.stream.scroll.Tops(a.position)
	var panes []bool
	switch {
	case a.panes == Both && !a.unified:
		panes = []bool{true, false}
	case a.panes == OldPane:
		panes = []bool{true}
	default:
		panes = []bool{false}
	}
	// The topmost moved line on screen, on either side.
	bestY := -1
	for _, oldSide := range panes {
		top := rightTop
		if oldSide {
			top = leftTop
		}
		for y, row := range a.shownRows(oldSide, top, max(a.bodyRows, 1)) {
			if m, isOld, ok := movedAt(oldSide, row); ok {
				if bestY < 0 || y < bestY {
					bestY, index, fromOld = y, m, isOld
				}
				break
			}
		}
	}
	if bestY < 0 {
		return 0, false, false
	}
	return index, fromOld, true
}

// jumpToOtherEnd is `m`: on moved code, select where it went (or where it came from).
func (a *App) jumpToOtherEnd() {
	index, fromOld, ok := a.moveHere()
	if !ok {
		if len(a.moves) == 0 {
			a.say("no moved code in this diff")
		} else {
			a.say("no moved code on screen (it shows in purple)")
		}
		return
	}
	found := a.moves[index]
	file, oldSide, rng := found.OldFile, true, found.Old
	if fromOld {
		file, oldSide, rng = found.NewFile, false, found.New
	}
	place := func(file int, oldSide bool, start, end int) string {
		return fmt.Sprintf("%s:%d–%d", a.files[file].diff.name(oldSide), start+1, end)
	}
	message := fmt.Sprintf("moved from %s to %s  (m: back)", place(found.OldFile, true, found.Old.Start, found.Old.End), place(found.NewFile, false, found.New.Start, found.New.End))
	if err := a.selectLines(file, oldSide, rng.Start+1, rng.End); err != nil {
		a.say(err.Error())
		return
	}
	a.say(message)
}
