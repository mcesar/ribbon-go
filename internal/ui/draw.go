package ui

import (
	"cmp"
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/samber/lo/it"

	"ribbon/internal/define"
	"ribbon/internal/edits"
	"ribbon/internal/highlight"
	"ribbon/internal/model"
	"ribbon/internal/notes"
	"ribbon/internal/ribbons"
	"ribbon/internal/search"
	selection "ribbon/internal/select"
	"ribbon/internal/status"

	"github.com/clipperhouse/displaywidth"
)

// strWidth is the width of s in columns. Use it where a local variable hides package width.
func strWidth(s string) int { return displaywidth.String(s) }

// codeArea is where code starts on a side, and how many columns it has. Line numbers are on
// the right edge of the side, or on its left edge.
func codeArea(area Rect, numberWidth uint16, numbersRight bool) (uint16, uint16) {
	codeX := area.X + numberWidth + 1
	if numbersRight {
		codeX = area.X + 1
	}
	return codeX, satSub16(area.Width, numberWidth+1)
}

// paintColumns changes the cells of text columns from..to of a line drawn at codeX, after
// sideways scroll.
func paintColumns(buf *Buffer, codeX, codeWidth, y uint16, hscroll, from, to int, paint func(*uv.Cell)) {
	from = max(from-hscroll, 0)
	to = min(max(to-hscroll, 0), int(codeWidth))
	for x := from; x < to; x++ {
		if cell := cellAt(buf, codeX+uint16(x), y); cell != nil {
			paint(cell)
		}
	}
}

// padLeft pads s on the left to w columns.
func padLeft(s string, w int) string { return strings.Repeat(" ", max(w-strWidth(s), 0)) + s }

// padRight pads s on the right to w columns.
func padRight(s string, w int) string { return s + strings.Repeat(" ", max(w-strWidth(s), 0)) }

// plural is noun, with an "s" unless n is 1.
func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// drawSide draws one side. Line numbers sit next to the ribbon column: at the right edge of
// the old side, the left edge of the new. A side alone has them on the left.
func drawSide(buf *Buffer, area Rect, top int, app *App, oldSide bool) {
	// A side that is not on screen. In the unified layout its rows hold new lines, which
	// the old side's data can't index.
	if area.Width == 0 {
		return
	}
	theme := app.theme
	rows := app.stream.side(oldSide)
	numberWidth := app.numberWidth
	numbersRight := app.numbersRight(oldSide)
	codeX, codeWidth := codeArea(area, numberWidth, numbersRight)
	numberX := area.X
	if numbersRight {
		numberX = area.X + satSub16(area.Width, numberWidth)
	}

	shown := app.shownRows(oldSide, top, int(area.Height))
	for row := uint16(0); row < area.Height; row++ {
		y := area.Y + row
		rowArea := Rect{X: area.X, Y: y, Width: area.Width, Height: 1}
		at := -1
		if int(row) < len(shown) {
			at = shown[row]
		}
		if at < 0 || at >= len(rows) {
			clearArea(buf, rowArea, theme.base())
			continue
		}
		r := rows[at]
		switch r.Kind {
		case RowGap:
			clearArea(buf, rowArea, theme.base())
		case RowHeader:
			drawFileTitle(buf, rowArea, app, r.A, oldSide, app.isSelected(oldSide, at))
		case RowNote:
			drawNoteRow(buf, rowArea, codeX, app, r.A, r.B)
		case RowFold:
			style := theme.base().WithFg(theme.muted()).Add(Italic)
			clearArea(buf, rowArea, style)
			label := fmt.Sprintf("⋯ %d unchanged lines (z or click to show)", r.B)
			setLine(buf, codeX, y, LineStyled(label, style), codeWidth)
		default:
			drawLineRow(buf, rowArea, at, r, app, oldSide, codeX, codeWidth, numberX)
		}
	}
}

