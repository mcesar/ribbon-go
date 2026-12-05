package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ribbon/internal/config"
	"ribbon/internal/model"
)

func testFile(name, old, new string) *FileState {
	return newFileState(FileDiff{OldName: name, NewName: name, Model: model.New(old, new)})
}

func spansText(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Content)
	}
	return b.String()
}

func position(rows []Row, r Row) int {
	i := slices.Index(rows, r)
	if i < 0 {
		panic("row not found")
	}
	return i
}

func numbers(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintln(&b, i)
	}
	return b.String()
}

func TestSkipsColumnsAcrossSpansAndWideCharacters(t *testing.T) {
	spans := []Span{Raw("const "), Raw("total"), Raw(" = 1")}
	if got := spansText(skipColumns(spans, 0)); got != "const total = 1" {
		t.Fatal(got)
	}
	if got := spansText(skipColumns(spans, 8)); got != "tal = 1" {
		t.Fatal(got)
	}
	if got := spansText(skipColumns(spans, 40)); got != "" {
		t.Fatal(got)
	}
	// A two-column character cut in half leaves one space in its place.
	if got := spansText(skipColumns([]Span{Raw("a漢b")}, 2)); got != " b" {
		t.Fatalf("%q", got)
	}
}

func TestWrappedLinesKeepBothSidesLevel(t *testing.T) {
	long := strings.Repeat("x", 25)
	old := "a\n" + long + "\nb\nc\nd\n"
	new := "a\n" + long + "\nb\nCHANGED " + long + "\nd\n"
	files := []*FileState{testFile("a.ts", old, new)}
	stream := newStream(files, model.NoContext, map[foldKey]bool{}, 10, nil, false)
	// Header, a, the long line in 3 rows, b, then the change: "c" (1 row) vs 4 rows.
	want := []Row{lineRow(0, 1), wrapRow(0, 1, 1), wrapRow(0, 1, 2), lineRow(0, 2)}
	if !slices.Equal(stream.right[2:6], want) || !slices.Equal(stream.left[2:6], stream.right[2:6]) {
		t.Fatalf("%v / %v", stream.left[2:6], stream.right[2:6])
	}
	if stream.blocks[0] != (model.Block{A0: 6, A1: 7, B0: 6, B1: 10}) {
		t.Fatal(stream.blocks[0])
	}
	// The line after the change sits level on both sides.
	d := func(rows []Row) int { return position(rows, lineRow(0, 4)) }
	l, r := stream.scroll.Tops(stream.scroll.PositionOfRow(d(stream.right), false))
	if l != d(stream.left) || r != d(stream.right) {
		t.Fatal(l, r)
	}
}

func TestNotesKeepBothSidesLevelAndFoldAroundThem(t *testing.T) {
	files := []*FileState{testFile("a.ts", numbers(30), strings.ReplaceAll(numbers(30), "\n20\n", "\ntwenty\n"))}
	note := func(line int, oldSide bool, n, rows int) NoteRows {
		return NoteRows{file: 0, oldSide: oldSide, line: line, note: n, rows: rows}
	}
	// A note outside changes on the new side (line 5, inside the first fold), and one on the
	// old side of the change (line 20).
	notesAt := []NoteRows{note(4, false, 0, 2), note(19, true, 1, 3)}
	stream := newStream(files, 3, map[foldKey]bool{}, 0, notesAt, false)
	left, right := stream.left, stream.right
	if got := right[position(right, lineRow(0, 4))+1:][:2]; !slices.Equal(got, []Row{noteRow(0, 0), noteRow(0, 1)}) {
		t.Fatal(got)
	}
	// The note shows with the two lines above it; the rest of the fold stays folded.
	if r := right[position(right, lineRow(0, 2))-1]; r.Kind != RowFold || r.A != 0 || r.B != 2 {
		t.Fatal(r)
	}
	if slices.Contains(right, lineRow(0, 5)) {
		t.Fatal("line 5 shown")
	}
	// The other side gets blank rows, so the fold after the note stays level.
	foldAfter := func(rows []Row) int {
		at := position(rows, lineRow(0, 4))
		return at + slices.IndexFunc(rows[at:], func(r Row) bool { return r.Kind == RowFold })
	}
	if foldAfter(left) != foldAfter(right) {
		t.Fatal(foldAfter(left), foldAfter(right))
	}
	if got := left[position(left, lineRow(0, 19))+1:][:3]; !slices.Equal(got, []Row{noteRow(1, 0), noteRow(1, 1), noteRow(1, 2)}) {
		t.Fatal(got)
	}
	// Inside the change only the old side grows, and the line after it is level by scrolling.
	block := stream.blocks[0]
	if block.A1-block.A0 != 4 || block.B1-block.B0 != 1 {
		t.Fatal(block)
	}
	next := func(rows []Row) int { return position(rows, lineRow(0, 20)) }
	l, r := stream.scroll.Tops(stream.scroll.PositionOfRow(next(right), false))
	if l != next(left) || r != next(right) {
		t.Fatal(l, r)
	}
}

