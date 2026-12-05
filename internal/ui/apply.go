package ui

import (
	"fmt"
	"slices"

	"ribbon/internal/config"
	"ribbon/internal/search"
)

func isChar(key KeyEvent, c rune) bool { return key.Code == config.Char(c) }

func isCode(key KeyEvent, kind config.KeyKind) bool { return key.Code == config.Code(kind) }

func (k KeyEvent) ctrl() bool  { return k.Modifiers&config.ModControl != 0 }
func (k KeyEvent) alt() bool   { return k.Modifiers&config.ModAlt != 0 }
func (k KeyEvent) shift() bool { return k.Modifiers&config.ModShift != 0 }

// apply applies one input event. Returns how to quit, if the event quits.
func (a *App) apply(event Event, page, maxPosition int) *Outcome {
	if a.job != nil && event.Kind == EventKey {
		if key := event.Key; isCode(key, config.KeyEsc) && key.Kind != Release {
			a.say(fmt.Sprintf("stopped waiting: %s", a.job.label))
			a.job = nil
			return nil
		}
	}
	if a.help != nil && event.Kind == EventKey {
		if event.Key.Kind != Release {
			a.applyHelpKey(event.Key, *a.help)
		}
		return nil
	}
	if a.definition != nil {
		switch {
		case event.Kind == EventKey && event.Key.Kind != Release:
			a.applyDefinitionKey(event.Key)
		// The wheel scrolls the box; other mouse events stay out of the diff behind it.
		case event.Kind == EventMouse:
			mouse := event.Mouse
			if mouse.Kind == MouseDown && mouse.Button == ButtonLeft {
				a.clickInDefinition(mouse.Column, mouse.Row)
			}
			var kind config.KeyKind
			scroll := true
			switch mouse.Kind {
			case ScrollDown:
				kind = config.KeyDown
			case ScrollUp:
				kind = config.KeyUp
			default:
				scroll = false
			}
			if scroll {
				for range 3 {
					a.applyDefinitionKey(NewKeyEvent(config.Code(kind), config.ModNone))
				}
			}
		}
		return nil
	}
	if a.picker != nil {
		if event.Kind == EventKey {
			a.applyPicker(event.Key, *a.picker)
		}
		return nil
	}
	if a.review != nil && event.Kind == EventKey {
		a.applyReviewKey(event.Key)
		return nil
	}
	if event.Kind == EventKey {
		if event.Key.Kind != Release {
			a.notice = nil
		}
		if a.copyMenu {
			a.applyCopyMenu(event.Key)
			return nil
		}
	}
	if a.historyList != nil && event.Kind == EventKey {
		a.applyHistoryList(event.Key)
		return nil
	}
	if a.repeatList != nil && event.Kind == EventKey {
		a.applyRepeatList(event.Key, a.repeatList.group, a.repeatList.selected)
		return nil
	}
	if a.noteList != nil && event.Kind == EventKey {
		a.applyNoteList(event.Key, *a.noteList)
		return nil
	}
	if a.noteDraft != nil {
		switch event.Kind {
		case EventKey:
			a.applyDraftKey(event.Key, a.editorColumns)
		case EventPaste:
			a.noteDraft.text.InsertString(event.Paste)
		}
		return nil
	}
	if a.search != nil && a.search.Editing {
		if event.Kind == EventKey {
			a.applySearchKey(event.Key)
		}
		return nil
	}
	if a.gotoText != nil {
		if event.Kind == EventKey {
			a.applyGotoKey(event.Key)
		}
		return nil
	}
	event = a.remap(event)
	if event.Kind == EventMouse {
		if a.selectWithMouse(event.Mouse) {
			// Lines picked on the line numbers act like `v`: j/k, o, and J/K go on from them.
			a.visual = a.gutter && a.selection != nil
			return nil
		}
	}
	if a.visual && event.Kind == EventKey {
		if a.applyVisualKey(event.Key) {
			return nil
		}
	}
	if columns, ok := a.horizontal(event); ok {
		a.hscroll = min(columns, max(a.maxWidth-a.codeWidth/2, 0))
		return nil
	}
	switch event.Kind {
	case EventKey:
		if event.Key.Kind == Release {
			break
		}
		if quit := a.applyKey(event.Key, page, maxPosition); quit != nil {
			return quit
		}
	case EventMouse:
		switch event.Mouse.Kind {
		case ScrollDown:
			a.scroll(3)
		case ScrollUp:
			a.scroll(-3)
		}
	}
	if a.selection == nil {
		a.visual = false
	}
	return nil
}