// drawLineRow draws a row of a source line (a Line, Wrap or Old row) on one side.
func drawLineRow(buf *Buffer, rowArea Rect, at int, r Row, app *App, paneOldSide bool, codeX, codeWidth, numberX uint16) {
	theme := app.theme
	numberWidth := app.numberWidth
	numbersRight := app.numbersRight(paneOldSide)
	y := rowArea.Y
	// Line rows have no part; wrap and old rows give theirs in C.
	fileIndex, index, part := r.A, r.B, r.C
	// The version this line is from: the side's own, or old in the unified column.
	oldSide := paneOldSide || r.Kind == RowOld
	// Wrapped rows show the next slice of the line; otherwise the sideways scroll.
	skip := app.hscroll
	if app.stream.wrap > 0 {
		skip = part * app.stream.wrap
	}
	file := app.files[fileIndex]
	m := file.diff.Model
	s := sideOf(oldSide)
	lines, tokens := file.diff.lines(oldSide), file.tokens[s]
	inline := [2][][]edits.Range{m.OldInline, m.NewInline}[s]
	changed := file.changed[s][index]
	moved := file.moved[s][index] >= 0
	// Moved lines take one tint, with no word marks: their words did not change.
	seen := file.seen[s][index] || file.reviewed[s][index]
	var tints *tintColors
	switch {
	case changed && moved:
		if tint, ok := theme.movedTint(); ok {
			tints = &tintColors{tint, tint}
		}
	case changed && seen:
		tints = theme.seenTints(oldSide)
	case changed:
		tints = theme.tints(oldSide)
	}
	rowStyle := theme.base()
	if tints != nil {
		rowStyle = rowStyle.WithBg(tints.row)
	}
	clearArea(buf, rowArea, rowStyle)
	numberColor := theme.muted()
	switch {
	case moved:
		numberColor = theme.movedColor()
	case changed:
		numberColor = theme.changeColor(oldSide)
	}
	numberStyle := rowStyle.WithFg(numberColor)
	var number string
	if numbersRight {
		number = padLeft(strconv.Itoa(index+1), int(numberWidth)-1) + " "
	} else {
		// In the unified column, changed lines start with - or +, as in a patch.
		sign := " "
		if app.unified && changed {
			sign = "+"
			if oldSide {
				sign = "-"
			}
		}
		number = sign + padRight(strconv.Itoa(index+1), int(numberWidth)-1)
	}
	// Lines marked with `ribbon send highlight` show their numbers in reverse cyan.
	marked := false
	if mk := app.mark; mk != nil {
		if mk.oldSide == oldSide {
			marked = file.diff.name(oldSide) == mk.path && mk.rng[0] <= index+1 && index+1 <= mk.rng[1]
		} else if app.unified && mk.oldSide && file.diff.OldName == mk.path {
			// The unified column shows unchanged old lines as their new lines.
			for old, n := mk.rng[0]-1, 0; old < mk.rng[1] && n < 2000; old, n = old+1, n+1 {
				if nl, ok := m.NewLineOutsideChanges(old); ok && nl == index {
					marked = true
					break
				}
			}
		}
	}
	// Changed lines no test ran: their numbers on orange.
	uncovered := !oldSide && index < len(file.newUncovered) && file.newUncovered[index]
	switch {
	case marked:
		numberStyle = numberStyle.WithBg(Cyan).WithFg(Black).Add(Bold)
	case uncovered:
		numberStyle = numberStyle.WithBg(Indexed(214)).WithFg(Black)
	}
	if part == 0 || marked || uncovered {
		if part != 0 {
			number = strings.Repeat(" ", int(numberWidth))
		}
		setLine(buf, numberX, y, LineStyled(number, numberStyle), numberWidth)
	}
	lineTokens := highlight.Tokens{{Paint: highlight.Plain, Text: lines[index]}}
	if index < len(tokens) {
		lineTokens = tokens[index]
	}
	var words []edits.Range
	if !moved {
		words = inline[index]
	}
	var change *changeStyle
	if changed {
		// A whole-line change, or a modified line without word matches, is all changed.
		change = &changeStyle{color: numberColor, tints: tints, wholeLine: len(words) == 0}
	}
	spans := skipColumns(styledTokens(lineTokens, words, rowStyle, change, theme), skip)
	setLine(buf, codeX, y, spans, codeWidth)
	// The tour stop's lines: the left side of its yellow frame, in the gutter.
	if codeX > rowArea.X && app.inTourStop(file.diff.name(oldSide), oldSide, index) {
		setLine(buf, codeX-1, y, []Span{Styled("┃", rowStyle.WithFg(tourColor))}, 1)
	}
	line := lines[index]
	paint := func(from, to int, paint func(*uv.Cell)) {
		paintColumns(buf, codeX, codeWidth, y, skip, from, to, paint)
	}
	paintBytes := func(b edits.Range, p func(*uv.Cell)) {
		paint(selection.LineWidth(line[:b.Start]), selection.LineWidth(line[:b.End]), p)
	}
	if found := app.search; found != nil {
		var current *search.Match
		if found.Current < len(found.Matches) {
			current = &found.Matches[found.Current]
		}
		for _, bytes := range search.FindAll(line, found.Query) {
			isCurrent := current != nil && current.OldSide == paneOldSide && current.Row == at-part && current.Bytes == bytes
			// Yellow like most editors; the current match is orange.
			bg := Yellow
			if isCurrent {
				bg = Indexed(208)
			}
			paintBytes(bytes, func(cell *uv.Cell) { cell.Style.Bg, cell.Style.Fg = bg, Black })
		}
	}
	if app.word != nil {
		for _, bytes := range define.FindWord(line, app.word.word) {
			// A soft tint over what is under it, so the change colors still show.
			paintBytes(bytes, func(cell *uv.Cell) {
				if theme.selection != nil {
					cell.Style.Bg = rgb(mix(clickedColor, underColor(cell, theme), clickedTint))
				} else {
					cell.Style.Underline = uv.UnderlineSingle
					cell.Style.Attrs |= Bold
				}
			})
		}
	}
	if from, to, ok := app.selectedColumns(paneOldSide, at); ok {
		// Selected text is lightened (or reversed), up to the end of the line.
		paint(from, min(to, selection.LineWidth(line)), func(cell *uv.Cell) {
			if theme.selection != nil {
				cell.Style.Bg = rgb(mix(theme.selection.foreground, underColor(cell, theme), selectionTint))
			} else {
				cell.Style.Attrs |= Reversed
			}
		})
	}
}

