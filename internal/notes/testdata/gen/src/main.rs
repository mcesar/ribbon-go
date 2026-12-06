//! Writes the parity fixtures for the Go ports of git.rs, history.rs, patch.rs, reviewed.rs,
//! notes.rs, listen.rs, github.rs, and the serde_json behavior they rely on.
//!
//! It compiles the real Rust modules from ribbon-diff with #[path]. To regenerate:
//!
//!     cd internal/notes/testdata/gen
//!     cargo run --offline --release -- ../../../../../ribbon-diff ../../..
//!
//! The first argument is the ribbon-diff checkout (git commands run there); the second is
//! the ribbon-go `internal` folder, where each package's testdata gets its fixture file.

#![allow(dead_code)]

#[path = "../../../../../../ribbon-diff/src/git.rs"]
mod git;
#[path = "../../../../../../ribbon-diff/src/github.rs"]
mod github;
#[path = "../../../../../../ribbon-diff/src/history.rs"]
mod history;
#[path = "../../../../../../ribbon-diff/src/listen.rs"]
mod listen;
#[path = "../../../../../../ribbon-diff/src/notes.rs"]
mod notes;
#[path = "../../../../../../ribbon-diff/src/patch.rs"]
mod patch;
#[path = "../../../../../../ribbon-diff/src/reviewed.rs"]
mod reviewed;

use serde_json::{json, Value};
use std::collections::{BTreeSet, HashMap};
use std::path::{Path, PathBuf};
use std::process::Command;

struct Rng(u64);

impl Rng {
    fn next(&mut self) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0
    }
    fn below(&mut self, n: usize) -> usize {
        (self.next() % n as u64) as usize
    }
    fn pick<'a, T>(&mut self, items: &'a [T]) -> &'a T {
        &items[self.below(items.len())]
    }
    fn chance(&mut self, percent: usize) -> bool {
        self.below(100) < percent
    }
}

fn git_out(dir: &Path, args: &[&str]) -> String {
    let out = Command::new("git").current_dir(dir).args(args).output().expect("git");
    String::from_utf8_lossy(&out.stdout).into_owned()
}

fn write_lines(path: PathBuf, lines: &[Value]) {
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    let text: String = lines.iter().map(|l| l.to_string() + "\n").collect();
    std::fs::write(&path, text).unwrap();
    eprintln!("{}: {} cases", path.display(), lines.len());
}

fn opt(s: &Option<String>) -> Value {
    s.as_ref().map_or(Value::Null, |s| json!(s))
}

fn fnv(bytes: &[u8]) -> String {
    let mut h = 0xcbf29ce484222325u64;
    for &b in bytes {
        h = (h ^ b as u64).wrapping_mul(0x100000001b3);
    }
    format!("{}:{h:016x}", bytes.len())
}

// ---------------------------------------------------------------- serde_json

const JSON_HAND: &[&str] = &[
    "", " ", "null", "true", "false", "nul", "tru", "fals", "nulx", "0", "-0", "-0.0", "00", "01", "-", "-a", "1.", "1.e5", "1e", "1e+",
    "1e-", "1E5", "1e400", "-1e400", "1e-400", "0e999999999999", "1e999999999999", "0.1", "0.3", "1.5", "123.456", "1e15", "1e16", "1e-5",
    "1e-6", "1e-7", "1.5e300", "5e-324", "2.2250738585072014e-308", "1.7976931348623157e308", "18446744073709551615",
    "18446744073709551616", "-9223372036854775808", "-9223372036854775809", "123456789012345678901234567890",
    "1234567890123456789012.5e-3", "0.000000000000000000000000000001", "12345678901234567890.123", "3.141592653589793238462643",
    "\"\"", "\"a\"", "\"\\u0041\"", "\"\\ud83d\\ude00\"", "\"\\ud83d\"", "\"\\ud83dx\"", "\"\\ud83d\\x\"", "\"\\ude00\"", "\"\\ud83d\\u0041\"",
    "\"\\u00\"", "\"\\u00zz\"", "\"\\q\"", "\"\\", "\"abc", "\"a\tb\"", "\"a\nb\"", "\"\\/\\b\\f\\n\\r\\t\\\"\\\\\"", "\"é漢😀\"",
    "\"\\u0000\\u001f\\u007f\"", "[]", "[ ]", "[1,]", "[1 2]", "[,1]", "[1", "[1,", "{}", "{ }", "{\"a\"}", "{\"a\":}", "{\"a\":1,}",
    "{\"a\":1 \"b\":2}", "{1:2}", "{\"a\":1,2}", "{\"a\"", "{\"a\":1", "{\"a\":1,", "{\"a\" 1}", "[1] x", "[1]  \n ", "{} {}",
    "{\"b\":1,\"a\":2,\"b\":3}", "{\"k\":[1,{\"x\":null,\"y\":[true,false]}],\"e\":{},\"f\":[]}", "\n\n  [\n1,\n  x]", "\r\n{\"a\":\r\n  ?}",
    "[\"a\", \"b\"\n,\n\"c\" \"d\"]", "{\"version\":1,\"files\":[]}", "  {\"a\": -12.50e+2, \"b\": 1E-2}", "[1e308, 1e309]", "[-1e-320]",
    "\u{feff}{}", "[\"\u{7f}\"]", "{\"a\":\"x\\u0020y\"}",
];

