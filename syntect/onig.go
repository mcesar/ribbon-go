package syntect

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2/v2"
)

// The syntaxes are written for Oniguruma's Ruby syntax. regexp2 follows
// .NET, so translateOnig rewrites the Oniguruma constructs that .NET reads differently or
// lacks: possessive quantifiers, \h, \x{...}, POSIX brackets, nested classes and class
// intersection, `{,n}`, (?m) (dot matches newline), and \p{^...}. All groups keep their
// left-to-right numbers, as Oniguruma numbers them with ONIG_OPTION_CAPTURE_GROUP.

// onigRegex is a lazily compiled pattern. A pattern that regexp2 cannot
// compile never matches.
type onigRegex struct {
	compiled func() *regexp2.Regexp
}

func newOnigRegex(source string) *onigRegex {
	return &onigRegex{compiled: sync.OnceValue(func() *regexp2.Regexp {
		re, _ := compileOnig(source)
		if re != nil {
			re.MatchTimeout = searchTimeout
		}
		return re
	})}
}

// searchTimeout ends a search that backtracks too long; it then counts as no match, like
// Oniguruma's retry-limit error. Some Markdown table patterns backtrack
// exponentially on long lines without a pipe.
const searchTimeout = 500 * time.Millisecond

// compileOnig translates and compiles one Oniguruma pattern.
func compileOnig(source string) (*regexp2.Regexp, error) {
	translated, err := translateOnig(source)
	if err != nil {
		return nil, err
	}
	return regexp2.Compile(translated, regexp2.OptionMaintainCaptureOrder())
}

// lineText is one line as runes, with the byte offset of every rune, for searches that take
// and give byte offsets.
type lineText struct {
	text    string
	runes   []rune
	offsets []int // byte offset of rune i; offsets[len(runes)] is len(text)
}

func newLineText(text string) *lineText {
	l := &lineText{text: text, runes: []rune(text)}
	l.offsets = make([]int, 0, len(l.runes)+1)
	for i := range text {
		l.offsets = append(l.offsets, i)
	}
	l.offsets = append(l.offsets, len(text))
	return l
}

// runeIndex turns a byte offset at a rune boundary into a rune index.
func (l *lineText) runeIndex(byteOffset int) int {
	if i, ok := slices.BinarySearch(l.offsets, byteOffset); ok {
		return i
	}
	return utf8.RuneCountInString(l.text[:byteOffset])
}

// region holds the byte positions of each group of a match; -1 for a group that did not
// take part.
type region struct {
	pos []int // start, end pairs
}

// at returns the start and end of group i, or false when the group did not match.
func (r *region) at(i int) (int, int, bool) {
	if r == nil || 2*i+1 >= len(r.pos) || r.pos[2*i] < 0 {
		return 0, 0, false
	}
	return r.pos[2*i], r.pos[2*i+1], true
}

// search finds the first match at or after byte offset start.
func (r *onigRegex) search(line *lineText, start int) (*region, bool) {
	re := r.compiled()
	if re == nil {
		return nil, false
	}
	m, err := re.FindRunesMatchStartingAt(line.runes, line.runeIndex(start))
	if err != nil || m == nil {
		return nil, false
	}
	groups := m.Groups()
	reg := &region{pos: make([]int, 2*len(groups))}
	for i, g := range groups {
		if len(g.Captures) == 0 {
			reg.pos[2*i], reg.pos[2*i+1] = -1, -1
			continue
		}
		reg.pos[2*i] = line.offsets[g.RuneIndex]
		reg.pos[2*i+1] = line.offsets[g.RuneIndex+g.RuneLength]
	}
	return reg, true
}

// translateOnig rewrites an Oniguruma (Ruby syntax) pattern as a regexp2 pattern.
func translateOnig(src string) (string, error) {
	if strings.Contains(src, `\g`) {
		src = expandCalls(src)
	}
	t := &onigTranslator{src: []rune(src)}
	out, err := t.sequence(false)
	if err != nil {
		return "", err
	}
	if t.pos < len(t.src) {
		return "", fmt.Errorf("unmatched ) at %d", t.pos)
	}
	return out, nil
}

type onigTranslator struct {
	src      []rune
	pos      int
	extended []bool // stack of the x flag, one entry per open group
}

func (t *onigTranslator) xmode() bool {
	return len(t.extended) > 0 && t.extended[len(t.extended)-1]
}

