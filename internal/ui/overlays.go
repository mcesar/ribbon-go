package ui

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"ribbon/internal/define"
	"ribbon/internal/highlight"
	"ribbon/internal/history"
	"ribbon/internal/model"
	"ribbon/internal/search"
	selection "ribbon/internal/select"
	"ribbon/internal/status"
)

// Section "overlays": the definition box, the key list, and the file picker.

// color colors the current result's lines.
func (v *DefinitionView) color(highlighter *highlight.Highlighter) {
	definition := &v.results[v.current]
	v.tokens = highlighter.Highlight(definition.Path, definition.Lines)
}

// definitionInDiff is how the definition's lines stand in the diff on screen: in a file of
// the diff, and which of them (0-based, into Lines) the diff changes. False when its file is
// not in the diff.
func definitionInDiff(app *App, oldSide bool, definition *define.Definition) ([]int, bool) {
	at := slices.IndexFunc(app.files, func(f *FileState) bool { return f.diff.name(oldSide) == definition.Path })
	if at < 0 {
		return nil, false
	}
	start := definition.First - 1
	changed := []int{}
	for i := range definition.Lines {
		line := start + i
		if slices.ContainsFunc(app.files[at].diff.Model.Blocks, func(b model.Block) bool {
			from, to := span(b, oldSide)
			return from <= line && line < to
		}) {
			changed = append(changed, i)
		}
	}
	return changed, true
}

// definitionBox is where the definition box goes: centered, as tall as its lines (plus a
// title and a key row), up to the screen less a margin.
func definitionBox(area Rect, lines int) Rect {
	return centeredBox(area, 120, uint16(lines)+definitionHeader+1, definitionHeader+2)
}

// centeredBox is a box centered on area: up to maxWidth wide and height tall, within a
// margin, and at least 20 wide and minHeight tall.
func centeredBox(area Rect, maxWidth, height, minHeight uint16) Rect {
	width := max(min(satSub16(area.Width, 8), maxWidth), 20)
	height = max(min(height, satSub16(area.Height, 4)), minHeight)
	return NewRect(area.X+satSub16(area.Width, width)/2, area.Y+satSub16(area.Height, height)/2, width, height)
}

// drawList draws a list over the diff: a box with room for size rows under its title, then
// the rows that fit around the selected one, which is reversed. title and row give the lines
// in the style they are drawn with.
func drawList(buf *Buffer, area Rect, theme *Theme, maxWidth uint16, size int, title func(bold Style) Line, count, selected int, row func(index int, style Style, width uint16) Line) {
	box := centeredBox(area, maxWidth, uint16(size)+2, 3)
	frame := overlayFrame(theme)
	clearArea(buf, box, frame)
	buf.SetLine(box.X, box.Y, title(frame.Add(Bold)), box.Width)
	rows := int(box.Height - 2)
	first := max(selected-max(rows-1, 0), 0)
	for index := first; index < count && index < first+rows; index++ {
		style := frame
		if index == selected {
			style = frame.Add(Reversed)
		}
		rowArea := NewRect(box.X, box.Y+1+uint16(index-first), box.Width, 1)
		clearArea(buf, rowArea, style)
		buf.SetLine(box.X, rowArea.Y, row(index, style, box.Width), box.Width)
	}
}

// listMove is the selected row after a key that moves it in a list of n rows: j/k or ↓/↑, or
// in a list with a typed filter ↓/↑, Ctrl-n/Ctrl-j, Ctrl-p/Ctrl-k, Home and End. False for
// other keys.
func listMove(key uv.Key, selected, n int, filtered bool) (int, bool) {
	c := ctrl(key)
	switch {
	case key.Code == uv.KeyDown || !filtered && key.Code == 'j' || filtered && c && (key.Code == 'n' || key.Code == 'j'):
		return min(selected+1, max(n-1, 0)), true
	case key.Code == uv.KeyUp || !filtered && key.Code == 'k' || filtered && c && (key.Code == 'p' || key.Code == 'k'):
		return max(selected-1, 0), true
	case filtered && key.Code == uv.KeyHome:
		return 0, true
	case filtered && key.Code == uv.KeyEnd:
		return max(n-1, 0), true
	}
	return selected, false
}

