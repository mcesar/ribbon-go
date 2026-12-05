// Package imports finds which lines belong to import statements, for `--ignore-imports`.
package imports

import (
	"strings"
	"unicode"
)

// startsImport is true for a line that starts an import: JavaScript and TypeScript `import`
// and `export … from`, Python `import` and `from … import`, Rust `use`, Go `import`.
func startsImport(line string) bool {
	text := strings.TrimLeftFunc(line, unicode.IsSpace)
	if r, ok := strings.CutPrefix(text, "pub "); ok {
		text = r
	} else if r, ok := strings.CutPrefix(text, "pub(crate) "); ok {
		text = r
	}
	return strings.HasPrefix(text, "import ") ||
		strings.HasPrefix(text, "import{") ||
		strings.HasPrefix(text, "import(") && !strings.Contains(text, ").then") ||
		strings.HasPrefix(text, "use ") ||
		strings.HasPrefix(text, "from ") && strings.Contains(text, " import") ||
		strings.HasPrefix(text, "export ") && (strings.Contains(text, " from '") || strings.Contains(text, " from \"") || strings.HasSuffix(text, "{") && strings.HasPrefix(text, "export {"))
}

// ImportLines gives, for each line, true when it is part of an import statement. A statement
// continues while its brackets are open, so `import {` … `} from 'x'` and `use a::{` … `};`
// count whole.
func ImportLines(lines []string) []bool {
	marks := make([]bool, len(lines))
	depth := 0
	for index, line := range lines {
		if depth == 0 && !startsImport(line) {
			continue
		}
		marks[index] = true
		for _, c := range line {
			switch c {
			case '{', '(', '[':
				depth++
			case '}', ')', ']':
				depth--
			}
		}
		depth = max(depth, 0)
	}
	return marks
}
