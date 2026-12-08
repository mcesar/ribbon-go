package ui

import (
	"errors"
	"fmt"
	"slices"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/samber/lo/it"

	"ribbon/internal/github"
	"ribbon/internal/notes"
)

// Section "review": pull request reviews and posting.

// askToPost is `P`: start a review of the pull request, with the open notes as its comments.
func (a *App) askToPost() {
	if a.pullRequest == nil {
		a.say("P reviews a pull request: open one with ribbon pr NUMBER")
		return
	}
	open := slices.Collect(it.Filter(it.RangeFrom(0, len(a.notes)), func(n int) bool { return a.notes[n].IsOpen() }))
	a.review = &ReviewDraft{notes: open}
}

// verdicts are the keys that pick how a review ends.
var verdicts = map[rune]github.Verdict{'c': github.Comment, 'a': github.Approve, 'r': github.RequestChanges}

// applyReviewKey handles keys while making a review: c/a/r pick the verdict, then the summary
// is typed.
func (a *App) applyReviewKey(key uv.Key) {
	review := a.review
	if review == nil {
		return
	}
	ctrl := ctrl(key)
	cancel := key.Code == uv.KeyEscape || (ctrl && key.Code == 'c')
	switch {
	case review.verdict == nil:
		verdict, ok := verdicts[key.Code]
		if !ok || cancel {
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
		case key.Code == uv.KeyEnter:
			a.review = nil
			writeOut(keysOn)
			a.post(review.notes, verdict, review.summary)
		case key.Code == uv.KeyBackspace:
			review.summary = dropLastRune(review.summary)
		case key.Text != "":
			review.summary += key.Text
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
		ids := slices.Collect(it.FilterMap(slices.Values(chosen), func(n notes.Note) (string, bool) { return n.ID, n.ID != "" }))
		return func(app *App) {
			if err != nil {
				app.fail(err.Error())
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
				app.fail(fmt.Sprintf("posted (%s), but could not mark the notes: %s", url, marked.Error()))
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
				app.fail(err.Error())
				return
			}
			if marked := app.markPosted(ids); marked == nil {
				app.say(fmt.Sprintf("posted: %s", url))
			} else {
				app.fail(fmt.Sprintf("posted (%s), but could not mark the note: %s", url, marked.Error()))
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
