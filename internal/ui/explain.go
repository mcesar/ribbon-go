package ui

// Section "explain": `E` asks the session that wrote the code for pseudo code or a diagram of
// the selected lines, and the answer opens in a Rex popup.

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"golang.org/x/sys/unix"

	"ribbon/internal/notes"
)

// explain is `E`: pick what to ask for about the selected lines. With no selection, on an
// answered explain request picked with } / { and on screen, it opens its file again.
func (a *App) explain() {
	// Only a request on screen: the pick stays after scrolling away from it.
	if a.selection == nil && a.pickedNote != nil && *a.pickedNote < a.labelStart && a.noteOnScreen(*a.pickedNote) {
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
	// Marked before it is saved, so it shows as being answered from the start; `ribbon
	// explain` marks it again with its own process id.
	headless := !diagram && a.canExplain()
	viaPane := !headless && a.viaPane()
	if headless || viaPane {
		_ = notes.MarkTaken(a.notesFile, id, os.Getpid())
	}
	if err := a.addNote(&note); err != nil {
		notes.Untake(a.notesFile, id)
		a.fail(err.Error())
		return
	}
	a.asked[id] = true
	if headless {
		if err := a.startExplain(id); err == nil {
			a.say("explain request saved: Claude writes it now, and it opens here")
			return
		}
		// The headless Claude didn't start: Claude's pane writes it.
		viaPane = a.viaPane()
		if !viaPane {
			notes.Untake(a.notesFile, id)
		}
	}
	if viaPane {
		a.handOff(id)
		return
	}
	a.say("explain request saved: no Claude pane in this Rex session, so ask Claude to write it; it opens here")
}

// canExplain says whether `ribbon explain` can write pseudo code with a headless Claude:
// the `claude` command is installed, and RIBBON_EXPLAIN_MODEL is not "off".
func (a *App) canExplain() bool {
	if os.Getenv("RIBBON_EXPLAIN_MODEL") == "off" || a.binary == "" {
		return false
	}
	_, err := exec.LookPath("claude")
	return err == nil
}

// startExplain runs `ribbon explain ID` in its own session, so it finishes even when this
// ribbon quits first. The answer comes back through the notes file; a failure comes back on
// explainFailed.
func (a *App) startExplain(id string) error {
	command := exec.Command(a.binary, "explain", id)
	command.Dir = a.repoPath(".")
	command.SysProcAttr = &unix.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	failed := a.explainFailed
	go func() {
		if command.Wait() != nil {
			select {
			case failed <- id:
			default:
			}
		}
	}()
	return nil
}

// explainFallback is a pseudo code request the headless Claude failed to write: it goes to
// Claude's pane, or stays open for the person to ask Claude.
func (a *App) explainFallback(id string) {
	open := slices.ContainsFunc(a.notes, func(n notes.Note) bool { return n.ID == id && n.IsOpen() })
	if !open {
		return
	}
	log := filepath.Join(notes.TakenDir(a.notesFile), id+".log")
	if a.viaPane() {
		a.takeForPane(id)
		a.handOff(id)
		return
	}
	a.fail(fmt.Sprintf("the headless Claude could not write the pseudo code (see %s): ask Claude to write it", log))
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
				a.fail(err.Error())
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
		"bounds":     popupBounds(block, place.Session, place.Window, path),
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

// defaultBounds is the popup's place, as fractions of the window, when ribbon can't fit it to
// an image.
var defaultBounds = []float64{0.08, 0.06, 0.84, 0.86}

// popupBounds fits the popup to a PNG and centers it in the window. The window's size in
// pixels is ribbon's pane size divided by the pane's share of the window, which Rex gives.
func popupBounds(block, session, window, path string) []float64 {
	if !strings.EqualFold(filepath.Ext(path), ".png") || ttyInput == nil {
		return defaultBounds
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultBounds
	}
	image, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return defaultBounds
	}
	size, err := unix.IoctlGetWinsize(int(ttyInput.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Xpixel == 0 || size.Ypixel == 0 || size.Col == 0 || size.Row == 0 {
		return defaultBounds
	}
	body, err := json.Marshal(map[string]any{"session_id": session})
	if err != nil {
		return defaultBounds
	}
	out, err := exec.Command("rex", "api", "call", "-s", block, "session.view", string(body)).Output()
	if err != nil {
		return defaultBounds
	}
	share, ok := paneShare(out, window, block)
	if !ok {
		return defaultBounds
	}
	return fitBounds(fitInput{
		imageW: float64(image.Width), imageH: float64(image.Height),
		cellW: float64(size.Xpixel) / float64(size.Col), cellH: float64(size.Ypixel) / float64(size.Row),
		windowCols: float64(size.Col) / share[0], windowRows: float64(size.Row) / share[1],
	})
}

// layoutNode is a node of a Rex window layout: a block, or a split in two.
type layoutNode struct {
	Rect  []float64 `json:"rect"`
	Block string    `json:"block_id"`
	Split *struct {
		Before layoutNode `json:"before"`
		After  layoutNode `json:"after"`
	} `json:"split"`
}

// paneShare is the [w, h] fraction of the window that the block takes, from session.view.
func paneShare(view []byte, window, block string) ([2]float64, bool) {
	var parsed struct {
		Windows []struct {
			ID     string `json:"window_id"`
			Layers []struct {
				Kind   string     `json:"kind"`
				Layout layoutNode `json:"layout"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if json.Unmarshal(view, &parsed) != nil {
		return [2]float64{}, false
	}
	var find func(node *layoutNode) []float64
	find = func(node *layoutNode) []float64 {
		if node.Block == block {
			return node.Rect
		}
		if node.Split == nil {
			return nil
		}
		if rect := find(&node.Split.Before); rect != nil {
			return rect
		}
		return find(&node.Split.After)
	}
	for _, w := range parsed.Windows {
		if w.ID != window {
			continue
		}
		for _, layer := range w.Layers {
			if layer.Kind != "tiled" {
				continue
			}
			if rect := find(&layer.Layout); len(rect) == 4 && rect[2] > 0 && rect[3] > 0 {
				return [2]float64{rect[2], rect[3]}, true
			}
		}
	}
	return [2]float64{}, false
}

// fitInput is what fitBounds needs: the image in pixels, a cell in pixels, and the window in
// cells.
type fitInput struct {
	imageW, imageH         float64
	cellW, cellH           float64
	windowCols, windowRows float64
}

// popupChrome is the cells the popup adds around the image: the viewer leaves a column and a
// row free, and the popup has a frame.
const popupChromeCols, popupChromeRows = 3, 3

// fitBounds is the popup that shows the image at its own size, or smaller to fit in 90% of
// the window, centered.
func fitBounds(in fitInput) []float64 {
	maxCols, maxRows := in.windowCols*0.9-popupChromeCols, in.windowRows*0.9-popupChromeRows
	if maxCols < 10 || maxRows < 4 {
		return defaultBounds
	}
	cols := min(in.imageW/in.cellW, maxCols)
	rows := cols * in.cellW * in.imageH / in.imageW / in.cellH
	if rows > maxRows {
		rows = maxRows
		cols = rows * in.cellH * in.imageW / in.imageH / in.cellW
	}
	w := (cols + popupChromeCols) / in.windowCols
	h := (rows + popupChromeRows) / in.windowRows
	return []float64{(1 - w) / 2, (1 - h) / 2, w, h}
}
