// Pseudo code in the style of Cormen et al., Introduction to Algorithms. Write it as plain
// text in a raw block: four spaces indent one level; `//` starts a comment; NAMES-IN-CAPS are
// procedures (small caps); other words are variables (italic), and "words in quotes" are
// prose (upright); `x_i` is a subscript; NIL, TRUE and FALSE are constants;
// `<-` `!=` `<=` `>=` `->` become arrows and relations. Two or more plain words in a row
// also print as prose, with the keywords between them, so "the keys and the lines" never
// prints its "and" as a keyword. `""` is the empty string.
//
// Keep it high level, as the book does: one line per step of the idea, in words and
// notation, not a translation of the code. Leave out loops over indexes, bounds checks,
// error handling and names that only matter to the program.
//
//   #import "clrs.typ": clrs
//   #clrs("Insertion-Sort", "A, n", ```
//   for i <- 2 to n
//       key <- A[i]          // insert A[i] into the sorted A[1 .. i - 1]
//       j <- i - 1
//       while j > 0 and A[j] > key
//           A[j + 1] <- A[j]
//           j <- j - 1
//       A[j + 1] <- key
//   ```)
#let keywords = ("if", "then", "else", "elseif", "for", "to", "downto", "by", "each", "in",
  "while", "do", "repeat", "until", "return", "and", "or", "not", "error", "break",
  "continue", "let", "yield")
#let constants = ("nil", "NIL", "true", "TRUE", "false", "FALSE")
#let symbols = ("<-": sym.arrow.l, "!=": sym.eq.not, "<=": sym.lt.eq, ">=": sym.gt.eq,
  "->": sym.arrow.r, "-": sym.minus, "==": "==", "inf": sym.infinity, "*": sym.dot.op, "...": sym.dots.h)
#let pattern = regex("//.*|\"[^\"]*\"|[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)+|[A-Za-z_][A-Za-z0-9_']*|\d+(?:\.\d+)?|\.\.\.|<-|!=|<=|>=|->|==|\S")

#let procedure(t) = smallcaps(t.split("-").map(w => w.first() + lower(w.slice(1))).join("-"))

#let token(t) = {
  if t == "\"\"" {
    "\"\""
  } else if t.starts-with("\"") {
    t.slice(1, -1)
  } else if t.starts-with("//") {
    h(1.2em)
    text(fill: luma(85), [▹ #t.slice(2).trim()])
  } else if t in constants {
    smallcaps(lower(t))
  } else if t in keywords {
    text(weight: "bold", lower(t))
  } else if t in symbols {
    symbols.at(t)
  } else if t.match(regex("^[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)+$")) != none or (t.len() > 1 and upper(t) == t and t.match(regex("^[A-Z]+$")) != none and t.len() > 3) {
    procedure(t)
  } else if t.match(regex("^\d")) != none {
    t
  } else if t.match(regex("^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+$")) != none {
    // A name in capitals such as RIBBON_DIFF, as it is written.
    t
  } else if t.match(regex("^[A-Za-z][A-Za-z0-9']*_[A-Za-z0-9']+$")) != none {
    let (base, index) = t.split("_")
    emph(base) + sub(emph(index))
  } else if t.match(regex("^[A-Za-z_]")) != none {
    emph(t)
  } else {
    t
  }
}

// plain is a lowercase word that is neither a keyword nor a constant: a variable when it
// stands alone, English when it stands next to another.
#let plain(t) = t.match(regex("^[a-z][a-z']+$")) != none and not (t in keywords) and not (t in constants)

#let line-content(s) = {
  let parts = s.matches(pattern).map(m => m.text)
  let n = parts.len()
  // A keyword between two plain words reads as English, as in "keys and lines".
  let english = parts.enumerate().map(((i, p)) => plain(p) or (p in keywords and i > 0 and i < n - 1 and plain(parts.at(i - 1)) and plain(parts.at(i + 1))))
  // Prose is a run of two or more English words.
  let prose = english.enumerate().map(((i, e)) => e and ((i > 0 and english.at(i - 1)) or (i < n - 1 and english.at(i + 1))))
  let out = ()
  for (i, p) in parts.enumerate() {
    // A space between words, none around punctuation such as ( ) [ ] , .
    if i > 0 {
      let prev = parts.at(i - 1)
      let tight = p in (")", "]", ",", ".", ":", ";") or prev in ("(", "[", ".") or (p in ("(", "[") and prev.match(regex("^[A-Za-z_]")) != none)
      if not tight { out.push(" ") }
    }
    out.push(if prose.at(i) { p } else { token(p) })
  }
  out.join()
}

#let clrs(name, params, code) = {
  set page(width: auto, height: auto, margin: (x: 18pt, y: 14pt), fill: white)
  set text(font: "New Computer Modern", size: 13pt)
  let lines = code.text.split("\n")
  while lines.len() > 0 and lines.last().trim() == "" { let _ = lines.pop() }
  let header = procedure(upper(name)) + "(" + line-content(params) + ")"
  block(below: 0.7em, header)
  let rows = ()
  let n = 0
  for l in lines {
    let content = l.trim(at: start)
    let depth = calc.floor((l.len() - content.len()) / 4)
    if content == "" { rows.push([]); rows.push([]); continue }
    n += 1
    rows.push(text(size: 10pt, fill: luma(110), str(n)))
    rows.push(pad(left: depth * 1.6em, line-content(content)))
  }
  grid(columns: 2, column-gutter: 1em, row-gutter: 0.55em, align: (right + horizon, left + horizon), ..rows)
}
