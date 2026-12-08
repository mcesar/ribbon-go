package ui

// Section "agent": in Rex, questions, follow-ups and explain requests are pasted into Claude's
// pane as a message. Claude answers in the notes file, which ribbon reads every second.
// Outside Rex, or with no Claude pane in the session, they stay open in the notes file until
// the person asks Claude to answer them.

import (
	"fmt"
	"os"
	"slices"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"ribbon/internal/notes"
	"ribbon/internal/rexpane"
)

// paneChoice is the list of Claude's panes when the session has more than one, and the
// selected row.
type paneChoice struct {
	panes    []rexpane.Pane
	selected int
}

// viaPane says whether a new request goes to Claude's pane: one was picked before, or the
// Rex session has one. With more than one, the person picks when the request is sent.
func (a *App) viaPane() bool {
	if a.agentPane != nil {
		return true
	}
	if !rexpane.Available() {
		return false
	}
	panes, err := rexpane.Claudes()
	if err != nil || len(panes) == 0 {
		return false
	}
	if len(panes) == 1 {
		a.agentPane = &panes[0]
	} else {
		a.paneChoices = panes
	}
	return true
}

// takeForPane marks a request as handed to Claude, so it shows as being answered.
func (a *App) takeForPane(id string) {
	_ = notes.MarkTaken(a.notesFile, id, os.Getpid())
}

// handOff pastes a saved request into Claude's pane, after the person picks the pane if
// there are more than one.
func (a *App) handOff(id string) {
	a.toSend = append(a.toSend, id)
	a.sendRequests()
}

// sendNotes is `S`: paste every open note into Claude's pane: the person's notes, the
// findings they chose to fix, and questions not sent yet. Notes Claude already has are left
// out.
func (a *App) sendNotes() {
	taken := notes.Taken(a.notesFile)
	var ids []string
	for i := range a.notes[:a.labelStart] {
		n := &a.notes[i]
		if n.ID != "" && n.IsOpen() && !taken[n.ID] && !slices.Contains(a.toSend, n.ID) {
			ids = append(ids, n.ID)
		}
	}
	switch {
	case len(ids) == 0:
		a.say("no open notes to send")
	case !a.viaPane():
		a.say("no Claude pane in this Rex session: ask Claude to handle the open notes")
	default:
		for _, id := range ids {
			a.takeForPane(id)
		}
		a.toSend = append(a.toSend, ids...)
		a.sendRequests()
	}
}

// sendRequests pastes the requests waiting to be sent. While Claude shows a dialog, an Enter
// would answer it: they wait, and the once-a-second check tries again.
func (a *App) sendRequests() {
	if len(a.toSend) == 0 || a.paneChoice != nil {
		return
	}
	if a.agentPane == nil {
		if len(a.paneChoices) > 1 {
			a.paneChoice = &paneChoice{panes: a.paneChoices}
			return
		}
		a.dropRequests("no Claude pane in this Rex session")
		return
	}
	if a.agentPane.Blocked() {
		a.say("Claude's pane shows a dialog: the request goes when it closes")
		return
	}
	if err := a.agentPane.Send(a.requestsText(a.toSend)); err != nil {
		// The pane may be gone: look again next time.
		a.agentPane = nil
		a.dropRequests(err.Error())
		return
	}
	a.toSend = nil
	a.say(fmt.Sprintf("sent to Claude in %s: the answer shows here", a.agentPane.Where))
}

// dropRequests leaves the waiting requests open in the notes file, and says why.
func (a *App) dropRequests(why string) {
	for _, id := range a.toSend {
		notes.Untake(a.notesFile, id)
	}
	a.toSend = nil
	a.fail(why + ": the request stays open, so ask Claude to answer it")
}

// requestsText is the message for Claude: each request, then where to answer.
func (a *App) requestsText(ids []string) string {
	var b strings.Builder
	top := a.repoPath(".")
	for _, id := range ids {
		for i := range a.notes {
			if a.notes[i].ID == id {
				b.WriteString(notes.Request(&a.notes[i], top))
			}
		}
	}
	fmt.Fprintf(&b, "ribbon sent this from its pane in Rex. Handle each in %s as the ribbon-notes skill says: do what it asks or answer it, then set the reply and \"status\": \"done\".", a.notesFile)
	return b.String()
}

// drawPaneChoice lists Claude's panes, to pick the one that gets the requests.
func drawPaneChoice(buf *Buffer, area Rect, app *App, choice *paneChoice) {
	title := func(bold Style) Line {
		return LineStyled(" Which Claude gets the request?  (Enter pick, Esc leave it open)", bold)
	}
	n := len(choice.panes)
	drawList(buf, area, app.theme, 110, n, title, n, choice.selected, func(index int, style Style, _ uint16) Line {
		p := choice.panes[index]
		return LineStyled(fmt.Sprintf(" %s  %s", padRight(p.Where, 40), p.Cwd), style)
	})
}

// applyPaneChoice is a key in the list of Claude's panes. The pick lasts while ribbon runs.
func (a *App) applyPaneChoice(key uv.Key) {
	choice := a.paneChoice
	if s, ok := listMove(key, choice.selected, len(choice.panes), false); ok {
		choice.selected = s
		return
	}
	switch key.Code {
	case uv.KeyEscape, 'q':
		a.paneChoice = nil
		a.dropRequests("not sent")
	case uv.KeyEnter:
		a.agentPane = &choice.panes[choice.selected]
		a.paneChoice = nil
		a.paneChoices = nil
		a.sendRequests()
	}
}