// drawNoteRow draws one row of a note: a colored bar, then the note's title, text,
// reasoning, or reply.
func drawNoteRow(buf *Buffer, area Rect, codeX uint16, app *App, index, part int) {
	theme := app.theme
	note := &app.notes[index]
	panel := theme.panel()
	clearArea(buf, area, panel)
	// Open notes from the person are yellow, done ones green, and notes from agents magenta.
	// Findings from a code review that wait for a decision are cyan, dismissed ones grey.
	if note.Kind == notes.KindTour || note.Kind == notes.KindTourTop {
		drawTourRow(buf, area, codeX, app, note, part)
		return
	}
	var accent Color
	switch {
	case index >= app.labelStart || note.Status == "dismissed":
		accent = theme.muted()
	case note.IsOpen():
		accent = Yellow
	case note.IsUndecided():
		accent = Cyan
	case note.Status == "done":
		accent = Green
	case note.Status == "posted":
		accent = Blue
	default:
		accent = Magenta
	}
	rows := notes.Rows(note, app.noteWidth)
	if part >= len(rows) {
		return
	}
	kind, text := rows[part].Part, rows[part].Text
	var style Style
	switch kind {
	case notes.Title:
		style = panel.WithFg(accent).Add(Bold)
	case notes.Summary:
		style = panel
	case notes.Rationale:
		style = panel.WithFg(theme.muted()).Add(Italic)
	default:
		style = panel.WithFg(Green)
	}
	bar := "▌ "
	if app.pickedNote != nil && *app.pickedNote == index {
		bar = "█ "
	}
	spans := []Span{Styled(bar, panel.WithFg(accent)), Styled(text, style)}
	// An open question: say whether a Claude session is there to answer it.
	if kind == notes.Title && note.IsAsk() && note.IsOpen() && index < app.labelStart {
		if app.answered(note) {
			spans = append(spans, Styled(fmt.Sprintf(" · %c Claude is answering", spinner()), panel.WithFg(Green)))
		} else {
			spans = append(spans, Styled(" · no Claude session is listening (ribbon wait)", panel.WithFg(theme.muted())))
		}
	}
	setLine(buf, codeX, area.Y, spans, satSub16(area.Width, codeX-area.X))
}

