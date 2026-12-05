package syntect

import "testing"

func TestFirstLinePatternsCompile(t *testing.T) {
	total, compiled := 0, 0
	for _, s := range syntaxes() {
		if s.FirstLine != nil {
			total++
			if s.firstLine != nil {
				compiled++
			}
		}
	}
	t.Logf("%d of %d first-line patterns compile", compiled, total)
	if compiled != total {
		t.Errorf("%d first-line patterns do not compile", total-compiled)
		for _, s := range syntaxes() {
			if s.FirstLine != nil && s.firstLine == nil {
				t.Logf("skipped: %s %q", s.Name, *s.FirstLine)
			}
		}
	}
}
