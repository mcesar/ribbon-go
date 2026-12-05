// Regenerate testdata/model_cases.txt: copy ribbon-diff src/model.rs and src/context.rs into src/
// (drop their test modules and the #[cfg(test)] on Model::new), then run, from ribbon-diff paths:
// `cargo run --release -- src/context.rs src/model.rs .ribbon/testing/keys.py src/notes.rs > ../model_cases.txt`.
#![allow(dead_code)]
mod context;
mod model;

use model::{Display, Item, Keep, Model, ScrollMap};
use std::collections::{BTreeSet, HashSet};
use std::fmt::Write as _;

struct Rng(std::cell::Cell<u64>);
impl Rng {
    fn next(&self) -> u64 {
        let mut x = self.0.get();
        x ^= x << 13;
        x ^= x >> 7;
        x ^= x << 17;
        self.0.set(x);
        x
    }
    fn below(&self, n: u64) -> u64 {
        self.next() % n
    }
}

fn hex(s: &str) -> String {
    let mut out = String::from("x");
    for b in s.bytes() {
        write!(out, "{b:02x}").unwrap();
    }
    out
}

const WORDS: [&str; 25] = [
    "let", "total", "=", "price", "*", "qty;", "fn", "run()", "{", "}", "if", "(a)", "return", "x", "  ", "\t", "é", "27500", "foo.bar(1)", "class", "def", ":", "=>", "async", "# c",
];

fn code_line(rng: &Rng) -> String {
    let r = rng.below(20);
    if r == 0 {
        return String::new();
    }
    if r == 1 {
        return format!("// note {}", rng.below(5));
    }
    let indent = "  ".repeat(rng.below(4) as usize);
    let n = 1 + rng.below(6);
    let words: Vec<&str> = (0..n).map(|_| WORDS[rng.below(WORDS.len() as u64) as usize]).collect();
    format!("{indent}{}", words.join(" "))
}

fn tweak(rng: &Rng, line: &str) -> String {
    let mut words: Vec<String> = line.split(' ').map(str::to_owned).collect();
    let at = rng.below(words.len() as u64) as usize;
    words[at] = WORDS[rng.below(WORDS.len() as u64) as usize].to_string();
    words.join(" ")
}

/// Byte ranges of `# ...` comments, and one range past the end of the line.
fn comment_ranges(line: &str) -> Vec<std::ops::Range<usize>> {
    match line.find('#') {
        Some(at) => vec![at..line.len() + 3],
        None if line.len() > 6 && line.is_char_boundary(2) && line.is_char_boundary(4) => vec![2..4],
        None => Vec::new(),
    }
}

fn items(v: &[Item]) -> String {
    v.iter()
        .map(|i| match i {
            Item::Line(n) => format!(" L{n}"),
            Item::Fold(n) => format!(" F{n}"),
            Item::Blank => " B".to_string(),
        })
        .collect()
}

fn blocks(v: &[model::Block]) -> String {
    v.iter().map(|b| format!(" {},{},{},{}", b.a0, b.a1, b.b0, b.b1)).collect()
}

