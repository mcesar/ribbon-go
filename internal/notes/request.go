package notes

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Lines is a note's lines as "12" or "12-14", with " (old side)" for the old version.
func Lines(note *Note) string {
	first, last := note.Range[0], note.Range[1]
	lines := fmt.Sprintf("%d-%d", first, last)
	if first == last {
		lines = strconv.Itoa(first)
	}
	if note.OldSide {
		lines += " (old side)"
	}
	return lines
}

// ExplainFormat says what to write into an explain request's file.
func ExplainFormat(top, artifact string) string {
	if strings.HasSuffix(artifact, "-diagram.png") {
		return "a diagram of the lines (for example Graphviz: dot -Tpng)"
	}
	template := filepath.Join(top, ExplainDir, TemplateName)
	return fmt.Sprintf("high-level pseudo code of the lines in the style of Cormen's Introduction to Algorithms: the idea in 5 to 15 lines, not a translation of the code; "+
		"say what a step is for in a // comment where it helps; write English phrases in double quotes. Typeset it with Typst: "+
		"write a .typ file next to the PNG that imports %s (its first lines show the syntax), then run typst compile --ppi 200 FILE.typ on it to this PNG", template)
}

// WriteTemplate writes the pseudo code template into the explain folder, for an explain
// request that asks for pseudo code.
func WriteTemplate(top, artifact string) {
	if !strings.HasSuffix(artifact, "-pseudo.png") {
		return
	}
	template := filepath.Join(top, ExplainDir, TemplateName)
	if os.MkdirAll(filepath.Dir(template), 0o777) == nil {
		_ = os.WriteFile(template, PseudoTemplate, 0o666)
	}
}

// Request is what Claude is told about an open note: its place and text, the conversation
// so far for a follow-up, and for an explain request what to write. top is the top of the
// repository; for pseudo code, Request writes the template there.
func Request(note *Note, top string) string {
	var b strings.Builder
	what := "note"
	if note.IsAsk() {
		what = note.Kind
	}
	fmt.Fprintf(&b, "%s %s on %s:%s: %s\n", what, cmp.Or(note.ID, "?"), note.Path, Lines(note), note.Summary)
	if followUp := note.Waiting(); followUp != "" {
		// A conversation: what was said, then the follow-up to answer.
		fmt.Fprintf(&b, "  you answered: %s\n", note.Reply)
		for _, m := range note.Thread[:len(note.Thread)-1] {
			said := "they asked"
			if m.FromClaude() {
				said = "you answered"
			}
			fmt.Fprintf(&b, "  %s: %s\n", said, m.Text)
		}
		fmt.Fprintf(&b, "  Follow-up: %s\n", followUp)
		fmt.Fprintf(&b, "  Answer it: add {\"author\": \"claude\", \"text\": \"...\"} to the note's \"thread\" and set \"status\": \"done\"; keep \"reply\" as it is.\n")
	}
	if note.IsExplain() && note.Artifact != "" {
		WriteTemplate(top, note.Artifact)
		fmt.Fprintf(&b, "  First write %s: %s. Then set a one-sentence reply and \"status\": \"done\". ribbon opens it in a Rex popup.\n",
			filepath.Join(top, note.Artifact), ExplainFormat(top, note.Artifact))
	}
	return b.String()
}
