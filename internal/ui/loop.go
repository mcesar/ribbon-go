package ui

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/samber/lo/it"

	"ribbon/internal/history"
	"ribbon/internal/model"
	"ribbon/internal/moves"
	"ribbon/internal/notes"
	"ribbon/internal/reviewed"
	"ribbon/internal/ribbons"
	"ribbon/internal/search"
	"ribbon/internal/status"
	"ribbon/internal/termcolors"
	"ribbon/internal/tour"
)

// RestoreTerminal puts the terminal back as it was before the viewer.
func RestoreTerminal(graphics Graphics) {
	// Only Kitty-capable terminals get graphics commands; others may print them as text.
	off := mouseOff + keysOff + "\x1b[?2004l"
	if graphics == Kitty {
		off = ribbons.KittyDelete() + off
	}
	closeTerminal(off)
}

// edit opens `path` at zero-based `line` in $VISUAL or $EDITOR (or vi), with the terminal
// back in its normal state until the editor exits.
func edit(path string, line int, graphics Graphics) error {
	words := strings.Fields(os.Getenv("VISUAL"))
	if len(words) == 0 {
		words = strings.Fields(os.Getenv("EDITOR"))
	}
	if len(words) == 0 {
		words = []string{"vi"}
	}
	program, args := words[0], words[1:]
	name := filepath.Base(program)
	if strings.HasSuffix(program, "/") {
		name = ""
	}
	at := fmt.Sprintf("%s:%d", path, line+1)
	// Editors that take `file:line`; the rest take `+line file`, like vi, emacs, and nano.
	switch name {
	case "code", "code-insiders", "cursor", "windsurf", "codium":
		args = append(args, "-g", at)
	case "zed", "zeditor", "subl", "hx", "helix", "mate":
		args = append(args, at)
	default:
		args = append(args, fmt.Sprintf("+%d", line+1), path)
	}
	RestoreTerminal(graphics)
	command := exec.Command(program, args...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	status := command.Run()
	if _, ok := errors.AsType[*exec.ExitError](status); ok {
		// The editor's exit code does not matter.
		status = nil
	}
	if _, err := openTerminal(mouseOn + keysOn); err != nil {
		return err
	}
	return status
}

// Pick shows a list to pick one line from, on its own screen before the viewer opens: typing
// filters it (words in any order), arrows or Ctrl-N/P move, Enter picks, Esc quits. Returns
// the index picked, or false.
func Pick(title string, lines []string) (int, bool, error) {
	t, err := openTerminal("")
	if err != nil {
		return 0, false, err
	}
	defer closeTerminal("")
	return pickLoop(t, title, lines)
}

func pickLoop(t *uv.Terminal, title string, lines []string) (int, bool, error) {
	term, err := NewTerminal(t)
	if err != nil {
		return 0, false, err
	}
	filter, selected := "", 0
	for {
		words := strings.Fields(strings.ToLower(filter))
		shown := slices.Collect(it.Filter(it.RangeFrom(0, len(lines)), func(i int) bool { return search.HasAllWords(strings.ToLower(lines[i]), words) }))
		selected = min(selected, max(len(shown)-1, 0))
		err := term.Draw(func(buf *Buffer) {
			area := bounds(buf)
			var heading string
			if filter == "" {
				heading = fmt.Sprintf(" %s  (type to filter, ↑/↓ move, Enter open, Esc quit)", title)
			} else {
				heading = fmt.Sprintf(" %d/%d · filter: %s█", len(shown), len(lines), filter)
			}
			setLine(buf, 0, 0, LineStyled(heading, Style{}.Add(Bold)), area.Width)
			rows := int(satSub16(area.Height, 1))
			first := max(selected-max(rows-1, 0), 0)
			for row := 0; row < rows && first+row < len(shown); row++ {
				place := first + row
				style := Style{}
				if place == selected {
					style = Style{}.Add(Reversed)
				}
				rowArea := NewRect(0, 1+uint16(row), area.Width, 1)
				clearArea(buf, rowArea, style)
				setLine(buf, 1, rowArea.Y, LineStyled(lines[shown[place]], style), satSub16(area.Width, 1))
			}
		})
		if err != nil {
			return 0, false, err
		}
		key, ok := keyOf(normalized(<-t.Events()))
		if !ok {
			continue
		}
		ctrl := ctrl(key)
		switch {
		case key.Code == uv.KeyEscape, key.Code == 'c' && ctrl:
			return 0, false, nil
		case key.Code == uv.KeyEnter:
			if selected < len(shown) {
				return shown[selected], true, nil
			}
			return 0, false, nil
		case key.Code == uv.KeyDown, (key.Code == 'n' || key.Code == 'j') && ctrl:
			selected++
		case key.Code == uv.KeyUp, (key.Code == 'p' || key.Code == 'k') && ctrl:
			selected = max(selected-1, 0)
		case key.Code == uv.KeyBackspace:
			filter = dropLastRune(filter)
			selected = 0
		case key.Text != "":
			filter += key.Text
			selected = 0
		}
	}
}

// dropLastRune removes the last character of s.
func dropLastRune(s string) string {
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

// Run shows the viewer until it is quit.
func Run(diffs []FileDiff, settings Settings) (result Outcome, err error) {
	// Ask before the event loop starts reading the terminal, so the replies are not taken as
	// keys.
	terminalColors := termcolors.Query()
	kitty := terminalColors.KittyGraphics || settings.KittyHint
	graphics := Blocks
	if kitty {
		graphics = Kitty
	}
	if settings.Graphics != nil {
		graphics = *settings.Graphics
	}
	// A panic on this goroutine leaves the terminal as it was.
	defer func() {
		if r := recover(); r != nil {
			RestoreTerminal(graphics)
			panic(r)
		}
	}()
	t, err := openTerminal(mouseOn + keysOn)
	if err != nil {
		return Quit, err
	}
	result, err = eventLoop(t, diffs, settings, graphics, terminalColors)
	RestoreTerminal(graphics)
	return result, err
}

// imageKey is what the ribbon image on screen was drawn for.
type imageKey struct {
	wholeFile  bool
	generation int
	view       ribbons.View
}

// viewer is the event loop's state: the app, and what the loop keeps between frames.
type viewer struct {
	t          *uv.Terminal
	term       *Terminal
	app        *App
	settings   Settings
	graphics   Graphics
	highlights *highlighting
	// lastImage is what the ribbon image on screen was drawn for; nil when none shows.
	lastImage    *imageKey
	notesChecked time.Time
	spun         time.Time
	statusAge    *string
}

// eventLoop draws a frame, waits for input or a background result, and handles it, until
// the person quits.
func eventLoop(t *uv.Terminal, diffs []FileDiff, settings Settings, graphics Graphics, terminalColors termcolors.TermColors) (Outcome, error) {
	term, err := NewTerminal(t)
	if err != nil {
		return Quit, err
	}
	files := make([]*FileState, len(diffs))
	for i, d := range diffs {
		files[i] = newFileState(d)
	}
	v := &viewer{
		t:            t,
		term:         term,
		app:          newApp(files, settings, terminalColors),
		settings:     settings,
		graphics:     graphics,
		highlights:   spawnHighlighting(files, settings.Highlighter),
		notesChecked: time.Now(),
		spun:         time.Now(),
	}
	defer func() { v.highlights.close() }()
	for {
		page, maxPosition, err := v.drawFrame()
		if err != nil {
			return Quit, err
		}
		next := v.waitForEvent()
		if next == nil {
			continue
		}
		out, err := v.handleEvents(next, page, maxPosition)
		if err != nil {
			return Quit, err
		}
		if out != nil {
			return *out, nil
		}
	}
}

// newApp is the app at start: the files, notes, reviewed marks, blame and coverage, on the
// first change, or where the last ribbon was after `Ctrl-R`.
func newApp(files []*FileState, settings Settings, terminalColors termcolors.TermColors) *App {
	var found []moves.Move
	if settings.Moved {
		found = markMoves(files)
	}
	groups := markRepeats(files)
	context, panes := settings.Context, Both
	if settings.Browse {
		context, panes = model.NoContext, NewPane
	}
	stream := newStream(files, context, map[foldKey]bool{}, 0, nil, false)
	maxWidth, numberWidth := measure(files)
	position := 0
	if starts := stream.changeStarts(settings.ScrollOff); len(starts) > 0 {
		position = starts[0]
	}
	app := &App{
		position:       position,
		stream:         stream,
		files:          files,
		context:        settings.Context,
		scrollOff:      settings.ScrollOff,
		keys:           slices.Clone(settings.Keys),
		layoutMode:     settings.Layout,
		splitPanes:     panes,
		wholeFile:      settings.Browse,
		browse:         settings.Browse,
		theme:          newTheme(settings.Highlighter, terminalColors),
		numberWidth:    numberWidth,
		maxWidth:       maxWidth,
		notice:         settings.Notice,
		panes:          panes,
		opened:         map[foldKey]bool{},
		wrap:           settings.Wrap,
		notesFile:      settings.NotesFile,
		agentFile:      settings.AgentContext,
		moves:          found,
		repeats:        groups,
		reviewedFile:   reviewed.ReviewedFile(settings.NotesFile),
		oldRevision:    settings.OldRevision,
		newRevision:    settings.NewRevision,
		highlighter:    settings.Highlighter,
		definitionAges: map[ageKey]*history.Commit{},
		recentDays:     settings.RecentDays,
		coverageFile:   settings.Coverage,
		top:            settings.Top,
		tourFile:       tour.TourFile(settings.NotesFile),
		findMoves:      settings.Moved,
		pullRequest:    settings.PullRequest,
		compared:       settings.Compared,
		watching:       settings.Reloads != nil,
		updated:        time.Now(),
		answering:      notes.Taken(settings.NotesFile),
		explainFailed:  make(chan string, 8),
		asked:          map[string]bool{},
		restartable:    settings.LoadAgain != nil,
	}
	if self, written, ok := buildStamp(); ok {
		app.binary, app.binaryTime = self, written
	}
	app.reviewed = reviewed.Load(app.reviewedFile)
	app.loadNotes()
	app.markReviewed()
	app.spawnBlame()
	app.markCoverage()
	if app.coverageError != nil {
		app.fail(*app.coverageError)
	}
	// The view opens on the first change.
	if len(app.stream.blocks) > 0 {
		app.pickedChange = new(0)
	}
	// After `Ctrl-R`: where the last ribbon was.
	if path := os.Getenv(RestoreEnv); path != "" {
		_ = os.Unsetenv(RestoreEnv)
		app.restoreState(path)
	}
	return app
}

// reloadFiles shows new diffs, and colors them again. It is false when diffs is empty and
// nothing changed.
func (v *viewer) reloadFiles(diffs []FileDiff) bool {
	if !v.app.reload(diffs) {
		return false
	}
	v.highlights.close()
	v.highlights = spawnHighlighting(v.app.files, v.settings.Highlighter)
	return true
}

// drawFrame lays out the screen for its size, draws it, and places the ribbon image. It
// returns the rows in a page and the last scroll position, for the keys.
func (v *viewer) drawFrame() (page, maxPosition int, err error) {
	app := v.app
	w, h, err := v.term.Size()
	if err != nil {
		return 0, 0, err
	}
	area := NewRect(0, 0, w, h)
	app.setUnified(app.layoutMode == Unified || (app.layoutMode != Split && area.Width < autoUnifiedBelow))
	parts := layout(area, app.panes)
	bodyRows := int(parts.left.Height)
	// Wrapping follows the width of the code on screen. Both sides have the same width, so
	// they wrap at the same width.
	shownSide := parts.left
	if app.panes == NewPane {
		shownSide = parts.right
	}
	app.codeWidth = int(satSub16(shownSide.Width, app.numberWidth+1))
	columns := app.codeWidth
	wrapWidth := 0
	if app.wrap {
		wrapWidth = columns
	}
	// Notes wrap at the width of the code, after their two-column bar.
	noteWidth := max(columns-2, 0)
	if wrapWidth != app.stream.wrap || (noteWidth != app.noteWidth && len(app.notes) > 0) {
		app.noteWidth = noteWidth
		app.rebuild(wrapWidth)
	}
	app.noteWidth = noteWidth
	if app.restoreTop != nil {
		app.placeRestoredTop()
	}
	app.editorColumns = noteEditorColumns(area)
	app.helpHeight = max(max(int(area.Height)-6, 0), 1)
	app.screen = area
	maxPosition = app.stream.scroll.MaxPosition(bodyRows)
	app.position = min(app.position, maxPosition)
	leftTop, rightTop := app.stream.scroll.Tops(app.position)
	cellWidth, cellHeight := cellPixels(area.Width, area.Height)
	view := ribbons.View{LeftTop: leftTop, RightTop: rightTop, Columns: parts.ribbons.Width, Rows: parts.ribbons.Height, CellWidth: cellWidth, CellHeight: cellHeight}
	file := app.currentFile()
	app.sides = [2]Rect{parts.left, parts.right}
	app.bodyRows = bodyRows

	emphasis := app.ribbonEmphasis()
	err = v.term.Draw(func(buf *Buffer) {
		drawSide(buf, parts.left, leftTop, app, true)
		drawSide(buf, parts.right, rightTop, app, false)
		// Pin the current file's title over the first row, like a pull request page.
		if sticky, ok := app.stickyFile(); ok {
			for i, title := range app.sides {
				oldSide := i == 0
				title.Height = 1
				drawFileTitle(buf, title, app, sticky, oldSide, app.isSelected(oldSide, app.headerRow(sticky, oldSide)))
			}
		}
		drawRibbons(buf, parts.ribbons, app.stream.blocks, emphasis, view, v.graphics, app.theme)
		drawStatus(buf, parts.status, app, file)
		if app.noteList != nil {
			drawNoteList(buf, area, app, *app.noteList)
		}
		if app.repeatList != nil {
			drawRepeatList(buf, area, app, app.repeatList.group, app.repeatList.selected)
		}
		if app.historyList != nil {
			drawHistoryList(buf, area, app, app.historyList.rows, app.historyList.selected)
		}
		if app.picker != nil {
			drawPicker(buf, area, app, *app.picker)
		}
		if app.paneChoice != nil {
			drawPaneChoice(buf, area, app, app.paneChoice)
		}
		if app.noteDraft != nil {
			drawNoteEditor(buf, area, app, app.noteDraft)
		}
		if app.definition != nil {
			drawDefinition(buf, area, app, app.definition)
		}
		if app.help != nil {
			drawHelp(buf, area, app, *app.help)
		}
	})
	if err != nil {
		return 0, 0, err
	}
	if v.graphics == Kitty {
		if err := v.placeImage(parts.ribbons, view, emphasis); err != nil {
			return 0, 0, err
		}
	}
	return max(bodyRows, 1), maxPosition, nil
}

// placeImage draws the ribbon image with Kitty graphics when it changed. The lists cover the
// ribbon column, so the image comes down while one is open.
func (v *viewer) placeImage(area Rect, view ribbons.View, emphasis []ribbons.Emphasis) error {
	app := v.app
	var wanted *imageKey
	if app.picker == nil && app.noteList == nil && app.noteDraft == nil && app.repeatList == nil && app.historyList == nil && app.help == nil && app.definition == nil && app.paneChoice == nil {
		wanted = &imageKey{app.wholeFile, app.generation, view}
	}
	if samePtr(wanted, v.lastImage) {
		return nil
	}
	if wanted != nil && view.Columns > 0 && view.Rows > 0 {
		if pixmap, ok := ribbons.Rasterize(app.stream.blocks, emphasis, view, &app.theme.ribbons); ok {
			writeOut(keepCursor(ribbons.KittyPlace(pixmap, area.X, area.Y, view)))
		}
	} else {
		writeOut(ribbons.KittyDelete())
	}
	if err := flushOut(); err != nil {
		return err
	}
	v.lastImage = wanted
	return nil
}

// waitForEvent waits for input and returns it; or returns nil when a background result
// (syntax colors, blame, a reload, a notes change) needs a new frame. It waits on the keys and
// every background channel at once, and takes all the results that are ready before one
// frame, so results that come together don't each wait for a key timeout and a redraw.
func (v *viewer) waitForEvent() uv.Event {
	app := v.app
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		// Claude, or a person in another terminal, can change the notes file at any time.
		if time.Since(v.notesChecked) >= time.Second {
			v.notesChecked = time.Now()
			if v.notesChanged() {
				return nil
			}
		}
		if app.spinning() && time.Since(v.spun) >= spinInterval {
			v.spun = time.Now()
			return nil
		}
		wait := time.Second - time.Since(v.notesChecked)
		if app.spinning() {
			wait = min(wait, spinInterval-time.Since(v.spun))
		}
		timer.Reset(max(wait, 0))
		var jobDone <-chan Finish
		if app.job != nil {
			jobDone = app.job.done
		}
		select {
		case e := <-v.t.Events():
			return normalized(e)
		case <-timer.C:
			continue
		case finish, ok := <-jobDone:
			v.finishJob(finish, ok)
		case age, ok := <-app.ages:
			v.takeAge(age, ok)
		case done, ok := <-v.highlights.results:
			v.takeHighlight(done, ok)
		case id := <-app.explainFailed:
			app.explainFallback(id)
		case diffs := <-v.settings.Reloads:
			v.reloadFiles(diffs)
		case b, ok := <-app.blames:
			v.takeBlame(b, ok)
		case line := <-v.settings.Checks:
			app.checks = new(line)
		}
		v.drainBackground()
		return nil
	}
}

// spinInterval is how often a spinner moves.
const spinInterval = 100 * time.Millisecond

// drainBackground takes every background result that is ready now, without waiting.
func (v *viewer) drainBackground() {
	app := v.app
	for {
		var jobDone <-chan Finish
		if app.job != nil {
			jobDone = app.job.done
		}
		select {
		case finish, ok := <-jobDone:
			v.finishJob(finish, ok)
		case age, ok := <-app.ages:
			v.takeAge(age, ok)
		case done, ok := <-v.highlights.results:
			v.takeHighlight(done, ok)
		case id := <-app.explainFailed:
			app.explainFallback(id)
		case diffs := <-v.settings.Reloads:
			v.reloadFiles(diffs)
		case b, ok := <-app.blames:
			v.takeBlame(b, ok)
		case line := <-v.settings.Checks:
			app.checks = new(line)
		default:
			return
		}
	}
}

// finishJob takes the answer of the job the status line waits on. Not ok: the goroutine died
// (a panic) without an answer.
func (v *viewer) finishJob(finish Finish, ok bool) {
	app := v.app
	label := app.job.label
	app.job = nil
	if ok {
		finish(app)
	} else {
		app.fail(fmt.Sprintf("failed while %s", label))
	}
}

// The channels below are closed when their goroutine ends: then they are dropped, because a
// closed channel would wake the select at once, again and again.

func (v *viewer) takeAge(age ageResult, ok bool) {
	if !ok {
		v.app.ages = nil
		return
	}
	v.app.definitionAges[age.key] = age.commit
}

func (v *viewer) takeHighlight(done highlighted, ok bool) {
	if !ok {
		v.highlights.results = nil
		return
	}
	v.app.files[done.file].tokens[done.side] = done.tokens
}

func (v *viewer) takeBlame(b blameResult, ok bool) {
	if !ok {
		v.app.blames = nil
		return
	}
	v.app.takeBlame(b.name, b.blame)
}

// notesChanged reads the notes file and the status line's facts again, and says whether
// anything on screen changed.
func (v *viewer) notesChanged() bool {
	app := v.app
	if app.refreshNotes() || app.checkNewBuild() {
		return true
	}
	// Requests that waited for Claude's dialog to close.
	if len(app.toSend) > 0 && app.paneChoice == nil {
		app.sendRequests()
		return true
	}
	// Which requests Claude works on, and how old the changes are on the status line.
	answering := notes.Taken(app.notesFile)
	if !maps.Equal(answering, app.answering) {
		app.answering = answering
		return true
	}
	var age *string
	if app.watching {
		age = new(statusAgo(app.updated))
	}
	if !samePtr(age, v.statusAge) {
		v.statusAge = age
		return true
	}
	return false
}

// handleEvents applies next and every event already queued after it, so a wheel burst draws
// once. It returns the outcome when the person quits.
func (v *viewer) handleEvents(next uv.Event, page, maxPosition int) (*Outcome, error) {
	app := v.app
	for next != nil {
		if _, ok := next.(uv.WindowSizeEvent); ok {
			resized, err := v.term.Autoresize()
			if err != nil {
				return nil, err
			}
			if resized {
				v.lastImage = nil
			}
		}
		if out := app.apply(next, page, maxPosition); out != nil {
			return out, nil
		}
		if pending := app.pendingEdit; pending != nil {
			app.pendingEdit = nil
			v.openEditor(pending.path, pending.line)
		}
		maxPosition = app.stream.scroll.MaxPosition(app.bodyRows)
		app.position = min(app.position, maxPosition)
		next = nextEvent(v.t, 0)
	}
	return nil, nil
}

// openEditor is `e`: the editor at the line, then the files read again.
func (v *viewer) openEditor(path string, line int) {
	edited := edit(path, line, v.graphics)
	v.term.Redraw()
	v.lastImage = nil
	switch {
	case edited != nil:
		v.app.fail(fmt.Sprintf("cannot open the editor: %s", edited))
	case v.settings.Reloads == nil && v.settings.LoadAgain != nil:
		// With --watch, the watcher sees the change; otherwise read the files again.
		diffs, err := v.settings.LoadAgain()
		if err != nil {
			// Not "no changes": the old files stay on screen, and the error says why.
			v.app.fail(fmt.Sprintf("cannot read the files again: %s", err))
			return
		}
		v.reloadFiles(diffs)
	}
}

// nextEvent is the next input event, or nil when none comes within timeout.
func nextEvent(t *uv.Terminal, timeout time.Duration) uv.Event {
	select {
	case e := <-t.Events():
		return normalized(e)
	case <-time.After(timeout):
		return nil
	}
}

// samePtr is true when both are nil, or both point to equal values.
func samePtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// statusAgo is how long ago a time was, as the status line says it.
func statusAgo(t time.Time) string { return status.Ago(elapsedSeconds(t)) }
