---
name: ribbon-notes
description: Act on the notes a person left on a diff in ribbon (the side-by-side terminal diff viewer), explain your own code changes with notes they see beside the code, show code-review findings in ribbon, and move the person's ribbon view with `rex send`. Use when the user says they left notes, comments, or review remarks in ribbon, mentions .ribbon/notes.json, asks you to explain your changes in ribbon, asks you to show something in ribbon, runs a code review in a repository that has a .ribbon folder, or when you change code in such a repository.
---

# Notes in ribbon

ribbon shows a git diff side by side. The person can select lines and press `a` to leave a
note for you. Notes are kept in `.ribbon/notes.json` at the top of the repository. ribbon
reads the file again every second, so your changes to it show at once.

## The file

```json
{
  "version": 1,
  "files": [
    {
      "path": "src/search.ts",
      "annotations": [
        {
          "id": "n1764000000000",
          "newRange": [12, 14],
          "anchor": "  return results;",
          "summary": "Sort the results before the slice.",
          "author": "you",
          "status": "open"
        }
      ]
    }
  ]
}
```

- `path` is relative to the top of the repository.
- `newRange` is `[first, last]`, 1-based and inclusive, in the new version of the file (the
  working tree, for an uncommitted diff). `oldRange` instead means lines of the old version:
  usually lines the change removed.
- `anchor` is the text of the last line of the range when the note was written. Line numbers
  move when code is edited: when they no longer match, find the line by its anchor text (the
  copy nearest to the range).
- `summary` is the note. `author` is `"you"` for the person's notes.
- `status` is `"open"` or `"done"`. A missing status means open. `"posted"` means the person
  posted the note to a pull request on GitHub (`P` in `ribbon pr`): it is not a task for you.

## Act on the open notes

1. Read `.ribbon/notes.json`. The open notes are the ones with `author` `"you"` and a status
   that is `"open"` or missing, and the findings (`author` `"review"`) with status `"open"`:
   the person chose to fix those.
2. For each open note, read the code at its range, then do what it asks. A question needs an
   answer, not a code change.
3. Then update that note:
   - set `"status": "done"`, and
   - add `"reply"`: one or two sentences that say what you changed, or the answer.

   If you can't do what the note asks, or the person must decide, keep the status `"open"`
   and write the question in `"reply"`.
4. Change only `status` and `reply`. Do not remove notes. Do not change `id`, the ranges,
   `anchor`, `summary`, or `author`, and keep fields you don't know.
5. Keep the file valid JSON. Read it again just before you write it, because the person can
   add notes while you work, and change only the notes you handled. ribbon refuses to
   overwrite a file it can't parse, so a broken file stops the person from adding notes.

Then tell the person how many notes you handled. In ribbon each one shows `done` with your
reply. With `ribbon --watch`, the diff also shows your code changes at once; without it, they
show after the person opens and closes the editor with `e`, or opens ribbon again.

## Explain your own changes

In a repository with a `.ribbon` folder, the person reads your changes in ribbon. Whenever you
change code there, for a note or for any other request, add one note of your own for each
change, so they see why beside the code. Add them when you finish the change, before you
reply. Skip changes too small to need a reason, such as a typo fix.

```json
{
  "id": "c1",
  "newRange": [40, 52],
  "anchor": "  }",
  "summary": "Retries the upload three times before it gives up.",
  "rationale": "The storage API fails about 1% of first attempts; the old code showed those as errors.",
  "author": "claude"
}
```

- Use `"author": "claude"` and leave out `status`: these are not tasks.
- Put the range only on lines your change added or changed, as the diff shows them. Don't stretch
  it over a whole function when you changed part of it. For code you only removed, use
  `oldRange`.
- When you change the same lines again, replace your earlier note on them instead of adding a
  second one. You may change or remove your own notes; never the person's.
- Give each one a unique `id`, and the text of the range's last line as `anchor`.
- Keep `summary` to one sentence about what changed. Put the reason in `rationale`.
- Add the file entry if the file has none yet.

ribbon shows each note under the last line of its range. A note on a line inside a fold opens
that fold.

## Code-review findings

