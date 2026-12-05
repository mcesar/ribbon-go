package ui

import (
	"slices"
	"strings"
	"unicode"
)

// rareWidth tells whether a text has characters whose width displaywidth counts differently
// from the Rust crate unicode-width that wrote the fixtures: control characters, regional
// indicators, joiners, variation selectors, emoji modifiers, prepended marks, spacing marks
// and the halfwidth voiced sound marks.
func rareWidth(texts ...string) bool {
	return slices.ContainsFunc(texts, func(s string) bool { return strings.ContainsFunc(s, rare) })
}

func rare(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7F && r < 0xA0, r >= 0x1F1E6 && r <= 0x1F1FF, r >= 0x1F3FB && r <= 0x1F3FF,
		r == 0x200D, r == 0xFE0E, r == 0xFE0F, r == 0xFF9E, r == 0xFF9F,
		r >= 0x600 && r <= 0x605, r == 0x6DD, r == 0x70F, r == 0x890, r == 0x891, r == 0x8E2, r == 0x110BD, r == 0x110CD:
		return true
	}
	return unicode.Is(unicode.Mc, r)
}