// keys are the keys that run one action, whatever the state.
var keys = map[rune]func(*App){
	'/': func(a *App) {
		a.search = &search.Search{Editing: true, Origin: [2]int{a.position, a.hscroll}}
	},
	'Y': (*App).copyChange,
	'e': (*App).requestEdit,
	'i': (*App).showDefinition,
	'a': func(a *App) {
		a.startNote()
		a.visual = false
	},
	'?': func(a *App) {
		a.startDraft(true)
		a.visual = false
	},
	'v': (*App).startVisual,
	'r': (*App).openRepeatList,
	't': func(a *App) { a.stepTour(true) },
	'T': func(a *App) { a.stepTour(false) },
	'U': (*App).nextUncovered,
	'B': (*App).openHistory,
	'R': (*App).toggleReviewed,
	'm': (*App).jumpToOtherEnd,
	':': func(a *App) { a.gotoText = new("") },
	'K': (*App).openHelp,
	'}': func(a *App) { a.stepNote(true) },
	'{': func(a *App) { a.stepNote(false) },
	'x': (*App).deletePickedNote,
	'P': (*App).askToPost,
	'F': func(a *App) { a.decidePicked("open") },
	'D': func(a *App) { a.decidePicked("dismissed") },
	'A': (*App).openNoteList,
	'z': (*App).openFoldOnScreen,
	'Z': (*App).closeFolds,
	'w': func(a *App) {
		// The event loop builds the rows again at the new width.
		a.wrap = !a.wrap
		a.hscroll = 0
	},
	's': func(a *App) {
		// The event loop switches the layout.
		a.layoutMode = Unified
		if a.unified {
			a.layoutMode = Split
		}
	},
	// Show one side alone; the same key again shows both.
	'<': func(a *App) { a.showPane(OldPane) },
	'>': func(a *App) { a.showPane(NewPane) },
	']': (*App).nextFile,
	'[': (*App).previousFile,
	'c': (*App).toggleWholeFile,
	'f': (*App).openPicker,
}

// applyKey applies a key in the diff view. Returns how to quit, if the key quits.
func (a *App) applyKey(key KeyEvent, page, maxPosition int) *Outcome {
	char := rune(-1)
	if key.Code.Kind == config.KeyChar {
		char = key.Code.Char
	}
	ctrl := key.ctrl()
	switch {
	case isCode(key, config.KeyEsc):
		return a.escape()
	case char == 'q':
		return new(Quit)
	case char == 'Q', ctrl && char == 'c':
		return new(QuitAll)
	case char == 'j', isCode(key, config.KeyDown), isCode(key, config.KeyEnter):
		a.scroll(1)
	case char == 'k', isCode(key, config.KeyUp):
		a.scroll(-1)
	case ctrl && char == 'f', char == ' ' && !key.shift(), isCode(key, config.KeyPageDown):
		a.scroll(page)
	case ctrl && char == 'b', char == ' ' && key.shift(), isCode(key, config.KeyPageUp):
		a.scroll(-page)
	case char == 'd':
		a.scroll(page / 2)
	case char == 'u':
		a.scroll(-(page / 2))
	case char == 'g', isCode(key, config.KeyHome):
		a.position = 0
	case char == 'G', isCode(key, config.KeyEnd):
		a.position = maxPosition
	case char == 'y' && a.selection != nil:
		a.copySelection()
	case char == 'y':
		a.copyMenu = true
	case char == 'n' && a.search != nil:
		a.stepMatch(true)
	case (char == 'N' || char == 'p') && a.search != nil:
		a.stepMatch(false)
	case char == 'n':
		a.stepChange(true)
	case char == 'N' || char == 'p':
		a.stepChange(false)
	case (char == '<' || char == '>') && a.unified:
		a.say("the unified layout shows both versions; s splits it")
	case key.Code == config.KeyCode{Kind: config.KeyF, Char: 1}:
		a.openHelp()
	case isCode(key, config.KeyTab):
		a.openPicker()
	default:
		if action, ok := keys[char]; ok {
			action(a)
		}
	}
	return nil
}

