package syntect

import (
	"strings"
	"testing"
)

// TestGrammarRegexesCompile translates and compiles every pattern of every syntax. The only
// ones allowed to fail are templates with backreferences, which compile once the parser
// fills in the captured text.
func TestGrammarRegexesCompile(t *testing.T) {
	seen := map[string]bool{}
	total, failed := 0, 0
	for i := range grammarsRaw() {
		g := loadGrammar(i)
		for _, c := range g.contexts {
			for _, p := range c.Patterns {
				if p.match == nil || seen[p.match.Regex] {
					continue
				}
				seen[p.match.Regex] = true
				total++
				_, err := compileOnig(p.match.Regex)
				if err == nil {
					continue
				}
				failed++
				name := syntaxes()[i].Name
				if p.match.HasCaptures && strings.Contains(err.Error(), "undefined group") {
					continue
				}
				t.Errorf("%s: %v\n  %q", name, err, p.match.Regex)
			}
		}
	}
	t.Logf("%d of %d patterns need a fill-in or do not compile", failed, total)
}

func TestTranslateOnig(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`a*+b`, `(?>a*)b`},
		{`(ab)++`, `(?>(ab)+)`},
		{`a{2}+`, `(?:a{2})+`},
		{`a{,3}`, `a{0,3}`},
		{`\h+`, `[0-9a-fA-F]+`},
		{`[\h_]`, `[0-9a-fA-F_]`},
		{`\x{41}`, `A`},
		{`[[:alpha:]]`, `[\p{L}\p{M}\p{Nl}]`},
		{`[a-z&&[^aeiou]]`, `(?:(?=[a-z])[^aeiou])`},
		{`(?m:.)`, `(?s:.)`},
		{`\p{^L}`, `\P{L}`},
		{`(\((?:[^()]|\g<1>)*\))`, ``},
	} {
		got, err := translateOnig(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if c.want != "" && got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
	re, err := compileOnig(`^(\((?:[^()]|\g<1>)*\))$`)
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{"(a(b)c)": true, "((()))": true, "(a(b)": false} {
		if ok, _ := re.MatchString(text); ok != want {
			t.Errorf("%q: got %v", text, ok)
		}
	}
}
