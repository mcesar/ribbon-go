// Package ui is the interactive two-pane view over one or more changed files.
package ui

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"ribbon/internal/define"
	"ribbon/internal/github"
	"ribbon/internal/highlight"
	"ribbon/internal/history"
	"ribbon/internal/model"
	"ribbon/internal/moves"
	"ribbon/internal/notes"
	"ribbon/internal/repeats"
	"ribbon/internal/reviewed"
	"ribbon/internal/rexpane"
	"ribbon/internal/ribbons"
	"ribbon/internal/search"
	selection "ribbon/internal/select"
	"ribbon/internal/termcolors"
	"ribbon/internal/textarea"
	"ribbon/internal/tour"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/samber/lo/it"
)

const ribbonColumns uint16 = 6
const tab = "    "

// How much of the change color goes into a changed row and into its changed words. A faint
// row with clearly stronger words keeps the edit itself easy to spot. These are variables so
// the arithmetic on them rounds to float32 at each step, unlike exact constant arithmetic.
var rowTint float32 = 0.10

// How much of the text color lightens selected text.
var selectionTint float32 = 0.22

// A clicked word's uses: a little of a warm yellow over the background, lighter than a
// search match, so change colors still show through.
var clickedColor = highlight.Rgb{229, 192, 123}
var clickedTint float32 = 0.28
var wordTint float32 = 0.42

var insertColor = highlight.Rgb{98, 186, 108}
var deleteColor = highlight.Rgb{224, 98, 88}

// movedColor is the color of moved lines, on both sides.
var movedColor = highlight.Rgb{150, 125, 230}

// Button, wheel, and drag reports (SGR encoding). Motion is reported only while a button is
// down. "Report every motion" is left off: it can flood the tty input queue while a frame is
// being written.
const mouseOn = "\x1b[?1000h\x1b[?1002h\x1b[?1006h"
const mouseOff = "\x1b[?1006l\x1b[?1002l\x1b[?1000l"

// Kitty keyboard protocol: report every key as an escape code (8) with its shifted form (4),
// so Shift+Space differs from Space. Terminals without the protocol ignore it. Pushed on the
// alternate screen and popped before leaving it, since each screen keeps its own flags.
const keysOn = "\x1b[>13u"
const keysOff = "\x1b[<u"

// While typing: only "disambiguate" from the Kitty keyboard protocol, so Shift-Enter can be
// told from Enter while text still arrives as text (composed characters stay whole).
const keysTyping = "\x1b[<u\x1b[>1u\x1b[?2004h"

// Back from typing: bracketed paste off, and the full key reports again.
const keysTyped = "\x1b[?2004l\x1b[<u\x1b[>13u"

// Graphics is how the ribbons are drawn.
type Graphics int

const (
	Kitty Graphics = iota
	Blocks
)

// LayoutMode is how the two versions are laid out.
type LayoutMode int

const (
	// Auto is unified in narrow terminals, split otherwise.
	Auto LayoutMode = iota
	// Split is two sides with ribbons between them.
	Split
	// Unified is one column: removed lines above the lines that replace them.
	Unified
)

// autoUnifiedBelow: auto layout is unified below this many columns.
const autoUnifiedBelow uint16 = 120

// lineEnd is the selection column for "the whole line", with room to add one.
const lineEnd = math.MaxInt / 4

// Outcome is how the viewer was left.
type Outcome int

const (
	Quit Outcome = iota
	QuitAll
	// Restart: `Ctrl-R` saved the state in RestartFile; run ribbon again with RestoreEnv set
	// to it.
	Restart
)

// FileDiff is one changed file, as given to the viewer.
type FileDiff struct {
	OldName string
	NewName string
	Model   *model.Model
	// Path is the new side on disk, for opening it in an editor. Empty when there is no such
	// file.
	Path string
}

// name is the file's name on one side.
func (d *FileDiff) name(oldSide bool) string {
	return [2]string{d.OldName, d.NewName}[sideOf(oldSide)]
}

// lines are the file's lines on one side.
func (d *FileDiff) lines(oldSide bool) []string {
	return [2][]string{d.Model.Old, d.Model.New}[sideOf(oldSide)]
}

// sideOld and sideNew index the per-side arrays, in the order of App.sides.
const (
	sideOld = iota
	sideNew
)

// sideOf is the index of a side in the per-side arrays.
func sideOf(oldSide bool) int {
	if oldSide {
		return sideOld
	}
	return sideNew
}

// fill sets every item of s to v.
func fill[T any](s []T, v T) {
	for i := range s {
		s[i] = v
	}
}

// span is a block's lines on one side.
func span(b model.Block, oldSide bool) (from, to int) {
	if oldSide {
		return b.A0, b.A1
	}
	return b.B0, b.B1
}

