package notes

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dsnet/try"
)

const hunkExample = `{
      "version": 1,
      "summary": "Improves matching.",
      "files": [
        { "path": "src/search.ts", "summary": "Scores matches.",
          "annotations": [
            { "newRange": [15, 35], "summary": "Prefix matches rank first.", "rationale": "The top result should be the obvious one.", "author": "sonnet" },
            { "oldRange": [3, 4], "summary": "Old loop removed." } ] } ] }`

func TestReadsHunkAgentContext(t *testing.T) {
	defer try.F(t.Fatal)
	notes := try.E1(Parse(hunkExample, false))
	if len(notes) != 2 {
		t.Fatalf("notes = %d", len(notes))
	}
	if notes[0].Path != "src/search.ts" || notes[0].OldSide || notes[0].Range != [2]int{15, 35} {
		t.Errorf("note 0 = %+v", notes[0])
	}
	if notes[0].Author != "sonnet" {
		t.Errorf("author = %v", notes[0].Author)
	}
	if notes[0].Rationale != "The top result should be the obvious one." {
		t.Errorf("rationale = %v", notes[0].Rationale)
	}
	if !notes[1].OldSide || notes[1].Range != [2]int{3, 4} {
		t.Errorf("note 1 = %+v", notes[1])
	}
	if notes[0].IsOpen() {
		t.Error("an agent note is open")
	}
	if _, err := Parse(`{"files":[{"path":"a","annotations":[{"newRange":[0,1],"summary":"x"}]}]}`, true); err == nil {
		t.Error("line 0 was accepted")
	}
}

func TestAddsAndRemovesNotesAndKeepsOtherFields(t *testing.T) {
	defer try.F(t.Fatal)
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("ribbon-notes-%d", os.Getpid()))
	os.RemoveAll(dir)
	path := NotesFile(dir)
	note := Note{
		ID:       "n1",
		Path:     "src/a.ts",
		OldSide:  false,
		Range:    [2]int{3, 4},
		Anchor:   new("  return x"),
		Summary:  "Use a constant",
		Author:   "you",
		Status:   "open",
		Editable: true,
	}
	try.E(Add(path, &note))
	// Claude marks it done and adds a field ribbon doesn't know.
	data, _ := os.ReadFile(path)
	text := strings.ReplaceAll(string(data), `"open"`, `"done", "reply": "Done.", "extra": 1`)
	try.E(os.WriteFile(path, []byte(text), 0o644))
	second := note
	second.ID = "n2"
	second.Range = [2]int{9, 9}
	try.E(Add(path, &second))
	read := try.E1(Load(path, true))
	if len(read) != 2 {
		t.Fatalf("notes = %d", len(read))
	}
	if read[0].Status != "done" || read[0].Reply != "Done." {
		t.Errorf("status, reply = %v, %v", read[0].Status, read[0].Reply)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), `"extra": 1`) {
		t.Error("the unknown field is gone")
	}
	if ignore, _ := os.ReadFile(filepath.Join(dir, ".ribbon/.gitignore")); string(ignore) != "*\n" {
		t.Errorf(".gitignore = %q", ignore)
	}
	try.E(Remove(path, "n1"))
	left, _ := Load(path, true)
	var ids []string
	for _, n := range left {
		ids = append(ids, n.ID)
	}
	if !reflect.DeepEqual(ids, []string{"n2"}) {
		t.Errorf("ids = %v", ids)
	}
	// A broken file is never overwritten.
	try.E(os.WriteFile(path, []byte("{ broken"), 0o644))
	if err := Add(path, &note); err == nil {
		t.Error("a broken file was accepted")
	}
	if data, _ := os.ReadFile(path); string(data) != "{ broken" {
		t.Errorf("file = %q", data)
	}
	os.RemoveAll(dir)
}

func TestPlacesNotesByTheirAnchorText(t *testing.T) {
	defer try.F(t.Fatal)
	lines := []string{"a", "b", "target", "c", "target"}
	parsed := try.E1(Parse(`{"files":[{"path":"f","annotations":[{"newRange":[1,2],"summary":"s","anchor":"target"}]}]}`, true))
	note := parsed[0]
	// Line 2 is "b" now: the nearest "target" is line index 2.
	if got, ok := Place(&note, lines); !ok || got != 2 {
		t.Errorf("place = %d %v", got, ok)
	}
	note.Anchor = nil
	if got, ok := Place(&note, lines); !ok || got != 1 {
		t.Errorf("place = %d %v", got, ok)
	}
	note.Range = [2]int{40, 50}
	if got, ok := Place(&note, lines); !ok || got != 4 {
		t.Errorf("place = %d %v", got, ok)
	}
	if got := Wrap("one two three", 7); !reflect.DeepEqual(got, []string{"one two", "three"}) {
		t.Errorf("wrap = %q", got)
	}
	if got := Wrap("abcdefghij", 4); !reflect.DeepEqual(got, []string{"abcd", "efgh", "ij"}) {
		t.Errorf("wrap = %q", got)
	}
}

func TestExplainRequestsKeepTheirFileOnlyInsideTheExplainFolder(t *testing.T) {
	defer try.F(t.Fatal)
	dir := t.TempDir()
	path := NotesFile(dir)
	note := Note{ID: "n1", Path: "a.go", Range: [2]int{1, 2}, Summary: "Show a diagram of these lines.",
		Author: "you", Status: "open", Kind: "explain", Artifact: ExplainFile("n1", true), Editable: true}
	try.E(Add(path, &note))
	loaded := try.E1(Load(path, true))
	if got := loaded[0]; got.Artifact != ".ribbon/explain/n1-diagram.png" || !got.IsAsk() || !got.IsExplain() || !got.IsOpen() {
		t.Fatalf("loaded %+v", got)
	}
	for artifact, want := range map[string]string{
		".ribbon/explain/n1.md":         ".ribbon/explain/n1.md",
		"./.ribbon/explain/n1.md":       ".ribbon/explain/n1.md",
		".ribbon/explain/../notes.json": "",
		"/tmp/.ribbon/explain/n1.png":   "",
		".ribbon/explain/":              "",
		"src/main.go":                   "",
	} {
		if got := artifactPath(artifact); got != want {
			t.Errorf("artifactPath(%q) = %q, want %q", artifact, got, want)
		}
	}
}

func TestFollowUpsGoInTheThreadAndOpenTheQuestionAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".ribbon", "notes.json")
	question := Note{ID: "q1", Path: "a.go", Range: [2]int{3, 4}, Summary: "Why?", Author: "you", Status: "done", Kind: "question"}
	if err := Add(path, &question); err != nil {
		t.Fatal(err)
	}
	if err := FollowUp(path, "q1", "And the error case?"); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded[0]
	if !got.IsOpen() || got.Waiting() != "And the error case?" {
		t.Fatalf("got status %q, waiting %q", got.Status, got.Waiting())
	}
	got.Thread = append(got.Thread, Message{Author: "claude", Text: "It returns early."})
	if got.Waiting() != "" {
		t.Fatalf("an answered thread still waits: %q", got.Waiting())
	}
	rows := Rows(&got, 40)
	if last := rows[len(rows)-1]; last.Part != Reply || last.Text != "↳ It returns early." {
		t.Fatalf("last row %+v", last)
	}
	if err := FollowUp(path, "nope", "x"); err == nil {
		t.Fatal("a follow-up on a missing note did not fail")
	}
}
