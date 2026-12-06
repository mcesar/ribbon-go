package ui

// Section "explain": `E` asks the session that wrote the code for pseudo code or a diagram of
// the selected lines, and the answer opens in a Rex popup.

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"ribbon/internal/notes"
)

// explain is `E`: pick what to ask for about the selected lines. With no selection, on an
// answered explain request picked with } / {, it opens its file again.
func (a *App) explain() {
	if a.selection == nil && a.pickedNote != nil && *a.pickedNote < a.labelStart {
		if note := &a.notes[*a.pickedNote]; note.IsExplain() && note.Artifact != "" {
			a.showArtifact(note.Artifact)
			return
		}
	}
	if _, ok := a.draftTarget(); !ok {
		a.say("select lines, or scroll to a change, to explain them")
		return
	}
	a.explainMenu = true
}

// applyExplainMenu is the key after `E`: p asks for pseudo code, d for a diagram.
func (a *App) applyExplainMenu(key uv.Key) {
	a.explainMenu = false
	diagram := key.Code == 'd'
	if key.Code != 'p' && !diagram {
		return
	}
	draft, ok := a.draftTarget()
	if !ok {
		return
	}
	id := notes.NewID()
	summary := "Show pseudo code of these lines."
	if diagram {
		summary = "Show a diagram of these lines."
	}
	note := notes.Note{
		ID:       id,
		Path:     draft.path,
		OldSide:  draft.oldSide,
		Range:    draft.rng,
		Anchor:   new(draft.anchor),
		Summary:  summary,
		Author:   "you",
		Status:   "open",
		Kind:     "explain",
		Artifact: notes.ExplainFile(id, diagram),
		Editable: true,
	}
	if err := a.addNote(&note); err != nil {
		a.say(err.Error())
		return
	}
	a.asked[id] = true
	a.say("explain request saved: a Claude session that runs `ribbon wait` writes it, and it opens here")
}

// openAnswered opens the files of the explain requests made in this ribbon that Claude
// answered since. Each opens once.
func (a *App) openAnswered() {
	for _, note := range a.notes {
		if !a.asked[note.ID] || note.IsOpen() || note.Artifact == "" {
			continue
		}
		if _, err := os.Stat(a.repoPath(note.Artifact)); err == nil {
			delete(a.asked, note.ID)
			a.showArtifact(note.Artifact)
		}
	}
}

// repoPath is a path relative to the top of the repository, the folder of `.ribbon`.
func (a *App) repoPath(relative string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(a.notesFile)), relative)
}

// showArtifact opens an explain request's file in a Rex popup, or outside Rex says how to
// see it.
func (a *App) showArtifact(relative string) {
	path := a.repoPath(relative)
	if _, err := os.Stat(path); err != nil {
		a.say(fmt.Sprintf("not written yet: %s", relative))
		return
	}
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		a.say(fmt.Sprintf("explanation ready: ribbon view %s", relative))
		return
	}
	a.startJob("opening "+relative, func() Finish {
		err := openPopup(block, path)
		return func(a *App) {
			if err != nil {
				a.say(err.Error())
			}
		}
	})
}

// openPopup runs `ribbon view FILE` in a Rex floating layer over the tab of the block; the
// layer closes when the viewer exits.
func openPopup(block, path string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	who, err := exec.Command("rex", "whoami", "--json").Output()
	if err != nil {
		return fmt.Errorf("rex whoami: %w", err)
	}
	var place struct {
		Session string `json:"session_id"`
		Window  string `json:"window_id"`
	}
	if err := json.Unmarshal(who, &place); err != nil || place.Session == "" {
		return errors.New("rex whoami gave no session")
	}
	request := map[string]any{
		"session_id": place.Session,
		"window_id":  place.Window,
		"bounds":     []float64{0.08, 0.06, 0.84, 0.86},
		"focus":      true,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell",
			"label":  filepath.Base(path),
			"options": map[string]any{
				"shell":   "none",
				"command": []string{self, "view", path},
				"cwd":     filepath.Dir(path),
			},
		}},
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if out, err := exec.Command("rex", "api", "call", "-s", block, "session.new_layer", string(body)).CombinedOutput(); err != nil {
		return fmt.Errorf("rex could not open the popup: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
