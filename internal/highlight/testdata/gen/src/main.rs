// Dumps syntect data for the Go highlight package.
// `cargo run --release -- themes` prints the default themes; the Go package embeds a compact
// form of them in themes.json (only the scope selectors and colors).
// `cargo run --release -- scopes FILE...` prints, for each file, every token's text and scope
// stack under the terminal theme, to compare with the Go parser.
// `cargo run --release -- paints THEME FILE...` prints each line's paint per byte with
// ribbon's highlight.rs (copied into src/ without its tests), for the Go comparison test.
// `cargo run --release -- grammars | gzip -9 > ../../grammars.json.gz` writes the linked
// syntax definitions for the Go parser.
// `cargo run --release -- syntaxes > ../../syntaxes.json` writes two-face's syntax names, scopes,
// extensions and first-line patterns, in syntax set order.
#![allow(dead_code)]
mod highlight;
use syntect::highlighting::ThemeSet;
use syntect::parsing::{ParseState, ScopeStack, ScopeStackOp};

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    match args[0].as_str() {
        "themes" => {
            let themes = ThemeSet::load_defaults();
            let mut out = serde_json::Map::new();
            for (name, theme) in &themes.themes {
                out.insert(name.clone(), serde_json::to_value(theme).unwrap());
            }
            println!("{}", serde_json::to_string_pretty(&out).unwrap());
        }
        "scopes" => {
            let ss = two_face::syntax::extra_no_newlines();
            for path in &args[1..] {
                let text = std::fs::read_to_string(path).unwrap();
                let ext = std::path::Path::new(path).extension().and_then(|e| e.to_str()).unwrap_or("");
                let syntax = ss.find_syntax_by_extension(ext).unwrap_or_else(|| ss.find_syntax_plain_text());
                println!("== {path} {}", syntax.name);
                let mut state = ParseState::new(syntax);
                let mut stack = ScopeStack::new();
                for line in text.lines() {
                    let ops = state.parse_line(line, &ss).unwrap();
                    let mut last = 0;
                    let mut pieces = Vec::new();
                    for (at, op) in ops {
                        if at > last {
                            pieces.push((line[last..at].to_owned(), stack.to_string()));
                            last = at;
                        }
                        stack.apply(&op).unwrap();
                        let _ = ScopeStackOp::Noop;
                    }
                    if last < line.len() {
                        pieces.push((line[last..].to_owned(), stack.to_string()));
                    }
                    for (text, scopes) in pieces {
                        println!("{text:?}\t{scopes}");
                    }
                    println!("--");
                }
            }
        }
        "syntaxes" => {
            let ss = two_face::syntax::extra_no_newlines();
            let list: Vec<_> = ss
                .syntaxes()
                .iter()
                .map(|s| serde_json::json!({"name": s.name, "scope": s.scope.to_string(), "extensions": s.file_extensions, "first_line": s.first_line_match}))
                .collect();
            println!("{}", serde_json::to_string(&list).unwrap());
        }
        "grammars" => {
            // The linked syntax definitions, contexts sorted by name so a context's position is
            // its ContextId index, for the Go parser (grammars.json.gz).
            let ss = two_face::syntax::extra_no_newlines();
            let builder = ss.into_builder();
            let list: Vec<_> = builder
                .syntaxes()
                .iter()
                .map(|s| {
                    let mut contexts: Vec<_> = s.contexts.iter().collect();
                    contexts.sort_by(|a, b| a.0.cmp(b.0));
                    let contexts: Vec<_> = contexts.into_iter().map(|(name, c)| serde_json::json!([name, c])).collect();
                    serde_json::json!({"name": s.name, "scope": s.scope.to_string(), "contexts": contexts})
                })
                .collect();
            println!("{}", serde_json::to_string(&list).unwrap());
        }
        "paints" => {
            // Every line's paint per byte: `.` plain, `c` comment, `1`-`7` ANSI, `#rrggbb` per
            // byte for RGB themes is too long, so RGB paints print as letters, A for the first color in
            // the `-- colors` line.
            let h = highlight::Highlighter::new(&args[1]).unwrap();
            for path in &args[2..] {
                let text = std::fs::read_to_string(path).unwrap();
                let lines: Vec<String> = text.lines().map(str::to_owned).collect();
                println!("== {path} {}", h.syntax_for(path, lines.first().map(String::as_str)).name);
                let mut colors: Vec<[u8; 3]> = Vec::new();
                for tokens in h.highlight(path, &lines) {
                    let mut out = String::new();
                    for (paint, text) in tokens {
                        let c = match paint {
                            highlight::Paint::Plain => ".".to_owned(),
                            highlight::Paint::Comment => "c".to_owned(),
                            highlight::Paint::Ansi(i) => i.to_string(),
                            highlight::Paint::Rgb(rgb) => {
                                let i = colors.iter().position(|c| *c == rgb).unwrap_or_else(|| { colors.push(rgb); colors.len() - 1 });
                                ((b'A' + i as u8) as char).to_string()
                            }
                        };
                        out.push_str(&c.repeat(text.len()));
                    }
                    println!("{out}");
                }
                println!("-- colors {}", colors.iter().map(|c| format!("{:02x}{:02x}{:02x}", c[0], c[1], c[2])).collect::<Vec<_>>().join(" "));
                let ranges = h.comment_ranges(path, &lines, &vec![true; lines.len()]);
                println!("-- comments");
                for r in ranges {
                    println!("{}", r.iter().map(|r| format!("{}..{}", r.start, r.end)).collect::<Vec<_>>().join(","));
                }
            }
        }
        _ => panic!("unknown command"),
    }
}
