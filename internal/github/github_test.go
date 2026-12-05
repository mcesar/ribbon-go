package github

import (
	"reflect"
	"testing"

	"ribbon/internal/notes"
)

func note(path string, oldSide bool, r [2]int) *notes.Note {
	return &notes.Note{
		ID:       "n",
		Path:     path,
		OldSide:  oldSide,
		Range:    r,
		Summary:  "s",
		Author:   "you",
		Status:   "open",
		Editable: true,
	}
}

func TestSummarizesChecks(t *testing.T) {
	json := `[{"name":"lint","bucket":"fail"},{"name":"test","bucket":"pass"},{"name":"e2e","bucket":"pending"},{"name":"x","bucket":"skipping"}]`
	if got, ok := ChecksLine(json); !ok || got != "CI ✗ 1 failed (lint) · 1 running · 1 passed" {
		t.Errorf("checks = %q %v", got, ok)
	}
	if got, ok := ChecksLine(`[{"name":"a","bucket":"pass"}]`); !ok || got != "CI ✓ 1 passed" {
		t.Errorf("checks = %q %v", got, ok)
	}
	if got, ok := ChecksLine("[]"); !ok || got != "CI: no checks" {
		t.Errorf("checks = %q %v", got, ok)
	}
	if got, ok := ChecksLine("no checks reported"); ok {
		t.Errorf("checks = %q", got)
	}
	if got, ok := repoOf("https://github.com/mcesar/ribbon-diff/pull/3"); !ok || got != "mcesar/ribbon-diff" {
		t.Errorf("repo = %q %v", got, ok)
	}
}

func TestPutsNotesOnLinesTheDiffShows(t *testing.T) {
	lines := Commentable{}
	lines["a.rs"] = Sides{Old: NewLineSet(9, 10), New: NewLineSet(10, 11, 12, 20)}
	list := []*notes.Note{note("a.rs", false, [2]int{10, 12}), note("a.rs", false, [2]int{12, 15}), note("a.rs", false, [2]int{30, 31}), note("a.rs", true, [2]int{9, 9}), note("b.rs", false, [2]int{1, 1})}
	comments, elsewhere := Review(list, lines)
	if len(comments) != 3 {
		t.Fatalf("comments = %d", len(comments))
	}
	if comments[0].StartLine != 10 || comments[0].Line != 12 {
		t.Errorf("comment 0 = %+v", comments[0])
	}
	// Only line 12 of 12-15 is in the diff.
	if comments[1].StartLine != 0 || comments[1].Line != 12 {
		t.Errorf("comment 1 = %+v", comments[1])
	}
	if comments[2].Side != "LEFT" {
		t.Errorf("comment 2 = %+v", comments[2])
	}
	if !reflect.DeepEqual(elsewhere, []string{"**a.rs:31** s", "**b.rs:1** s"}) {
		t.Errorf("elsewhere = %q", elsewhere)
	}
}