fn json_case(input: &str) -> Value {
    let value = match serde_json::from_str::<Value>(input) {
        Ok(v) => json!({ "pretty": serde_json::to_string_pretty(&v).unwrap(), "compact": v.to_string() }),
        Err(e) => json!({ "err": e.to_string() }),
    };
    let array = match serde_json::from_str::<Vec<Value>>(input) {
        Ok(v) => json!({ "compact": Value::Array(v).to_string() }),
        Err(e) => json!({ "err": e.to_string() }),
    };
    json!({ "in": input, "value": value, "array": array })
}

fn json_fixtures(rng: &mut Rng) -> Vec<Value> {
    let mut cases: Vec<String> = JSON_HAND.iter().map(|s| s.to_string()).collect();
    for depth in [126, 127, 128, 129] {
        cases.push("[".repeat(depth) + &"]".repeat(depth));
        cases.push("{\"a\":".repeat(depth) + "1" + &"}".repeat(depth));
    }
    let alphabet: Vec<char> = "{}[]\":,0123456789-+.eEtrufalsn \n\t\\u/abcdDC8Fé\u{1}".chars().collect();
    for _ in 0..4000 {
        let len = rng.below(24);
        cases.push((0..len).map(|_| *rng.pick(&alphabet)).collect());
    }
    let docs = [
        "{\"version\": 1, \"files\": [{\"path\": \"a.rs\", \"annotations\": [{\"newRange\": [1, 2], \"summary\": \"s\\n\\u00e9\"}]}]}",
        "[{\"name\":\"lint\",\"bucket\":\"fail\"},{\"name\":\"x\",\"bucket\":null}, -1.25e-3, 18446744073709551615]",
        "{\"a\": [true, false, null, \"\\ud83d\\ude00\", 0.5, -7]}",
    ];
    for doc in docs {
        for end in 0..=doc.len() {
            if doc.is_char_boundary(end) {
                cases.push(doc[..end].to_owned());
            }
        }
        let chars: Vec<char> = doc.chars().collect();
        for _ in 0..300 {
            let mut c = chars.clone();
            let at = rng.below(c.len());
            match rng.below(3) {
                0 => {
                    c.remove(at);
                }
                1 => c.insert(at, *rng.pick(&alphabet)),
                _ => c[at] = *rng.pick(&alphabet),
            }
            cases.push(c.into_iter().collect());
        }
    }
    let mut out: Vec<Value> = cases.iter().map(|c| json_case(c)).collect();
    // Floats: random bit patterns and random decimal texts.
    for _ in 0..3000 {
        let f = f64::from_bits(rng.next());
        if f.is_finite() {
            out.push(json!({ "bits": f.to_bits().to_string(), "text": Value::from(f).to_string() }));
        }
    }
    for _ in 0..3000 {
        let digits = 1 + rng.below(25);
        let mut s: String = if rng.chance(30) { "-".into() } else { String::new() };
        for i in 0..digits {
            if i == 0 {
                s.push((b'1' + rng.below(9) as u8) as char);
            } else {
                s.push((b'0' + rng.below(10) as u8) as char);
            }
        }
        if rng.chance(60) {
            let at = 1 + rng.below(s.len());
            s.insert(at.min(s.len()), '.');
            if s.ends_with('.') {
                s.push('5');
            }
        }
        if rng.chance(50) {
            s.push_str(&format!("e{}{}", if rng.chance(50) { "-" } else { "" }, rng.below(330)));
        }
        out.push(json_case(&s));
    }
    out
}

// ---------------------------------------------------------------- notes

fn note_value(n: &notes::Note) -> Value {
    json!({
        "id": opt(&n.id), "path": n.path, "old_side": n.old_side, "range": [n.range.0, n.range.1], "anchor": opt(&n.anchor),
        "summary": n.summary, "rationale": opt(&n.rationale), "author": opt(&n.author), "status": opt(&n.status),
        "reply": opt(&n.reply), "kind": opt(&n.kind), "editable": n.editable,
    })
}

fn note_from(v: &Value) -> notes::Note {
    let s = |k: &str| v[k].as_str().map(str::to_owned);
    notes::Note {
        id: s("id"),
        path: v["path"].as_str().unwrap().to_owned(),
        old_side: v["old_side"].as_bool().unwrap(),
        range: (v["range"][0].as_u64().unwrap() as usize, v["range"][1].as_u64().unwrap() as usize),
        anchor: s("anchor"),
        summary: v["summary"].as_str().unwrap().to_owned(),
        rationale: s("rationale"),
        author: s("author"),
        status: s("status"),
        reply: s("reply"),
        kind: s("kind"),
        editable: v["editable"].as_bool().unwrap(),
    }
}

fn random_text(rng: &mut Rng, max: usize) -> String {
    let pieces = ["a", "bc", "word", "longerword", " ", " ", "  ", "\n", "漢字", "😀", "e\u{301}", "\t", "\u{7}", "·", "x-y", "\u{200b}", "ｗ", "", "z"];
    let n = rng.below(max + 1);
    (0..n).map(|_| *rng.pick(&pieces)).collect()
}