// tourColor frames the tour stop on screen.
var tourColor = Yellow

// drawTourRow draws a row of the tour stop's frame: the line above its lines, a row of its
// text with the frame's left side in the gutter, or the line under the text.
func drawTourRow(buf *Buffer, area Rect, codeX uint16, app *App, note *notes.Note, part int) {
	theme := app.theme
	panel := theme.panel()
	rows := notes.Rows(note, app.noteWidth)
	if part >= len(rows) {
		return
	}
	gutter := codeX - min(codeX-area.X, 1)
	width := satSub16(area.Width, gutter-area.X)
	kind, text := rows[part].Part, rows[part].Text
	if kind == notes.Border {
		clearArea(buf, area, theme.base())
		corner := "┏"
		if note.Kind == notes.KindTour {
			corner = "┗"
		}
		setLine(buf, gutter, area.Y, []Span{Styled(corner+strings.Repeat("━", int(width)), theme.base().WithFg(tourColor))}, width)
		return
	}
	clearArea(buf, area, panel)
	style := panel
	switch kind {
	case notes.Title:
		style = panel.WithFg(tourColor).Add(Bold)
	case notes.Rationale:
		style = panel.WithFg(theme.muted()).Add(Italic)
	}
	setLine(buf, gutter, area.Y, []Span{Styled("┃ ", panel.WithFg(tourColor)), Styled(text, style)}, width)
}

// drawFileTitle draws one side of a file's title row: its path and its line count on that
// side. A selected title shows its path reversed; copying it copies the whole path.
func drawFileTitle(buf *Buffer, area Rect, app *App, index int, oldSide bool, selected bool) {
	theme := app.theme
	file := app.files[index]
	clearArea(buf, area, theme.panel())
	name := file.diff.name(oldSide)
	var counts string
	switch {
	case app.browse:
	case app.unified:
		counts = fmt.Sprintf("-%d +%d", file.removed, file.added)
	case oldSide:
		counts = fmt.Sprintf("-%d", file.removed)
	default:
		counts = fmt.Sprintf("+%d", file.added)
	}
	room := int(satSub16(area.Width, uint16(len(counts))+3))
	pathStyle := theme.fileTitle()
	if selected {
		pathStyle = theme.fileTitle().Add(Reversed)
	}
	setLine(buf, area.X+1, area.Y, Line{
		Styled(fitPath(name, room), pathStyle), Styled(" ", theme.panel()),
		Styled(counts, theme.panel().WithFg(theme.changeColor(oldSide))),
	}, satSub16(area.Width, 1))
}

// skipColumns drops the first `columns` terminal columns of a styled line, for horizontal
// scrolling.
func skipColumns(spans []Span, columns int) []Span {
	if columns == 0 {
		return spans
	}
	left := columns
	var kept []Span
	for _, span := range spans {
		if left == 0 {
			kept = append(kept, span)
			continue
		}
		var text strings.Builder
		for _, c := range span.Content {
			w := displaywidth.Rune(c)
			switch {
			case left == 0:
				text.WriteRune(c)
			case w > left:
				// A wide character cut in half: keep its place with spaces.
				text.WriteString(strings.Repeat(" ", w-left))
				left = 0
			default:
				left -= w
			}
		}
		if text.Len() > 0 {
			kept = append(kept, Styled(text.String(), span.Style))
		}
	}
	return kept
}

// changeStyle is how changed text on a changed line is drawn.
type changeStyle struct {
	color Color
	// tints, when known, give a stronger background for changed words. Without them, color the
	// text instead.
	tints     *tintColors
	wholeLine bool
}

