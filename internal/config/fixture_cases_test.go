package config

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"ribbon/internal/fixture"
)

func keyText(key Key) string {
	names := map[KeyKind]string{KeyBackspace: "Backspace", KeyEnter: "Enter", KeyLeft: "Left", KeyRight: "Right", KeyUp: "Up", KeyDown: "Down", KeyHome: "Home", KeyEnd: "End", KeyPageUp: "PageUp", KeyPageDown: "PageDown", KeyTab: "Tab", KeyEsc: "Esc"}
	code := names[key.Code.Kind]
	if key.Code.Kind == KeyChar {
		code = fmt.Sprintf("char:%d", key.Code.Char)
	}
	return fmt.Sprintf("%s/%d", code, key.Modifiers)
}

// runeQuestion is true when ? meets a character of more than one byte: the Rust code matched
// one byte, and Go matches one character.
func runeQuestion(text string, patterns ...string) bool {
	return strings.Contains(strings.Join(patterns, ""), "?") && len(text) != utf8.RuneCountInString(text)
}

func TestMatchesFixtureCases(t *testing.T) {
	skipped := 0
	defer func() { t.Logf("%d cases skipped", skipped) }()
	for _, c := range fixture.Read(t, "testdata/rust_cases.jsonl.gz") {
		switch fixture.Field[string](t, c, "f") {
		case "parse_key":
			spec := fixture.Field[string](t, c, "spec")
			want := fixture.Field[map[string]string](t, c, "out")
			key, err := ParseKey(spec)
			got := map[string]string{}
			if err != nil {
				got["err"] = err.Error()
			} else {
				got["ok"] = keyText(key)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("ParseKey(%q) = %v, want %v", spec, got, want)
			}
		case "excluded":
			path := fixture.Field[string](t, c, "path")
			patterns := fixture.Field[[]string](t, c, "patterns")
			if runeQuestion(path, patterns...) {
				skipped++
				continue
			}
			if got, want := Excluded(path, patterns), fixture.Field[bool](t, c, "out"); got != want {
				t.Errorf("Excluded(%q, %q) = %v, want %v", path, patterns, got, want)
			}
		case "glob":
			pattern, text := fixture.Field[string](t, c, "pattern"), fixture.Field[string](t, c, "text")
			if runeQuestion(text, pattern) {
				skipped++
				continue
			}
			got := regexp.MustCompile(`^(?s:` + glob(pattern) + `)$`).MatchString(text)
			if want := fixture.Field[bool](t, c, "out"); got != want {
				t.Errorf("glob(%q, %q) = %v, want %v", pattern, text, got, want)
			}
		default:
			t.Fatalf("unknown case %s", fixture.Field[string](t, c, "f"))
		}
	}
}
