package syntect

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"io"
	"sync"
)

// grammars.json.gz holds two-face's linked syntax set (bat's syntaxes as syntect loads them
// with extra_no_newlines), one entry per syntax in syntax set order, each context list sorted
// by name so that a context's position is its ContextId index. testdata/gen writes it.
//
//go:embed grammars.json.gz
var grammarsGz []byte

// contextID names a context: a syntax and a context of it.
type contextID struct {
	Syntax  int `json:"syntax_index"`
	Context int `json:"context_index"`
}

// contextRef is a reference to a context. Only direct references are usable after linking;
// the others never resolve.
type contextRef struct {
	direct *contextID
}

func (r *contextRef) UnmarshalJSON(data []byte) error {
	var v struct {
		Direct *contextID `json:"Direct"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		// A non-object form; it stays unresolved.
		return nil
	}
	r.direct = v.Direct
	return nil
}

// opKind tells what a match does to the context stack.
type opKind uint8

const (
	opNone opKind = iota
	opPush
	opSet
	opPop
)

// matchOperation is what a match does to the context stack, and the contexts it pushes or
// sets.
type matchOperation struct {
	kind opKind
	refs []contextRef
}

func (m *matchOperation) UnmarshalJSON(data []byte) error {
	var name string
	if json.Unmarshal(data, &name) == nil {
		switch name {
		case "Pop":
			m.kind = opPop
		default:
			m.kind = opNone
		}
		return nil
	}
	var v struct {
		Push []contextRef `json:"Push"`
		Set  []contextRef `json:"Set"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v.Push != nil {
		m.kind, m.refs = opPush, v.Push
	} else {
		m.kind, m.refs = opSet, v.Set
	}
	return nil
}

// clearAmount is how many scopes a context clears: all of them (-1) or the top n.
type clearAmount int

func (c *clearAmount) UnmarshalJSON(data []byte) error {
	var name string
	if json.Unmarshal(data, &name) == nil {
		*c = -1
		return nil
	}
	var v struct {
		TopN int `json:"TopN"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*c = clearAmount(v.TopN)
	return nil
}

// capture is one entry of a capture mapping: a group index and its scopes.
type capture struct {
	index  int
	scopes scopeList
}

func (c *capture) UnmarshalJSON(data []byte) error {
	var v []json.RawMessage
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if len(v) != 2 {
		return nil
	}
	if err := json.Unmarshal(v[0], &c.index); err != nil {
		return err
	}
	return json.Unmarshal(v[1], &c.scopes)
}

// scopeAtoms is a scope with its atoms, shared by every use of the same name.
type scopeAtoms struct {
	name  string
	atoms scope
}

var (
	scopeMu    sync.Mutex
	scopeTable = map[string]*scopeAtoms{}
)

func internScope(name string) *scopeAtoms {
	scopeMu.Lock()
	defer scopeMu.Unlock()
	if s, ok := scopeTable[name]; ok {
		return s
	}
	s := &scopeAtoms{name: name, atoms: parseScope(name)}
	scopeTable[name] = s
	return s
}

// scopeList is a list of interned scopes.
type scopeList []*scopeAtoms

func (s *scopeList) UnmarshalJSON(data []byte) error {
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return err
	}
	*s = make(scopeList, len(names))
	for i, name := range names {
		(*s)[i] = internScope(name)
	}
	return nil
}

// matchPattern is a match rule of a context: a regex, its scopes and captures, and what it
// does to the context stack.
type matchPattern struct {
	HasCaptures   bool           `json:"has_captures"`
	Regex         string         `json:"regex"`
	Scope         scopeList      `json:"scope"`
	Captures      []capture      `json:"captures"`
	Operation     matchOperation `json:"operation"`
	WithPrototype *contextRef    `json:"with_prototype"`

	regex *onigRegex
}

// pattern is an entry of a context: a match or an include.
type pattern struct {
	match   *matchPattern
	include *contextRef
}

func (p *pattern) UnmarshalJSON(data []byte) error {
	var v struct {
		Match   *matchPattern `json:"Match"`
		Include *contextRef   `json:"Include"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	p.match, p.include = v.Match, v.Include
	if p.match != nil {
		p.match.regex = newOnigRegex(p.match.Regex)
	}
	return nil
}

// grammarContext is a context of a syntax: its scopes and patterns.
type grammarContext struct {
	MetaScope            scopeList    `json:"meta_scope"`
	MetaContentScope     scopeList    `json:"meta_content_scope"`
	MetaIncludePrototype bool         `json:"meta_include_prototype"`
	ClearScopes          *clearAmount `json:"clear_scopes"`
	Prototype            *contextID   `json:"prototype"`
	UsesBackrefs         bool         `json:"uses_backrefs"`
	Patterns             []pattern    `json:"patterns"`
}

// grammar is one syntax's contexts.
type grammar struct {
	names    map[string]int
	contexts []*grammarContext
}

type rawGrammar struct {
	Name     string            `json:"name"`
	Contexts []json.RawMessage `json:"contexts"`
}

var (
	grammarMu    sync.Mutex
	grammarCache = map[int]*grammar{}
)

// grammarsRaw is every syntax's undecoded grammar, in syntax set order.
var grammarsRaw = sync.OnceValue(func() []json.RawMessage {
	zr, err := gzip.NewReader(bytes.NewReader(grammarsGz))
	if err != nil {
		panic(err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		panic(err)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		panic(err)
	}
	return raw
})

// loadGrammar decodes the contexts of one syntax on first use.
func loadGrammar(index int) *grammar {
	all := grammarsRaw()
	grammarMu.Lock()
	defer grammarMu.Unlock()
	if g, ok := grammarCache[index]; ok {
		return g
	}
	if index < 0 || index >= len(all) {
		grammarCache[index] = nil
		return nil
	}
	var raw rawGrammar
	if err := json.Unmarshal(all[index], &raw); err != nil {
		panic(err)
	}
	g := &grammar{names: map[string]int{}}
	for i, entry := range raw.Contexts {
		var pair []json.RawMessage
		if err := json.Unmarshal(entry, &pair); err != nil || len(pair) != 2 {
			panic("bad context entry")
		}
		var name string
		if err := json.Unmarshal(pair[0], &name); err != nil {
			panic(err)
		}
		ctx := &grammarContext{}
		if err := json.Unmarshal(pair[1], ctx); err != nil {
			panic(err)
		}
		g.names[name] = i
		g.contexts = append(g.contexts, ctx)
	}
	grammarCache[index] = g
	return g
}

// getContext returns the context that id names.
func getContext(id contextID) *grammarContext {
	g := loadGrammar(id.Syntax)
	if g == nil || id.Context < 0 || id.Context >= len(g.contexts) {
		return nil
	}
	return g.contexts[id.Context]
}