func TestUnifiedPutsOldLinesAboveNewOnes(t *testing.T) {
	files := []*FileState{testFile("a.ts", "a\nb\nc\nd\n", "a\nB\nB2\nc\nd\n")}
	stream := newStream(files, model.NoContext, map[foldKey]bool{}, 0, nil, true)
	if !slices.Equal(stream.left, stream.right) {
		t.Fatal("sides differ")
	}
	want := []Row{headerRow(0), lineRow(0, 0), oldRow(0, 1, 0), lineRow(0, 1), lineRow(0, 2), lineRow(0, 3), lineRow(0, 4)}
	if !slices.Equal(stream.right, want) {
		t.Fatal(stream.right)
	}
	if !slices.Equal(stream.blocks, []model.Block{{A0: 2, A1: 5, B0: 2, B1: 5}}) {
		t.Fatal(stream.blocks)
	}
	if got := stream.changeStarts(0); !slices.Equal(got, []int{2}) {
		t.Fatal(got)
	}
}

func TestBothSidesReachEachFileHeaderTogether(t *testing.T) {
	files := []*FileState{
		// The first file grows by four lines, so the sides are offset after it.
		testFile("a.ts", numbers(20), strings.ReplaceAll(numbers(20), "\n18\n", "\n18\nx\ny\nz\nw\n")),
		testFile("b.ts", numbers(30), strings.ReplaceAll(numbers(30), "\n5\n", "\nfive\n")),
	}
	stream := newStream(files, 3, map[foldKey]bool{}, 0, nil, false)
	for index, row := range stream.headers {
		left, right := stream.scroll.Tops(stream.headerPosition(index))
		if stream.left[left] != headerRow(index) || stream.right[right] != headerRow(index) || left != row {
			t.Fatal(index, left, right)
		}
		if stream.fileAt(stream.headerPosition(index)) != index {
			t.Fatal(index)
		}
	}
	if len(stream.blocks) != 2 {
		t.Fatal(stream.blocks)
	}
	// Wherever a header is on screen, it is on the same screen row on both sides.
	height := 10
	for pos := 0; pos <= stream.scroll.MaxPosition(height); pos++ {
		leftTop, rightTop := stream.scroll.Tops(pos)
		for _, header := range stream.headers[1:] {
			leftRow, rightRow := -1, -1
			if header >= leftTop && header-leftTop < height {
				leftRow = header - leftTop
			}
			if h := slices.Index(stream.right, stream.left[header]); h >= rightTop && h-rightTop < height {
				rightRow = h - rightTop
			}
			if (leftRow >= 0 || rightRow >= 0) && leftRow != rightRow {
				t.Fatalf("position %d: %d %d", pos, leftRow, rightRow)
			}
		}
	}
	if _, ok := stream.stickyFile(stream.headers[1], true); ok {
		t.Fatal("sticky on header")
	}
	if f, ok := stream.stickyFile(stream.headers[1]+1, true); !ok || f != 1 {
		t.Fatal(f, ok)
	}
	if f, ok := stream.stickyFile(stream.headers[1]-2, true); !ok || f != 0 {
		t.Fatal(f, ok)
	}
}