// styledTokens splits syntax tokens at word-change boundaries, styles them, and expands tabs.
func styledTokens(tokens highlight.Tokens, changed []edits.Range, row Style, change *changeStyle, theme *Theme) []Span {
	var spans []Span
	offset := 0
	for _, token := range tokens {
		text := token.Text
		start := offset
		offset += len(text)
		cuts := []int{0, len(text)}
		for _, r := range changed {
			for _, edge := range []int{r.Start, r.End} {
				if edge > start && edge < offset && utf8.RuneStart(text[edge-start]) {
					cuts = append(cuts, edge-start)
				}
			}
		}
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
		for i := 0; i+1 < len(cuts); i++ {
			piece := text[cuts[i]:cuts[i+1]]
			if piece == "" {
				continue
			}
			absolute := start + cuts[i]
			inWord := slices.ContainsFunc(changed, func(r edits.Range) bool { return r.Start <= absolute && absolute < r.End })
			style := theme.tokenStyle(row, token.Paint)
			if change != nil {
				switch {
				case change.tints != nil && inWord:
					// Keep syntax colors; mark changed words with a stronger tint.
					style = style.WithBg(change.tints.strong)
				case change.tints != nil:
				case change.wholeLine || inWord:
					// No tints available: changed text takes the side's color.
					style = style.WithFg(change.color)
				}
			}
			spans = append(spans, Styled(strings.ReplaceAll(piece, "\t", tab), style))
		}
	}
	return spans
}

// underColor is the RGB color under a tint: the cell's background, or the selection's.
func underColor(cell *uv.Cell, theme *Theme) highlight.Rgb {
	if c, ok := cell.Style.Bg.(color.RGBA); ok {
		return highlight.Rgb{c.R, c.G, c.B}
	}
	return theme.selection.background
}

// drawRibbons draws the ribbon column. Kitty mode leaves blank cells under the image; block
// mode draws the ribbons itself.
func drawRibbons(buf *Buffer, area Rect, blocks []model.Block, emphasis []ribbons.Emphasis, view ribbons.View, graphics Graphics, theme *Theme) {
	base := theme.base()
	clearArea(buf, area, base)
	if graphics == Kitty {
		return
	}
	background := cmp.Or(base.Bg, Reset)
	color := func(c *highlight.Rgb) Color {
		if c == nil {
			return background
		}
		return rgb(*c)
	}
	cells := ribbons.HalfBlocks(blocks, emphasis, view, &theme.ribbons)
	for row, line := range cells {
		for col, half := range line {
			if half.Top == nil && half.Bottom == nil {
				continue
			}
			if cell := cellAt(buf, area.X+uint16(col), area.Y+uint16(row)); cell != nil {
				put(cell, "▀", Style{}.WithFg(color(half.Top)).WithBg(color(half.Bottom)))
			}
		}
	}
}

// fitPath shortens a path from the left so its file name stays visible.
func fitPath(path string, w int) string {
	count := utf8.RuneCountInString(path)
	if count <= w || w < 2 {
		return path
	}
	runes := []rune(path)
	return "…" + string(runes[count-(w-1):])
}

// clearArea blanks a rectangle in style.
func clearArea(buf *Buffer, area Rect, style Style) {
	blank := uv.Cell{Content: " ", Width: 1}
	style.apply(&blank)
	buf.FillArea(&blank, area.uv())
}

