package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"ribbon/internal/define"
	"ribbon/internal/edits"
	"ribbon/internal/highlight"
	"ribbon/internal/model"
	"ribbon/internal/notes"
	"ribbon/internal/ribbons"
	"ribbon/internal/search"
	selection "ribbon/internal/select"
	"ribbon/internal/status"
	"ribbon/internal/width"
)

// strWidth is the width of s in columns. Use it where a local variable hides package width.
func strWidth(s string) int { return width.String(s) }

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
func paintColumns(buf *Buffer, codeX, codeWidth, y uint16, hscroll, from, to int, paint func(*Cell)) {
	from = max(from-hscroll, 0)
	to = min(max(to-hscroll, 0), int(codeWidth))
	for x := from; x < to; x++ {
		if cell := buf.Cell(codeX+uint16(x), y); cell != nil {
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
	rows := app.stream.right
	if oldSide {
		rows = app.stream.left
	}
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
			buf.SetLine(codeX, y, LineStyled(label, style), codeWidth)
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
	fileIndex, index := r.A, r.B
	part := 0
	if r.Kind == RowWrap || r.Kind == RowOld {
		part = r.C
	}
	// The version this line is from: the side's own, or old in the unified column.
	oldSide := paneOldSide || r.Kind == RowOld
	// Wrapped rows show the next slice of the line; otherwise the sideways scroll.
	skip := app.hscroll
	if app.stream.wrap > 0 {
		skip = part * app.stream.wrap
	}
	file := app.files[fileIndex]
	m := file.diff.Model
	lines, tokens, changedAt, inline := m.New, file.newTokens, file.newChanged, m.NewInline
	movedAt, seenAt, reviewedAt := file.newMoved, file.newSeen, file.newReviewed
	if oldSide {
		lines, tokens, changedAt, inline = m.Old, file.oldTokens, file.oldChanged, m.OldInline
		movedAt, seenAt, reviewedAt = file.oldMoved, file.oldSeen, file.oldReviewed
	}
	changed := changedAt[index]
	moved := movedAt[index] >= 0
	// Moved lines take one tint, with no word marks: their words did not change.
	seen := seenAt[index] || reviewedAt[index]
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
		rowStyle = theme.base().WithBg(tints.row)
	}
	clearArea(buf, rowArea, rowStyle)
	var numberStyle Style
	switch {
	case moved:
		numberStyle = rowStyle.WithFg(theme.movedColor())
	case changed:
		numberStyle = rowStyle.WithFg(theme.changeColor(oldSide))
	default:
		numberStyle = rowStyle.WithFg(theme.muted())
	}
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
		buf.SetLine(numberX, y, LineStyled(number, numberStyle), numberWidth)
	}
	lineTokens := highlight.Tokens{{Paint: highlight.Plain, Text: lines[index]}}
	if index < len(tokens) {
		lineTokens = tokens[index]
	}
	var change *changeStyle
	if changed {
		color := theme.changeColor(oldSide)
		if moved {
			color = theme.movedColor()
		}
		change = &changeStyle{color: color, tints: tints,
			// A whole-line change, or a modified line without word matches, is all changed.
			wholeLine: moved || len(inline[index]) == 0}
	}
	var words []edits.Range
	if !moved {
		words = inline[index]
	}
	spans := skipColumns(styledTokens(lineTokens, words, rowStyle, change, theme), skip)
	buf.SetLine(codeX, y, LineFrom(spans...), codeWidth)
	line := lines[index]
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
			from, to := selection.LineWidth(line[:bytes.Start]), selection.LineWidth(line[:bytes.End])
			paintColumns(buf, codeX, codeWidth, y, skip, from, to, func(cell *Cell) {
				cell.SetBg(bg).SetFg(Black)
			})
		}
	}
	if app.word != nil {
		for _, bytes := range define.FindWord(line, app.word.word) {
			from, to := selection.LineWidth(line[:bytes.Start]), selection.LineWidth(line[:bytes.End])
			// A soft tint over what is under it, so the change colors still show.
			paintColumns(buf, codeX, codeWidth, y, skip, from, to, func(cell *Cell) {
				if theme.selection != nil {
					cell.SetBg(rgb(mix(clickedColor, underColor(cell, theme), clickedTint)))
				} else {
					cell.Modifier |= Underlined | Bold
				}
			})
		}
	}
	if from, to, ok := app.selectedColumns(paneOldSide, at); ok {
		// Selected text is lightened (or reversed), up to the end of the line.
		to = min(to, selection.LineWidth(line))
		paintColumns(buf, codeX, codeWidth, y, skip, from, to, func(cell *Cell) {
			if theme.selection != nil {
				cell.SetBg(rgb(mix(theme.selection.foreground, underColor(cell, theme), selectionTint)))
			} else {
				cell.Modifier |= Reversed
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
	var accent Color
	switch {
	case index >= app.labelStart:
		accent = theme.muted()
	case note.IsOpen():
		accent = Yellow
	case note.IsUndecided():
		accent = Cyan
	case note.Status == "done":
		accent = Green
	case note.Status == "dismissed":
		accent = theme.muted()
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
	picked := app.pickedNote != nil && *app.pickedNote == index
	bar := "▌ "
	if picked {
		bar = "█ "
	}
	w := satSub16(area.Width, codeX-area.X)
	spans := []Span{Styled(bar, panel.WithFg(accent)), Styled(text, style)}
	// An open question: say whether a Claude session is there to answer it.
	if kind == notes.Title && note.IsQuestion() && note.IsOpen() && index < app.labelStart {
		if app.answered(note) {
			spans = append(spans, Styled(fmt.Sprintf(" · %c Claude is answering", spinner()), panel.WithFg(Green)))
		} else {
			spans = append(spans, Styled(" · no Claude session is listening (ribbon wait)", panel.WithFg(theme.muted())))
		}
	}
	buf.SetLine(codeX, area.Y, LineFrom(spans...), w)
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
	spans := []Span{
		Raw(" "),
		Styled(fitPath(name, room), pathStyle),
		Raw(" "),
		Styled(counts, theme.panel().WithFg(theme.changeColor(oldSide))),
	}
	buf.SetLine(area.X, area.Y, LineFrom(spans...), area.Width)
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
			w := width.CharOr0(c)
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
			style := row.Patch(theme.tokenStyle(token.Paint))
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
func underColor(cell *Cell, theme *Theme) highlight.Rgb {
	if cell.Bg.Kind == ColorRgb {
		return highlight.Rgb{cell.Bg.R, cell.Bg.G, cell.Bg.B}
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
	background := Reset
	if base.Bg != nil {
		background = *base.Bg
	}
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
			if cell := buf.Cell(area.X+uint16(col), area.Y+uint16(row)); cell != nil {
				cell.SetChar('▀')
				cell.SetStyle(Style{}.WithFg(color(half.Top)).WithBg(color(half.Bottom)))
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

// clearArea blanks a rectangle: setting styles alone would keep the old characters.
func clearArea(buf *Buffer, area Rect, style Style) {
	for y := area.Y; y < area.Y+area.Height; y++ {
		for x := area.X; x < area.X+area.Width; x++ {
			if cell := buf.Cell(x, y); cell != nil {
				cell.SetChar(' ')
				cell.SetStyle(style)
			}
		}
	}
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
	case app.visual && app.notice == nil:
		lines := app.selectedLines()
		tourKeys := ""
		if app.tourStop != nil {
			tourKeys = "t/T tour  "
		}
		message = fmt.Sprintf(" VISUAL %d %s   %sj/k extend  o other end  J/K move  y copy  a note  ? ask  R reviewed  Y change  e edit  Esc cancel", lines, plural(lines, "line"), tourKeys)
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
		buf.SetLine(area.X, area.Y, LineStyled(message, style), area.Width)
		return
	}
	var spans []Span
	for _, s := range status.Fit(app.statusPieces(file, style), int(area.Width), style) {
		spans = append(spans, Styled(s.Content, s.Style))
	}
	buf.SetLine(area.X, area.Y, LineFrom(spans...), area.Width)
}

// cellPixels is the size of a cell in pixels, from the terminal, or 10x20 when unknown.
func cellPixels(columns, rows uint16) (uint16, uint16) {
	size, err := getWindowSize()
	if err == nil && size.Width > 0 && size.Height > 0 && columns > 0 && rows > 0 {
		return max(size.Width/columns, 1), max(size.Height/rows, 1)
	}
	return 10, 20
}

type piece = status.Piece[Style]
type statusSpan = status.Span[Style]

// statusPieces is the status line: where you are, data about the review, and the keys for
// this spot.
func (a *App) statusPieces(file int, style Style) []piece {
	theme := a.theme
	fg := Reset
	if b := theme.base(); b.Fg != nil {
		fg = *b.Fg
	}
	strong := style.WithFg(fg).Add(Bold)
	plain := func(text string) []statusSpan { return []statusSpan{status.Styled(text, style)} }
	orange := style.WithFg(Indexed(214))
	green := style.WithFg(theme.changeColor(false))
	red := style.WithFg(theme.changeColor(true))
	var pieces []piece

	// Where you are.
	mode := ""
	switch {
	case a.unified:
		mode = "UNIFIED"
	case a.panes == Both:
		mode = ""
	case a.panes == OldPane:
		mode = "OLD SIDE ONLY"
	default:
		mode = "NEW SIDE ONLY"
	}
	pieces = append(pieces, status.Left(9, []statusSpan{status.Styled(mode, strong)}))
	if file >= 0 && file < len(a.files) {
		state := a.files[file]
		spans := []statusSpan{status.Styled(fitPath(state.diff.NewName, 40), strong)}
		if len(a.files) > 1 {
			spans = append(spans, status.Styled(fmt.Sprintf(" %d/%d", file+1, len(a.files)), style))
		}
		pieces = append(pieces, status.Left(10, spans))
	}
	if len(a.stream.blocks) > 0 {
		pieces = append(pieces, status.Left(9, plain(fmt.Sprintf("change %d/%d", a.currentChange(), len(a.stream.blocks)))))
	}
	if f, line, ok := a.focus(); ok && f == file {
		pieces = append(pieces, status.Left(4, plain(fmt.Sprintf("line %d", line+1))))
	}
	if a.compared != nil {
		pieces = append(pieces, status.Left(5, plain(*a.compared)))
	}
	if selected := a.selectedLines(); selected > 0 {
		pieces = append(pieces, status.Left(8, plain(fmt.Sprintf("%d %s selected", selected, plural(selected, "line")))))
	}
	if w := a.word; w != nil {
		uses := func(n int) string { return fmt.Sprintf("%d %s", n, plural(n, "use")) }
		var text string
		if a.unified || w.old == w.new || w.old == 0 || w.new == 0 {
			text = fmt.Sprintf("%s: %s", w.word, uses(max(w.new, w.old)))
		} else {
			text = fmt.Sprintf("%s: %s old, %s new", w.word, uses(w.old), uses(w.new))
		}
		pieces = append(pieces, status.Left(8, []statusSpan{status.Styled(text, style.WithFg(rgb(clickedColor)))}))
	}

	// What needs you.
	real := a.notes[:a.labelStart]
	undecided, questions, open := 0, 0, 0
	for i := range real {
		n := &real[i]
		if n.IsUndecided() {
			undecided++
		}
		if n.IsQuestion() && n.IsOpen() {
			questions++
		}
		if n.IsOpen() && !n.IsQuestion() && !n.IsUndecided() {
			open++
		}
	}
	if undecided > 0 {
		pieces = append(pieces, status.Left(8, []statusSpan{status.Styled(fmt.Sprintf("%d %s to decide", undecided, plural(undecided, "finding")), orange)}))
	}
	if questions > 0 {
		pieces = append(pieces, status.Left(7, []statusSpan{status.Styled(fmt.Sprintf("%d %s waiting", questions, plural(questions, "question")), orange)}))
	}
	switch {
	case len(real) == 0:
	case open == 0:
		pieces = append(pieces, status.Left(7, plain(fmt.Sprintf("%d %s", len(real), plural(len(real), "note")))))
	default:
		pieces = append(pieces, status.Left(7, plain(fmt.Sprintf("%d open %s", open, plural(open, "note")))))
	}
	if a.claudeWaiting {
		pieces = append(pieces, status.Left(6, []statusSpan{status.Styled("● Claude listening", green)}))
	}
	if a.pullRequest != nil {
		pieces = append(pieces, status.Left(7, plain(fmt.Sprintf("PR #%d", a.pullRequest.Number))))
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
		pieces = append(pieces, status.Left(6, []statusSpan{status.Styled(checks, color)}))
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
		var text string
		if a.tourStop != nil {
			text = fmt.Sprintf("tour %d/%d", *a.tourStop+1, len(a.tour.Stops))
		} else {
			text = fmt.Sprintf("tour of %d stops", len(a.tour.Stops))
		}
		pieces = append(pieces, status.Left(5, plain(text)))
	}
	coverable, uncovered := 0, 0
	for _, f := range a.files {
		coverable += f.coverable
		for _, u := range f.newUncovered {
			if u {
				uncovered++
			}
		}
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
		pieces = append(pieces, status.Left(4, []statusSpan{status.Styled(fmt.Sprintf("%d%% tested%s", percent, stale), color)}))
	}
	added, removed := 0, 0
	for _, f := range a.files {
		added += f.added
		removed += f.removed
	}
	pieces = append(pieces, status.Left(3, []statusSpan{status.Styled(fmt.Sprintf("+%d", added), green), status.Styled(" ", style), status.Styled(fmt.Sprintf("−%d", removed), red)}))
	if a.watching {
		pieces = append(pieces, status.Left(4, plain("live, updated "+status.Ago(elapsedSeconds(a.updated)))))
	}
	if n := len(a.moves); n > 0 {
		pieces = append(pieces, status.Left(2, plain(fmt.Sprintf("%d %s", n, plural(n, "move")))))
	}
	if n := len(a.repeats); n > 0 {
		pieces = append(pieces, status.Left(2, plain(fmt.Sprintf("%d repeated %s", n, plural(n, "edit")))))
	}
	if a.hscroll > 0 {
		pieces = append(pieces, status.Left(1, plain(fmt.Sprintf("col %d", a.hscroll+1))))
	}

	// Keys for this spot, the most useful first; the key list always.
	keys := a.hereKeys()
	count := len(keys)
	for i, k := range keys {
		pieces = append(pieces, status.Right(uint8(5+min(count-i, 3)), []statusSpan{status.Styled(k[0], strong), status.Styled(" "+k[1], style)}))
	}
	pieces = append(pieces, status.Right(10, []statusSpan{status.Styled("K", strong), status.Styled(" keys", style)}))
	return pieces
}

// reviewedCount is how many blocks of all files are marked reviewed.
func (a *App) reviewedCount() int {
	done := 0
	for _, f := range a.files {
		for _, r := range f.blockReviewed {
			if r {
				done++
			}
		}
	}
	return done
}

// hereKeys is the keys that act on what is on screen now, most useful first.
func (a *App) hereKeys() [][2]string {
	var keys [][2]string
	if a.tourStop != nil {
		keys = append(keys, [2]string{"t", "next stop"}, [2]string{"T", "back"})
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
			isMoved := func(m int) bool { return m >= 0 }
			if slices.ContainsFunc(state.oldMoved[b.A0:b.A1], isMoved) || slices.ContainsFunc(state.newMoved[b.B0:b.B1], isMoved) {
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
	keys = append(keys, [2]string{"n", "next change"})
	// Keys that go to what the data on the left counts, from anywhere.
	hasKey := func(key string) bool {
		return slices.ContainsFunc(keys, func(k [2]string) bool { return k[0] == key })
	}
	hasU := hasKey("U")
	if !hasKey("F") && anyUndecided(a.notes[:a.labelStart]) {
		keys = append([][2]string{{"F", "next finding"}}, keys...)
	}
	if a.tourStop == nil && a.tour != nil && len(a.tour.Stops) > 0 {
		keys = append(keys, [2]string{"t", "tour"})
	}
	if !hasU && slices.ContainsFunc(a.files, func(f *FileState) bool { return slices.Contains(f.newUncovered, true) }) {
		keys = append(keys, [2]string{"U", "next untested"})
	}
	return keys
}