// overlayFrame is the style of a box drawn over the diff.
func overlayFrame(theme *Theme) Style {
	if theme.rgb != nil {
		return theme.panel()
	}
	return Style{}.WithBg(Black).WithFg(Reset)
}

// drawDefinition draws the definition box.
func drawDefinition(buf *Buffer, area Rect, app *App, view *DefinitionView) {
	theme := app.theme
	definition := &view.results[view.current]
	frame := overlayFrame(theme)
	rect := definitionBox(area, len(definition.Lines))
	clearArea(buf, rect, frame)
	bold := frame.Add(Bold)
	count := ""
	if len(view.results) > 1 {
		count = fmt.Sprintf("   %d/%d", view.current+1, len(view.results))
	}
	title := LineFrom(
		Styled(" "+view.name, bold),
		Styled(fmt.Sprintf("   %s:%d", definition.Path, definition.Line), frame),
		Styled(count, bold),
		Styled(fmt.Sprintf("   (%s)", view.source), frame.WithFg(theme.muted())),
	)
	buf.SetLine(rect.X, rect.Y, title, rect.Width)

	changed, inDiff := definitionInDiff(app, view.oldSide, definition)
	var info []Span
	switch {
	case inDiff && len(changed) > 0:
		info = append(info, Styled(" changed in this diff", bold.WithFg(theme.changeColor(view.oldSide))))
	case inDiff:
		info = append(info, Styled(" in this diff, not changed", frame))
	}
	var last string
	commit, known := app.definitionAges[newAgeKey(view.revision, definition.Path, definition.Line)]
	switch {
	case !known:
		last = fmt.Sprintf("%c last change…", spinner())
	case commit == nil:
		last = "no history"
	case !commit.IsCommitted():
		last = "not committed yet"
	default:
		last = fmt.Sprintf("last changed %s by %s in %s: %s",
			history.Age(commit.Time, time.Now()), commit.Author, commit.ShortID(), commit.Summary)
	}
	lead := " "
	if inDiff {
		lead = " · "
	}
	info = append(info, Styled(lead+last, frame.WithFg(theme.muted())))
	buf.SetLine(rect.X, rect.Y+1, LineFrom(info...), rect.Width)

	rows := int(satSub16(rect.Height, definitionHeader+1))
	lastNumber := definition.First + len(definition.Lines) - 1
	numberWidth := len(strconv.Itoa(lastNumber))
	for row := range rows {
		index := view.scroll + row
		if index >= len(view.tokens) {
			break
		}
		y := rect.Y + definitionHeader + uint16(row)
		number := definition.First + index
		var numberStyle Style
		switch {
		case slices.Contains(changed, index):
			numberStyle = bold.WithFg(theme.changeColor(view.oldSide))
		case number == definition.Line:
			numberStyle = bold
		default:
			numberStyle = frame.WithFg(theme.muted())
		}
		spans := append([]Span{Styled(" "+padLeft(strconv.Itoa(number), numberWidth)+"  ", numberStyle)},
			styledTokens(view.tokens[index], nil, frame, nil, theme)...)
		buf.SetLine(rect.X, y, LineFrom(spans...), rect.Width)
	}
	var keys []string
	if len(view.results) > 1 {
		keys = append(keys, "n/N other definitions")
	}
	if len(definition.Lines) > rows {
		keys = append(keys, "j/k scroll")
	}
	if inDiff {
		keys = append(keys, "Enter go there   e edit")
	} else {
		keys = append(keys, "Enter, e edit")
	}
	keys = append(keys, "click a name: its definition")
	if len(app.definitionBack) > 0 {
		keys = append(keys, "Backspace back")
	}
	keys = append(keys, "Esc close")
	footer := " " + strings.Join(keys, "   ")
	buf.SetLine(rect.X, rect.Y+rect.Height-1, LineStyled(footer, frame.WithFg(theme.muted())), rect.Width)
}

