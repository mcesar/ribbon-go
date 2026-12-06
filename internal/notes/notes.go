// Package notes keeps notes on lines of the diff: the user's notes for Claude in
// `.ribbon/notes.json`, and notes from an agent (`--agent-context`). Both files use Hunk's
// agent-context format:
//
//	{ "version": 1, "files": [ { "path": "src/a.ts", "annotations": [
//	    { "newRange": [12, 14], "summary": "...", "rationale": "...", "author": "claude" } ] } ] }
//
// Ranges are 1-based and inclusive; `oldRange` puts a note on the old side. Ribbon's own
// notes add `id`, `status` ("open" or "done"), `reply`, and `anchor` (the text of the range's
// last line, to find the line again after edits move it). Hunk ignores those fields.
//
// Findings from a code review are notes with `author` "review". Their status starts "new";
// the person sets it to "open" (Claude fixes it, then marks it "done") or "dismissed".
package notes

import (
	"cmp"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ribbon/internal/model"

	"github.com/clipperhouse/displaywidth"
)

// Note is one note. An empty string is a field the note does not have.
type Note struct {
	ID      string
	Path    string
	OldSide bool
	// 1-based, inclusive: first and last line.
	Range [2]int
	// Anchor is nil when the note has none; the text of a blank line is "".
	Anchor    *string
	Summary   string
	Rationale string
	Author    string
	Status    string
	Reply     string
	// "question" for a question to the session that wrote the code, "explain" for a request
	// for pseudo code or a diagram of the lines; "" for a note.
	Kind string
	// Artifact is the file Claude writes for an explain request, relative to the top of the
	// repository: ribbon names it when it asks. "" for other notes, or when the path is not
	// directly in ExplainDir.
	Artifact string
	// Thread is the conversation after the first answer (Reply) of a question or an explain
	// request: follow-ups from the person and Claude's answers, oldest first.
	Thread []Message
	// From the notes file, so it can be deleted. Notes from `--agent-context` can't.
	Editable bool
}

// Message is one message of a note's thread: Author is "you" or "claude".
type Message struct {
	Author string `json:"author"`
	Text   string `json:"text"`
}

// FromClaude says whether Claude wrote the message.
func (m Message) FromClaude() bool { return m.Author == "claude" }

// Waiting is the person's follow-up that has no answer yet, or "".
func (n *Note) Waiting() string {
	if len(n.Thread) == 0 || n.Thread[len(n.Thread)-1].FromClaude() {
		return ""
	}
	return n.Thread[len(n.Thread)-1].Text
}

// IsOpen is true for a note from the person that is not done yet. Claude's own notes explain
// its changes and are never open.
// A finding the person chose to fix is open too.
func (n *Note) IsOpen() bool {
	def := "open"
	if n.IsFinding() {
		def = "new"
	}
	return n.Editable && (n.isFromPerson() || n.IsFinding()) && cmp.Or(n.Status, def) == "open"
}

// IsUndecided is true for a finding from a code review (author "review") that the person has
// not decided on: fix it, or dismiss it.
func (n *Note) IsUndecided() bool {
	return n.Editable && n.IsFinding() && cmp.Or(n.Status, "new") == "new"
}

// IsQuestion is true for a note of kind "question".
func (n *Note) IsQuestion() bool { return n.Kind == "question" }

// IsExplain is true for a request for pseudo code or a diagram (kind "explain").
func (n *Note) IsExplain() bool { return n.Kind == "explain" }

// IsAsk is true for a question or an explain request: `ribbon wait` hands both to the
// session that wrote the code.
func (n *Note) IsAsk() bool { return n.IsQuestion() || n.IsExplain() }

// ExplainDir is where Claude writes the files for explain requests, under the top of the
// repository. ribbon opens a viewer on these files, so it takes no path outside it.
const ExplainDir = ".ribbon/explain"

// ExplainFile is the PNG to write for an explain request: typeset pseudo code, or a diagram.
func ExplainFile(id string, diagram bool) string {
	if diagram {
		return ExplainDir + "/" + id + "-diagram.png"
	}
	return ExplainDir + "/" + id + "-pseudo.png"
}

// PseudoTemplate is the Typst template for pseudo code in the style of Cormen et al.,
// Introduction to Algorithms. `ribbon wait` writes it into ExplainDir as TemplateName.
//
//go:embed clrs.typ
var PseudoTemplate []byte

// TemplateName is the file name of PseudoTemplate in ExplainDir.
const TemplateName = "clrs.typ"

// artifactPath is the path when it is a file directly in ExplainDir, or "".
func artifactPath(path string) string {
	clean := filepath.ToSlash(filepath.Clean(path))
	if dir, name := filepath.Split(clean); strings.TrimSuffix(dir, "/") != ExplainDir || name == "" {
		return ""
	}
	return clean
}