In a repository with a `.ribbon` folder, after a code review (`/code-review`, `/review`, or a
review the person asks for), also put each finding in ribbon, so the person can go through them
beside the code. Add one note per finding to `.ribbon/notes.json`, after you report them:

```json
{
  "id": "f1",
  "newRange": [40, 52],
  "anchor": "  return results.slice(start, end);",
  "summary": "Sorts after the slice, so page 2 repeats items.",
  "rationale": "With 30 results and a page size of 20, page 2 shows items 1-10 again.",
  "author": "review",
  "status": "new"
}
```

- The range is the lines the finding is about, in the new version (`oldRange` for removed
  lines), and `anchor` is the text of its last line, as for any note.
- `summary` is one sentence about the problem; `rationale` holds the failure scenario.
- Use `"author": "review"` and `"status": "new"`, and a unique `id`.

In ribbon, the person presses `F` on each finding to have you fix it (status `"open"`) or `D`
to dismiss it (status `"dismissed"`). When they ask you to handle the notes, fix the `"open"`
findings as in "Act on the open notes": set `"done"` and a `"reply"`. Never fix a finding that
is still `"new"` or `"dismissed"`.

## Control the view

When the person runs ribbon in Rex, you can move their view by typing keys into ribbon's pane
with `rex send`. Find the pane: it is the one in your Rex session whose foreground program is
ribbon.

```sh
for b in $(rex api call -s "$REX_BLOCK" session.view | jq -r '.windows[].layers[].blocks[].block_id'); do
  rex api call -s "$REX_BLOCK" com.superlogical.terminal.process "{\"block_id\":\"$b\",\"args\":{}}" |
    jq -r --arg b "$b" 'select((.foreground.argv0 // "") | test("ribbon")) | $b'
done
```

Then, with `PANE` that block:

```sh
rex send -b PANE ':search.ts:40-52' && rex send-key -b PANE enter   # select lines and scroll to them
rex send -b PANE ':search.ts:40' && rex send-key -b PANE enter      # one line; o40 for the old side
rex send-key -b PANE escape                                         # clear the selection
rex send-key -b PANE ctrl+r                                         # read the files again
rex capture -b PANE                                                 # what is on the screen
```

- `:` takes `40`, `40-52`, or `o40` (old side) in the current file, or `PATH:40` for another
  file, where PATH is any part of the file's path.
- Press `escape` only while lines are selected: with nothing to clear, Esc quits ribbon.
- `ctrl+r` restarts ribbon where it is, so it reads the files again. You don't need it with
  `--watch`, and ribbon reads the notes file every second anyway.
- Use the selection when you explain code to the person ("this is the line that fails"). To
  add a note, write it to `.ribbon/notes.json` as in "Explain your own changes".
- If no pane runs ribbon, do not start ribbon yourself; it needs the person's terminal.

## Answer questions about your code

The person can select lines in ribbon, press `?`, and ask a question. It is saved as a note
with `"kind": "question"`. You wrote the code, so you are the one to answer it.

When ribbon runs in Rex, it pastes each question into the prompt of the Claude pane in the
same Rex session, as a message that starts with the question and ends with "ribbon sent this
from its pane in Rex". With more than one Claude pane, it asks the person which one. Outside
Rex, or with no Claude pane, the question stays open in the notes file until the person asks
you to answer it. Either way:

1. Answer each question in its note: set `"reply"` to the answer and `"status"` to `"done"`, as
   in "Act on the open notes". Answer from what you know about why you wrote the code. Do not
   change code for a question unless it asks for a change.
2. ribbon reads the file every second, so the answer shows under the lines at once.

The person can also press `S` to send every open note the same way: their notes, the
findings they chose to fix, and questions not sent yet. Handle those as in "Act on the open
notes".

`RIBBON_AGENT_PANE=off` stops ribbon from pasting into Claude's pane.

### Follow-ups

The person can pick an answered question with `}` / `{` and press `?` again to ask more. ribbon
adds the message to the note's `"thread"` and sets `"status"` back to `"open"`:

```json
"reply": "It retries three times.",
"thread": [
  { "author": "you", "text": "Why three?" }
]
```