// drawHelp draws the key list.
func drawHelp(buf *Buffer, area Rect, app *App, first int) {
	rows := status.HelpRows(app.helpFilter)
	box := centeredBox(area, 110, uint16(len(rows))+2, 3)
	x, y, width, height := box.X, box.Y, box.Width, box.Height
	frame := overlayFrame(app.theme)
	clearArea(buf, box, frame)
	title := " keys  (type to filter, ↑/↓ scroll, Esc close)"
	if app.helpFilter != "" {
		title = fmt.Sprintf(" keys  filter: %s█   (Esc clears)", app.helpFilter)
	}
	buf.SetLine(x, y, LineStyled(title, frame.Add(Bold)), width)
	if len(rows) == 0 {
		buf.SetLine(x, y+1, LineStyled("  no key matches", frame.WithFg(app.theme.muted())), width)
		return
	}
	shown := int(height - 2)
	keyWidth := 0
	for _, r := range rows {
		if r.HasKey {
			keyWidth = max(keyWidth, strWidth(r.Key))
		}
	}
	keyWidth = min(keyWidth, int(width)/2)
	skip := min(first, max(len(rows)-shown, 0))
	for row, r := range rows[skip:] {
		if row >= shown {
			break
		}
		var line Line
		if !r.HasKey {
			line = LineStyled(" "+r.Text, frame.WithFg(app.theme.changeColor(false)).Add(Bold))
		} else {
			line = LineFrom(
				Styled("   "+padRight(r.Key, keyWidth)+"  ", frame.Add(Bold)),
				Styled(r.Text, frame),
			)
		}
		buf.SetLine(x, y+1+uint16(row), line, width)
	}
}

// drawPicker draws the file list.
func drawPicker(buf *Buffer, area Rect, app *App, selected int) {
	theme := app.theme
	shown := app.pickerFiles()
	count := len(app.files)
	noun := plural(count, "changed file")
	// Totals of the files listed: every file, or the ones the filter keeps.
	changes, added, removed := 0, 0, 0
	for _, i := range shown {
		file := app.files[i]
		changes += len(file.diff.Model.Blocks)
		added += file.added
		removed += file.removed
	}
	counted, tail := strconv.Itoa(count), "  (type to filter, ↑/↓ move, Enter open, Esc close)"
	if app.pickerFilter != "" {
		counted = fmt.Sprintf("%d/%d", len(shown), count)
		tail = fmt.Sprintf("  filter: %s█   (Esc clears)", app.pickerFilter)
	}
	head := " " + counted + " " + noun + "  "
	title := func(bold Style) Line {
		return LineFrom(
			Styled(head, bold),
			Styled(fmt.Sprintf("%d %s  ", changes, plural(changes, "change")), bold.WithFg(theme.muted())),
			Styled(fmt.Sprintf("+%d ", added), bold.WithFg(theme.changeColor(false))),
			Styled(fmt.Sprintf("-%d", removed), bold.WithFg(theme.changeColor(true))),
			Styled(tail, bold),
		)
	}
	drawList(buf, area, theme, 110, count, title, len(shown), selected, func(place int, style Style, width uint16) Line {
		file := app.files[shown[place]]
		changes := len(file.diff.Model.Blocks)
		return LineFrom(
			Styled(" "+padLeft(strconv.Itoa(changes), 3)+" "+padRight(plural(changes, "change"), 8), style.WithFg(theme.muted())),
			Styled(padLeft(fmt.Sprintf("+%d", file.added), 5)+" ", style.WithFg(theme.changeColor(false))),
			Styled(padLeft(fmt.Sprintf("-%d", file.removed), 5)+"  ", style.WithFg(theme.changeColor(true))),
			Styled(fitPath(file.diff.NewName, int(satSub16(width, 27))), style),
		)
	})
}