// Settings are the viewer's options. Nil pointers and channels are options not given.
type Settings struct {
	// Graphics nil: use Kitty graphics when the terminal answers the Kitty query, or KittyHint
	// is set.
	Graphics *Graphics
	// KittyHint: the environment names a terminal known to show Kitty graphics.
	KittyHint bool
	// Context is the unchanged lines kept around each change; the `c` key shows the whole file
	// instead.
	Context     int
	Highlighter *highlight.Highlighter
	// Reloads, with `--watch`: a fresh set of changed files whenever they change on disk.
	Reloads <-chan []FileDiff
	// LoadAgain reads the changed files again, after the editor closes (without `--watch`).
	LoadAgain func() ([]FileDiff, error)
	// ScrollOff is the rows kept above a change, a match, or a note the view jumps to, and
	// around the cursor of a keyboard selection.
	ScrollOff int
	// Wrap starts with long lines wrapped.
	Wrap   bool
	Layout LayoutMode
	// Keys from the config file: a key, and the key it acts as.
	Keys [][2]uv.Key
	// NotesFile is where notes for Claude are kept: `.ribbon/notes.json`.
	NotesFile string
	// AgentContext holds notes from an agent to show, read-only (`--agent-context`).
	AgentContext *string
	// Notice is shown in the status line at the start, such as the commit for `ribbon show`.
	Notice *string
	// Moved shows moved blocks of code in their own color (`--no-moved` turns it off).
	Moved bool
	// OldRevision is the commit the old side comes from, to blame removed lines. Nil outside git.
	OldRevision *string
	// NewRevision is the commit the new side comes from, to look up definitions. Nil: the
	// working tree.
	NewRevision *string
	// RecentDays: removed code younger than this many days gets a label (0: never).
	RecentDays uint64
	// Coverage is an lcov file: added lines no test runs are marked.
	Coverage *string
	// Top is the top of the repository, which file names are relative to.
	Top string
	// PullRequest, for `ribbon pr`: the pull request, and Checks its checks in one line
	// whenever they are read.
	PullRequest *github.PullRequest
	Checks      <-chan string
	// Compared is what the two sides are, such as "main → working tree", for the status line.
	Compared *string
	// Browse is `ribbon browse`: files with no changes, shown whole on one side.
	Browse bool
}

// highlighted is the syntax colors for one side of one file, sent by a background goroutine.
type highlighted struct {
	file, side int
	tokens     []highlight.Tokens
}

// highlighting is the receiving end of spawnHighlighting. Close stop to end the goroutine.
type highlighting struct {
	results <-chan highlighted
	stop    chan struct{}
}

func (h *highlighting) close() {
	if h != nil {
		close(h.stop)
	}
}

// tryRecv is a value when one is waiting on c. False when none is, or c is nil or closed.
func tryRecv[T any](c <-chan T) (T, bool) {
	select {
	case v, ok := <-c:
		return v, ok
	default:
		var zero T
		return zero, false
	}
}

// spawnHighlighting colors files in stream order on a background goroutine; each result
// redraws. Stopping the receiver stops the goroutine.
func spawnHighlighting(files []*FileState, highlighter *highlight.Highlighter) *highlighting {
	type job struct {
		file  int
		name  string
		lines [2][]string
	}
	var jobs []job
	for i, f := range files {
		if len(f.tokens[sideOld]) == 0 || len(f.tokens[sideNew]) == 0 {
			jobs = append(jobs, job{i, f.diff.NewName, [2][]string{f.diff.Model.Old, f.diff.Model.New}})
		}
	}
	results := make(chan highlighted, 2*len(jobs))
	stop := make(chan struct{})
	go func() {
		defer close(results)
		for _, j := range jobs {
			for side, lines := range j.lines {
				select {
				case <-stop:
					return
				default:
				}
				results <- highlighted{j.file, side, highlighter.Highlight(j.name, lines)}
			}
		}
	}()
	return &highlighting{results: results, stop: stop}
}

// measure gives the columns of the widest line, and the width of the line number column.
func measure(files []*FileState) (int, uint16) {
	maxWidth := 0
	maxLine := 1
	for _, f := range files {
		for _, lines := range [][]string{f.diff.Model.Old, f.diff.Model.New} {
			for _, line := range lines {
				maxWidth = max(maxWidth, strWidth(strings.ReplaceAll(line, "\t", tab)))
			}
		}
		maxLine = max(maxLine, len(f.diff.Model.Old), len(f.diff.Model.New))
	}
	return maxWidth, uint16(len(strconv.Itoa(maxLine)) + 1)
}

// repeatAt is a repeated edit, and which place it is (0 for the first).
type repeatAt struct {
	group, place int
}

// FileState is one file of the stream, with what is known about its lines.
type FileState struct {
	diff FileDiff
	// Each array holds the old side, then the new side (index with sideOf).
	// For each line, whether a change holds it.
	changed [2][]bool
	// For each line, the moved block it belongs to (an index into the app's moves), or -1.
	moved [2][]int
	// For each block, its repeated edit and which place it is (0 for the first).
	blockRepeat []*repeatAt
	// Lines of the repeats after the first, drawn dimmer: the edit was already read.
	seen [2][]bool
	// Each block's content hash, and whether it is marked reviewed.
	blockHash     []string
	blockReviewed []bool
	// Lines of reviewed blocks, drawn dimmer.
	reviewed [2][]bool
	// Who wrote the removed lines, once `git blame` answers.
	oldBlame *history.Blame
	// Added (or changed) lines that no test ran, from the coverage file.
	newUncovered []bool
	// Changed lines the coverage file knows (it has no entry for blank lines and comments).
	coverable int
	// Blocks that remove recent code someone else wrote.
	blockRecent []bool
	tokens      [2][]highlight.Tokens
	added       int
	removed     int
}

func newFileState(diff FileDiff) *FileState {
	m := diff.Model
	f := &FileState{
		blockRepeat:   make([]*repeatAt, len(m.Blocks)),
		blockReviewed: make([]bool, len(m.Blocks)),
		newUncovered:  make([]bool, len(m.New)),
		blockRecent:   make([]bool, len(m.Blocks)),
		diff:          diff,
	}
	for s, lines := range [2][]string{m.Old, m.New} {
		f.changed[s] = make([]bool, len(lines))
		f.moved[s] = slices.Repeat([]int{-1}, len(lines))
		f.reviewed[s] = make([]bool, len(lines))
		f.seen[s] = make([]bool, len(lines))
		for _, b := range m.Blocks {
			from, to := span(b, s == sideOld)
			fill(f.changed[s][from:to], true)
		}
	}
	for _, b := range m.Blocks {
		f.added += b.B1 - b.B0
		f.removed += b.A1 - b.A0
		f.blockHash = append(f.blockHash, reviewed.HunkHash(diff.NewName, m.Old[b.A0:b.A1], m.New[b.B0:b.B1]))
	}
	return f
}