fn random_annotation(rng: &mut Rng) -> Value {
    let mut a = serde_json::Map::new();
    let strings = ["", "  ", "x", "open", "done", "new", "dismissed", "review", "you", "claude", "question", "n1", "n2", "line one\nline two"];
    for key in ["id", "anchor", "summary", "rationale", "author", "status", "reply", "kind"] {
        if rng.chance(if key == "summary" { 92 } else { 45 }) {
            let v = match rng.below(10) {
                0 => json!(5),
                1 => Value::Null,
                2 => json!(random_text(rng, 8)),
                _ => json!(rng.pick(&strings)),
            };
            a.insert(key.into(), v);
        }
    }
    for key in ["newRange", "oldRange"] {
        if rng.chance(40) {
            let v = match rng.below(8) {
                0 => json!([0, 1]),
                1 => json!([3, 2]),
                2 => json!([1]),
                3 => json!("1-2"),
                4 => json!([1.0, 2]),
                _ => {
                    let a0 = 1 + rng.below(12);
                    json!([a0, a0 + rng.below(4)])
                }
            };
            a.insert(key.into(), v);
        }
    }
    Value::Object(a)
}

fn notes_fixtures(rng: &mut Rng, dir: &Path) -> Vec<Value> {
    let mut out = Vec::new();
    let mut inputs: Vec<String> = vec![
        "".into(), "[]".into(), "{}".into(), "null".into(), "{\"files\": 5}".into(), "{\"files\": [5]}".into(), "{\"files\": [{}]}".into(),
        "{\"files\": [{\"path\": \" \"}]}".into(), "{\"files\": [{\"path\": \"a\", \"annotations\": [{}]}]}".into(), "{ broken".into(),
        "{\"files\": [{\"path\": \"a\", \"annotations\": 3}]}".into(),
    ];
    for _ in 0..600 {
        let files: Vec<Value> = (0..rng.below(3))
            .map(|_| {
                let mut f = serde_json::Map::new();
                if rng.chance(93) {
                    f.insert("path".into(), json!(rng.pick(&["a.rs", "src/b.ts", " ", "漢.rs"])));
                }
                f.insert("annotations".into(), Value::Array((0..rng.below(4)).map(|_| random_annotation(rng)).collect()));
                Value::Object(f)
            })
            .collect();
        inputs.push(json!({ "version": 1, "files": files }).to_string());
    }
    let line_sets: Vec<Vec<String>> = vec![
        vec![],
        ["a", "b", "target", "c", "target"].iter().map(|s| s.to_string()).collect(),
        ["x", "open", "x", "done", "x", "open", "", "n1"].iter().map(|s| s.to_string()).collect(),
    ];
    for input in inputs {
        let editable = rng.chance(60);
        let result = match notes::parse(&input, editable) {
            Ok(list) => {
                let details: Vec<Value> = list
                    .iter()
                    .map(|n| {
                        let lines = rng.pick(&line_sets);
                        let width = rng.below(20);
                        json!({
                            "note": note_value(n), "is_open": n.is_open(), "is_undecided": n.is_undecided(), "is_question": n.is_question(),
                            "is_finding": n.is_finding(), "state": n.state(), "lines": lines, "place": notes::place(n, lines),
                            "width": width,
                            "rows": notes::rows(n, width).into_iter().map(|(p, r)| json!([format!("{p:?}"), r])).collect::<Vec<_>>(),
                        })
                    })
                    .collect();
                json!({ "notes": details })
            }
            Err(e) => json!({ "err": format!("{e:#}") }),
        };
        out.push(json!({ "kind": "parse", "in": input, "editable": editable, "result": result }));
    }
    for _ in 0..1500 {
        let text = random_text(rng, 14);
        let width = rng.below(14);
        out.push(json!({ "kind": "wrap", "in": text, "width": width, "rows": notes::wrap(&text, width) }));
    }
    // File changes, replayed in order in one folder.
    let root = dir.join("notes-root");
    let _ = std::fs::remove_dir_all(&root);
    let path = notes::notes_file(&root);
    let shown = |text: String| text.replace(root.to_str().unwrap(), "<dir>");
    let mut ops: Vec<Value> = Vec::new();
    for step in 0..400 {
        let op = match rng.below(12) {
            0..=4 => {
                let mut n = json!({
                    "id": format!("n{}", rng.below(6)), "path": rng.pick(&["a.rs", "b.rs", "c/d.rs"]), "old_side": rng.chance(30),
                    "range": [1 + step % 5, 1 + step % 5 + rng.below(3)], "summary": random_text(rng, 5) + "s", "editable": true,
                });
                for key in ["anchor", "rationale", "author", "status", "kind"] {
                    if rng.chance(50) {
                        n[key] = json!(rng.pick(&["", "x", "open", "you", "review", "question"]));
                    }
                }
                if rng.chance(15) {
                    n["id"] = Value::Null;
                }
                json!({ "op": "add", "note": n })
            }
            5 | 6 => json!({ "op": "set_status", "id": format!("n{}", rng.below(6)), "status": rng.pick(&["done", "open", "posted"]) }),
            7 | 8 => json!({ "op": "remove", "id": format!("n{}", rng.below(6)) }),
            9 => json!({ "op": "write", "text": rng.pick(&[
                "{ broken", "[]", "null", "{\"files\": 3, \"extra\": {\"k\": [1.5, -0.0, 1e20]}}", "{\"version\":1,\"files\":[{\"path\":\"a.rs\",\"annotations\":\"x\"},{\"path\":\"b.rs\"},7]}",
                "{\"z\":1,\"files\":[{\"annotations\":[{\"id\":\"n1\",\"summary\":\"keep\",\"newRange\":[2,3]}],\"path\":\"a.rs\",\"other\":\"\\u0001\"}]}",
            ]) }),
            10 => json!({ "op": "delete" }),
            _ => json!({ "op": "load" }),
        };
        let error = match op["op"].as_str().unwrap() {
            "add" => notes::add(&path, &note_from(&op["note"])).err().map(|e| format!("{e:#}")),
            "set_status" => notes::set_status(&path, op["id"].as_str().unwrap(), op["status"].as_str().unwrap()).err().map(|e| format!("{e:#}")),
            "remove" => notes::remove(&path, op["id"].as_str().unwrap()).err().map(|e| format!("{e:#}")),
            "write" => {
                std::fs::create_dir_all(path.parent().unwrap()).unwrap();
                std::fs::write(&path, op["text"].as_str().unwrap()).unwrap();
                None
            }
            "delete" => {
                let _ = std::fs::remove_file(&path);
                None
            }
            _ => match notes::load(&path, true) {
                Ok(list) => Some(Value::Array(list.iter().map(note_value).collect()).to_string()),
                Err(e) => Some(format!("{e:#}")),
            },
        };
        let file = std::fs::read_to_string(&path).ok();
        ops.push(json!({ "op": op, "error": error.map(shown), "file": file }));
    }
    let _ = std::fs::remove_dir_all(&root);
    out.push(json!({ "kind": "ops", "ops": ops }));
    // Errors from the file system.
    for setup in ["dir-is-file", "notes-is-dir", "not-utf8", "load-dir", "load-not-utf8"] {
        let root = dir.join(format!("io-{setup}"));
        let _ = std::fs::remove_dir_all(&root);
        std::fs::create_dir_all(&root).unwrap();
        let path = notes::notes_file(&root);
        match setup {
            "dir-is-file" => std::fs::write(root.join(".ribbon"), "x").unwrap(),
            "notes-is-dir" | "load-dir" => std::fs::create_dir_all(&path).unwrap(),
            _ => {
                std::fs::create_dir_all(path.parent().unwrap()).unwrap();
                std::fs::write(&path, b"{\xff}").unwrap();
            }
        }
        let note = notes::Note { id: Some("n1".into()), path: "a".into(), old_side: false, range: (1, 1), anchor: None, summary: "s".into(), rationale: None, author: None, status: None, reply: None, kind: None, editable: true };
        let error = if setup.starts_with("load") { notes::load(&path, true).err() } else { notes::add(&path, &note).err() };
        out.push(json!({ "kind": "io", "setup": setup, "error": error.map(|e| format!("{e:#}").replace(root.to_str().unwrap(), "<dir>")) }));
        let _ = std::fs::remove_dir_all(&root);
    }
    out
}