// pickerFiles is the files the list shows: those whose path holds every word of the filter.
func (a *App) pickerFiles() []int {
	words := strings.Fields(strings.ToLower(a.pickerFilter))
	var shown []int
	for i := range a.files {
		if search.HasAllWords(strings.ToLower(a.files[i].diff.NewName), words) {
			shown = append(shown, i)
		}
	}
	return shown
}

// definitionWord is the name to look up, with its side and file: the selected text when it is
// one name on one line, else the word last clicked.
func (a *App) definitionWord() (isOld bool, file int, word string, ok bool) {
	if a.selection != nil {
		sel := *a.selection
		start, end := sel.Bounds()
		if start[0] == end[0] && start != end {
			l, found := a.lineOf(sel.OldSide, start[0])
			if !found {
				return false, 0, "", false
			}
			text, found := a.textOf(sel.OldSide, start[0])
			if !found {
				return false, 0, "", false
			}
			from, to, found := a.selectedColumns(sel.OldSide, start[0])
			if !found {
				return false, 0, "", false
			}
			w := strings.TrimSpace(selection.SliceColumns(text, from, to))
			if define.IsName(w) {
				return l.isOld, l.file, w, true
			}
		}
	}
	w, found := a.clickedWord()
	if !found {
		return false, 0, "", false
	}
	return a.clicked.oldSide, a.clicked.file, w, true
}

// showDefinition looks up the clicked or selected name.
func (a *App) showDefinition() {
	isOld, file, name, ok := a.definitionWord()
	if !ok {
		a.say("click a name, then press i (or Ctrl-click or Alt-click it)")
		return
	}
	revision := [2]*string{a.oldRevision, a.newRevision}[sideOf(isOld)]
	a.lookUp(name, revision, a.files[file].diff.name(isOld), isOld, false)
}

// lookUp finds where `name` is defined in a background job, and opens the definition box.
// `nested`: the name was clicked in the box, so the box it was in is kept for Backspace.
func (a *App) lookUp(name string, revision *string, near string, oldSide, nested bool) {
	names := map[string]bool{}
	for _, f := range a.files {
		names[f.diff.OldName] = true
		names[f.diff.NewName] = true
	}
	top := a.top
	a.startJob("looking up "+name, func() Finish {
		results, err := define.Find(top, revision, name, near, func(path string) bool { return names[path] })
		return func(app *App) {
			switch {
			case err != nil:
				app.say(fmt.Sprintf("cannot look up %s: %s", name, err.Error()))
			case len(results) == 0:
				app.say(fmt.Sprintf("no definition of %s found", name))
			default:
				var source string
				switch {
				case revision != nil && isFullHash(*revision):
					source = (*revision)[:10]
				case revision != nil:
					source = *revision
				default:
					source = "working tree"
				}
				view := &DefinitionView{name: name, source: source, revision: revision, oldSide: oldSide, results: results}
				view.color(app.highlighter)
				app.findAges(view)
				from := app.definition
				app.definition = nil
				if nested && from != nil {
					app.definitionBack = append(app.definitionBack, from)
				} else {
					app.definitionBack = nil
				}
				app.definition = view
			}
		}
	})
}

// isFullHash is true for 40 ASCII hex digits.
func isFullHash(r string) bool {
	_, err := hex.DecodeString(r)
	return len(r) == 40 && err == nil
}