// blockMoved is whether any line of the block is moved code.
func (f *FileState) blockMoved(b model.Block) bool {
	isMoved := func(m int) bool { return m >= 0 }
	return slices.ContainsFunc(f.moved[sideOld][b.A0:b.A1], isMoved) || slices.ContainsFunc(f.moved[sideNew][b.B0:b.B1], isMoved)
}

// markRepeats finds the edits made in more than one place, leaving out moved code, and marks
// their blocks.
func markRepeats(files []*FileState) []repeats.Group {
	models := make([]*model.Model, len(files))
	for i, f := range files {
		models[i] = f.diff.Model
	}
	groups := repeats.Find(models, func(file, block int) bool {
		return files[file].blockMoved(files[file].diff.Model.Blocks[block])
	})
	for group, found := range groups {
		for place, p := range found.Places {
			state := files[p.File]
			state.blockRepeat[p.Block] = &repeatAt{group, place}
			if place > 0 {
				b := state.diff.Model.Blocks[p.Block]
				fill(state.seen[sideOld][b.A0:b.A1], true)
				fill(state.seen[sideNew][b.B0:b.B1], true)
			}
		}
	}
	return groups
}

// markMoves finds the moved blocks in all files, and marks their lines.
func markMoves(files []*FileState) []moves.Move {
	pairs := make([]moves.FilePair, len(files))
	for i, f := range files {
		pairs[i] = moves.FilePair{
			Old: moves.Side{Lines: f.diff.Model.Old, Changed: f.changed[sideOld]},
			New: moves.Side{Lines: f.diff.Model.New, Changed: f.changed[sideNew]},
		}
	}
	found := moves.Find(pairs)
	for index, m := range found {
		fill(files[m.OldFile].moved[sideOld][m.Old.Start:m.Old.End], index)
		fill(files[m.NewFile].moved[sideNew][m.New.Start:m.New.End], index)
	}
	return found
}

// RowKind names the kinds of row of one side of the stream.
type RowKind uint8

const (
	// RowHeader is the title row that starts a file: A is the file.
	RowHeader RowKind = iota
	// RowLine is a source line: A is the file, B the zero-based line index.
	RowLine
	// RowWrap is more of a long line, with wrapping on: file, line index, and C which screen
	// row of the line (1 or more).
	RowWrap
	// RowFold is hidden unchanged lines: file, B how many, and C the first new line hidden
	// (which names the fold for opening it), or noFold.
	RowFold
	// RowNote is one row of a note under a line: A is the note's index in the app's notes, B
	// which row.
	RowNote
	// RowOld, in the unified layout, is a line of the old version: file, line index, and C
	// which screen row of the line (0, or more when it wraps).
	RowOld
	// RowGap is space between two files.
	RowGap
)

// Row is one row of one side of the stream. Rows compare with ==.
type Row struct {
	Kind    RowKind
	A, B, C int
}

// noFold stands for a fold the display did not name.
const noFold = math.MaxInt

var gapRow = Row{Kind: RowGap}

func headerRow(file int) Row              { return Row{Kind: RowHeader, A: file} }
func lineRow(file, line int) Row          { return Row{Kind: RowLine, A: file, B: line} }
func wrapRow(file, line, part int) Row    { return Row{Kind: RowWrap, A: file, B: line, C: part} }
func foldRow(file, hidden, start int) Row { return Row{Kind: RowFold, A: file, B: hidden, C: start} }
func noteRow(note, part int) Row          { return Row{Kind: RowNote, A: note, B: part} }
func oldRow(file, line, part int) Row     { return Row{Kind: RowOld, A: file, B: line, C: part} }

// NoteRows is where one note shows: under `line` of `file`, on one side, taking `rows` rows.
type NoteRows struct {
	file    int
	oldSide bool
	line    int
	note    int
	rows    int
}

// foldKey names an opened fold: new file name, first new line hidden.
type foldKey struct {
	name  string
	start int
}

// Stream is every file one after another, like `git diff` or a pull request page. Header and
// gap rows sit on both sides, so the sides stay level between changes across file boundaries
// too.
type Stream struct {
	left   []Row
	right  []Row
	blocks []model.Block
	scroll *model.ScrollMap
	// headers is the left row of each file's header.
	headers []int
	// wrap is the columns per screen row when long lines wrap; 0 for no wrapping.
	wrap int
	// unified is one column for both versions (the two sides hold the same rows).
	unified bool
}