// Input cases from crossterm's parse.rs tests: the decoded events keep crossterm's meaning.
func TestParsesKeysMouseAndPaste(t *testing.T) {
	key := func(c config.KeyCode, m config.KeyModifiers) Event { return keyEvent(NewKeyEvent(c, m)) }
	cases := []struct {
		in   string
		want Event
	}{
		{"\x1b", key(config.Code(config.KeyEsc), 0)},
		{"\x1bc", key(config.Char('c'), config.ModAlt)},
		{"\x1bH", key(config.Char('H'), config.ModAlt|config.ModShift)},
		{"\x1b\x14", key(config.Char('t'), config.ModAlt|config.ModControl)},
		{"\r", key(config.Code(config.KeyEnter), 0)},
		{"\x7f", key(config.Code(config.KeyBackspace), 0)},
		{"\x1b[D", key(config.Code(config.KeyLeft), 0)},
		{"\x1b[3~", key(config.Code(config.KeyDelete), 0)},
		{"\x1b[3;2~", key(config.Code(config.KeyDelete), config.ModShift)},
		{"\x1b[Z", key(config.Code(config.KeyBackTab), config.ModShift)},
		{"\x1b[97u", key(config.Char('a'), 0)},
		{"\x1b[97;5u", key(config.Char('a'), config.ModControl)},
		{"\x1b[13;2u", key(config.Code(config.KeyEnter), config.ModShift)},
		{"\x1b[32:32;2u", key(config.Char(' '), 0)},
		{"\x1b[97:65;2u", key(config.Char('A'), 0)},
		{"Ž", key(config.Char('Ž'), config.ModShift)},
		{"\x1b[<0;20;10M", Event{Kind: EventMouse, Mouse: MouseEvent{Kind: MouseDown, Button: ButtonLeft, Column: 19, Row: 9}}},
		{"\x1b[<0;20;10m", Event{Kind: EventMouse, Mouse: MouseEvent{Kind: MouseUp, Button: ButtonLeft, Column: 19, Row: 9}}},
		{"\x1b[<32;20;10M", Event{Kind: EventMouse, Mouse: MouseEvent{Kind: MouseDrag, Button: ButtonLeft, Column: 19, Row: 9}}},
		{"\x1b[<69;20;10M", Event{Kind: EventMouse, Mouse: MouseEvent{Kind: ScrollDown, Column: 19, Row: 9, Modifiers: config.ModShift}}},
		{"\x1b[200~o\x1b[2D\x1b[201~", Event{Kind: EventPaste, Paste: "o\x1b[2D"}},
	}
	for _, c := range cases {
		got, n := decode([]byte(c.in), true, false)
		if n != len(c.in) || len(got) != 1 || got[0] != c.want {
			t.Errorf("%q: got %+v (%d bytes); want %+v", c.in, got, n, c.want)
		}
	}
	// A key release keeps its kind.
	if got, _ := decode([]byte("\x1b[97;1:3u"), true, false); len(got) != 1 || got[0].Key.Kind != Release {
		t.Errorf("release: %+v", got)
	}
	// Incomplete sequences wait for more bytes.
	for _, in := range []string{"\x1b", "\x1b[", "\x1b[<0;2", "\xc5", "\x1b[200~abc"} {
		if got, n := decode([]byte(in), false, false); len(got) != 0 || n != 0 {
			t.Errorf("%q: got %+v (%d bytes)", in, got, n)
		}
	}
}

func TestDecodeSplitsAChunkIntoEvents(t *testing.T) {
	got, n := decode([]byte("ab\x1b[A\x1b"), true, false)
	want := []Event{
		keyEvent(NewKeyEvent(config.Char('a'), 0)),
		keyEvent(NewKeyEvent(config.Char('b'), 0)),
		keyEvent(NewKeyEvent(config.Code(config.KeyUp), 0)),
		keyEvent(NewKeyEvent(config.Code(config.KeyEsc), 0)),
	}
	if n != 6 || !slices.Equal(got, want) {
		t.Fatalf("%d %+v", n, got)
	}
}

func TestMixRoundsInFloat32(t *testing.T) {
	// mix([10,20,30],[200,100,0],0.6) in float32: 0.6*10+0.4*200 = 86 etc.
	got := mix([3]uint8{10, 20, 30}, [3]uint8{200, 100, 0}, 0.6)
	if got != [3]uint8{86, 52, 18} {
		t.Fatal(got)
	}
}