func drawStatus(buf *Buffer, area Rect, app *App, file int) {
	style := app.theme.panel().WithFg(app.theme.muted())
	clearArea(buf, area, style)
	// Modes that take the line: what was typed, and the keys that work in them.
	message := ""
	switch {
	case app.review != nil:
		if pr := app.pullRequest; pr != nil {
			review := app.review
			var noteText string
			switch len(review.notes) {
			case 0:
				noteText = "no notes"
			case 1:
				noteText = "1 note as a comment"
			default:
				noteText = fmt.Sprintf("%d notes as comments", len(review.notes))
			}
			if review.verdict == nil {
				message = fmt.Sprintf(" review PR #%d (%s) with %s:   c comment  a approve  r request changes   Esc cancel", pr.Number, pr.Repo, noteText)
			} else {
				message = fmt.Sprintf(" %s · summary (optional): %s█   Enter post  Esc cancel", review.verdict.Name(), review.summary)
			}
		}
	case app.explainMenu:
		message = " explain with:  p pseudo code  d diagram   Esc cancel"
	case app.visual && app.notice == nil:
		lines := app.selectedLines()
		tourKeys := ""
		if app.tourStop != nil {
			tourKeys = "t/T tour  "
		}
		changeKeys := "R reviewed  Y change  "
		if app.browse {
			changeKeys = ""
		}
		message = fmt.Sprintf(" VISUAL %d %s   %sj/k extend  o other end  J/K move  y copy  a note  ? ask  E explain  %se edit  Esc cancel", lines, plural(lines, "line"), tourKeys, changeKeys)
	case app.copyMenu:
		message = " copy:  p path  a absolute path  f file name  l path:line  c change   Esc cancel"
	case app.noteDraft != nil:
		message = " typing a note"
	case app.gotoText != nil:
		message = fmt.Sprintf(" :%s█   line: 42  lines: 40-52  old side: o42  other file: main.rs:42   Enter go  Esc cancel", *app.gotoText)
	case app.job != nil:
		message = fmt.Sprintf(" %c %s…   Esc stop waiting", spinner(), app.job.label)
	case app.notice != nil:
		message = " " + *app.notice
	case app.search != nil && app.search.Editing:
		message = fmt.Sprintf(" /%s█   %d matches   Enter done  Esc cancel", app.search.Query, len(app.search.Matches))
	case app.search != nil:
		found := app.search
		message = fmt.Sprintf(" match %d/%d   /%s   n/N next/previous  Esc clear search  K keys", found.Current+1, len(found.Matches), found.Query)
	}
	if message != "" {
		setLine(buf, area.X, area.Y, LineStyled(message, style), area.Width)
		return
	}
	fitted := status.Fit(app.statusPieces(file, style), int(area.Width), style)
	spans := slices.Collect(it.Map(slices.Values(fitted), func(s statusSpan) Span { return Styled(s.Content, s.Style) }))
	setLine(buf, area.X, area.Y, spans, area.Width)
}

// cellPixels is the size of a cell in pixels, from the terminal, or 10x20 when unknown.
func cellPixels(columns, rows uint16) (uint16, uint16) {
	size, err := windowSize()
	if err == nil && size.Xpixel > 0 && size.Ypixel > 0 && columns > 0 && rows > 0 {
		return max(size.Xpixel/columns, 1), max(size.Ypixel/rows, 1)
	}
	return 10, 20
}

type piece = status.Piece[Style]
type statusSpan = status.Span[Style]

