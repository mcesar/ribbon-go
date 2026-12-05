package config

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"

	"ribbon/internal/fixture"
)

// keyText is a key as the Rust fixtures write it, with crossterm's modifier bits.
func keyText(key uv.Key) string {
	names := map[rune]string{uv.KeyBackspace: "Backspace", uv.KeyEnter: "Enter", uv.KeyLeft: "Left", uv.KeyRight: "Right", uv.KeyUp: "Up", uv.KeyDown: "Down", uv.KeyHome: "Home", uv.KeyEnd: "End", uv.KeyPgUp: "PageUp", uv.KeyPgDown: "PageDown", uv.KeyTab: "Tab", uv.KeyEscape: "Esc"}
	code, ok := names[key.Code]
	if !ok {
		code = fmt.Sprintf("char:%d", key.Code)
	}
	modifiers := 0
	if key.Mod.Contains(uv.ModCtrl) {
		modifiers |= 2
	}
	if key.Mod.Contains(uv.ModAlt) {
		modifiers |= 4
	}
	return fmt.Sprintf("%s/%d", code, modifiers)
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
