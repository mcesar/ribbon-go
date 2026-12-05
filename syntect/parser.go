package syntect

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// This file holds the parser, the scope stack and the highlighter that walks the scope
// changes of a line.

// errParse is a scope stack change that the stack cannot make.
var errParse = errors.New("parsing error")

// stackOpKind tells what a stackOp does.
type stackOpKind uint8

const (
	stackPush stackOpKind = iota
	stackPop
	stackClear
	stackRestore
	stackNoop
)

// stackOp is one change of the scope stack.
type stackOp struct {
	kind  stackOpKind
	scope *scopeAtoms
	n     int // Pop count
	clear clearAmount
}

// posOp is a scope stack change at a byte offset of the line.
type posOp struct {
	at int
	op stackOp
}

// stateLevel is one level of the context stack: a context, its prototypes, and the captures
// its backreferences use.
type stateLevel struct {
	context    contextID
	prototypes []contextID
	captures   *levelCaptures
}

// levelCaptures are the groups of the match that pushed a context that uses backreferences,
// with the line they index.
type levelCaptures struct {
	region *region
	line   string
}

// parseState is the context stack, carried from line to line.
type parseState struct {
	stack     []stateLevel
	firstLine bool
	// protoStarts holds the indices of frames pushed by with_prototype patterns.
	protoStarts []int
}

// regexMatch is the best match found at a position, and the pattern that made it.
type regexMatch struct {
	regions           *region
	context           *grammarContext
	patIndex          int
	fromWithPrototype bool
	wouldLoop         bool
}

func newParseState(syntaxIndex int) (*parseState, bool) {
	g := loadGrammar(syntaxIndex)
	if g == nil {
		return nil, false
	}
	start, ok := g.names["__start"]
	if !ok {
		return nil, false
	}
	return &parseState{stack: []stateLevel{{context: contextID{syntaxIndex, start}}}, firstLine: true}, true
}

// parseLine parses one line and returns its scope stack changes.
func (p *parseState) parseLine(line string) ([]posOp, error) {
	if len(p.stack) == 0 {
		return nil, errParse
	}
	text := newLineText(line)
	matchStart := 0
	var res []posOp
	if p.firstLine {
		cur := p.stack[len(p.stack)-1]
		ctx := getContext(cur.context)
		if ctx == nil {
			return nil, errParse
		}
		if len(ctx.MetaContentScope) > 0 {
			res = append(res, posOp{0, stackOp{kind: stackPush, scope: ctx.MetaContentScope[0]}})
		}
		p.firstLine = false
	}
	cache := map[*matchPattern]*region{}
	nonConsumingPushAt := [2]int{0, 0}
	for {
		more, err := p.parseNextToken(text, &matchStart, cache, &nonConsumingPushAt, &res)
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
	}
	return res, nil
}

func (p *parseState) parseNextToken(line *lineText, start *int, cache map[*matchPattern]*region, nonConsumingPushAt *[2]int, ops *[]posOp) (bool, error) {
	checkPopLoop := nonConsumingPushAt[0] == *start && nonConsumingPushAt[1] == len(p.stack)

	for len(p.protoStarts) > 0 && p.protoStarts[len(p.protoStarts)-1] >= len(p.stack) {
		p.protoStarts = p.protoStarts[:len(p.protoStarts)-1]
	}

	best, err := p.findBestMatch(line, *start, cache, checkPopLoop)
	if err != nil {
		return false, err
	}
	if best == nil {
		return false, nil
	}
	if best.wouldLoop {
		// A non-consuming push followed by a non-consuming pop would loop; advance one
		// character, as Sublime Text does.
		rest := line.text[*start:]
		if rest == "" {
			return false, nil
		}
		_, size := utf8.DecodeRuneInString(rest)
		if size >= len(rest) {
			return false, nil
		}
		*start += size
		return true, nil
	}
	_, matchEnd, _ := best.regions.at(0)
	consuming := matchEnd > *start
	if !consuming {
		pat := best.context.Patterns[best.patIndex].match
		if pat.Operation.kind == opPush {
			*nonConsumingPushAt = [2]int{matchEnd, len(p.stack) + 1}
		}
	}
	*start = matchEnd
	if best.fromWithPrototype {
		p.protoStarts = append(p.protoStarts, len(p.stack))
	}
	levelContext := getContext(p.stack[len(p.stack)-1].context)
	if levelContext == nil {
		return false, errParse
	}
	if _, err := p.execPattern(line, best, levelContext, ops); err != nil {
		return false, err
	}
	return true, nil
}

