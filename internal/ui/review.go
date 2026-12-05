package ui

import (
	"errors"
	"fmt"
	"time"

	"ribbon/internal/config"
	"ribbon/internal/github"
	"ribbon/internal/listen"
	"ribbon/internal/notes"
)

// Section "review": pull request reviews and posting, and commands from `ribbon send`.

// askToPost is `P`: start a review of the pull request, with the open notes as its comments.
func (a *App) askToPost() {
	if a.pullRequest == nil {
		a.say("P reviews a pull request: open one with ribbon pr NUMBER")
		return
	}
	var open []int
	for n := range a.notes {
		if a.notes[n].IsOpen() {
			open = append(open, n)
		}
	}
	a.review = &ReviewDraft{notes: open}
}

// verdicts are the keys that pick how a review ends.
var verdicts = map[rune]github.Verdict{'c': github.Comment, 'a': github.Approve, 'r': github.RequestChanges}

// applyReviewKey handles keys while making a review: c/a/r pick the verdict, then the summary
// is typed.
func (a *App) applyReviewKey(key KeyEvent) {
	if key.Kind == Release {
		return
	}
	review := a.review
	if review == nil {
		return
	}
	ctrl := key.ctrl()
	cancel := isCode(key, config.KeyEsc) || (ctrl && isChar(key, 'c'))
	switch {
	case review.verdict == nil:
		verdict, ok := verdicts[key.Code.Char]
		if !ok || key.Code.Kind != config.KeyChar || cancel {
			a.review = nil
			a.say("review canceled")
			return
		}
		review.verdict = &verdict
		// Plain keys while typing: the Kitty keyboard protocol can split composed characters.
		writeOut(keysOff)
	case cancel:
		a.review = nil
		a.say("review canceled")
		writeOut(keysOn)
	default:
		verdict := *review.verdict
		switch {
		case isCode(key, config.KeyEnter):
			a.review = nil
			writeOut(keysOn)
			a.post(review.notes, verdict, review.summary)
		case isCode(key, config.KeyBackspace):
			review.summary = dropLastRune(review.summary)
		case key.Code.Kind == config.KeyChar && !ctrl:
			review.summary += string(key.Code.Char)
		}
	}
}

// post posts notes as one review, then marks them "posted" so they are not posted again and
// are no longer tasks for Claude.
func (a *App) post(noteIndexes []int, verdict github.Verdict, summary string) {
	if a.pullRequest == nil {
		return
	}
	pr := *a.pullRequest
	var chosen []notes.Note
	for _, n := range noteIndexes {
		if n >= 0 && n < len(a.notes) {
			chosen = append(chosen, a.notes[n])
		}
	}
	a.startJob(fmt.Sprintf("posting the review to PR #%d", pr.Number), func() Finish {
		refs := make([]*notes.Note, len(chosen))
		for i := range chosen {
			refs[i] = &chosen[i]
		}
		var url string
		var count, elsewhereCount int
		lines, err := github.CommentableLines(&pr)
		if err == nil {
			comments, elsewhere := github.Review(refs, lines)
			count = len(comments)
			elsewhereCount = len(elsewhere)
			url, err = github.PostReview(&pr, verdict, summary, comments, elsewhere)
		}
		var ids []string
		for _, n := range chosen {
			if n.ID != "" {
				ids = append(ids, n.ID)
			}
		}
		return func(app *App) {
			if err != nil {
				app.say(err.Error())
				return
			}
			onLines, inText := count, elsewhereCount
			marked := app.markPosted(ids)
			text := ""
			if inText > 0 {
				text = fmt.Sprintf(", %d in the review text (lines not in the diff)", inText)
			}
			comments := fmt.Sprintf("%d %s", onLines, plural(onLines, "comment"))
			if marked == nil {
				app.say(fmt.Sprintf("posted the review (%s) with %s%s: %s", verdict.Name(), comments, text, url))
			} else {
				app.say(fmt.Sprintf("posted (%s), but could not mark the notes: %s", url, marked.Error()))
			}
		}
	})
}

// postNow is Ctrl-P while typing a note: post that note as a comment at once, not in a review.
func (a *App) postNow(note int) {
	if a.pullRequest == nil {
		return
	}
	pr := *a.pullRequest
	if note < 0 || note >= len(a.notes) {
		return
	}
	found := a.notes[note]
	a.startJob(fmt.Sprintf("posting the note to PR #%d", pr.Number), func() Finish {
		var url string
		lines, err := github.CommentableLines(&pr)
		if err == nil {
			comments, _ := github.Review([]*notes.Note{&found}, lines)
			if len(comments) == 0 {
				err = errors.New("note saved; its lines are not in the pull request's diff, so it can only go in the review text (P)")
			} else {
				url, err = github.PostComment(&pr, comments[0])
			}
		}
		var ids []string
		if found.ID != "" {
			ids = append(ids, found.ID)
		}
		return func(app *App) {
			if err != nil {
				app.say(err.Error())
				return
			}
			if marked := app.markPosted(ids); marked == nil {
				app.say(fmt.Sprintf("posted: %s", url))
			} else {
				app.say(fmt.Sprintf("posted (%s), but could not mark the note: %s", url, marked.Error()))
			}
		}
	})
}

