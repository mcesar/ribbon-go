package moves

import (
	"reflect"
	"strings"
	"testing"
)

// lines splits at "\n", drops a "\r" before it, and gives no last empty line.
func lines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.TrimSuffix(text, "\n")
	out := strings.Split(text, "\n")
	for i, l := range out {
		out[i] = strings.TrimSuffix(l, "\r")
	}
	return out
}

func TestFindsBlocksMovedWithinAndAcrossFiles(t *testing.T) {
	// File 0: a function moves from the top to the bottom, indented one level deeper.
	old0 := lines("fn helper() {\n    compute_the_answer(42)\n}\nfn main() {}\nx")
	new0 := lines("fn main() {}\nmod inner {\n    fn helper() {\n        compute_the_answer(42)\n    }\n}\nx")
	changedOld0, changedNew0 := []bool{true, true, true, false, false}, []bool{false, true, true, true, true, true, false}
	// File 1: a line too short to count moves to file 2.
	old1 := lines("return;\nlet configuration_value = load_settings();")
	changedOld1 := []bool{true, true}
	new2 := lines("let configuration_value = load_settings();\nreturn;")
	changedNew2 := []bool{true, true}
	files := []FilePair{
		{Side{old0, changedOld0}, Side{new0, changedNew0}},
		{Side{old1, changedOld1}, Side{nil, nil}},
		{Side{nil, nil}, Side{new2, changedNew2}},
	}
	moves := Find(files)
	want := []Move{
		{OldFile: 0, Old: Range{0, 3}, NewFile: 0, New: Range{2, 5}},
		{OldFile: 1, Old: Range{1, 2}, NewFile: 2, New: Range{0, 1}},
	}
	if !reflect.DeepEqual(moves, want) {
		t.Fatalf("got %v, want %v", moves, want)
	}
}

func TestUnchangedLinesAndSmallBlocksAreNotMoves(t *testing.T) {
	old := lines("a\nb\nshort")
	new := lines("short\na\nb")
	files := []FilePair{{Side{old, []bool{true, true, true}}, Side{new, []bool{true, false, false}}}}
	if got := Find(files); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