// findAges reads in the background when each result's lines last changed.
func (a *App) findAges(view *DefinitionView) {
	type job struct {
		key         ageKey
		revision    string
		first, last int
	}
	var wanted []job
	for _, d := range view.results {
		key := newAgeKey(view.revision, d.Path, d.Line)
		if _, known := a.definitionAges[key]; known {
			continue
		}
		revision := ""
		if view.revision != nil {
			revision = *view.revision
		}
		wanted = append(wanted, job{key, revision, d.First, d.First + len(d.Lines) - 1})
	}
	if len(wanted) == 0 {
		return
	}
	top := a.top
	ages := make(chan ageResult, len(wanted))
	go func() {
		defer close(ages)
		for _, w := range wanted {
			var commit *history.Commit
			if c, ok := history.LastChange(top, w.key.path, w.revision, w.first, w.last); ok {
				commit = &c
			}
			ages <- ageResult{key: w.key, commit: commit}
		}
	}()
	a.ages = ages
}

// clickInDefinition is a click in the definition box: look up the name under it.
func (a *App) clickInDefinition(x, y uint16) {
	view := a.definition
	if view == nil {
		return
	}
	definition := &view.results[view.current]
	rect := definitionBox(a.screen, len(definition.Lines))
	rows := satSub16(rect.Height, definitionHeader+1)
	if x < rect.X || x >= rect.X+rect.Width || y < rect.Y+definitionHeader || y >= rect.Y+definitionHeader+rows {
		return
	}
	index := view.scroll + int(y-rect.Y-definitionHeader)
	// The row starts with " 123  ", as drawDefinition writes it.
	numberWidth := len(strconv.Itoa(definition.First + len(definition.Lines) - 1))
	column := int(x-rect.X) - (numberWidth + 3)
	if column < 0 || index >= len(definition.Lines) {
		return
	}
	name, ok := define.WordAt(definition.Lines[index], column)
	if !ok {
		return
	}
	a.lookUp(name, view.revision, definition.Path, view.oldSide, true)
}

// closeDefinition closes the box.
func (a *App) closeDefinition() {
	a.definition = nil
	a.definitionBack = nil
}

// definitionGoBack shows again the box that a click in the box went on from.
func (a *App) definitionGoBack() {
	n := len(a.definitionBack)
	if n == 0 {
		return
	}
	back := a.definitionBack[n-1]
	a.definitionBack = a.definitionBack[:n-1]
	// Its ages may have been cut short by the lookup that left it.
	a.findAges(back)
	a.definition = back
}

// applyDefinitionKey is a key in the definition box.
func (a *App) applyDefinitionKey(key uv.Key) {
	ctrl := ctrl(key)
	view := a.definition
	if view == nil {
		return
	}
	lines := len(view.results[view.current].Lines)
	rows := max(int(satSub16(definitionBox(a.screen, lines).Height, definitionHeader+1)), 1)
	last := max(lines-rows, 0)
	count := len(view.results)
	step := func(forward bool) {
		if forward {
			view.current = (view.current + 1) % count
		} else {
			view.current = (view.current + count - 1) % count
		}
		view.scroll = 0
		view.color(a.highlighter)
	}
	switch {
	case key.Code == uv.KeyEscape || key.Code == 'q' || key.Code == 'i':
		a.closeDefinition()
	case key.Code == 'c' && ctrl:
		a.closeDefinition()
	case key.Code == uv.KeyBackspace || key.Code == 'b':
		a.definitionGoBack()
	case key.Code == 'o' && ctrl:
		a.definitionGoBack()
	case key.Code == 'N' || key.Code == uv.KeyLeft || backTab(key):
		step(false)
	case key.Code == 'n' || key.Code == uv.KeyRight || plainTab(key):
		step(true)
	case key.Code == uv.KeyDown || key.Code == 'j':
		view.scroll = min(view.scroll+1, last)
	case key.Code == uv.KeyUp || key.Code == 'k':
		view.scroll = max(view.scroll-1, 0)
	case key.Code == uv.KeyPgDown || key.Code == ' ':
		view.scroll = min(view.scroll+rows, last)
	case key.Code == uv.KeyPgUp:
		view.scroll = max(view.scroll-rows, 0)
	case key.Code == 'g':
		view.scroll = 0
	case key.Code == 'G':
		view.scroll = last
	case key.Code == uv.KeyEnter:
		a.goToDefinition(true)
	case key.Code == 'e':
		a.goToDefinition(false)
	}
}