// ---------------------------------------------------------------- reviewed

fn reviewed_fixtures(rng: &mut Rng, dir: &Path) -> Vec<Value> {
    let mut out = Vec::new();
    for _ in 0..500 {
        let path = random_text(rng, 3);
        let old: Vec<String> = (0..rng.below(4)).map(|_| random_text(rng, 3)).collect();
        let new: Vec<String> = (0..rng.below(4)).map(|_| random_text(rng, 3)).collect();
        out.push(json!({ "kind": "hash", "path": path, "old": old, "new": new, "hash": reviewed::hunk_hash(&path, &old, &new) }));
    }
    let root = dir.join("reviewed-root");
    let _ = std::fs::remove_dir_all(&root);
    let file = reviewed::reviewed_file(&notes::notes_file(&root));
    let mut ops = Vec::new();
    for _ in 0..200 {
        let op = match rng.below(8) {
            0..=4 => {
                let changes: Vec<Value> = (0..rng.below(4)).map(|_| json!([format!("h{}", rng.below(6)), rng.pick(&["a.rs", "b.rs"])])).collect();
                json!({ "op": "set", "changes": changes, "reviewed": rng.chance(65) })
            }
            5 => json!({ "op": "write", "text": rng.pick(&["{ broken", "null", "{\"reviewed\": 5, \"x\": [1]}", "{\"reviewed\": [{\"hash\": 3}, {\"hash\": \"h1\", \"path\": \"z\"}, 4]}", "\u{ff}"]) }),
            6 => json!({ "op": "delete" }),
            _ => json!({ "op": "load" }),
        };
        let mut loaded = Value::Null;
        let error = match op["op"].as_str().unwrap() {
            "set" => {
                let changes: Vec<(String, String)> = op["changes"].as_array().unwrap().iter().map(|c| (c[0].as_str().unwrap().into(), c[1].as_str().unwrap().into())).collect();
                reviewed::set(&file, &changes, op["reviewed"].as_bool().unwrap()).err().map(|e| format!("{e:#}").replace(root.to_str().unwrap(), "<dir>"))
            }
            "write" => {
                std::fs::create_dir_all(file.parent().unwrap()).unwrap();
                std::fs::write(&file, op["text"].as_str().unwrap()).unwrap();
                None
            }
            "delete" => {
                let _ = std::fs::remove_file(&file);
                None
            }
            _ => {
                let set: BTreeSet<String> = reviewed::load(&file).into_iter().collect();
                loaded = json!(set);
                None
            }
        };
        let text = std::fs::read_to_string(&file).ok().map(|t| {
            let mut masked = String::new();
            let mut rest = t.as_str();
            while let Some(at) = rest.find("\"at\": ") {
                masked.push_str(&rest[..at + 6]);
                rest = rest[at + 6..].trim_start_matches(|c: char| c.is_ascii_digit());
                masked.push('0');
            }
            masked + rest
        });
        ops.push(json!({ "op": op, "error": error, "file": text, "loaded": loaded }));
    }
    let _ = std::fs::remove_dir_all(&root);
    out.push(json!({ "kind": "ops", "ops": ops }));
    for setup in ["dir-is-file", "file-is-dir"] {
        let root = dir.join(format!("rio-{setup}"));
        let _ = std::fs::remove_dir_all(&root);
        std::fs::create_dir_all(&root).unwrap();
        let file = reviewed::reviewed_file(&notes::notes_file(&root));
        if setup == "dir-is-file" {
            std::fs::write(root.join(".ribbon"), "x").unwrap();
        } else {
            std::fs::create_dir_all(&file).unwrap();
        }
        let error = reviewed::set(&file, &[("h".into(), "a".into())], true).err().map(|e| format!("{e:#}").replace(root.to_str().unwrap(), "<dir>"));
        out.push(json!({ "kind": "io", "setup": setup, "error": error }));
        let _ = std::fs::remove_dir_all(&root);
    }
    out
}