func (t *onigTranslator) setX(on bool) {
	if len(t.extended) == 0 {
		t.extended = append(t.extended, on)
		return
	}
	t.extended[len(t.extended)-1] = on
}

func (t *onigTranslator) peek(offset int) rune {
	if t.pos+offset < len(t.src) {
		return t.src[t.pos+offset]
	}
	return 0
}

func (t *onigTranslator) more() bool { return t.pos < len(t.src) }

// atom is one piece of output that a quantifier can follow.
type atom struct {
	text       string
	quantified bool
	canRepeat  bool
}

// sequence reads until the end of the pattern or the `)` of the group (not consumed).
func (t *onigTranslator) sequence(inGroup bool) (string, error) {
	var atoms []atom
	for t.more() {
		c := t.src[t.pos]
		if t.xmode() {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' {
				t.pos++
				continue
			}
			if c == '#' {
				for t.more() && t.src[t.pos] != '\n' {
					t.pos++
				}
				continue
			}
		}
		switch c {
		case ')':
			if !inGroup {
				return "", fmt.Errorf("unmatched ) at %d", t.pos)
			}
			return joinAtoms(atoms), nil
		case '|':
			t.pos++
			atoms = append(atoms, atom{text: "|"})
		case '(':
			a, err := t.group()
			if err != nil {
				return "", err
			}
			if a.text != "" {
				atoms = append(atoms, a)
			}
		case '[':
			text, err := t.class()
			if err != nil {
				return "", err
			}
			atoms = append(atoms, atom{text: text, canRepeat: true})
		case '\\':
			text, err := t.escape()
			if err != nil {
				return "", err
			}
			atoms = append(atoms, atom{text: text, canRepeat: true})
		case '*', '+', '?', '{':
			q, ok := t.quantifier()
			if !ok {
				// A brace that starts no interval is a literal.
				t.pos++
				atoms = append(atoms, atom{text: `\{`, canRepeat: true})
				continue
			}
			if len(atoms) == 0 || !atoms[len(atoms)-1].canRepeat {
				return "", fmt.Errorf("target of repeat operator is not specified at %d", t.pos)
			}
			last := &atoms[len(atoms)-1]
			if last.quantified {
				last.text = "(?:" + last.text + ")"
			}
			if q.possessive {
				last.text = "(?>" + last.text + q.text + ")"
			} else {
				last.text += q.text
			}
			last.quantified = !q.possessive
		case '^', '$', '.':
			t.pos++
			atoms = append(atoms, atom{text: string(c), canRepeat: true})
		default:
			t.pos++
			atoms = append(atoms, atom{text: literal(c, false), canRepeat: true})
		}
	}
	if inGroup {
		return "", fmt.Errorf("end pattern with unmatched parenthesis")
	}
	return joinAtoms(atoms), nil
}

func joinAtoms(atoms []atom) string {
	var b strings.Builder
	for _, a := range atoms {
		b.WriteString(a.text)
	}
	return b.String()
}

type quant struct {
	text       string
	possessive bool
}

// quantifier reads a quantifier at the current position. In Ruby syntax `*+`, `++` and `?+`
// are possessive, while `{n,m}+` is an interval followed by `+`.
func (t *onigTranslator) quantifier() (quant, bool) {
	c := t.src[t.pos]
	var text string
	interval := false
	if c == '{' {
		end := t.pos + 1
		for end < len(t.src) && t.src[end] != '}' {
			end++
		}
		if end >= len(t.src) {
			return quant{}, false
		}
		body := string(t.src[t.pos+1 : end])
		lo, hi, hasComma := body, "", false
		if before, after, ok := strings.Cut(body, ","); ok {
			lo, hi, hasComma = before, after, true
		}
		if !isDigits(lo) && (lo != "" || !hasComma || !isDigits(hi) || hi == "") {
			return quant{}, false
		}
		if hasComma && hi != "" && !isDigits(hi) {
			return quant{}, false
		}
		if lo == "" {
			lo = "0"
		}
		if hasComma {
			text = "{" + lo + "," + hi + "}"
		} else {
			text = "{" + lo + "}"
		}
		t.pos = end + 1
		interval = true
	} else {
		text = string(c)
		t.pos++
	}
	if t.more() {
		switch t.src[t.pos] {
		case '?':
			t.pos++
			return quant{text: text + "?"}, true
		case '+':
			if !interval {
				t.pos++
				return quant{text: text, possessive: true}, true
			}
		}
	}
	return quant{text: text}, true
}