// goToDefinition closes the definition box and goes to the definition: in the diff when its
// file is there (`inDiff`), else in the editor.
func (a *App) goToDefinition(inDiff bool) {
	view := a.definition
	if view == nil {
		return
	}
	a.definition = nil
	a.definitionBack = nil
	definition := &view.results[view.current]
	last := definition.First + len(definition.Lines) - 1
	// In the diff when the lines are there: the diff can be older than the files on disk.
	file := slices.IndexFunc(a.files, func(f *FileState) bool {
		return f.diff.name(view.oldSide) == definition.Path && last <= len(f.diff.lines(view.oldSide))
	})
	if inDiff && file >= 0 {
		if err := a.selectLines(file, view.oldSide, definition.Line, last); err != nil {
			a.say(err.Error())
		}
		return
	}
	path := filepath.Join(a.top, definition.Path)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		a.pendingEdit = &pendingEdit{path: path, line: definition.Line - 1}
	} else {
		a.say(fmt.Sprintf("%s is not in the working tree", definition.Path))
	}
}

// applyHelpKey is a key in the key list.
func (a *App) applyHelpKey(key uv.Key, first int) {
	ctrl := ctrl(key)
	page := max(max(a.helpHeight-1, 0), 1)
	// The last first row: the one that shows the end of the list at the bottom.
	last := max(len(status.HelpRows(a.helpFilter))-a.helpHeight, 0)
	switch {
	case key.Code == uv.KeyEscape && a.helpFilter != "":
		a.helpFilter = ""
		a.help = new(0)
	case key.Code == uv.KeyEscape || key.Code == uv.KeyEnter || key.Code == uv.KeyF1:
		a.help = nil
	case key.Code == 'c' && ctrl:
		a.help = nil
	case key.Code == uv.KeyDown:
		a.help = new(min(first+1, last))
	case (key.Code == 'n' || key.Code == 'j') && ctrl:
		a.help = new(min(first+1, last))
	case key.Code == uv.KeyUp:
		a.help = new(max(first-1, 0))
	case (key.Code == 'p' || key.Code == 'k') && ctrl:
		a.help = new(max(first-1, 0))
	case key.Code == uv.KeyPgDown:
		a.help = new(min(first+page, last))
	case key.Code == uv.KeyPgUp:
		a.help = new(max(first-page, 0))
	case key.Code == uv.KeyBackspace:
		a.helpFilter = dropLastRune(a.helpFilter)
		a.help = new(0)
	case key.Text != "":
		a.helpFilter += key.Text
		a.help = new(0)
	default:
		a.help = new(first)
	}
}

// applyPicker is a key in the file list.
func (a *App) applyPicker(key uv.Key, selected int) {
	if s, ok := listMove(key, selected, len(a.pickerFiles()), true); ok {
		a.picker = new(s)
		return
	}
	switch {
	case key.Code == uv.KeyEscape && a.pickerFilter != "":
		a.pickerFilter = ""
		a.picker = new(0)
	case key.Code == uv.KeyEscape || plainTab(key):
		a.picker = nil
	case key.Code == 'c' && ctrl(key):
		a.picker = nil
	case key.Code == uv.KeyEnter:
		if shown := a.pickerFiles(); selected < len(shown) {
			a.position = a.stream.headerPosition(shown[selected])
		}
		a.picker = nil
	case key.Code == uv.KeyBackspace:
		a.pickerFilter = dropLastRune(a.pickerFilter)
		a.picker = new(0)
	case key.Text != "":
		a.pickerFilter += key.Text
		a.picker = new(0)
	}
}