// ---------------------------------------------------------------- listen

fn command_value(c: &listen::Command) -> Value {
    use listen::Command::*;
    match c {
        Navigate { path, old_side, line } => json!({ "kind": "navigate", "path": path, "old_side": old_side, "line": line }),
        Highlight { path, old_side, range } => json!({ "kind": "highlight", "path": path, "old_side": old_side, "range": [range.0, range.1] }),
        Clear => json!({ "kind": "clear" }),
        Reload => json!({ "kind": "reload" }),
        Status => json!({ "kind": "status" }),
        Note { path, old_side, range, summary, rationale, author, status } => json!({
            "kind": "note", "path": path, "old_side": old_side, "range": [range.0, range.1], "summary": summary,
            "rationale": rationale, "author": author, "status": status,
        }),
    }
}

fn listen_fixtures(rng: &mut Rng, dir: &Path) -> Vec<Value> {
    let mut out = Vec::new();
    let short = PathBuf::from(format!("/tmp/rgen-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&short);
    std::fs::create_dir_all(&short).unwrap();
    std::fs::write(short.join("file"), "x").unwrap();
    let shown = |e: anyhow::Error| format!("{e:#}").replace(short.to_str().unwrap(), "<dir>");
    let _ = dir;
    out.push(json!({ "kind": "io", "setup": "parent-is-file", "error": listen::listen(&short.join("file/s.sock")).err().map(shown) }));
    out.push(json!({ "kind": "io", "setup": "send-missing", "error": listen::send(&short.join("none.sock"), &json!({})).err().map(shown) }));
    out.push(json!({ "kind": "io", "setup": "send-not-socket", "error": listen::send(&short.join("file"), &json!({})).err().map(shown) }));
    out.push(json!({ "kind": "io", "setup": "too-long", "error": listen::listen(&short.join("z".repeat(100))).err().map(shown) }));
    let _ = std::fs::remove_dir_all(&short);
    let mut inputs: Vec<String> = vec!["navigate a.rs".into(), "".into(), "[]".into(), "{\"command\": \" \"}".into(), "{\"command\": 3}".into()];
    let commands = ["navigate", "highlight", "clear", "reload", "status", "note", "add note", "add-note", "finding", "jump", "Navigate"];
    for _ in 0..1500 {
        let mut m = serde_json::Map::new();
        if rng.chance(95) {
            m.insert("command".into(), json!(rng.pick(&commands)));
        }
        let fields: [(&str, Vec<Value>); 7] = [
            ("path", vec![json!("a.rs"), json!(""), json!(" "), json!(4), json!("漢/b.rs")]),
            ("side", vec![json!("old"), json!("new"), json!("both"), json!(1), Value::Null, json!("\"q\"\n")]),
            ("line", vec![json!(1), json!(0), json!(7), json!(-1), json!(1.5), Value::Null, json!("3")]),
            ("range", vec![json!([1, 2]), json!([2, 2]), json!([3, 2]), json!([0, 1]), json!([1]), json!("1-2"), Value::Null, json!([1, 2, 3])]),
            ("summary", vec![json!("s"), json!(""), json!(2)]),
            ("rationale", vec![json!("why"), json!("  "), Value::Null]),
            ("author", vec![json!("me"), json!(""), json!(true)]),
        ];
        for (key, values) in fields.iter() {
            if rng.chance(50) {
                m.insert((*key).into(), rng.pick(values).clone());
            }
        }
        if rng.chance(30) {
            m.insert("status".into(), json!(rng.pick(&["open", "new", ""])));
        }
        let mut text = Value::Object(m).to_string();
        if rng.chance(5) {
            text.truncate(rng.below(text.len() + 1));
        }
        inputs.push(text);
    }
    for input in inputs {
        let result = match listen::parse(&input) {
            Ok(c) => json!({ "command": command_value(&c) }),
            Err(e) => json!({ "err": format!("{e:#}") }),
        };
        out.push(json!({ "kind": "parse", "in": input, "result": result }));
    }
    for n in 80..=110 {
        let root = format!("/x/{}", "y".repeat(n - 3));
        out.push(json!({ "kind": "socket", "root": root, "socket": listen::socket_file(Path::new(&root)).to_string_lossy() }));
    }
    for root in ["", ".", "/", "rel/dir", "/tmp/a"] {
        out.push(json!({ "kind": "socket", "root": root, "socket": listen::socket_file(Path::new(root)).to_string_lossy() }));
    }
    for fields in [json!({}), json!({ "a": 1, "ok": false }), json!([1]), json!(null), json!({ "x": { "y": [] } })] {
        out.push(json!({ "kind": "ok", "fields": fields, "reply": listen::ok(fields.clone()).to_string() }));
    }
    out
}

// ---------------------------------------------------------------- github

fn github_fixtures(rng: &mut Rng) -> Vec<Value> {
    let mut out = Vec::new();
    let mut inputs: Vec<String> = vec!["no checks reported".into(), "{}".into(), "".into(), "[]".into(), "null".into(), "[1]".into()];
    for _ in 0..800 {
        let checks: Vec<Value> = (0..rng.below(8))
            .map(|_| {
                let mut m = serde_json::Map::new();
                if rng.chance(85) {
                    m.insert("bucket".into(), json!(rng.pick(&["pass", "fail", "cancel", "pending", "skipping", "", "PASS"])));
                } else if rng.chance(50) {
                    m.insert("bucket".into(), json!(1));
                }
                if rng.chance(90) {
                    m.insert("name".into(), json!(rng.pick(&["lint", "test", "build", "e2e", "a b"])));
                }
                Value::Object(m)
            })
            .collect();
        inputs.push(Value::Array(checks).to_string());
    }
    for input in inputs {
        out.push(json!({ "kind": "checks", "in": input, "line": github::checks_line(&input) }));
    }
    for _ in 0..400 {
        let mut lines = github::Commentable::new();
        let mut lines_value = serde_json::Map::new();
        for path in ["a.rs", "b.rs"] {
            if rng.chance(70) {
                let old: BTreeSet<usize> = (0..rng.below(8)).map(|_| 1 + rng.below(20)).collect();
                let new: BTreeSet<usize> = (0..rng.below(8)).map(|_| 1 + rng.below(20)).collect();
                lines_value.insert(path.into(), json!([old, new]));
                lines.insert(path.into(), (old, new));
            }
        }
        let notes_list: Vec<notes::Note> = (0..rng.below(5))
            .map(|_| {
                let first = 1 + rng.below(20);
                notes::Note {
                    id: None,
                    path: rng.pick(&["a.rs", "b.rs", "c.rs"]).to_string(),
                    old_side: rng.chance(40),
                    range: (first, first + rng.below(4)),
                    anchor: None,
                    summary: rng.pick(&["s", "fix this", "漢"]).to_string(),
                    rationale: if rng.chance(40) { Some("because\nreasons".into()) } else { None },
                    author: None,
                    status: None,
                    reply: None,
                    kind: None,
                    editable: true,
                }
            })
            .collect();
        let refs: Vec<&notes::Note> = notes_list.iter().collect();
        let (comments, elsewhere) = github::review(&refs, &lines);
        out.push(json!({
            "kind": "review", "lines": lines_value, "notes": notes_list.iter().map(note_value).collect::<Vec<_>>(),
            "comments": comments.iter().map(|c| c.to_string()).collect::<Vec<_>>(), "elsewhere": elsewhere,
        }));
    }
    out
}

// ---------------------------------------------------------------- patch and history

fn patch_value(f: &patch::FilePatch) -> Value {
    let (old, new) = f.sides();
    json!({
        "old_name": f.old_name, "new_name": f.new_name, "old_id": f.old_id, "new_id": f.new_id,
        "old_lines": f.old_lines, "new_lines": f.new_lines, "old_missing": f.old_missing, "new_missing": f.new_missing,
        "binary": f.binary, "sides": [old, new],
    })
}

fn patch_fixtures(rng: &mut Rng, repo: &Path, commits: &[String]) -> Vec<Value> {
    let mut inputs: Vec<(String, bool)> = Vec::new();
    for commit in &commits[..6] {
        inputs.push((git_out(repo, &["show", "-M", "--format=commit %H%n%n    %s%n", commit]), false));
    }
    inputs.push((git_out(repo, &["diff", "--color=always", "-M", &commits[8], &commits[5]]), true));
    inputs.push((git_out(repo, &["diff", "--no-prefix", "-U0", &commits[4], &commits[3]]), false));
    inputs.push((git_out(repo, &["format-patch", "--stdout", "-1", &commits[2]]), false));
    inputs.push(("--- a.txt\n+++ b.txt\n@@ -1 +1 @@\n-old\n+new\n--- c.txt\t2020-01-01\n+++ \"d e.txt\"\n@@ -0,0 +1 @@\n+x\n".into(), false));
    inputs.push(("diff --git a/x b/y\nsimilarity index 90%\nrename from x\nrename to y\nindex 0000000..0000000\nBinary files a/x and b/y differ\n".into(), false));
    inputs.push(("diff --git a/q.bin b/q.bin\nGIT binary patch\nliteral 3\n@@ -+1,2 +1,2 @@\n\\ No newline\n".into(), false));
    // Random cuts of a real patch, to walk the state machine off the happy path.
    let base: Vec<String> = git_out(repo, &["show", "-M", &commits[1]]).lines().take(150).map(str::to_owned).collect();
    for _ in 0..80 {
        let mut lines = base.clone();
        for _ in 0..1 + rng.below(6) {
            if lines.is_empty() {
                break;
            }
            let at = rng.below(lines.len());
            match rng.below(3) {
                0 => {
                    lines.remove(at);
                }
                1 => lines.insert(at, rng.pick(&["", "@@ -1,2 +1 @@", "--- /dev/null", "+++ b/z", "\\ x", "index 00..1a", "diff --git a/m b/m", "-", "+"]).to_string()),
                _ => lines.truncate(at),
            }
        }
        inputs.push((lines.join("\n") + "\n", false));
    }
    inputs
        .into_iter()
        .map(|(text, colored)| {
            let text = if colored { patch::strip_escapes(&text) } else { text };
            // Keep the fixture small: at most about 40 KB of each input, cut at a line end.
            let text = if text.len() > 40_000 { text[..=text[..40_000].rfind('\n').unwrap()].to_owned() } else { text };
            let files: Vec<Value> = patch::parse(&text).iter().map(patch_value).collect();
            json!({ "in": text, "files": files })
        })
        .chain([json!({ "strip_in": "a\x1b[1;31mb\x1b[mc\x1b]0;t\x07d\x1b", "strip_out": patch::strip_escapes("a\x1b[1;31mb\x1b[mc\x1b]0;t\x07d\x1b") })])
        .collect()
}

fn blame_value(b: &history::Blame) -> Value {
    let mut lines: Vec<(&usize, &String)> = b.lines.iter().collect();
    lines.sort();
    let mut commits: Vec<&history::Commit> = b.commits.values().collect();
    commits.sort_by(|a, b| a.id.cmp(&b.id));
    json!({
        "lines": lines.iter().map(|(n, id)| json!([n, id])).collect::<Vec<_>>(),
        "commits": commits.iter().map(|c| json!({ "id": c.id, "author": c.author, "time": c.time, "summary": c.summary, "short": c.short_id(), "committed": c.is_committed() })).collect::<Vec<_>>(),
    })
}

fn history_fixtures(rng: &mut Rng, repo: &Path, commits: &[String]) -> Vec<Value> {
    let mut out = Vec::new();
    for file in ["src/patch.rs", "src/notes.rs", "Cargo.toml"] {
        let text = git_out(repo, &["blame", "--porcelain", &commits[0], "--", file]);
        out.push(json!({ "kind": "porcelain", "in": text, "blame": blame_value(&history::parse_porcelain(&text)) }));
    }
    let zero = "0".repeat(40);
    out.push(json!({ "kind": "porcelain", "in": format!("{zero} 1 1 1\nauthor Not Committed Yet\nauthor-time 99\nsummary Version of x\n\tl\n"), "blame": blame_value(&history::parse_porcelain(&format!("{zero} 1 1 1\nauthor Not Committed Yet\nauthor-time 99\nsummary Version of x\n\tl\n"))) }));
    for _ in 0..2000 {
        let days = rng.below(2000) as u64;
        let now = 1_700_000_000 + rng.below(1000) as u64;
        let time = if rng.chance(5) { now + 10 } else { now.saturating_sub(days * 86_400 + rng.below(86_400) as u64) };
        out.push(json!({ "kind": "age", "time": time, "now": now, "age": history::age(time, now) }));
    }
    // Real git runs at fixed commits; the Go test runs them only where the checkout has them.
    let saved = std::env::current_dir().unwrap();
    std::env::set_current_dir(repo).unwrap();
    for (file, ranges) in [("src/patch.rs", vec![0..10, 40..60]), ("src/notes.rs", vec![100..101]), ("src/missing.rs", vec![0..1])] {
        let text = git_out(repo, &["show", &format!("{}:{file}", commits[3])]);
        let blame = history::blame(file, &text, &commits[3], &ranges);
        out.push(json!({ "kind": "blame", "file": file, "revision": commits[3], "ranges": ranges.iter().map(|r| [r.start, r.end]).collect::<Vec<_>>(), "blame": blame.as_ref().map(blame_value) }));
    }
    for (file, first, last) in [("src/patch.rs", 10, 40), ("src/notes.rs", 1, 3), ("src/patch.rs", 9999, 10000)] {
        let commit = history::last_change(repo, file, Some(&commits[2]), first, last);
        out.push(json!({ "kind": "last_change", "file": file, "revision": commits[2], "first": first, "last": last, "commit": commit.map(|c| c.id) }));
    }
    std::env::set_current_dir(saved).unwrap();
    out
}

// ---------------------------------------------------------------- git

fn change_values(changes: &[git::Change], top: &Path) -> Value {
    Value::Array(changes.iter().map(|c| json!({
        "old_name": c.old_name, "new_name": c.new_name, "old": fnv(&c.old), "new": fnv(&c.new),
        "path": c.path.as_ref().map(|p| p.strip_prefix(top).unwrap_or(p).to_string_lossy().into_owned()),
    })).collect())
}

/// Masks the times in a signature and the top folder, which differ between runs.
fn mask_signature(signature: &[u8], top: &Path) -> String {
    let text = String::from_utf8_lossy(signature).replace(top.to_str().unwrap(), "<top>");
    let mut out = String::new();
    let mut rest = text.as_str();
    while let Some(at) = rest.find('=') {
        out.push_str(&rest[..=at]);
        rest = &rest[at + 1..];
        let digits = rest.len() - rest.trim_start_matches(|c: char| c.is_ascii_digit()).len();
        if digits > 0 && rest[digits..].starts_with(':') {
            out.push('N');
            rest = &rest[digits..];
        }
    }
    out + rest
}

fn worktree_fixtures(internal: &Path, scratch: &Path) -> Vec<Value> {
    let repo = scratch.join("worktree-repo");
    let _ = std::fs::remove_dir_all(&repo);
    std::fs::create_dir_all(&repo).unwrap();
    let script = internal.join("git/testdata/make_repo.sh").canonicalize().unwrap();
    assert!(Command::new("sh").arg(&script).arg(&repo).status().unwrap().success());
    let saved = std::env::current_dir().unwrap();
    std::env::set_current_dir(repo.join("sub")).unwrap();
    let top = git::top_level().unwrap();
    let mut out = Vec::new();
    let arg_sets: [&[&str]; 10] = [&[], &["--cached"], &["HEAD"], &["HEAD~1", "HEAD"], &["HEAD~1..HEAD"], &["--", "sub"], &["../a.txt"], &["-w"], &["--staged", "--", "."], &["HEAD", "--", "../sub", "../c.txt"]];
    for args in arg_sets {
        let args: Vec<String> = args.iter().map(|s| s.to_string()).collect();
        let changes = git::changes(&args).map(|c| change_values(&c, &top)).map_err(|e| format!("{e:#}"));
        let untracked = git::untracked(&args).map(|c| change_values(&c, &top)).map_err(|e| format!("{e:#}"));
        let signature = git::signature(&args, true).map(|s| mask_signature(&s, &top)).map_err(|e| format!("{e:#}"));
        let signature_tracked = git::signature(&args, false).map(|s| mask_signature(&s, &top)).map_err(|e| format!("{e:#}"));
        let shown = |r: Result<Value, String>| match r { Ok(v) => json!({ "ok": v }), Err(e) => json!({ "err": e }) };
        out.push(json!({
            "kind": "worktree", "args": args, "changes": shown(changes), "untracked": shown(untracked),
            "signature": shown(signature.map(Value::from)), "signature_tracked": shown(signature_tracked.map(Value::from)),
        }));
    }
    std::env::set_current_dir(saved).unwrap();
    let _ = std::fs::remove_dir_all(&repo);
    out
}

fn git_fixtures(repo: &Path, commits: &[String]) -> Vec<Value> {
    let saved = std::env::current_dir().unwrap();
    std::env::set_current_dir(repo).unwrap();
    let mut out = Vec::new();
    let arg_sets: Vec<Vec<String>> = vec![
        vec![format!("{}..{}", commits[6], commits[0])],
        vec![commits[2].clone(), commits[1].clone()],
        vec![format!("{}...{}", commits[11], commits[4]), "--".into(), "src".into()],
        vec![commits[5].clone(), commits[3].clone(), "src/main.rs".into(), "Cargo.toml".into()],
        vec!["--no-such-flag".into()],
        vec!["not-a-revision-xyz".into()],
    ];
    for args in arg_sets {
        let result = match git::changes(&args) {
            Ok(changes) => json!({ "changes": changes.iter().map(|c| json!({
                "old_name": c.old_name, "new_name": c.new_name, "old": fnv(&c.old), "new": fnv(&c.new),
                "path": c.path.as_ref().map(|p| p.strip_prefix(repo).unwrap_or(p).to_string_lossy().into_owned()),
            })).collect::<Vec<_>>() }),
            Err(e) => json!({ "err": format!("{e:#}") }),
        };
        out.push(json!({ "kind": "changes", "args": args, "result": result }));
    }
    let ids: Vec<String> = vec![
        git_out(repo, &["rev-parse", &format!("{}:src/patch.rs", commits[0])]).trim().to_owned(),
        "0123456789012345678901234567890123456789".into(),
        git_out(repo, &["rev-parse", &format!("{}:Cargo.toml", commits[4])]).trim().to_owned(),
        git_out(repo, &["rev-parse", &format!("{}:src/patch.rs", commits[0])]).trim().to_owned(),
    ];
    let blobs = git::read_blobs(ids.clone()).unwrap();
    let mut keys: Vec<&String> = blobs.keys().collect();
    keys.sort();
    out.push(json!({ "kind": "blobs", "ids": ids, "blobs": keys.iter().map(|k| json!([k, fnv(&blobs[*k])])).collect::<Vec<_>>() }));
    std::env::set_current_dir(saved).unwrap();
    out
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let repo = PathBuf::from(&args[1]).canonicalize().unwrap();
    let internal = PathBuf::from(&args[2]);
    let scratch = std::env::temp_dir().join(format!("ribbon-io-gen-{}", std::process::id()));
    std::fs::create_dir_all(&scratch).unwrap();
    let commits: Vec<String> = git_out(&repo, &["log", "--format=%H", "-n", "12", "8a5c5c4d2d0b4e5070f4e14a0b203092416f4e89"]).lines().map(str::to_owned).collect();
    assert_eq!(commits.len(), 12);
    let mut rng = Rng(0x9e3779b97f4a7c15);
    write_lines(internal.join("jsonvalue/testdata/serde_json_cases.jsonl"), &json_fixtures(&mut rng));
    write_lines(internal.join("notes/testdata/notes_cases.jsonl"), &notes_fixtures(&mut rng, &scratch));
    write_lines(internal.join("reviewed/testdata/reviewed_cases.jsonl"), &reviewed_fixtures(&mut rng, &scratch));
    write_lines(internal.join("listen/testdata/listen_cases.jsonl"), &listen_fixtures(&mut rng, &scratch));
    write_lines(internal.join("github/testdata/github_cases.jsonl"), &github_fixtures(&mut rng));
    write_lines(internal.join("patch/testdata/patch_cases.jsonl"), &patch_fixtures(&mut rng, &repo, &commits));
    write_lines(internal.join("history/testdata/history_cases.jsonl"), &history_fixtures(&mut rng, &repo, &commits));
    let mut git_cases = git_fixtures(&repo, &commits);
    git_cases.extend(worktree_fixtures(&internal, &scratch));
    write_lines(internal.join("git/testdata/git_cases.jsonl"), &git_cases);
    let _ = std::fs::remove_dir_all(&scratch);
    let _: HashMap<(), ()> = HashMap::new();
}