// chainEntry is one context to search: the current context and its prototypes.
type chainEntry struct {
	fromWithProto bool
	ctx           contextID
	captures      *levelCaptures
}

// contextIter visits the match patterns of a context, following includes.
func contextIter(ctx *grammarContext, visit func(*grammarContext, int) (bool, error)) (bool, error) {
	ctxStack := []*grammarContext{ctx}
	indexStack := []int{0}
	for len(ctxStack) > 0 {
		last := len(ctxStack) - 1
		c := ctxStack[last]
		index := indexStack[last]
		indexStack[last] = index + 1
		if index < len(c.Patterns) {
			pat := c.Patterns[index]
			if pat.match != nil {
				stop, err := visit(c, index)
				if err != nil || stop {
					return stop, err
				}
				continue
			}
			if pat.include == nil || pat.include.direct == nil {
				continue
			}
			included := getContext(*pat.include.direct)
			if included == nil {
				return false, errParse
			}
			ctxStack = append(ctxStack, included)
			indexStack = append(indexStack, 0)
		} else {
			ctxStack = ctxStack[:last]
			indexStack = indexStack[:last]
		}
	}
	return false, nil
}

func (p *parseState) findBestMatch(line *lineText, start int, cache map[*matchPattern]*region, checkPopLoop bool) (*regexMatch, error) {
	cur := p.stack[len(p.stack)-1]
	context := getContext(cur.context)
	if context == nil {
		return nil, errParse
	}
	var chain []chainEntry
	protoStart := 0
	if len(p.protoStarts) > 0 {
		protoStart = p.protoStarts[len(p.protoStarts)-1]
	}
	// Sublime applies with_prototypes from bottom to top.
	for _, lvl := range p.stack[protoStart:] {
		for _, ctx := range lvl.prototypes {
			chain = append(chain, chainEntry{true, ctx, lvl.captures})
		}
	}
	if context.Prototype != nil {
		chain = append(chain, chainEntry{false, *context.Prototype, nil})
	}
	chain = append(chain, chainEntry{false, cur.context, cur.captures})

	minStart := math.MaxInt
	var best *regexMatch
	popWouldLoop := false
	for _, entry := range chain {
		ctx := getContext(entry.ctx)
		if ctx == nil {
			return nil, errParse
		}
		var result *regexMatch
		earlyReturn := false
		_, err := contextIter(ctx, func(patContext *grammarContext, patIndex int) (bool, error) {
			matchPat := patContext.Patterns[patIndex].match
			matchRegion := p.search(line, start, matchPat, entry.captures, cache)
			if matchRegion == nil {
				return false, nil
			}
			matchStart, matchEnd, _ := matchRegion.at(0)
			if matchStart < minStart || (matchStart == minStart && popWouldLoop) {
				minStart = matchStart
				consuming := matchEnd > start
				popWouldLoop = checkPopLoop && !consuming && matchPat.Operation.kind == opPop
				pushTooDeep := matchPat.Operation.kind == opPush && len(p.stack) >= 100
				if pushTooDeep {
					result = nil
					earlyReturn = true
					return true, nil
				}
				best = &regexMatch{
					regions:           matchRegion,
					context:           patContext,
					patIndex:          patIndex,
					fromWithPrototype: entry.fromWithProto,
					wouldLoop:         popWouldLoop,
				}
				if matchStart == start && !popWouldLoop {
					result = best
					earlyReturn = true
					return true, nil
				}
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if earlyReturn {
			return result, nil
		}
	}
	return best, nil
}

// regexEscape puts a backslash before every regex meta character.
func regexEscape(text string) string {
	var b strings.Builder
	for _, c := range text {
		if strings.ContainsRune(`\.+*?()|[]{}^$#&-~`, c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// substituteBackrefsInRegex replaces each one-digit backreference \N in regexStr with
// substituter(N), or with nothing when it gives no value.
func substituteBackrefsInRegex(regexStr string, substituter func(int) (string, bool)) string {
	var b strings.Builder
	lastWasEscape := false
	for _, c := range regexStr {
		if lastWasEscape && c >= '0' && c <= '9' {
			if sub, ok := substituter(int(c - '0')); ok {
				b.WriteString(sub)
			}
		} else if lastWasEscape {
			b.WriteByte('\\')
			b.WriteRune(c)
		} else if c != '\\' {
			b.WriteRune(c)
		}
		lastWasEscape = c == '\\' && !lastWasEscape
	}
	if lastWasEscape {
		b.WriteByte('\\')
	}
	return b.String()
}

var backrefRegexes = map[string]*onigRegex{}

// regexWithRefs is the pattern's regex with its backreferences filled from captures.
func (m *matchPattern) regexWithRefs(captures *levelCaptures) *onigRegex {
	source := substituteBackrefsInRegex(m.Regex, func(i int) (string, bool) {
		s, e, ok := captures.region.at(i)
		if !ok {
			return "", false
		}
		return regexEscape(captures.line[s:e]), true
	})
	grammarMu.Lock()
	defer grammarMu.Unlock()
	if r, ok := backrefRegexes[source]; ok {
		return r
	}
	r := newOnigRegex(source)
	backrefRegexes[source] = r
	return r
}

func (p *parseState) search(line *lineText, start int, matchPat *matchPattern, captures *levelCaptures, cache map[*matchPattern]*region) *region {
	if r, ok := cache[matchPat]; ok {
		if r == nil {
			return nil
		}
		if matchStart, _, _ := r.at(0); matchStart >= start {
			return r
		}
	}
	regex, canCache := matchPat.regex, true
	if matchPat.HasCaptures && captures != nil {
		regex, canCache = matchPat.regexWithRefs(captures), false
	}
	regions, matched := regex.search(line, start)
	if matched {
		matchStart, matchEnd, _ := regions.at(0)
		var doesSomething bool
		switch matchPat.Operation.kind {
		case opNone:
			doesSomething = matchStart != matchEnd
		case opPush:
			doesSomething = len(p.stack) < 100
		default:
			doesSomething = true
		}
		if canCache && doesSomething {
			cache[matchPat] = regions
		}
		if doesSomething {
			return regions
		}
	} else if canCache {
		cache[matchPat] = nil
	}
	return nil
}

func resolve(ref contextRef) (*grammarContext, error) {
	if ref.direct == nil {
		return nil, errParse
	}
	ctx := getContext(*ref.direct)
	if ctx == nil {
		return nil, errParse
	}
	return ctx, nil
}

// execPattern applies a match: its scopes and captures as stack changes, then its context
// operation. It returns true when the context stack changed.
func (p *parseState) execPattern(line *lineText, m *regexMatch, levelContext *grammarContext, ops *[]posOp) (bool, error) {
	matchStart, matchEnd, _ := m.regions.at(0)
	pat := m.context.Patterns[m.patIndex].match
	if err := p.pushMetaOps(true, matchStart, levelContext, &pat.Operation, ops); err != nil {
		return false, err
	}
	for _, s := range pat.Scope {
		*ops = append(*ops, posOp{matchStart, stackOp{kind: stackPush, scope: s}})
	}
	if pat.Captures != nil {
		type keyed struct {
			index int
			order int
			op    stackOp
		}
		var list []keyed
		for _, c := range pat.Captures {
			capStart, capEnd, ok := m.regions.at(c.index)
			if !ok || capStart == capEnd {
				continue
			}
			for _, s := range c.scopes {
				list = append(list, keyed{capStart, -(capEnd - capStart), stackOp{kind: stackPush, scope: s}})
			}
			list = append(list, keyed{capEnd, -(1 << 31), stackOp{kind: stackPop, n: len(c.scopes)}})
		}
		slices.SortStableFunc(list, func(a, b keyed) int { return cmp.Or(cmp.Compare(a.index, b.index), cmp.Compare(a.order, b.order)) })
		for _, k := range list {
			*ops = append(*ops, posOp{k.index, k.op})
		}
	}
	if len(pat.Scope) > 0 {
		*ops = append(*ops, posOp{matchEnd, stackOp{kind: stackPop, n: len(pat.Scope)}})
	}
	if err := p.pushMetaOps(false, matchEnd, levelContext, &pat.Operation, ops); err != nil {
		return false, err
	}
	return p.performOp(line, m.regions, pat)
}

// pushMetaOps adds the meta scope and clear changes of the contexts a match leaves or enters.
func (p *parseState) pushMetaOps(initial bool, index int, curContext *grammarContext, matchOp *matchOperation, ops *[]posOp) error {
	switch matchOp.kind {
	case opPop:
		v := curContext.MetaScope
		if initial {
			v = curContext.MetaContentScope
		}
		if len(v) > 0 {
			*ops = append(*ops, posOp{index, stackOp{kind: stackPop, n: len(v)}})
		}
		if !initial && curContext.ClearScopes != nil {
			*ops = append(*ops, posOp{index, stackOp{kind: stackRestore}})
		}
	case opPush, opSet:
		isSet := matchOp.kind == opSet
		if initial {
			if isSet && curContext.ClearScopes != nil {
				*ops = append(*ops, posOp{index, stackOp{kind: stackRestore}})
			}
			for _, r := range matchOp.refs {
				ctx, err := resolve(r)
				if err != nil {
					return err
				}
				if !isSet && ctx.ClearScopes != nil {
					*ops = append(*ops, posOp{index, stackOp{kind: stackClear, clear: *ctx.ClearScopes}})
				}
				for _, s := range ctx.MetaScope {
					*ops = append(*ops, posOp{index, stackOp{kind: stackPush, scope: s}})
				}
			}
		} else {
			repush := isSet && (len(curContext.MetaScope) > 0 || len(curContext.MetaContentScope) > 0)
			if !repush {
				for _, r := range matchOp.refs {
					ctx, err := resolve(r)
					if err != nil {
						// A context that does not resolve: stop with an error.
						return err
					}
					if len(ctx.MetaContentScope) > 0 || (ctx.ClearScopes != nil && isSet) {
						repush = true
						break
					}
				}
			}
			if repush {
				numToPop := 0
				for _, r := range matchOp.refs {
					ctx, err := resolve(r)
					if err != nil {
						return err
					}
					numToPop += len(ctx.MetaScope)
				}
				if isSet {
					numToPop += len(curContext.MetaContentScope) + len(curContext.MetaScope)
				}
				if numToPop > 0 {
					*ops = append(*ops, posOp{index, stackOp{kind: stackPop, n: numToPop}})
				}
				for _, r := range matchOp.refs {
					ctx, err := resolve(r)
					if err != nil {
						return err
					}
					if isSet && ctx.ClearScopes != nil {
						*ops = append(*ops, posOp{index, stackOp{kind: stackClear, clear: *ctx.ClearScopes}})
					}
					for _, s := range ctx.MetaScope {
						*ops = append(*ops, posOp{index, stackOp{kind: stackPush, scope: s}})
					}
					for _, s := range ctx.MetaContentScope {
						*ops = append(*ops, posOp{index, stackOp{kind: stackPush, scope: s}})
					}
				}
			}
		}
	}
	return nil
}

// performOp makes the match's change to the context stack. It returns true when the context
// stack changed.
func (p *parseState) performOp(line *lineText, regions *region, pat *matchPattern) (bool, error) {
	var oldProtoIDs []contextID
	hasOld := false
	switch pat.Operation.kind {
	case opPush:
	case opSet:
		if n := len(p.stack); n > 0 {
			oldProtoIDs = p.stack[n-1].prototypes
			hasOld = true
			p.stack = p.stack[:n-1]
		}
	case opPop:
		if n := len(p.stack); n > 0 {
			p.stack = p.stack[:n-1]
		}
		return true, nil
	default:
		return false, nil
	}
	refs := pat.Operation.refs
	for i, r := range refs {
		var protoIDs []contextID
		if i == 0 && hasOld {
			protoIDs = append(protoIDs, oldProtoIDs...)
		}
		if i == len(refs)-1 && pat.WithPrototype != nil {
			if pat.WithPrototype.direct == nil {
				return false, errParse
			}
			protoIDs = append(protoIDs, *pat.WithPrototype.direct)
		}
		if r.direct == nil {
			return false, errParse
		}
		contextID := *r.direct
		ctx := getContext(contextID)
		if ctx == nil {
			return false, errParse
		}
		usesBackrefs := ctx.UsesBackrefs
		for _, id := range protoIDs {
			if c := getContext(id); c != nil && c.UsesBackrefs {
				usesBackrefs = true
			}
		}
		var captures *levelCaptures
		if usesBackrefs {
			captures = &levelCaptures{region: regions, line: line.text}
		}
		p.stack = append(p.stack, stateLevel{context: contextID, prototypes: protoIDs, captures: captures})
	}
	return true, nil
}

// scopeStack is the scopes at a position, and the scopes that clears set aside.
type scopeStack struct {
	clearStack [][]*scopeAtoms
	scopes     []*scopeAtoms
}

// applyWithHook makes a stack change and calls hook for each push (true) and pop.
func (s *scopeStack) applyWithHook(op stackOp, hook func(push bool, stack []*scopeAtoms)) error {
	switch op.kind {
	case stackPush:
		s.scopes = append(s.scopes, op.scope)
		hook(true, s.scopes)
	case stackPop:
		for range op.n {
			if len(s.scopes) > 0 {
				s.scopes = s.scopes[:len(s.scopes)-1]
			}
			hook(false, s.scopes)
		}
	case stackClear:
		var cleared []*scopeAtoms
		if int(op.clear) < 0 {
			cleared = s.scopes
			s.scopes = nil
		} else {
			toLeave := len(s.scopes) - min(int(op.clear), len(s.scopes))
			cleared = slices.Clone(s.scopes[toLeave:])
			s.scopes = s.scopes[:toLeave:toLeave]
		}
		s.clearStack = append(s.clearStack, cleared)
		for range cleared {
			hook(false, s.scopes)
		}
	case stackRestore:
		if len(s.clearStack) == 0 {
			return errors.New("no cleared scopes to restore")
		}
		toPush := s.clearStack[len(s.clearStack)-1]
		s.clearStack = s.clearStack[:len(s.clearStack)-1]
		for _, sc := range toPush {
			s.scopes = append(s.scopes, sc)
			hook(true, s.scopes)
		}
	}
	return nil
}

// highlightState is the foreground of each scope stack level, and the stack.
type highlightState struct {
	styles []Color
	path   scopeStack
}

// Piece is a piece of a line and its foreground.
type Piece struct {
	Foreground Color
	Text       string
}

// HighlightLines colors the lines of one file in order,
// carrying the parse state from line to line.
type HighlightLines struct {
	theme  *Theme
	parse  *parseState
	hstate highlightState
}

// NewHighlightLines starts coloring a file with a syntax and a theme. It is false when the
// syntax's grammar does not load.
func NewHighlightLines(syntax *Syntax, theme *Theme) (*HighlightLines, bool) {
	ps, ok := newParseState(syntax.index)
	if !ok {
		return nil, false
	}
	return &HighlightLines{theme: theme, parse: ps, hstate: highlightState{styles: []Color{theme.defaultForeground()}}}, true
}

// defaultForeground is the theme's foreground, or black when it has none.
func (t *Theme) defaultForeground() Color {
	if t.Foreground != nil {
		return *t.Foreground
	}
	return Color{0, 0, 0}
}

// HighlightLine returns the pieces of the next line with their foregrounds. A failed scope
// change ends the pieces early.
func (hl *HighlightLines) HighlightLine(line string) ([]Piece, error) {
	ops, err := hl.parse.parseLine(line)
	if err != nil {
		return nil, err
	}
	var out []Piece
	pos := 0
	st := &hl.hstate
	for index := 0; ; index++ {
		if pos == len(line) && index >= len(ops) {
			break
		}
		end, op := len(line), stackOp{kind: stackNoop}
		if index < len(ops) {
			end, op = ops[index].at, ops[index].op
		}
		style := Color{0, 0, 0}
		if len(st.styles) > 0 {
			style = st.styles[len(st.styles)-1]
		}
		text := line[pos:end]
		err := st.path.applyWithHook(op, func(push bool, stack []*scopeAtoms) {
			if push {
				st.styles = append(st.styles, hl.theme.stackForeground(stack))
			} else if len(st.styles) > 0 {
				st.styles = st.styles[:len(st.styles)-1]
			}
		})
		if err != nil {
			break
		}
		pos = end
		if text != "" {
			out = append(out, Piece{style, text})
		}
	}
	return out, nil
}

// stackForeground resolves the foreground for a scope stack, with a cache.
func (t *Theme) stackForeground(stack []*scopeAtoms) Color {
	var b strings.Builder
	for i, s := range stack {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s.name)
	}
	key := b.String()
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.colors[key]; ok {
		return c
	}
	atoms := make([]scope, len(stack))
	for i, s := range stack {
		atoms[i] = s.atoms
	}
	c := t.foregroundFor(atoms)
	if t.colors == nil {
		t.colors = map[string]Color{}
	}
	t.colors[key] = c
	return c
}