// IsFinding is true for a note that a code review wrote.
func (n *Note) IsFinding() bool { return n.Author == "review" }

// State is the status to show: the one written, or "open" for the person's notes without
// one, or "new" for a finding without one. False when there is none.
func (n *Note) State() (string, bool) {
	if n.IsFinding() && n.Editable {
		return cmp.Or(n.Status, "new"), true
	}
	if n.Status != "" {
		return n.Status, true
	}
	if n.Editable && n.isFromPerson() {
		return "open", true
	}
	return "", false
}

func (n *Note) isFromPerson() bool { return cmp.Or(n.Author, "you") == "you" }

// NotesFile is `.ribbon/notes.json` under `root`.
func NotesFile(root string) string {
	return filepath.Join(root, ".ribbon", "notes.json")
}

// WaitingFile is touched by `ribbon wait` while it waits, next to the notes file.
func WaitingFile(notesFile string) string {
	return filepath.Join(filepath.Dir(notesFile), "waiting")
}

// age is how long ago a file changed, or false when it is missing or changed in the future.
func age(path string) (time.Duration, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	elapsed := time.Since(info.ModTime())
	if elapsed < 0 {
		return 0, false
	}
	return elapsed, true
}

// ClaudeWaiting is true when a `ribbon wait` touched its file in the last few seconds.
func ClaudeWaiting(notesFile string) bool {
	a, ok := age(WaitingFile(notesFile))
	return ok && a < 3*time.Second
}

// AnsweringFile is written by `ribbon wait` when it hands questions to Claude: their ids, one
// per line. `ribbon wait` exits then, so the heartbeat stops while Claude writes the answers.
func AnsweringFile(notesFile string) string {
	return filepath.Join(filepath.Dir(notesFile), "answering")
}

// ExplainingDir holds a file for each explain request that `ribbon explain` writes with a
// headless Claude: named by the request's id, holding the process id.
func ExplainingDir(notesFile string) string {
	return filepath.Join(filepath.Dir(notesFile), "explaining")
}

// MarkExplaining says that process pid writes the explain request id.
func MarkExplaining(notesFile, id string, pid int) error {
	dir := ExplainingDir(notesFile)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, id), []byte(strconv.Itoa(pid)), 0o666)
}

// Explaining is the ids of the explain requests that a running `ribbon explain` writes. A
// file left by a process that is gone does not count.
func Explaining(notesFile string) map[string]bool {
	ids := map[string]bool{}
	entries, _ := os.ReadDir(ExplainingDir(notesFile))
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(ExplainingDir(notesFile), entry.Name()))
		if err != nil {
			continue
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 && syscall.Kill(pid, 0) == nil {
			ids[entry.Name()] = true
		}
	}
	return ids
}