// escape clears the search, the word mark or the selection, in that order, and quits when
// there is none.
func (a *App) escape() *Outcome {
	switch {
	case a.search != nil:
		a.search = nil
	case a.word != nil:
		a.word = nil
	case a.selection != nil:
		a.selection = nil
	default:
		return new(Quit)
	}
	return nil
}

func (a *App) scroll(delta int) { a.position = a.scrolled(a.position, delta) }

func (a *App) copyChange() {
	if text, what, ok := a.changeText(); ok {
		a.copyText(text, what)
	} else {
		a.say("no change to copy")
	}
}

func (a *App) openHelp() {
	a.help = new(0)
	a.helpFilter = ""
}

// openPicker opens the file picker on the current file, unfiltered.
func (a *App) openPicker() {
	a.pickerFilter = ""
	a.picker = new(a.currentFile())
}

func (a *App) deletePickedNote() {
	if a.pickedNote != nil && a.noteOnScreen(*a.pickedNote) {
		a.deleteNote(*a.pickedNote)
	} else {
		a.say("go to a note with } or { first")
	}
}

// decidePicked sets the status of the finding picked on screen, or goes to the next finding.
func (a *App) decidePicked(status string) {
	if n := a.pickedNote; n != nil && a.notes[*n].IsUndecided() && a.noteOnScreen(*n) {
		a.decide(*n, status, true)
	} else {
		a.nextFinding()
	}
}

func (a *App) openNoteList() {
	if a.labelStart == 0 {
		a.say("no notes (a adds one)")
		return
	}
	selected := 0
	if a.pickedNote != nil {
		selected = *a.pickedNote
	}
	a.noteList = new(selected)
}

func (a *App) closeFolds() {
	if len(a.opened) == 0 {
		a.say("no opened folds")
		return
	}
	clear(a.opened)
	a.rebuild(a.stream.wrap)
}

// showPane shows one side alone, or both when it is shown alone already.
func (a *App) showPane(pane Panes) {
	if a.panes == pane {
		pane = Both
	}
	a.panes = pane
	a.selection = nil
}

func (a *App) nextFile() {
	if file := a.currentFile(); file+1 < len(a.files) {
		a.position = a.stream.headerPosition(file + 1)
	}
}

// previousFile goes to the top of this file first, then to the previous file.
func (a *App) previousFile() {
	file := a.currentFile()
	here := a.stream.headerPosition(file)
	if a.position > here || file == 0 {
		a.position = here
	} else {
		a.position = a.stream.headerPosition(file - 1)
	}
}

// stepChange goes to the next or previous change from the one picked last, while it is on
// screen (n/N pick a change even when the view can't scroll to it); otherwise from the scroll
// position. Repeats of an edit already read are skipped.
func (a *App) stepChange(forward bool) {
	starts := a.stream.changeStarts(a.scrollOff)
	step := 1
	if !forward {
		step = -1
	}
	index := -1
	switch {
	case a.pickedChange != nil && a.changeOnScreen(*a.pickedChange):
		index = *a.pickedChange + step
	case forward:
		index = slices.IndexFunc(starts, func(s int) bool { return s > a.position })
	default:
		for i, start := range slices.Backward(starts) {
			if start < a.position {
				index = i
				break
			}
		}
	}
	skipped := 0
	for index >= 0 && index < len(starts) && a.isSeenRepeat(index) {
		skipped++
		index += step
	}
	if skipped > 0 {
		a.say(fmt.Sprintf("skipped %d %s already reviewed or repeating an edit shown before", skipped, plural(skipped, "change")))
	}
	if index >= 0 && index < len(starts) {
		a.pickedChange = new(index)
		a.position = starts[index]
	}
}