// statusPieces is the status line: where you are, data about the review, and the keys for
// this spot.
func (a *App) statusPieces(file int, style Style) []piece {
	theme := a.theme
	strong := style.WithFg(theme.base().Fg).Add(Bold)
	orange := style.WithFg(Indexed(214))
	green := style.WithFg(theme.changeColor(false))
	red := style.WithFg(theme.changeColor(true))
	var pieces []piece
	add := func(priority uint8, st Style, text string) {
		pieces = append(pieces, status.Left(priority, []statusSpan{status.Styled(text, st)}))
	}

	// Where you are.
	var mode string
	switch {
	case a.browse:
	case a.unified:
		mode = "UNIFIED"
	case a.panes == OldPane:
		mode = "OLD SIDE ONLY"
	case a.panes == NewPane:
		mode = "NEW SIDE ONLY"
	}
	add(9, strong, mode)
	if file >= 0 && file < len(a.files) {
		state := a.files[file]
		spans := []statusSpan{status.Styled(fitPath(state.diff.NewName, 40), strong)}
		if len(a.files) > 1 {
			spans = append(spans, status.Styled(fmt.Sprintf(" %d/%d", file+1, len(a.files)), style))
		}
		pieces = append(pieces, status.Left(10, spans))
	}
	if len(a.stream.blocks) > 0 {
		add(9, style, fmt.Sprintf("change %d/%d", a.currentChange(), len(a.stream.blocks)))
	}
	if f, line, ok := a.focus(); ok && f == file {
		add(4, style, fmt.Sprintf("line %d", line+1))
	}
	if a.compared != nil {
		add(5, style, *a.compared)
	}
	if selected := a.selectedLines(); selected > 0 {
		add(8, style, fmt.Sprintf("%d %s selected", selected, plural(selected, "line")))
	}
	if w := a.word; w != nil {
		uses := func(n int) string { return fmt.Sprintf("%d %s", n, plural(n, "use")) }
		var text string
		if a.unified || w.old == w.new || w.old == 0 || w.new == 0 {
			text = fmt.Sprintf("%s: %s", w.word, uses(max(w.new, w.old)))
		} else {
			text = fmt.Sprintf("%s: %s old, %s new", w.word, uses(w.old), uses(w.new))
		}
		add(8, style.WithFg(rgb(clickedColor)), text)
	}

	// What needs you. A note is open or undecided, never both.
	real := a.notes[:a.labelStart]
	undecided, questions, open := 0, 0, 0
	for i := range real {
		switch n := &real[i]; {
		case n.IsUndecided():
			undecided++
		case n.IsOpen() && n.IsAsk():
			questions++
		case n.IsOpen():
			open++
		}
	}
	if undecided > 0 {
		add(8, orange, fmt.Sprintf("%d %s to decide", undecided, plural(undecided, "finding")))
	}
	if questions > 0 {
		add(7, orange, fmt.Sprintf("%d %s waiting", questions, plural(questions, "question")))
	}
	switch {
	case len(real) == 0:
	case open == 0:
		add(7, style, fmt.Sprintf("%d %s", len(real), plural(len(real), "note")))
	default:
		add(7, style, fmt.Sprintf("%d open %s", open, plural(open, "note")))
	}
	if a.claudeWaiting {
		add(6, green, "● Claude listening")
	}
	if a.newBuild {
		add(8, orange, "new build: Ctrl-R restarts")
	}
	if a.pullRequest != nil {
		add(7, style, fmt.Sprintf("PR #%d", a.pullRequest.Number))
	}
	if a.checks != nil {
		checks := *a.checks
		color := style
		switch {
		case strings.ContainsRune(checks, '✗') || strings.Contains(checks, "fail"):
			color = red
		case strings.ContainsRune(checks, '✓'):
			color = green
		}
		add(6, color, checks)
	}

	// Progress and data.
	if total := len(a.stream.blocks); total > 0 {
		done := a.reviewedCount()
		color := style
		if done == total {
			color = green
		}
		pieces = append(pieces, status.Left(6, []statusSpan{status.Styled(status.Bar(done, total, 6), color), status.Styled(fmt.Sprintf(" %d/%d reviewed", done, total), style)}))
	}
	if a.tour != nil && len(a.tour.Stops) > 0 {
		text := fmt.Sprintf("tour of %d stops", len(a.tour.Stops))
		if a.tourStop != nil {
			text = fmt.Sprintf("tour %d/%d", *a.tourStop+1, len(a.tour.Stops))
		}
		add(5, style, text)
	}
	coverable, uncovered, added, removed := 0, 0, 0, 0
	for _, f := range a.files {
		coverable += f.coverable
		added += f.added
		removed += f.removed
		uncovered += it.Count(slices.Values(f.newUncovered), true)
	}
	if coverable > 0 {
		percent := (coverable - uncovered) * 100 / coverable
		stale := ""
		if a.coverageStale {
			stale = " (coverage older than the changes)"
		}
		color := green
		if uncovered > 0 {
			color = orange
		}
		add(4, color, fmt.Sprintf("%d%% tested%s", percent, stale))
	}
	if !a.browse {
		pieces = append(pieces, status.Left(3, []statusSpan{status.Styled(fmt.Sprintf("+%d", added), green), status.Styled(" ", style), status.Styled(fmt.Sprintf("−%d", removed), red)}))
	}
	if a.watching {
		add(4, style, "live, updated "+status.Ago(elapsedSeconds(a.updated)))
	}
	if n := len(a.moves); n > 0 {
		add(2, style, fmt.Sprintf("%d %s", n, plural(n, "move")))
	}
	if n := len(a.repeats); n > 0 {
		add(2, style, fmt.Sprintf("%d repeated %s", n, plural(n, "edit")))
	}
	if a.hscroll > 0 {
		add(1, style, fmt.Sprintf("col %d", a.hscroll+1))
	}

	// Keys for this spot, the most useful first; the key list always.
	keys := a.hereKeys()
	for i, k := range keys {
		pieces = append(pieces, status.Right(uint8(5+min(len(keys)-i, 3)), []statusSpan{status.Styled(k[0], strong), status.Styled(" "+k[1], style)}))
	}
	pieces = append(pieces, status.Right(10, []statusSpan{status.Styled("K", strong), status.Styled(" keys", style)}))
	return pieces
}

