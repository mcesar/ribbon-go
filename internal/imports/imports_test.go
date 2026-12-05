package imports

import (
	"slices"
	"strings"
	"testing"
)

// lines splits at `\n`, dropping one `\r` before it, with no empty
// line after a final `\n`.
func lines(text string) []string {
	var out []string
	for text != "" {
		line, rest, found := strings.Cut(text, "\n")
		if found {
			line = strings.TrimSuffix(line, "\r")
		}
		out = append(out, line)
		text = rest
	}
	return out
}

func marks(text string) []bool {
	return ImportLines(lines(text))
}

func TestMarksSingleAndMultiLineImports(t *testing.T) {
	ts := "import { a } from 'x'\nimport {\n  b,\n  c,\n} from 'y'\nexport { d } from './d'\n\nconst e = 1\nexport const f = {\n}"
	if got := marks(ts); !slices.Equal(got, []bool{true, true, true, true, true, true, false, false, false, false}) {
		t.Errorf("ts: %v", got)
	}
	rust := "use std::io;\nuse crate::{\n    a,\n};\n\nfn main() {}"
	if got := marks(rust); !slices.Equal(got, []bool{true, true, true, true, false, false}) {
		t.Errorf("rust: %v", got)
	}
	python := "from a import (\n    b,\n)\nimport os\nx = 1"
	if got := marks(python); !slices.Equal(got, []bool{true, true, true, true, false}) {
		t.Errorf("python: %v", got)
	}
	golang := "import (\n\t\"fmt\"\n)\nfunc main() {}"
	if got := marks(golang); !slices.Equal(got, []bool{true, true, true, false}) {
		t.Errorf("go: %v", got)
	}
}