// markPosted sets the status of the notes with these ids to "posted", then loads the notes
// again.
func (a *App) markPosted(ids []string) error {
	var marked error
	for _, id := range ids {
		if err := notes.SetStatus(a.notesFile, id, "posted"); err != nil {
			marked = err
			break
		}
	}
	a.loadNotes()
	a.rebuild(a.stream.wrap)
	return marked
}

// command runs a command from `ribbon send`. Reloading is left to the event loop.
func (a *App) command(c listen.Command) listen.Reply {
	switch c.Kind {
	case listen.Navigate:
		file, err := a.fileNamed(c.Path, c.OldSide)
		if err == nil {
			line := -1
			if c.Line != nil {
				line = *c.Line - 1
			}
			err = a.navigate(file, c.OldSide, line)
		}
		if err != nil {
			return listen.Error(err.Error())
		}
		return listen.Done
	case listen.Highlight:
		file, err := a.fileNamed(c.Path, c.OldSide)
		if err != nil {
			return listen.Error(err.Error())
		}
		// Open every fold the range crosses, up to a sane size.
		for line, n := c.Range[0]-1, 0; line < c.Range[1] && n < 2000; line, n = line+1, n+1 {
			a.reveal(file, c.OldSide, line)
		}
		if err := a.navigate(file, c.OldSide, c.Range[0]-1); err != nil {
			return listen.Error(err.Error())
		}
		a.mark = &Mark{path: a.files[file].diff.name(c.OldSide), oldSide: c.OldSide, rng: c.Range}
		return listen.Done
	case listen.Clear:
		a.mark = nil
		return listen.Done
	case listen.Note:
		// A note on a file that is not in the diff is kept, and shows when the file does.
		path := c.Path
		var anchor *string
		shown := false
		if file, err := a.fileNamed(c.Path, c.OldSide); err == nil {
			diff := &a.files[file].diff
			lines := diff.Model.New
			if c.OldSide {
				lines = diff.Model.Old
			}
			path = diff.name(c.OldSide)
			if i := c.Range[1] - 1; i >= 0 && i < len(lines) {
				s := lines[i]
				anchor = &s
			}
			shown = true
		}
		id := notes.NewID()
		note := notes.Note{
			ID:        id,
			Path:      path,
			OldSide:   c.OldSide,
			Range:     c.Range,
			Anchor:    anchor,
			Summary:   c.Summary,
			Rationale: c.Rationale,
			Author:    c.Author,
			Status:    c.Status,
			Editable:  true,
		}
		if err := notes.Add(a.notesFile, &note); err != nil {
			return listen.Error(err.Error())
		}
		a.loadNotes()
		a.rebuild(a.stream.wrap)
		// Ids are milliseconds: two notes in the same one would share an id.
		time.Sleep(2 * time.Millisecond)
		return listen.Ok(struct {
			ID     string `json:"id"`
			InDiff bool   `json:"in_diff"`
		}{id, shown})
	case listen.Status:
		type place struct {
			Path string `json:"path"`
			Line int    `json:"line"`
		}
		type mark struct {
			Path  string `json:"path"`
			Side  string `json:"side"`
			Range [2]int `json:"range"`
		}
		var status struct {
			File             *string `json:"file"`
			Focus            *place  `json:"focus"`
			Files            int     `json:"files"`
			Changes          int     `json:"changes"`
			OpenNotes        int     `json:"open_notes"`
			FindingsToDecide int     `json:"findings_to_decide"`
			Highlight        *mark   `json:"highlight"`
		}
		if file, line, ok := a.focus(); ok {
			status.Focus = &place{a.files[file].diff.NewName, line + 1}
		}
		if file := a.currentFile(); file >= 0 && file < len(a.files) {
			status.File = &a.files[file].diff.NewName
		}
		status.Files, status.Changes = len(a.files), len(a.stream.blocks)
		for i := range a.notes {
			if a.notes[i].IsOpen() {
				status.OpenNotes++
			}
			if a.notes[i].IsUndecided() {
				status.FindingsToDecide++
			}
		}
		if m := a.mark; m != nil {
			side := "new"
			if m.oldSide {
				side = "old"
			}
			status.Highlight = &mark{m.path, side, m.rng}
		}
		return listen.Ok(status)
	}
	return listen.Error("reload is handled by the event loop")
}