// reviewedCount is how many blocks of all files are marked reviewed.
func (a *App) reviewedCount() int {
	return it.SumBy(slices.Values(a.files), func(f *FileState) int { return it.Count(slices.Values(f.blockReviewed), true) })
}

// hereKeys is the keys that act on what is on screen now, most useful first.
func (a *App) hereKeys() [][2]string {
	var keys [][2]string
	if a.tourStop != nil {
		keys = append(keys, [2]string{"t", "next stop"}, [2]string{"T", "back"}, [2]string{"a ? E", "on this stop"})
	}
	picked := -1
	if a.pickedNote != nil && *a.pickedNote < len(a.notes) && a.noteOnScreen(*a.pickedNote) {
		picked = *a.pickedNote
	}
	switch {
	case picked >= 0 && a.notes[picked].IsUndecided():
		keys = append(keys, [2]string{"F", "fix"}, [2]string{"D", "dismiss"}, [2]string{"}", "next note"})
	case picked >= 0:
		keys = append(keys, [2]string{"}/{", "notes"}, [2]string{"x", "delete"})
	}
	if a.selection != nil {
		return append(keys, [2]string{"a", "note"}, [2]string{"?", "ask"}, [2]string{"y", "copy"}, [2]string{"Esc", "clear"})
	}
	if c := a.currentChange(); c > 0 {
		if file, block, ok := a.changeAt(c - 1); ok {
			state := a.files[file]
			b := state.diff.Model.Blocks[block]
			if state.blockMoved(b) {
				keys = append(keys, [2]string{"m", "other end"})
			}
			if state.blockRepeat[block] != nil {
				keys = append(keys, [2]string{"r", "every place"})
			}
			if slices.Contains(state.newUncovered[b.B0:b.B1], true) {
				keys = append(keys, [2]string{"U", "untested"})
			}
			if b.A0 < b.A1 && a.oldRevision != nil && (state.blockRecent[block] || len(keys) < 3) {
				keys = append(keys, [2]string{"B", "who wrote it"})
			}
			mark := "reviewed"
			if state.blockReviewed[block] {
				mark = "unmark"
			}
			keys = append(keys, [2]string{"R", mark})
		}
	}
	if picked < 0 {
		keys = append(keys, [2]string{"a", "note"})
	}
	if a.browse {
		keys = append(keys, [2]string{"]", "next file"}, [2]string{"f", "files"})
	} else {
		keys = append(keys, [2]string{"n", "next change"})
	}
	// Keys that go to what the data on the left counts, from anywhere.
	hasKey := func(key string) bool {
		return slices.ContainsFunc(keys, func(k [2]string) bool { return k[0] == key })
	}
	if !hasKey("F") && anyUndecided(a.notes[:a.labelStart]) {
		keys = append([][2]string{{"F", "next finding"}}, keys...)
	}
	if a.tourStop == nil && a.tour != nil && len(a.tour.Stops) > 0 {
		keys = append(keys, [2]string{"t", "tour"})
	}
	if !hasKey("U") && slices.ContainsFunc(a.files, func(f *FileState) bool { return slices.Contains(f.newUncovered, true) }) {
		keys = append(keys, [2]string{"U", "next untested"})
	}
	return keys
}