fn main() {
    let rng = Rng(std::cell::Cell::new(0x2545F4914F6CDD1D));
    let mut out = String::new();
    for case in 0..250 {
        let n = rng.below(if case % 10 == 0 { 400 } else { 90 }) as usize;
        let old: Vec<String> = (0..n).map(|_| code_line(&rng)).collect();
        let mut new = old.clone();
        for _ in 0..rng.below(12) {
            if new.is_empty() {
                new.push(code_line(&rng));
                continue;
            }
            let at = rng.below(new.len() as u64) as usize;
            match rng.below(5) {
                0 => {
                    new.remove(at);
                }
                1 => new.insert(at, code_line(&rng)),
                2 => {
                    for _ in 0..rng.below(4) {
                        new.insert(at, code_line(&rng));
                    }
                }
                _ => new[at] = tweak(&rng, &new[at]),
            }
        }
        if case % 20 == 0 && new.len() > 120 {
            // A large rewritten block, paired by position.
            let start = rng.below(new.len() as u64 - 90) as usize;
            for k in 0..90 {
                new[start + k] = format!("{} zz{k}", tweak(&rng, &new[start + k]));
            }
        }
        let with_keys = case % 3 == 1;
        let keys = |lines: &[String]| -> Vec<String> { lines.iter().map(|l| if l.trim_start().starts_with("//") { String::new() } else { model::line_key(l, &comment_ranges(l), case % 2 == 0) }).collect() };
        let m = Model::from_lines(old.clone(), new.clone(), with_keys.then(|| (keys(&old), keys(&new))));
        writeln!(out, "CASE {case} {}", with_keys as u8).unwrap();
        writeln!(out, "OLD{}", old.iter().map(|l| format!(" {}", hex(l))).collect::<String>()).unwrap();
        writeln!(out, "NEW{}", new.iter().map(|l| format!(" {}", hex(l))).collect::<String>()).unwrap();
        writeln!(out, "BLOCKS{}", blocks(&m.blocks)).unwrap();
        writeln!(out, "QUIET{}", blocks(&m.quiet)).unwrap();
        for (tag, inline) in [("OI", &m.old_inline), ("NI", &m.new_inline)] {
            let mut s = String::from(tag);
            for (i, ranges) in inline.iter().enumerate() {
                if !ranges.is_empty() {
                    write!(s, " {i}:{}", ranges.iter().map(|r| format!("{}-{}", r.start, r.end)).collect::<Vec<_>>().join(",")).unwrap();
                }
            }
            writeln!(out, "{s}").unwrap();
        }
        let (no, nn) = model::near_changes(&old, &new, 3);
        writeln!(out, "NEAR {} {}", no.iter().map(|&b| if b { '1' } else { '0' }).collect::<String>() + "|", nn.iter().map(|&b| if b { '1' } else { '0' }).collect::<String>() + "|").unwrap();
        writeln!(out, "NLOC{}", (0..old.len()).map(|o| format!(" {}", m.new_line_outside_changes(o).map_or(-1, |x| x as i64))).collect::<String>()).unwrap();
        let plain = Display::with_open(&m, Some(1), &Keep::default());
        let fold_names: Vec<usize> = plain.folds.iter().map(|f| f.2).collect();
        let pick = |names: &[usize]| names.get(rng.below(names.len().max(1) as u64) as usize).copied();
        let mut seeded = Keep::default();
        if let Some(name) = pick(&fold_names) {
            seeded.folds.insert(name);
            seeded.new.insert(name + 3);
            seeded.old.insert(name.saturating_sub(1));
        }
        if let Some(name) = pick(&fold_names) {
            seeded.new.insert(name + 5);
        }
        let keeps: Vec<Keep> = vec![
            seeded,
            Keep::default(),
            Keep {
                folds: (0..rng.below(4)).map(|_| rng.below(new.len() as u64 + 1) as usize).collect::<HashSet<_>>(),
                old: (0..rng.below(4)).map(|_| rng.below(old.len() as u64 + 1) as usize).collect::<BTreeSet<_>>(),
                new: (0..rng.below(4)).map(|_| rng.below(new.len() as u64 + 1) as usize).collect::<BTreeSet<_>>(),
            },
        ];
        for (ki, keep) in keeps.iter().enumerate() {
            let mut folds: Vec<_> = keep.folds.iter().copied().collect();
            folds.sort();
            for context in [None, Some(0), Some(1), Some(3)] {
                let d = Display::with_open(&m, context, keep);
                writeln!(
                    out,
                    "DISPLAY {} {ki} {}|{}|{}",
                    context.map_or(-1, |c| c as i64),
                    folds.iter().map(|f| f.to_string()).collect::<Vec<_>>().join(","),
                    keep.old.iter().map(|f| f.to_string()).collect::<Vec<_>>().join(","),
                    keep.new.iter().map(|f| f.to_string()).collect::<Vec<_>>().join(",")
                )
                .unwrap();
                writeln!(out, "LEFT{}", items(&d.left)).unwrap();
                writeln!(out, "RIGHT{}", items(&d.right)).unwrap();
                writeln!(out, "DBLOCKS{}", blocks(&d.blocks)).unwrap();
                writeln!(out, "SBLOCKS{}", blocks(&d.scroll_blocks)).unwrap();
                writeln!(out, "FOLDS{}", d.folds.iter().map(|f| format!(" {},{},{}", f.0, f.1, f.2)).collect::<String>()).unwrap();
                let scroll = ScrollMap::new(&d.scroll_blocks, d.left.len(), d.right.len());
                let max = scroll.max_position(5);
                writeln!(out, "TOPS {max}{}", (0..max + 7).map(|p| { let (a, b) = scroll.tops(p); format!(" {a},{b}") }).collect::<String>()).unwrap();
                writeln!(out, "POS{}", (0..d.left.len().max(d.right.len()) + 2).map(|r| format!(" {},{}", scroll.position_of_row(r, true), scroll.position_of_row(r, false))).collect::<String>()).unwrap();
                writeln!(out, "BSTART{}", d.scroll_blocks.iter().map(|b| format!(" {}", scroll.block_start(b.a0, b.b0).map_or(-1, |x| x as i64))).collect::<String>()).unwrap();
            }
        }
        writeln!(out, "END").unwrap();
    }
    // Block context on real files given as arguments.
    for path in std::env::args().skip(1) {
        let text = std::fs::read_to_string(&path).unwrap();
        let lines = model::split_lines(&text);
        writeln!(out, "CTXFILE{}", lines.iter().map(|l| format!(" {}", hex(l))).collect::<String>()).unwrap();
        for i in 0..lines.len() {
            let list = |v: Vec<usize>| v.iter().map(|x| x.to_string()).collect::<Vec<_>>().join(",");
            writeln!(out, "CTX {i} {} {}| {}|", context::is_definition(&lines[i]) as u8, list(context::enclosing(&lines, i, 3)), list(context::definitions(&lines, i))).unwrap();
        }
    }
    print!("{out}");
}
