// Package rexpane reaches Claude's pane in Rex, so a viewer can paste a request into Claude's
// prompt. It talks to the Rex server through the `rex` command.
package rexpane

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// OffEnv set to "off" stops ribbon from pasting into Claude's pane; tests set it, so they never
// type into a real Claude.
const OffEnv = "RIBBON_AGENT_PANE"

// pauseBeforeEnter is the time between the paste and Enter: an Enter that arrives in the same
// read as the paste can be taken as part of it.
const pauseBeforeEnter = 150 * time.Millisecond

// Pane is a Rex pane that runs Claude.
type Pane struct {
	Session string `json:"session"`
	Block   string `json:"block"`
	// Where is the pane's tab and label, to tell panes apart.
	Where string `json:"where"`
	Cwd   string `json:"cwd,omitzero"`
}

// Available says whether this ribbon runs in Rex and may paste into Claude's pane.
func Available() bool {
	if os.Getenv(OffEnv) == "off" || os.Getenv("REX_BLOCK") == "" {
		return false
	}
	_, err := exec.LookPath("rex")
	return err == nil
}

// call runs a Rex server method in the session of this ribbon's pane.
func call(method string, args any) ([]byte, error) {
	input, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	command := exec.Command("rex", "api", "call", "-s", os.Getenv("REX_BLOCK"), method, "-")
	command.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		if text := bytes.TrimSpace(stderr.Bytes()); len(text) > 0 {
			return nil, fmt.Errorf("rex: %s", text)
		}
		return nil, err
	}
	return out, nil
}

// sessionView is the part of `session.view` this package reads.
type sessionView struct {
	SessionID string `json:"session_id"`
	Windows   []struct {
		Label  string `json:"label"`
		Layers []struct {
			Blocks []struct {
				BlockID string `json:"block_id"`
				Label   string `json:"label"`
				Flavor  string `json:"flavor"`
			} `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

// process is the part of a terminal's `process` reply this package reads.
type process struct {
	Foreground *struct {
		Argv0 string `json:"argv0"`
		Path  string `json:"path"`
		Cwd   string `json:"cwd"`
	} `json:"foreground"`
}

const terminal = "com.superlogical.terminal"

// Claudes is the panes in this ribbon's Rex session whose foreground program is Claude.
func Claudes() ([]Pane, error) {
	out, err := call("session.view", map[string]any{})
	if err != nil {
		return nil, err
	}
	var view sessionView
	if err := json.Unmarshal(out, &view); err != nil {
		return nil, err
	}
	self := os.Getenv("REX_BLOCK")
	var panes []Pane
	for _, window := range view.Windows {
		for _, layer := range window.Layers {
			for _, block := range layer.Blocks {
				if block.BlockID == self || block.Flavor != terminal+".shell" {
					continue
				}
				out, err := call(terminal+".process", map[string]any{"session_id": view.SessionID, "block_id": block.BlockID, "args": map[string]any{}})
				if err != nil {
					continue
				}
				var p process
				if json.Unmarshal(out, &p) != nil || p.Foreground == nil || filepath.Base(p.Foreground.Argv0) != "claude" {
					continue
				}
				panes = append(panes, Pane{
					Session: view.SessionID,
					Block:   block.BlockID,
					Where:   fmt.Sprintf("%s / %s", window.Label, block.Label),
					Cwd:     p.Foreground.Cwd,
				})
			}
		}
	}
	return panes, nil
}

// Blocked says whether Claude waits for the person in a dialog, such as a permission
// question: an Enter there would answer it.
func (p Pane) Blocked() bool {
	out, err := call(terminal+".program_status", map[string]any{"session_id": p.Session, "block_id": p.Block, "args": map[string]any{}})
	if err != nil {
		return false
	}
	var status struct {
		Records []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"records"`
	}
	if json.Unmarshal(out, &status) != nil {
		return false
	}
	for _, r := range status.Records {
		if r.ID == "" {
			return r.State == "blocked"
		}
	}
	return false
}

// ErrGone is the error of Send when the pane is no longer there.
var ErrGone = errors.New("Claude's pane is gone")

// Send pastes text into the pane's prompt and presses Enter, so Claude gets it as a message.
// One paste, so the newlines in it don't submit it partway.
func (p Pane) Send(text string) error {
	event := func(kind string, payload any) error {
		_, err := call("block.event", map[string]any{
			"session_id": p.Session,
			"block_id":   p.Block,
			"event":      map[string]any{"type": kind, "payload": payload},
		})
		return err
	}
	if err := event("paste", map[string]any{"text": text}); err != nil {
		return fmt.Errorf("%w: %w", ErrGone, err)
	}
	time.Sleep(pauseBeforeEnter)
	for _, action := range []string{"press", "release"} {
		key := map[string]any{"key": "enter", "mods": "", "consumed_mods": "", "text": "", "unshifted_codepoint": 0, "composing": false, "action": action}
		if err := event("key", key); err != nil {
			return err
		}
	}
	return nil
}