The message shows the conversation and the follow-up. Answer it: add
`{ "author": "claude", "text": "..." }` to the end of `"thread"` and set `"status"` to `"done"`.
Keep `"reply"` and the earlier messages as they are. A follow-up on an explain request (below)
can ask for a change to its file: write the file again, then answer in the thread.

## Pseudo code and diagrams

The person can also select lines and press `E` to ask for pseudo code (`p`) or a diagram (`d`)
of them. It is saved as a note with `"kind": "explain"` and an `"artifact"` path that ribbon
chose: `.ribbon/explain/<id>-pseudo.png` or `.ribbon/explain/<id>-diagram.png`.

When the `claude` command is installed, ribbon has a headless Claude write pseudo code
requests (`ribbon explain <id>`, Sonnet at low effort; set `RIBBON_EXPLAIN_MODEL` and
`RIBBON_EXPLAIN_EFFORT` to change them, or `RIBBON_EXPLAIN_MODEL=off` to send them to you).
If that fails, ribbon sends the request to you like a diagram request. ribbon also writes
the pseudo code template `.ribbon/explain/clrs.typ`. For each request it shows you:

1. Write the artifact file first.
   - Pseudo code: in the style of Cormen et al., *Introduction to Algorithms*, typeset with
     Typst. Write `<id>-pseudo.typ` next to the template, then
     `typst compile --ppi 200 <id>-pseudo.typ <id>-pseudo.png`:

     ```typst
     #import "clrs.typ": clrs
     #clrs("Diff", "old, new", ```
     P <- "the longest common prefix of" old "and" new
     S <- "the longest common suffix of the rest"
     E <- MYERS(M_old, M_new)      // M: what is left between P and S
     if E = NIL                    // Myers gave up
         E <- "one change: all of" M_old -> "all of" M_new
     return P, E, S
     ```)
     ```

     Four spaces indent a level. Keywords (`if`, `while`, `for`, `return`, ...) turn bold,
     NAMES-WITH-CAPS turn into small-caps procedures, other words are italic variables,
     `"words in quotes"` are upright prose (so are two or more plain words in a row),
     `x_i` is a subscript, `""` is the empty string, NIL/TRUE/FALSE are constants, and `//`
     starts a comment. Write English phrases in quotes, and keep to 15 lines.

     Keep it high level, as the book does: one line per step of the idea, in words and
     notation, usually 5 to 15 lines. It is not a translation of the code: leave out index
     loops, bounds checks, error handling and names that only matter to the program. For
     example, "P ← the longest common prefix of old and new", not the loop that finds it.
   - Diagram: render it to PNG, for example with Graphviz (`dot -Tpng -o FILE`).
2. Then set a one-sentence `"reply"` and `"status": "done"`. Do not change `artifact`.

When ribbon runs in Rex, it opens the file in a popup as soon as the note is done; `E` on the
note opens it again. Outside Rex it shows the path, and `ribbon view FILE` shows it.

## Guided tour

When the person asks for a tour or a walkthrough of a change, or after a change that touches
many files, write `.ribbon/tour.json`: the stops in the order to read the change, each with one
or two sentences. Start where the change starts (a new type, the entry point), then follow the
calls. Keep it to the stops that matter, usually 3 to 10.

```json
{
  "version": 1,
  "title": "How uploads retry",
  "stops": [
    { "path": "src/retry.rs", "newRange": [1, 30], "text": "Start here: the retry policy, three tries with backoff." },
    { "path": "src/upload.rs", "newRange": [40, 52], "text": "The upload calls the policy around the request." },
    { "path": "src/upload.rs", "oldRange": [60, 75], "text": "The old loop that retried forever is gone." }
  ]
}
```

Ranges work as in notes (1-based, inclusive; `oldRange` for removed lines). In ribbon, `t` goes
to the next stop and `T` back; the stop's text shows under its lines. Writing the file again
starts a new tour. Tours and notes also work in `ribbon browse [PATHS]`, which shows files with
no changes, so a tour can walk through existing code.

## Notes from other tools

`ribbon --agent-context FILE` shows a file in the same format (Hunk's agent-context format),
read-only, beside the diff. Hunk can read `.ribbon/notes.json` too; it ignores the `id`,
`anchor`, `status`, and `reply` fields.