// Answering is the ids of the questions a Claude session took in the last 10 minutes, and
// has not necessarily answered yet, and of the explain requests a headless Claude writes.
func Answering(notesFile string) map[string]bool {
	path := AnsweringFile(notesFile)
	ids := Explaining(notesFile)
	if a, ok := age(path); !ok || a >= 600*time.Second {
		return ids
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	for _, line := range model.SplitLines(text) {
		line = strings.TrimSpace(line)
		if line != "" {
			ids[line] = true
		}
	}
	return ids
}

// document is the JSON of a notes file. Fields ribbon does not know are kept as they are.
type document struct {
	Version int            `json:"version,omitzero"`
	Files   []fileNotes    `json:"files,omitzero"`
	Other   jsontext.Value `json:",embed"`
}

type fileNotes struct {
	Path        string         `json:"path"`
	Annotations []annotation   `json:"annotations"`
	Other       jsontext.Value `json:",embed"`
}

type annotation struct {
	ID        string         `json:"id,omitzero"`
	NewRange  *[2]int        `json:"newRange,omitzero"`
	OldRange  *[2]int        `json:"oldRange,omitzero"`
	Anchor    *string        `json:"anchor,omitzero"`
	Summary   string         `json:"summary"`
	Rationale string         `json:"rationale,omitzero"`
	Author    string         `json:"author,omitzero"`
	Status    string         `json:"status,omitzero"`
	Kind      string         `json:"kind,omitzero"`
	Reply     string         `json:"reply,omitzero"`
	Artifact  string         `json:"artifact,omitzero"`
	Thread    []Message      `json:"thread,omitzero"`
	Other     jsontext.Value `json:",embed"`
}

func validRange(r *[2]int, key string) error {
	if r != nil && (r[0] < 1 || r[0] > r[1]) {
		return fmt.Errorf("%s must be [start, end] with 1-based line numbers", key)
	}
	return nil
}

func blank(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return s
}

// Parse reads the notes in a file's text.
func Parse(text string, editable bool) ([]Note, error) {
	var doc document
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	var notes []Note
	for _, file := range doc.Files {
		if blank(file.Path) == "" {
			return nil, errors.New("each file needs a path")
		}
		for _, a := range file.Annotations {
			if blank(a.Summary) == "" {
				return nil, errors.New("each annotation needs a summary")
			}
			if err := cmp.Or(validRange(a.NewRange, "newRange"), validRange(a.OldRange, "oldRange")); err != nil {
				return nil, err
			}
			note := Note{
				ID:        blank(a.ID),
				Path:      file.Path,
				Range:     [2]int{1, 1},
				Anchor:    a.Anchor,
				Summary:   a.Summary,
				Rationale: blank(a.Rationale),
				Author:    blank(a.Author),
				Status:    blank(a.Status),
				Reply:     blank(a.Reply),
				Kind:      blank(a.Kind),
				Artifact:  artifactPath(a.Artifact),
				Thread: slices.DeleteFunc(slices.Clone(a.Thread), func(m Message) bool {
					return blank(m.Text) == ""
				}),
				Editable: editable,
			}
			// A note with both ranges sits on the new side.
			switch {
			case a.NewRange != nil:
				note.Range = *a.NewRange
			case a.OldRange != nil:
				note.OldSide, note.Range = true, *a.OldRange
			}
			notes = append(notes, note)
		}
	}
	return notes, nil
}

// Load reads the notes in a file. A missing file has none.
func Load(path string, editable bool) ([]Note, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	notes, err := Parse(string(data), editable)
	if err != nil {
		return nil, fmt.Errorf("cannot read notes in %s: %w", path, err)
	}
	return notes, nil
}

// change changes the notes file. It reads it again first, so changes another program
// (Claude) made since are kept, and refuses to touch a file it can't read.
func change(path string, edit func(doc *document)) error {
	doc := document{Version: 1, Files: []fileNotes{}}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		doc = document{}
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("%s is not a notes file; fix it or move it away: %w", path, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("cannot read %s: %w", path, err)
	}
	edit(&doc)
	return WriteJSON(path, doc)
}

// EnsureIgnored gives dir a .gitignore that ignores the whole folder, so git status and
// --untracked don't show it.
func EnsureIgnored(dir string) error {
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(ignore); err == nil {
		return nil
	}
	return os.WriteFile(ignore, []byte("*\n"), 0o666)
}

// WriteJSON writes a value as indented JSON into a file in the `.ribbon` folder. The folder
// ignores itself, so git status and --untracked don't show it. It writes a temporary file
// and renames it, so a reader never sees half a file.
func WriteJSON[T any](path string, value T) error {
	data, err := json.Marshal(value, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	if err := EnsureIgnored(dir); err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o666); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// Add writes a note to the notes file.
func Add(path string, note *Note) error {
	a := annotation{
		ID:        note.ID,
		Anchor:    note.Anchor,
		Summary:   note.Summary,
		Rationale: note.Rationale,
		Author:    note.Author,
		Status:    note.Status,
		Kind:      note.Kind,
		Artifact:  note.Artifact,
	}
	if note.OldSide {
		a.OldRange = &note.Range
	} else {
		a.NewRange = &note.Range
	}
	return change(path, func(doc *document) {
		for i := range doc.Files {
			if doc.Files[i].Path == note.Path {
				doc.Files[i].Annotations = append(doc.Files[i].Annotations, a)
				return
			}
		}
		doc.Files = append(doc.Files, fileNotes{Path: note.Path, Annotations: []annotation{a}})
	})
}

// SetStatus sets a note's status, such as "open" or "dismissed" for a finding.
func SetStatus(path, id, status string) error {
	return change(path, func(doc *document) {
		for _, file := range doc.Files {
			for i := range file.Annotations {
				if file.Annotations[i].ID == id {
					file.Annotations[i].Status = status
				}
			}
		}
	})
}

// Answer sets a note's reply and marks it done.
func Answer(path, id, reply string) error {
	found := false
	err := change(path, func(doc *document) {
		for _, file := range doc.Files {
			for i := range file.Annotations {
				if a := &file.Annotations[i]; a.ID == id {
					a.Reply, a.Status = reply, "done"
					found = true
				}
			}
		}
	})
	if err == nil && !found {
		err = fmt.Errorf("no note %s in %s", id, path)
	}
	return err
}

// FollowUp adds the person's message to a note's thread and opens the note again, so the
// Claude session that answered it answers again.
func FollowUp(path, id, text string) error {
	found := false
	err := change(path, func(doc *document) {
		for _, file := range doc.Files {
			for i := range file.Annotations {
				if a := &file.Annotations[i]; a.ID == id {
					a.Thread = append(a.Thread, Message{Author: "you", Text: text})
					a.Status = "open"
					found = true
				}
			}
		}
	})
	if err == nil && !found {
		err = fmt.Errorf("no note %s in %s", id, path)
	}
	return err
}

// Remove deletes a note, and a file entry left with no notes.
func Remove(path, id string) error {
	return change(path, func(doc *document) {
		for i := range doc.Files {
			doc.Files[i].Annotations = slices.DeleteFunc(doc.Files[i].Annotations, func(a annotation) bool { return a.ID == id })
		}
		doc.Files = slices.DeleteFunc(doc.Files, func(file fileNotes) bool { return len(file.Annotations) == 0 })
	})
}

// NewID is a new note id: the time in milliseconds, which is unique enough for one person's
// notes.
func NewID() string {
	millis := max(time.Now().UnixMilli(), 0)
	return fmt.Sprintf("n%d", millis)
}

// Place is the zero-based line a note sits under: the last line of its range, or, when that
// line's text is no longer its anchor, the nearest line that has that text. False when there
// are no lines.
func Place(note *Note, lines []string) (int, bool) {
	if len(lines) == 0 {
		return 0, false
	}
	line := min(note.Range[1]-1, len(lines)-1)
	if note.Anchor != nil && lines[line] != *note.Anchor {
		found, best := -1, 0
		for i, l := range lines {
			if l != *note.Anchor {
				continue
			}
			d := max(i-line, line-i)
			// Of equal distances, the first wins.
			if found < 0 || d < best {
				found, best = i, d
			}
		}
		if found >= 0 {
			return found, true
		}
	}
	return line, true
}

// Part is the kind of a note's row on screen.
type Part int

const (
	Title Part = iota
	Summary
	Rationale
	Reply
	// Border is a yellow line that frames a tour stop: under its text, or alone above its lines.
	Border
)

// Kinds of the notes ribbon makes for the tour stop on screen: its text, and the line above
// its lines.
const (
	KindTour    = "tour"
	KindTourTop = "tour-top"
)

// Wrap breaks text into rows of at most `width` columns, at spaces when it can.
func Wrap(text string, cols int) []string {
	cols = max(cols, 4)
	var rows []string
	for paragraph := range strings.SplitSeq(text, "\n") {
		var row strings.Builder
		used := 0
		for word := range strings.SplitSeq(paragraph, " ") {
			wordWidth := 0
			for _, c := range word {
				wordWidth += displaywidth.Rune(c)
			}
			if used > 0 && used+1+wordWidth > cols {
				rows = append(rows, row.String())
				row.Reset()
				used = 0
			}
			if used > 0 {
				row.WriteByte(' ')
				used++
			}
			for _, c := range word {
				w := displaywidth.Rune(c)
				if used+w > cols {
					rows = append(rows, row.String())
					row.Reset()
					used = 0
				}
				row.WriteRune(c)
				used += w
			}
		}
		rows = append(rows, row.String())
	}
	return rows
}

// Row is one row of a note on screen.
type Row struct {
	Part Part
	Text string
}

// Rows are the rows a note takes on screen, `width` columns wide.
func Rows(note *Note, cols int) []Row {
	if note.Kind == KindTourTop {
		return []Row{{Border, ""}}
	}
	title := cmp.Or(note.Author, "note")
	if note.IsAsk() {
		title = note.Kind
	}
	if state, ok := note.State(); ok {
		title += " · " + state
	}
	if note.Range[0] != note.Range[1] {
		title += fmt.Sprintf(" · lines %d–%d", note.Range[0], note.Range[1])
	}
	rows := []Row{{Title, title}}
	for _, r := range Wrap(note.Summary, cols) {
		rows = append(rows, Row{Summary, r})
	}
	if note.Rationale != "" {
		for _, r := range Wrap(note.Rationale, cols) {
			rows = append(rows, Row{Rationale, r})
		}
	}
	if note.Reply != "" {
		replyRows := Wrap(note.Reply, max(cols-2, 0))
		for i, r := range replyRows {
			if i == 0 {
				rows = append(rows, Row{Reply, "↳ " + r})
			} else {
				rows = append(rows, Row{Reply, "  " + r})
			}
		}
	}
	// The thread: the person's follow-ups as plain rows, Claude's answers like the reply.
	for _, m := range note.Thread {
		if !m.FromClaude() {
			for _, r := range Wrap(m.Text, cols) {
				rows = append(rows, Row{Summary, r})
			}
			continue
		}
		for i, r := range Wrap(m.Text, max(cols-2, 0)) {
			if i == 0 {
				rows = append(rows, Row{Reply, "↳ " + r})
			} else {
				rows = append(rows, Row{Reply, "  " + r})
			}
		}
	}
	if note.Kind == KindTour {
		rows = append(rows, Row{Border, ""})
	}
	return rows
}