func isDigits(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// group reads a parenthesized group.
func (t *onigTranslator) group() (atom, error) {
	start := t.pos
	t.pos++ // (
	opener := "("
	if t.peek(0) == '?' {
		switch t.peek(1) {
		case '#':
			for t.more() && t.src[t.pos] != ')' {
				t.pos++
			}
			if !t.more() {
				return atom{}, fmt.Errorf("end pattern in group")
			}
			t.pos++
			return atom{}, nil
		case ':', '>', '=', '!':
			opener = "(?" + string(t.peek(1))
			t.pos += 2
		case '<':
			switch t.peek(2) {
			case '=', '!':
				opener = "(?<" + string(t.peek(2))
				t.pos += 3
			default:
				end := t.pos + 2
				for end < len(t.src) && t.src[end] != '>' {
					end++
				}
				if end >= len(t.src) {
					return atom{}, fmt.Errorf("bad group name at %d", start)
				}
				opener = "(?<" + string(t.src[t.pos+2:end]) + ">"
				t.pos = end + 1
			}
		case '~':
			return atom{}, fmt.Errorf("absent operator is not supported")
		default:
			// Option flags: (?imx-imx) or (?imx-imx:...).
			end := t.pos + 1
			on := true
			x := t.xmode()
			var flags strings.Builder
			for end < len(t.src) && t.src[end] != ')' && t.src[end] != ':' {
				f := t.src[end]
				switch f {
				case '-':
					on = false
					flags.WriteRune('-')
				case 'i':
					flags.WriteRune('i')
				case 'm':
					// Ruby's m is dot-matches-newline.
					flags.WriteRune('s')
				case 'x':
					x = on
					flags.WriteRune('x')
				default:
					return atom{}, fmt.Errorf("unsupported option %q", f)
				}
				end++
			}
			if end >= len(t.src) {
				return atom{}, fmt.Errorf("end pattern in group")
			}
			f := strings.TrimSuffix(flags.String(), "-")
			if t.src[end] == ')' {
				t.pos = end + 1
				t.setX(x)
				if f == "" {
					return atom{}, nil
				}
				return atom{text: "(?" + f + ")"}, nil
			}
			t.pos = end + 1
			t.extended = append(t.extended, x)
			body, err := t.sequence(true)
			t.extended = t.extended[:len(t.extended)-1]
			if err != nil {
				return atom{}, err
			}
			t.pos++ // )
			if f == "" {
				return atom{text: "(?:" + body + ")", canRepeat: true}, nil
			}
			return atom{text: "(?" + f + ":" + body + ")", canRepeat: true}, nil
		}
	}
	t.extended = append(t.extended, t.xmode())
	body, err := t.sequence(true)
	t.extended = t.extended[:len(t.extended)-1]
	if err != nil {
		return atom{}, err
	}
	t.pos++ // )
	return atom{text: opener + body + ")", canRepeat: true}, nil
}

// literal writes one character so that it matches itself, inside a class or outside.
func literal(c rune, inClass bool) string {
	if inClass {
		switch c {
		case '\\', ']', '[', '^', '-':
			return `\` + string(c)
		}
	} else if strings.ContainsRune(`\.+*?()|[]{}^$#`, c) {
		return `\` + string(c)
	}
	switch {
	case c == '\n':
		return `\n`
	case c == '\t':
		return `\t`
	case c == '\r':
		return `\r`
	case c == ' ':
		return `\x20`
	case c < 0x20 || c == 0x7f:
		return fmt.Sprintf(`\x%02x`, c)
	}
	return string(c)
}

// escape reads a backslash escape outside a class.
func (t *onigTranslator) escape() (string, error) {
	t.pos++ // backslash
	if !t.more() {
		return "", fmt.Errorf("end pattern at escape")
	}
	c := t.src[t.pos]
	t.pos++
	switch c {
	case 'h':
		return `[0-9a-fA-F]`, nil
	case 'H':
		return `[^0-9a-fA-F]`, nil
	case 'R':
		return `(?>\r\n|[\n\v\f\r\x85  ])`, nil
	case 'X':
		return `(?>\P{M}\p{M}*)`, nil
	case 'N':
		return `[^\n]`, nil
	case 'O':
		return `[\s\S]`, nil
	case 'K', 'g', 'Q', 'E', 'y', 'Y':
		return "", fmt.Errorf(`\%c is not supported`, c)
	case 'x', 'u', 'o', '0':
		r, ok := t.codePoint(c)
		if !ok {
			return "", fmt.Errorf(`bad \%c escape`, c)
		}
		return literal(r, false), nil
	case 'p', 'P':
		return t.property(c)
	case 'k':
		// \k<name> and \k<n> work as written.
		end := t.pos
		for end < len(t.src) && t.src[end] != '>' {
			end++
		}
		if t.peek(0) != '<' || end >= len(t.src) {
			return "", fmt.Errorf(`bad \k`)
		}
		name := string(t.src[t.pos+1 : end])
		t.pos = end + 1
		if isDigits(name) {
			return `\` + name, nil
		}
		return `\k<` + name + `>`, nil
	}
	if c >= '1' && c <= '9' {
		start := t.pos - 1
		for t.more() && t.src[t.pos] >= '0' && t.src[t.pos] <= '9' {
			t.pos++
		}
		return `(?:\` + string(t.src[start:t.pos]) + `)`, nil
	}
	return t.simpleEscape(c, false), nil
}

// simpleEscape handles the escapes that read the same inside and outside a class.
func (t *onigTranslator) simpleEscape(c rune, inClass bool) string {
	switch c {
	case 'd', 'D', 'w', 'W', 's', 'S', 'b', 'B', 'A', 'z', 'Z', 'G':
		if inClass && (c == 'b') {
			return `\x08`
		}
		return `\` + string(c)
	case 't':
		return `\t`
	case 'n':
		return `\n`
	case 'r':
		return `\r`
	case 'f':
		return `\f`
	case 'v':
		return `\v`
	case 'a':
		return `\a`
	case 'e':
		return `\x1b`
	}
	return literal(c, inClass)
}

func isHex(r rune) bool { return unicode.Is(unicode.ASCII_Hex_Digit, r) }

func isOct(r rune) bool { return r >= '0' && r <= '7' }

// readWhile reads up to max runes that ok accepts.
func (t *onigTranslator) readWhile(max int, ok func(rune) bool) string {
	start := t.pos
	for t.more() && t.pos-start < max && ok(t.src[t.pos]) {
		t.pos++
	}
	return string(t.src[start:t.pos])
}

// codePoint reads the code point of \xHH, \x{H...}, \uHHHH, \o{...} or \0oo (the escape
// letter already read).
func (t *onigTranslator) codePoint(kind rune) (rune, bool) {
	readWhile := t.readWhile
	parse := func(s string, base int) (rune, bool) {
		v, err := strconv.ParseUint(s, base, 32)
		return rune(v), err == nil
	}
	switch kind {
	case 'x':
		if t.peek(0) == '{' {
			t.pos++
			s := readWhile(8, isHex)
			if t.peek(0) != '}' {
				return 0, false
			}
			t.pos++
			return parse(s, 16)
		}
		s := readWhile(2, isHex)
		if s == "" {
			return 0, true
		}
		return parse(s, 16)
	case 'u':
		return parse(readWhile(4, isHex), 16)
	case 'o':
		if t.peek(0) != '{' {
			return 'o', true
		}
		save := t.pos
		t.pos++
		s := readWhile(11, isOct)
		if t.peek(0) != '}' || s == "" {
			t.pos = save
			return 'o', true
		}
		t.pos++
		return parse(s, 8)
	default: // '0'
		s := readWhile(2, isOct)
		if s == "" {
			return 0, true
		}
		return parse(s, 8)
	}
}

// propertyNames map Oniguruma property names that regexp2 does not know.
var propertyNames = map[string]string{
	"alpha":  `\p{L}\p{M}\p{Nl}`,
	"alnum":  `\p{L}\p{M}\p{Nl}\p{Nd}`,
	"ascii":  `\x00-\x7f`,
	"digit":  `\p{Nd}`,
	"upper":  `\p{Lu}`,
	"lower":  `\p{Ll}`,
	"space":  `\s`,
	"word":   `\w`,
	"punct":  `\p{P}$+<=>^` + "`" + `|~`,
	"cntrl":  `\p{Cc}`,
	"blank":  `\p{Zs}\t`,
	"print":  `\P{C}\x20`,
	"graph":  `\P{C}`,
	"xdigit": `0-9a-fA-F`,
}

// property reads \p{...} or \P{...} (the letter already read). The result is a class item
// list for use inside brackets when the property needs a translation.
func (t *onigTranslator) property(kind rune) (string, error) {
	if t.peek(0) != '{' {
		return "", fmt.Errorf(`bad \%c`, kind)
	}
	end := t.pos
	for end < len(t.src) && t.src[end] != '}' {
		end++
	}
	if end >= len(t.src) {
		return "", fmt.Errorf(`bad \%c`, kind)
	}
	name := string(t.src[t.pos+1 : end])
	t.pos = end + 1
	negated := kind == 'P'
	if strings.HasPrefix(name, "^") {
		negated = !negated
		name = name[1:]
	}
	if items, ok := propertyNames[strings.ToLower(name)]; ok {
		if negated {
			return "[^" + items + "]", nil
		}
		return "[" + items + "]", nil
	}
	if negated {
		return `\P{` + name + `}`, nil
	}
	return `\p{` + name + `}`, nil
}

// classItem is one member of a bracket class.
type classItem struct {
	text string     // items to write inside brackets
	set  *classNode // a nested set, when the item is one
}

// classNode is a bracket class: a negation flag and operands that all must match
// (intersection); each operand matches when any of its items matches.
type classNode struct {
	negated  bool
	operands [][]classItem
}

// simple: the class can be written as one .NET bracket class.
func (n *classNode) simple() bool {
	if len(n.operands) != 1 {
		return false
	}
	for _, item := range n.operands[0] {
		if item.set != nil {
			return false
		}
	}
	return true
}

// emit writes the class as an expression that matches one character.
func (n *classNode) emit() string {
	if n.simple() {
		var b strings.Builder
		b.WriteString("[")
		if n.negated {
			b.WriteString("^")
		}
		items := n.operands[0]
		if len(items) == 0 {
			// An empty class matches nothing; its negation matches anything.
			if n.negated {
				return `[\s\S]`
			}
			return `(?!)`
		}
		for _, item := range items {
			b.WriteString(item.text)
		}
		b.WriteString("]")
		return b.String()
	}
	var parts []string
	for _, operand := range n.operands {
		parts = append(parts, emitUnion(operand))
	}
	var body string
	if len(parts) == 1 {
		body = parts[0]
	} else {
		var b strings.Builder
		for _, p := range parts[:len(parts)-1] {
			fmt.Fprintf(&b, "(?=%s)", p)
		}
		b.WriteString(parts[len(parts)-1])
		body = "(?:" + b.String() + ")"
	}
	if n.negated {
		return `(?:(?!` + body + `)[\s\S])`
	}
	return body
}

func emitUnion(items []classItem) string {
	var plain strings.Builder
	var alternatives []string
	for _, item := range items {
		if item.set != nil {
			alternatives = append(alternatives, item.set.emit())
		} else {
			plain.WriteString(item.text)
		}
	}
	if plain.Len() > 0 {
		alternatives = append([]string{"[" + plain.String() + "]"}, alternatives...)
	}
	switch len(alternatives) {
	case 0:
		return `(?!)`
	case 1:
		return alternatives[0]
	}
	return "(?:" + strings.Join(alternatives, "|") + ")"
}

// class reads a bracket class and writes it for regexp2.
func (t *onigTranslator) class() (string, error) {
	node, err := t.classNode()
	if err != nil {
		return "", err
	}
	return node.emit(), nil
}

// posixClasses are the items for each POSIX bracket name.
var posixClasses = func() map[string]string {
	m := maps.Clone(propertyNames)
	m["print"] = `\P{C}`
	return m
}()

// classNode parses a bracket class starting at `[`.
func (t *onigTranslator) classNode() (*classNode, error) {
	t.pos++ // [
	node := &classNode{}
	if t.peek(0) == '^' {
		node.negated = true
		t.pos++
	}
	var items []classItem
	first := true
	// prev is the last single character read, for ranges.
	prev := rune(-1)
	for {
		if !t.more() {
			return nil, fmt.Errorf("premature end of char-class")
		}
		c := t.src[t.pos]
		if c == ']' && !first {
			t.pos++
			break
		}
		first = false
		switch {
		case c == '[' && t.peek(1) == ':':
			end := t.pos + 2
			for end < len(t.src) && t.src[end] != ':' && t.src[end] != ']' {
				end++
			}
			if end+1 < len(t.src) && t.src[end] == ':' && t.src[end+1] == ']' {
				name := string(t.src[t.pos+2 : end])
				name, negated := strings.CutPrefix(name, "^")
				if body, ok := posixClasses[name]; ok {
					t.pos = end + 2
					if negated {
						items = append(items, classItem{set: &classNode{negated: true, operands: [][]classItem{{{text: body}}}}})
					} else {
						items = append(items, classItem{text: body})
					}
					prev = -1
					continue
				}
			}
			fallthrough
		case c == '[':
			sub, err := t.classNode()
			if err != nil {
				return nil, err
			}
			items = append(items, classItem{set: sub})
			prev = -1
		case c == '&' && t.peek(1) == '&':
			t.pos += 2
			node.operands = append(node.operands, items)
			items = nil
			prev = -1
		case c == '-' && prev >= 0 && t.peek(1) != ']' && t.peek(1) != 0:
			// A range from prev.
			save := t.pos
			t.pos++
			hi, ok, err := t.classChar()
			if err != nil {
				return nil, err
			}
			if !ok {
				// The range end is a class like \w: the dash is a literal.
				t.pos = save + 1
				items = append(items, classItem{text: `\-`})
				prev = -1
				continue
			}
			items[len(items)-1] = classItem{text: literal(prev, true) + "-" + literal(hi, true)}
			prev = -1
		default:
			save := t.pos
			r, ok, err := t.classChar()
			if err != nil {
				return nil, err
			}
			if ok {
				items = append(items, classItem{text: literal(r, true)})
				prev = r
				continue
			}
			t.pos = save
			text, err := t.classEscape()
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(text, "[^") {
				items = append(items, classItem{set: &classNode{negated: true, operands: [][]classItem{{{text: text[2 : len(text)-1]}}}}})
			} else if strings.HasPrefix(text, "[") {
				items = append(items, classItem{text: text[1 : len(text)-1]})
			} else {
				items = append(items, classItem{text: text})
			}
			prev = -1
		}
	}
	node.operands = append(node.operands, items)
	return node, nil
}

// classChar reads one literal character in a class, or reports false for an escape that is
// a set (like \w).
func (t *onigTranslator) classChar() (rune, bool, error) {
	c := t.src[t.pos]
	if c != '\\' {
		t.pos++
		return c, true, nil
	}
	if t.pos+1 >= len(t.src) {
		return 0, false, fmt.Errorf("end pattern at escape")
	}
	e := t.src[t.pos+1]
	switch e {
	case 'd', 'D', 'w', 'W', 's', 'S', 'h', 'H', 'p', 'P', 'R', 'X', 'N', 'O':
		return 0, false, nil
	case 'x', 'u', 'o', '0', '1', '2', '3', '4', '5', '6', '7':
		t.pos += 2
		if e >= '1' && e <= '7' {
			// Octal inside a class.
			t.pos--
			v, _ := strconv.ParseUint(t.readWhile(3, isOct), 8, 32)
			return rune(v), true, nil
		}
		r, ok := t.codePoint(e)
		if !ok {
			return 0, false, fmt.Errorf(`bad \%c escape`, e)
		}
		return r, true, nil
	}
	t.pos += 2
	switch e {
	case 't':
		return '\t', true, nil
	case 'n':
		return '\n', true, nil
	case 'r':
		return '\r', true, nil
	case 'f':
		return '\f', true, nil
	case 'v':
		return '\v', true, nil
	case 'a':
		return '\a', true, nil
	case 'e':
		return 0x1b, true, nil
	case 'b':
		return 0x08, true, nil
	}
	return e, true, nil
}

// classEscape writes a set escape (like \w or \p{L}) inside a class.
func (t *onigTranslator) classEscape() (string, error) {
	t.pos++ // backslash
	e := t.src[t.pos]
	t.pos++
	switch e {
	case 'h':
		return `0-9a-fA-F`, nil
	case 'H':
		return `[^0-9a-fA-F]`, nil
	case 'p', 'P':
		return t.property(e)
	case 'R', 'X', 'N', 'O':
		return "", fmt.Errorf(`\%c in a class`, e)
	}
	return `\` + string(e), nil
}

// groupSpan is a capture group of a pattern: the positions of its `(` and `)`, and its name.
type groupSpan struct {
	open, close int
	name        string
}

// scanGroups finds the capture groups of a pattern, numbered from 1 in order, and the
// subexpression calls (\g<...>) with their start and end.
func scanGroups(src []rune) (groups []groupSpan, calls [][2]int) {
	var stack []int // index into groups, or -1 for a group that does not capture
	inClass := 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '\\':
			if i+2 < len(src) && src[i+1] == 'g' && (src[i+2] == '<' || src[i+2] == '\'') {
				end := i + 3
				for end < len(src) && src[end] != '>' && src[end] != '\'' {
					end++
				}
				if inClass == 0 && end < len(src) {
					calls = append(calls, [2]int{i, end + 1})
				}
				i = end
				continue
			}
			i++
		case c == '[':
			inClass++
		case c == ']' && inClass > 0:
			inClass--
		case inClass > 0:
		case c == '(':
			capturing := true
			name := ""
			if i+1 < len(src) && src[i+1] == '?' {
				capturing = false
				if i+2 < len(src) && src[i+2] == '<' && i+3 < len(src) && src[i+3] != '=' && src[i+3] != '!' {
					end := i + 3
					for end < len(src) && src[end] != '>' {
						end++
					}
					capturing = true
					name = string(src[i+3 : min(end, len(src))])
				}
			}
			if capturing {
				groups = append(groups, groupSpan{open: i, close: -1, name: name})
				stack = append(stack, len(groups)-1)
			} else {
				stack = append(stack, -1)
			}
		case c == ')':
			if n := len(stack); n > 0 {
				if g := stack[n-1]; g >= 0 {
					groups[g].close = i
				}
				stack = stack[:n-1]
			}
		}
	}
	return groups, calls
}

// expandCalls replaces subexpression calls (\g<n>, \g<-n>, \g<name>) with the body of the
// group they call, as a group that does not capture. A call inside the group it calls
// (recursion) is expanded a fixed number of levels deep, and the deepest level never matches.
func expandCalls(src string) string {
	runes := []rune(src)
	groups, calls := scanGroups(runes)
	targets := make([]int, len(calls))
	for k, call := range calls {
		ref := string(runes[call[0]+3 : call[1]-1])
		target := -1
		if n, err := strconv.Atoi(ref); err == nil {
			if n < 0 || strings.HasPrefix(ref, "+") {
				// Relative to the groups opened before the call.
				before := 0
				for _, g := range groups {
					if g.open < call[0] {
						before++
					}
				}
				if n < 0 {
					target = before + n
				} else {
					target = before + n - 1
				}
			} else {
				target = n - 1
			}
		} else {
			for i, g := range groups {
				if g.name == ref {
					target = i
				}
			}
		}
		if target >= len(groups) || (target >= 0 && groups[target].close < 0) {
			target = -1
		}
		targets[k] = target
	}
	var render func(start, end, depth int) string
	render = func(start, end, depth int) string {
		var b strings.Builder
		last := start
		for k, call := range calls {
			if call[0] < start || call[1] > end {
				continue
			}
			b.WriteString(string(runes[last:call[0]]))
			last = call[1]
			if targets[k] < 0 || depth == 0 {
				b.WriteString("(?!)")
				continue
			}
			g := groups[targets[k]]
			bodyStart := g.open + 1
			if runes[bodyStart] == '?' {
				// Skip the name of a named group.
				for bodyStart < g.close && runes[bodyStart] != '>' {
					bodyStart++
				}
				bodyStart++
			}
			fmt.Fprintf(&b, "(?:%s)", uncapture(render(bodyStart, g.close, depth-1)))
		}
		b.WriteString(string(runes[last:end]))
		return b.String()
	}
	for depth := 12; ; depth-- {
		out := render(0, len(runes), depth)
		if len(out) <= 1<<15 || depth == 0 {
			return out
		}
	}
}

// uncapture turns the capture groups of a pattern piece into groups that do not capture.
func uncapture(src string) string {
	runes := []rune(src)
	groups, _ := scanGroups(runes)
	var b strings.Builder
	last := 0
	for _, g := range groups {
		b.WriteString(string(runes[last:g.open]))
		b.WriteString("(?:")
		last = g.open + 1
		if g.name != "" {
			last = len(runes) + 1
			if i := slices.Index(runes[g.open:], '>'); i >= 0 {
				last = g.open + i + 1
			}
		}
	}
	b.WriteString(string(runes[last:]))
	return b.String()
}