// newStream builds the stream. `opened` holds the folds to show, as (new file name, first
// new line hidden). With `wrap` (above 0), long lines take more rows, and the shorter of two
// level lines gets blank rows. With `unified`, both sides hold the same single column: each
// change's old lines (as RowOld) above its new lines, and no ribbons. A negative context
// shows whole files.
func newStream(files []*FileState, context int, opened map[foldKey]bool, wrap int, noteRows []NoteRows, unified bool) *Stream {
	var left, right []Row
	var headers []int
	var blocks, scrollBlocks []model.Block
	for index, file := range files {
		if index > 0 {
			left = append(left, gapRow)
			right = append(right, gapRow)
		}
		headers = append(headers, len(left))
		left = append(left, headerRow(index))
		right = append(right, headerRow(index))
		name := file.diff.NewName
		fileNotes := slices.Collect(it.Filter(slices.Values(noteRows), func(n NoteRows) bool { return n.file == index }))
		// Lines with notes stay visible.
		open := model.Keep{Folds: map[int]bool{}, Old: map[int]bool{}, New: map[int]bool{}}
		for k := range opened {
			if k.name == name {
				open.Folds[k.start] = true
			}
		}
		for _, n := range fileNotes {
			if n.oldSide {
				open.Old[n.line] = true
			} else {
				open.New[n.line] = true
			}
		}
		display := model.WithOpen(file.diff.Model, context, &open)
		toRows := func(items []model.Item, oldSide bool) []Row {
			rows := make([]Row, len(items))
			for at, item := range items {
				switch item.Kind {
				case model.ItemLine:
					rows[at] = lineRow(index, item.N)
				case model.ItemFold:
					start := noFold
					for _, f := range display.Folds {
						side := f.Right
						if oldSide {
							side = f.Left
						}
						if at == side {
							start = f.NewLine
							break
						}
					}
					rows[at] = foldRow(index, item.N, start)
				default:
					rows[at] = gapRow
				}
			}
			return rows
		}
		// WithOpen gives fresh block slices, so they can change in place.
		fileLeft, fileRight := toRows(display.Left, true), toRows(display.Right, false)
		fileBlocks, fileScrollBlocks := display.Blocks, display.ScrollBlocks

		if unified {
			// Both sides show the same rows, and the unified layout scrolls with no blocks.
			rows, ub := unifiedRows(fileLeft, fileRight, display.Blocks, display.ScrollBlocks)
			fileLeft = expandUnified(file, wrap, fileNotes, rows, ub)
			fileRight, fileBlocks, fileScrollBlocks = fileLeft, ub, nil
		} else {
			// Pad the shorter side with blank rows right after the file's last change, so both
			// sides end the file on the same row and the next file header lines up. The
			// padding belongs to the last change for scrolling, but not to its ribbon.
			if n := len(fileScrollBlocks); n > 0 {
				last := &fileScrollBlocks[n-1]
				shortfall := absDiff(len(fileLeft), len(fileRight))
				if len(fileLeft) < len(fileRight) {
					fileLeft = splice(fileLeft, last.A1, shortfall)
					last.A1 += shortfall
				} else {
					fileRight = splice(fileRight, last.B1, shortfall)
					last.B1 += shortfall
				}
			}
			if wrap > 0 || len(fileNotes) > 0 {
				fileLeft, fileRight = expandRows(file, wrap, fileNotes, fileLeft, fileRight, fileBlocks, fileScrollBlocks)
			}
		}

		leftStart, rightStart := len(left), len(right)
		shift := func(b model.Block) model.Block {
			return model.Block{A0: b.A0 + leftStart, A1: b.A1 + leftStart, B0: b.B0 + rightStart, B1: b.B1 + rightStart}
		}
		for _, b := range fileBlocks {
			blocks = append(blocks, shift(b))
		}
		for _, b := range fileScrollBlocks {
			scrollBlocks = append(scrollBlocks, shift(b))
		}
		left = append(left, fileLeft...)
		right = append(right, fileRight...)
	}
	scroll := model.NewScrollMap(scrollBlocks, len(left), len(right))
	return &Stream{left: left, right: right, blocks: blocks, scroll: scroll, headers: headers, wrap: wrap, unified: unified}
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// splice inserts n gap rows at `at`.
func splice(rows []Row, at, n int) []Row {
	return slices.Insert(rows, at, slices.Repeat([]Row{gapRow}, n)...)
}

// side is the rows of one side.
func (s *Stream) side(oldSide bool) []Row {
	return [2][]Row{s.left, s.right}[sideOf(oldSide)]
}

// stickyFile is the file title to pin at the top: the file at the top of the view, unless
// its own header row is already there.
func (s *Stream) stickyFile(top int, oldSide bool) (int, bool) {
	rows := s.side(oldSide)
	if top >= len(rows) || rows[top].Kind == RowHeader {
		return 0, false
	}
	if i, ok := it.Find(it.RangeWithSteps(top-1, -1, -1), func(i int) bool { return rows[i].Kind == RowHeader }); ok {
		return rows[i].A, true
	}
	return 0, true
}

// changeStarts are the scroll positions that put each shown change a few rows below the top.
func (s *Stream) changeStarts(scrollOff int) []int {
	var starts []int
	for _, b := range s.blocks {
		var start int
		if s.unified {
			start = s.scroll.PositionOfRow(b.B0, false)
		} else {
			var ok bool
			if start, ok = s.scroll.BlockStart(b.A0, b.B0); !ok {
				continue
			}
		}
		starts = append(starts, max(start-scrollOff, 0))
	}
	return starts
}

func (s *Stream) headerPosition(file int) int {
	if file < 0 || file >= len(s.headers) {
		return 0
	}
	return s.scroll.PositionOfLeftRow(s.headers[file])
}

// fileAt is the file whose rows are at the top of the view.
func (s *Stream) fileAt(position int) int {
	leftTop, _ := s.scroll.Tops(position)
	_, i, _ := it.FindLastIndexOf(slices.Values(s.headers), func(v int) bool { return v <= leftTop })
	return max(i, 0)
}

// unifiedRows is the unified column of one file, from its two sides: rows outside changes
// once (from the new side), and for each shown change its old lines, then its new lines. A
// change whose differences are ignored (quiet) shows only its new lines. Also returns the
// changes, as row ranges of the column (the same on both "sides").
func unifiedRows(left, right []Row, shown, scrollBlocks []model.Block) ([]Row, []model.Block) {
	var rows []Row
	var blocks []model.Block
	b := 0
	sorted := slices.Clone(scrollBlocks)
	slices.SortStableFunc(sorted, func(a, b model.Block) int { return cmp.Compare(a.B0, b.B0) })
	sorted = append(sorted, model.Block{A0: len(left), A1: len(left), B0: len(right), B1: len(right)})
	for _, block := range sorted {
		for _, r := range right[b:block.B0] {
			if r != gapRow {
				rows = append(rows, r)
			}
		}
		start := len(rows)
		isShown := slices.ContainsFunc(shown, func(s model.Block) bool { return s.A0 == block.A0 && s.B0 == block.B0 })
		if isShown {
			for _, r := range left[block.A0:block.A1] {
				if r.Kind == RowLine {
					rows = append(rows, oldRow(r.A, r.B, 0))
				}
			}
		}
		for _, r := range right[block.B0:block.B1] {
			if r != gapRow {
				rows = append(rows, r)
			}
		}
		if isShown {
			blocks = append(blocks, model.Block{A0: start, A1: len(rows), B0: start, B1: len(rows)})
		}
		b = block.B1
	}
	return rows, blocks
}

// wrapParts is how many screen rows a line takes at `width` columns.
func wrapParts(text string, width int) int {
	return max(ceilDiv(selection.LineWidth(text), max(width, 1)), 1)
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// expandUnified adds wrap rows and note rows to the unified column, moving the blocks to
// match.
func expandUnified(file *FileState, wrap int, fileNotes []NoteRows, rows []Row, blocks []model.Block) []Row {
	if wrap == 0 && len(fileNotes) == 0 {
		return rows
	}
	var out []Row
	var at []int
	for _, row := range rows {
		at = append(at, len(out))
		if row.Kind != RowLine && row.Kind != RowOld {
			out = append(out, row)
			continue
		}
		out = append(out, lineRows(&file.diff, wrap, fileNotes, row, row.Kind == RowOld)...)
	}
	at = append(at, len(out))
	for i, b := range blocks {
		blocks[i] = model.Block{A0: at[b.A0], A1: at[b.A1], B0: at[b.B0], B1: at[b.B1]}
	}
	return out
}

// lineRows is the rows of one line: the line, a row for each wrapped piece after the first (an
// old row in the unified column, else a wrap row), and the rows of the line's notes.
func lineRows(d *FileDiff, wrap int, fileNotes []NoteRows, row Row, isOld bool) []Row {
	f, line := row.A, row.B
	rows := []Row{row}
	if wrap > 0 {
		part := wrapRow
		if row.Kind == RowOld {
			part = oldRow
		}
		for p := 1; p < wrapParts(d.lines(isOld)[line], wrap); p++ {
			rows = append(rows, part(f, line, p))
		}
	}
	for _, n := range fileNotes {
		if n.oldSide == isOld && n.line == line {
			for p := range n.rows {
				rows = append(rows, noteRow(n.note, p))
			}
		}
	}
	return rows
}

// expandRows gives each long line one more row per `wrap` columns (with wrapping on), and
// each line with notes the rows of its notes. Outside changes, the rows of the two sides are
// level pairs: both get as many rows as the taller of the two, so they stay level (lines that
// only look equal, with `-w`, can wrap differently). Blocks move to match.
func expandRows(file *FileState, wrap int, fileNotes []NoteRows, left, right []Row, blocks, scrollBlocks []model.Block) ([]Row, []Row) {
	rowsOf := func(row Row, oldSide bool) []Row {
		if row.Kind != RowLine {
			return []Row{row}
		}
		return lineRows(&file.diff, wrap, fileNotes, row, oldSide)
	}
	push := func(out []Row, rows []Row, height int) []Row {
		return append(append(out, rows...), slices.Repeat([]Row{gapRow}, height-len(rows))...)
	}
	var newLeft, newRight []Row
	// Old row -> new row, with one entry past the end.
	var leftMap, rightMap []int
	a, b := 0, 0
	sorted := slices.Clone(scrollBlocks)
	slices.SortStableFunc(sorted, func(a, b model.Block) int { return cmp.Compare(a.A0, b.A0) })
	sorted = append(sorted, model.Block{A0: len(left), A1: len(left), B0: len(right), B1: len(right)})
	for _, block := range sorted {
		for a < block.A0 && b < block.B0 {
			l, r := rowsOf(left[a], true), rowsOf(right[b], false)
			height := max(len(l), len(r))
			leftMap = append(leftMap, len(newLeft))
			rightMap = append(rightMap, len(newRight))
			newLeft = push(newLeft, l, height)
			newRight = push(newRight, r, height)
			a++
			b++
		}
		// Each side of a change grows on its own.
		for _, row := range left[a:block.A1] {
			leftMap = append(leftMap, len(newLeft))
			newLeft = append(newLeft, rowsOf(row, true)...)
		}
		for _, row := range right[b:block.B1] {
			rightMap = append(rightMap, len(newRight))
			newRight = append(newRight, rowsOf(row, false)...)
		}
		a, b = block.A1, block.B1
	}
	leftMap = append(leftMap, len(newLeft))
	rightMap = append(rightMap, len(newRight))
	for _, bs := range [][]model.Block{blocks, scrollBlocks} {
		for i, bl := range bs {
			bs[i] = model.Block{A0: leftMap[bl.A0], A1: leftMap[bl.A1], B0: rightMap[bl.B0], B1: rightMap[bl.B1]}
		}
	}
	return newLeft, newRight
}

func rgb(c highlight.Rgb) Color { return RgbColor(c[0], c[1], c[2]) }

// mix blends two colors in float32: each product is rounded to float32 on its own (the
// conversions stop a fused multiply-add), and the sum is rounded half away from zero.
func mix(a, b highlight.Rgb, amount float32) highlight.Rgb {
	var out highlight.Rgb
	rest := float32(1) - amount
	for i := range 3 {
		x := float32(float32(a[i])*amount) + float32(float32(b[i])*rest)
		out[i] = uint8(min(max(math.Round(float64(x)), 0), 255))
	}
	return out
}

type layoutParts struct {
	left    Rect
	ribbons Rect
	right   Rect
	status  Rect
}

// Panes says which sides are on screen.
type Panes int

const (
	Both Panes = iota
	OldPane
	NewPane
)

// layout splits the screen. One side alone takes the whole width, with no ribbon column;
// the other side gets no columns.
func layout(area Rect, panes Panes) layoutParts {
	bodyHeight := satSub16(area.Height, 1)
	var leftWidth, ribbonsWidth uint16
	switch panes {
	case Both:
		side := satSub16(area.Width, ribbonColumns) / 2
		leftWidth, ribbonsWidth = side, satSub16(area.Width, side*2)
	case OldPane:
		leftWidth, ribbonsWidth = area.Width, 0
	case NewPane:
		leftWidth, ribbonsWidth = 0, 0
	}
	rightWidth := area.Width - leftWidth - ribbonsWidth
	body := func(x, w uint16) Rect { return Rect{X: x, Y: area.Y, Width: w, Height: bodyHeight} }
	return layoutParts{
		left:    body(area.X, leftWidth),
		ribbons: body(area.X+leftWidth, ribbonsWidth),
		right:   body(area.X+leftWidth+ribbonsWidth, rightWidth),
		status:  Rect{X: area.X, Y: area.Y + satSub16(area.Height, 1), Width: area.Width, Height: min(1, area.Height)},
	}
}

// themeColors are a background and a text color.
type themeColors struct {
	background, foreground highlight.Rgb
}

// tintColors are the row tint and the stronger word tint of a changed line.
type tintColors struct {
	row, strong Color
}

// Theme holds all colors on screen. The terminal theme colors syntax with the terminal's ANSI
// palette and tints changed rows with the terminal's own red and green, mixed into its
// background. An RGB theme does the same with the theme's colors.
type Theme struct {
	// rgb is the colors of an RGB theme; nil for the terminal palette.
	rgb *themeColors
	// tintBase is the background the tints mix into: the RGB theme's, or the one the terminal
	// reported.
	tintBase *highlight.Rgb
	// comment is comment text: halfway between text and background, so it reads on tinted rows
	// too.
	comment Color
	// selection is the text and background colors that selected text is lightened with: the
	// text color mixed into each cell's own background, so syntax colors and the change tints
	// stay. Nil when the colors are unknown: then selected text is reversed.
	selection *themeColors
	ribbons   ribbons.RibbonColors
}

func newTheme(highlighter *highlight.Highlighter, terminal termcolors.TermColors) *Theme {
	t := &Theme{ribbons: ribbons.RibbonColors{Insert: insertColor, Delete: deleteColor}}
	if bg, fg, ok := highlighter.Colors(); ok {
		t.rgb = &themeColors{bg, fg}
		t.tintBase = new(bg)
		t.ribbons.Background = new(bg)
	} else {
		t.tintBase = terminal.Background
		t.ribbons.Background = terminal.Background
		if terminal.Green != nil {
			t.ribbons.Insert = *terminal.Green
		}
		if terminal.Red != nil {
			t.ribbons.Delete = *terminal.Red
		}
	}
	switch {
	case t.rgb != nil:
		t.comment = rgb(mix(t.rgb.foreground, t.rgb.background, 0.6))
		t.selection = t.rgb
	case terminal.Foreground != nil && terminal.Background != nil:
		t.comment = rgb(mix(*terminal.Foreground, *terminal.Background, 0.6))
		t.selection = &themeColors{*terminal.Background, *terminal.Foreground}
	default:
		// Unknown colors mean no tints either, so the palette's gray stays readable.
		t.comment = DarkGray
	}
	return t
}

func (t *Theme) base() Style {
	if t.rgb != nil {
		return Style{}.WithBg(rgb(t.rgb.background)).WithFg(rgb(t.rgb.foreground))
	}
	return Style{}.WithBg(Reset).WithFg(Reset)
}

func (t *Theme) muted() Color {
	if t.rgb != nil {
		return rgb(mix(t.rgb.foreground, t.rgb.background, 0.45))
	}
	return DarkGray
}

// panel is the style of the header, status line, and fold rows.
func (t *Theme) panel() Style {
	if t.rgb != nil {
		return Style{}.WithBg(rgb(mix(t.rgb.foreground, t.rgb.background, 0.12))).WithFg(rgb(t.rgb.foreground))
	}
	return Style{}.WithBg(Reset).WithFg(Reset)
}

// failed styles an error on the status line: white on red, bold.
func (t *Theme) failed() Style {
	return Style{}.WithBg(t.changeColor(true)).WithFg(White).Add(Bold)
}

// asking styles a question on the status line, which waits for a key: black on yellow, bold.
func (t *Theme) asking() Style {
	return Style{}.WithBg(Yellow).WithFg(Black).Add(Bold)
}

// fileTitle styles file names: bold, and yellow on the terminal palette.
func (t *Theme) fileTitle() Style {
	if t.rgb != nil {
		return t.panel().Add(Bold)
	}
	return t.panel().WithFg(Yellow).Add(Bold)
}

// sideRgb is red on the old side, green on the new side, whatever the change.
func (t *Theme) sideRgb(oldSide bool) highlight.Rgb {
	if oldSide {
		return t.ribbons.Delete
	}
	return t.ribbons.Insert
}

// movedColor colors moved lines: one color on both sides, so a move does not read as a
// removal and an addition.
func (t *Theme) movedColor() Color {
	if t.rgb == nil && t.tintBase == nil {
		return Magenta
	}
	return rgb(movedColor)
}

// seenTints are the tints for a repeat of an edit already read: half as strong.
func (t *Theme) seenTints(oldSide bool) *tintColors {
	if t.tintBase == nil {
		return nil
	}
	color := t.sideRgb(oldSide)
	return &tintColors{rgb(mix(color, *t.tintBase, rowTint/2)), rgb(mix(color, *t.tintBase, wordTint/2))}
}

func (t *Theme) movedTint() (Color, bool) {
	if t.tintBase == nil {
		return nil, false
	}
	return rgb(mix(movedColor, *t.tintBase, rowTint)), true
}

// changeColor is the color for changed line numbers and, without tints, changed text.
func (t *Theme) changeColor(oldSide bool) Color {
	if t.rgb == nil && t.tintBase == nil {
		if oldSide {
			return Red
		}
		return Green
	}
	return rgb(t.sideRgb(oldSide))
}

// tints are the row tint and stronger word tint for a changed line. Nil when the terminal did
// not report its background: then changed text is colored instead, like difftastic.
func (t *Theme) tints(oldSide bool) *tintColors {
	if t.tintBase == nil {
		return nil
	}
	color := t.sideRgb(oldSide)
	return &tintColors{rgb(mix(color, *t.tintBase, rowTint)), rgb(mix(color, *t.tintBase, wordTint))}
}

func (t *Theme) tokenStyle(row Style, paint highlight.Paint) Style {
	palette := [...]Color{Reset, Red, Green, Yellow, Blue, Magenta, Cyan}
	switch {
	case paint.Kind == highlight.PaintRgb:
		return row.WithFg(rgb(paint.Rgb))
	case paint.Kind == highlight.PaintAnsi && int(paint.Ansi) < len(palette):
		return row.WithFg(palette[paint.Ansi])
	case paint.Kind == highlight.PaintComment:
		return row.WithFg(t.comment).Add(Italic)
	}
	return row.WithFg(cmp.Or(t.base().Fg, Reset))
}

// wordUses is the word a click highlights, whole, on both sides; and how often it is on each
// side of the diff.
type wordUses struct {
	word     string
	old, new int
}

// pendingEdit is a file and line (zero-based) to open in the editor after this event.
type pendingEdit struct {
	path string
	line int
}

// sideRow is a side and a stream row.
type sideRow struct {
	oldSide bool
	row     int
}

// repeatList is the places of one repeated edit (`r`), and the selected row.
type repeatList struct {
	group, selected int
}

// clickedPlace is the last place clicked in the code: old side, file, line, and column.
type clickedPlace struct {
	oldSide            bool
	file, line, column int
}

// ageKey names a definition's lines: (revision, path, line). A struct, since a Go map key
// with a *string would compare pointers.
type ageKey struct {
	hasRevision bool
	revision    string
	path        string
	line        int
}

func newAgeKey(revision *string, path string, line int) ageKey {
	k := ageKey{path: path, line: line}
	if revision != nil {
		k.hasRevision, k.revision = true, *revision
	}
	return k
}

// ageResult is one answer of the background age lookups. Commit nil: no history.
type ageResult struct {
	key    ageKey
	commit *history.Commit
}

// blameResult is one answer of the background blame: the file's old name and its blame.
type blameResult struct {
	name  string
	blame history.Blame
}

// historyRow is one commit of the `B` list, and the lines it wrote.
type historyRow struct {
	commit history.Commit
	lines  string
}

// historyList is the `B` list and its selected row.
type historyList struct {
	rows     []historyRow
	selected int
}

// App is the whole state of the viewer. Optional fields are pointers (nil when not set),
// except where a comment says otherwise; optional channels are nil channels.
type App struct {
	// hscroll is the columns scrolled to the right, on both sides.
	hscroll int
	// maxWidth is the widest line in any file, in columns, to stop scrolling past all text.
	maxWidth int
	// codeWidth is the code columns on one side, from the last frame (for half-screen steps).
	codeWidth int
	files     []*FileState
	stream    *Stream
	position  int
	wholeFile bool
	// browse shows files with no changes: whole, on the new side alone.
	browse  bool
	context int
	// picker is the file list, with the selected row of the filtered list.
	picker *int
	// pickerFilter is what was typed in the file list.
	pickerFilter string
	theme        *Theme
	numberWidth  uint16
	// sides are the two sides from the last frame, to place mouse events.
	sides     [2]Rect
	selection *selection.Selection
	// dragging is true while the mouse button that started the selection is down.
	dragging bool
	// gutter: the selection was made on the line numbers: whole lines, which the keys of `v`
	// change.
	gutter bool
	// notice is a short message that replaces the key help until the next key.
	notice *string
	// noticeFailed: the notice is an error, drawn in red so it is seen.
	noticeFailed bool
	search       *search.Search
	// word is the word a click highlights, whole, on both sides; and how often it is on each
	// side of the diff (old, new).
	word *wordUses
	// bodyRows is the body rows from the last frame.
	bodyRows int
	panes    Panes
	// generation counts reloads, so the ribbon image is drawn again for new changes.
	generation int
	// opened is the folds opened with `z` or a click: new file name, first new line hidden.
	opened map[foldKey]bool
	// wrap: long lines wrap instead of scrolling sideways.
	wrap bool
	// copyMenu: `y` without a selection: the next key picks what to copy.
	copyMenu bool
	// explainMenu: after `E`, the next key picks pseudo code or a diagram.
	explainMenu bool
	// asked is the ids of the explain requests made in this ribbon whose files have not
	// opened yet.
	asked map[string]bool
	// pendingEdit is a file and line (zero-based) to open in the editor after this event.
	pendingEdit *pendingEdit
	// pickedChange is the change n/N moved to last, by index.
	pickedChange *int
	// scrollOff is the rows kept above jump targets and around the selection cursor.
	scrollOff  int
	keys       [][2]uv.Key
	layoutMode LayoutMode
	// unified: the unified layout is on screen (from layoutMode and the terminal width).
	unified bool
	// splitPanes is the panes to go back to when the split layout returns.
	splitPanes Panes
	// visual: a keyboard selection (`v`) is being made: j/k move its end.
	visual bool
	// visualAnchor is the line where the keyboard selection started: side and stream row.
	visualAnchor sideRow
	// notes is the notes from the notes file, then from --agent-context.
	notes     []notes.Note
	notesFile string
	agentFile *string
	// notesStamp is the times and sizes of both files when last read, to read them again when
	// they change.
	notesStamp string
	// noteWidth is the columns for the text of a note.
	noteWidth int
	// pickedNote is the note `}`/`{` or the list went to last.
	pickedNote *int
	// noteDraft is a note being typed.
	noteDraft *Draft
	// editorColumns is the text columns of the note editor, from the last frame.
	editorColumns int
	// gotoText: `:` was pressed: what has been typed after it, such as `42` or
	// `main.rs:40-52`.
	gotoText *string
	// moves are blocks of code moved from one place to another; empty with `moved = false`.
	moves []moves.Move
	// repeats are edits made in more than one place.
	repeats []repeats.Group
	// labelStart: notes before this index are real; the rest are labels ribbon adds (on
	// repeated edits).
	labelStart int
	// repeatList is `r`: the places of one repeated edit, and the selected row.
	repeatList *repeatList
	// reviewed is the hashes of the changes marked reviewed, from `.ribbon/reviewed.json`.
	reviewed     map[string]bool
	reviewedFile string
	oldRevision  *string
	// newRevision is the commit the new side comes from; nil for the working tree.
	newRevision *string
	highlighter *highlight.Highlighter
	// clicked is the last place clicked in the code: old side, file, line, and column.
	clicked *clickedPlace
	// definition is the definition box, when open.
	definition *DefinitionView
	// definitionBack is the boxes a click in the definition box went on from, for Backspace.
	definitionBack []*DefinitionView
	// definitionAges is the newest commit of each definition's lines, by (revision, path,
	// line); a nil value when there is no history. Filled from the background.
	definitionAges map[ageKey]*history.Commit
	ages           <-chan ageResult
	// screen is the screen, from the last frame, to size the definition box.
	screen     Rect
	recentDays uint64
	// blames is the blame results from the background, by the file's old name.
	blames       <-chan blameResult
	coverageFile *string
	top          string
	// tour is a guided tour from `.ribbon/tour.json`, and tourStop the stop on screen.
	tour     *tour.Tour
	tourFile string
	tourStop *int
	// coverageStale: the coverage file is older than a changed file: its marks may be wrong.
	coverageStale bool
	// coverageError is why the coverage file could not be read.
	coverageError *string
	// historyList is `B`: the commits that wrote the current change's removed lines, and the
	// selected row.
	historyList *historyList
	findMoves   bool
	// noteList is the list of notes, with its selected row.
	noteList    *int
	pullRequest *github.PullRequest
	// checks is the pull request's checks, such as "CI ✓ 9 passed".
	checks *string
	// review is a review being made with `P`.
	review   *ReviewDraft
	compared *string
	// watching, with --watch, and updated: when the changes were last read.
	watching bool
	updated  time.Time
	// agentPane is Claude's pane in Rex that requests are pasted into; nil until one is found.
	agentPane *rexpane.Pane
	// paneChoices is Claude's panes when the Rex session has more than one, until one is picked.
	paneChoices []rexpane.Pane
	// paneChoice is the open list of paneChoices.
	paneChoice *paneChoice
	// toSend is the ids of the requests waiting to be pasted: for a pick, or for Claude's
	// dialog to close.
	toSend []string
	// answering is the ids of the requests handed to Claude and not answered yet.
	answering map[string]bool
	// explainFailed gets the id of a pseudo code request the headless Claude failed to write.
	explainFailed chan string
	// help is the key list (`K`, `F1`): its first row on screen; helpFilter what was typed to
	// filter it.
	help       *int
	helpFilter string
	// helpHeight is the rows the key list can show, from the last frame.
	helpHeight int
	// job is slow work running in the background, shown with a spinner on the status line.
	job *Job
	// restartable: the diff can be read again, so `Ctrl-R` can restart.
	restartable bool
	// restoreTop is the line to put back at the top on the first frame after a restart.
	restoreTop *savedState
	// binary is the running executable and binaryTime when it was written; newBuild: it
	// changed since, so `Ctrl-R` would run a new build.
	binary     string
	binaryTime time.Time
	newBuild   bool
}

// Finish is what a background job does with its result, on the main goroutine.
type Finish func(app *App)

// Job is slow work (a lookup, a post to GitHub) that runs in a goroutine, so the screen stays
// live.
type Job struct {
	// label is what it does, such as "looking up Foo".
	label string
	// done gets the Finish, or is closed without one when the work panicked.
	done <-chan Finish
}

// spinner is one frame of a spinner, from the clock, so every spinner on screen turns
// together.
func spinner() rune {
	frames := []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}
	millis := max(time.Now().UnixMilli(), 0)
	return frames[millis/100%int64(len(frames))]
}

// ReviewDraft is `P`: the notes to post, then the verdict picked, then the summary typed.
type ReviewDraft struct {
	notes []int
	// verdict is nil until one is picked.
	verdict *github.Verdict
	summary string
}

// Draft is a note being typed: where it goes, and its text so far.
type Draft struct {
	path    string
	oldSide bool
	// rng is 1-based, inclusive.
	rng    [2]int
	anchor string
	text   textarea.TextArea
	// lineY is the screen row of the note's last line when typing started, to keep it in
	// sight. Nil when it was not on screen.
	lineY *uint16
	// question is a question to the session that wrote the code (`?`), not a note.
	question bool
	// followUp is the id of the question whose thread this draft goes on (`?` on a picked,
	// answered question); "" for a new note or question.
	followUp string
}

// DefinitionView is the definition box (`i`, or Ctrl-click or Alt-click on a word): where a
// name is defined.
type DefinitionView struct {
	name string
	// source is what was searched: "working tree" or a commit.
	source string
	// revision is the commit searched; nil for the working tree. A name clicked in the box is
	// looked up in the same one.
	revision *string
	// oldSide: the name was on the old side: Enter goes to the old side of a file in the diff.
	oldSide bool
	results []define.Definition
	current int
	// scroll is the first line shown of the current result.
	scroll int
	// tokens is the current result's lines, colored.
	tokens []highlight.Tokens
}

// definitionHeader is the rows above the code in the definition box: the title, and where
// the lines stand.
const definitionHeader uint16 = 2

// say sets the notice.
func (a *App) say(text string) { a.notice, a.noticeFailed = &text, false }

// fail sets the notice to an error.
func (a *App) fail(text string) { a.notice, a.noticeFailed = &text, true }
