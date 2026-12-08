package ui

// Section "restart": `Ctrl-R` saves what is on screen, and ribbon runs its binary again with
// the same arguments, so a new build takes over where the old one was.

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"time"

	"ribbon/internal/notes"
	"ribbon/internal/rexpane"
	"ribbon/internal/search"
)

// RestoreEnv names the file a restarted ribbon reads its state from. Only a restart sets it,
// so a file left by a crash is never read by a later ribbon.
const RestoreEnv = "RIBBON_RESTORE"

// RestartFile is where `Ctrl-R` saves the state: next to the notes file.
func RestartFile(notesFile string) string {
	return filepath.Join(filepath.Dir(notesFile), "restart.json")
}

// savedState is what a restart keeps.
type savedState struct {
	// Path and Line (zero-based) are the line at the top of the screen; OldSide its version.
	Path    string `json:"path,omitzero"`
	OldSide bool   `json:"oldSide,omitzero"`
	Line    int    `json:"line"`
	HScroll int    `json:"hscroll,omitzero"`

	Layout     LayoutMode `json:"layout"`
	Panes      Panes      `json:"panes"`
	SplitPanes Panes      `json:"splitPanes"`
	Wrap       bool       `json:"wrap,omitzero"`
	WholeFile  bool       `json:"wholeFile,omitzero"`
	Context    int        `json:"context"`

	// Opened is the folds opened: new file name, first new line hidden.
	Opened     []savedFold `json:"opened,omitzero"`
	TourStop   *int        `json:"tourStop,omitzero"`
	PickedNote string      `json:"pickedNote,omitzero"`
	Search     string      `json:"search,omitzero"`
	// Asked is the explain requests whose files have not opened yet.
	Asked []string `json:"asked,omitzero"`
	// AgentPane is Claude's pane in Rex that requests go to.
	AgentPane *rexpane.Pane `json:"agentPane,omitzero"`
}

type savedFold struct {
	Name  string `json:"name"`
	Start int    `json:"start"`
}

// restart is `Ctrl-R`: save the state and quit, for the caller to run ribbon again. A diff
// from stdin or from git's external-diff hook can't be read again, so those don't restart.
func (a *App) restart() *Outcome {
	if !a.restartable {
		a.fail("can't restart: this diff can't be read again (it came from stdin or git)")
		return nil
	}
	state := a.saveState()
	if err := notes.WriteJSON(RestartFile(a.notesFile), state); err != nil {
		a.fail("can't restart: " + err.Error())
		return nil
	}
	return new(Restart)
}

// saveState is the state to restore after a restart.
func (a *App) saveState() savedState {
	state := savedState{
		HScroll:    a.hscroll,
		Layout:     a.layoutMode,
		Panes:      a.panes,
		SplitPanes: a.splitPanes,
		Wrap:       a.wrap,
		WholeFile:  a.wholeFile,
		Context:    a.context,
		TourStop:   a.tourStop,
		AgentPane:  a.agentPane,
	}
	// The first line at the top of the screen, on the side that shows.
	pane := a.panes == OldPane
	for row := a.sideTop(pane); row < len(a.stream.side(pane)); row++ {
		if line, ok := a.lineOf(pane, row); ok {
			state.Path = a.files[line.file].diff.name(line.isOld)
			state.OldSide, state.Line = line.isOld, line.line
			break
		}
	}
	for fold := range a.opened {
		state.Opened = append(state.Opened, savedFold{fold.name, fold.start})
	}
	slices.SortFunc(state.Opened, func(x, y savedFold) int {
		if x.Name != y.Name {
			if x.Name < y.Name {
				return -1
			}
			return 1
		}
		return x.Start - y.Start
	})
	if a.pickedNote != nil && *a.pickedNote < a.labelStart {
		state.PickedNote = a.notes[*a.pickedNote].ID
	}
	if a.search != nil && !a.search.Editing {
		state.Search = a.search.Query
	}
	for id := range a.asked {
		state.Asked = append(state.Asked, id)
	}
	slices.Sort(state.Asked)
	return state
}

// restoreState reads the state a restart saved, and deletes the file. The line at the top
// is placed on the first frame, once lines wrap at the screen's width.
func (a *App) restoreState(path string) {
	data, err := os.ReadFile(path)
	_ = os.Remove(path)
	if err != nil {
		return
	}
	var state savedState
	if json.Unmarshal(data, &state) != nil {
		return
	}
	a.layoutMode, a.panes, a.splitPanes = state.Layout, state.Panes, state.SplitPanes
	a.wrap, a.wholeFile, a.context, a.hscroll = state.Wrap, state.WholeFile, state.Context, state.HScroll
	for _, fold := range state.Opened {
		a.opened[foldKey{fold.Name, fold.Start}] = true
	}
	for _, id := range state.Asked {
		a.asked[id] = true
	}
	a.agentPane = state.AgentPane
	if a.tour != nil && state.TourStop != nil && *state.TourStop < len(a.tour.Stops) {
		a.tourStop = new(*state.TourStop)
		a.addLabels()
	}
	a.rebuild(a.stream.wrap)
	if state.PickedNote != "" {
		a.pickNoteID(state.PickedNote)
	}
	if state.Search != "" {
		a.search = &search.Search{Query: state.Search}
		a.updateMatches()
	}
	if state.Path != "" {
		a.restoreTop = &state
	}
	a.say("restarted")
}

// placeRestoredTop scrolls the saved line back to the top of the screen.
func (a *App) placeRestoredTop() {
	state := a.restoreTop
	a.restoreTop = nil
	file, err := a.fileNamed(state.Path, state.OldSide)
	if err != nil {
		return
	}
	oldSide := state.OldSide && !a.browse
	line := min(state.Line, max(len(a.files[file].diff.lines(oldSide))-1, 0))
	a.reveal(file, oldSide, line)
	if pane, row, ok := a.lineRow(file, oldSide, line); ok {
		a.position = a.stream.scroll.PositionOfRow(row, pane)
	}
}

// buildStamp is the time the running binary was last written, to notice a new build.
func buildStamp() (string, time.Time, bool) {
	self, err := os.Executable()
	if err != nil {
		return "", time.Time{}, false
	}
	info, err := os.Stat(self)
	if err != nil {
		return "", time.Time{}, false
	}
	return self, info.ModTime(), true
}

// checkNewBuild says whether the binary on disk changed since this ribbon started.
func (a *App) checkNewBuild() bool {
	if a.newBuild || a.binary == "" {
		return false
	}
	info, err := os.Stat(a.binary)
	if err != nil || info.ModTime().Equal(a.binaryTime) {
		return false
	}
	a.newBuild = true
	return true
}
