//! Writes the fixtures for internal/ui: the bytes ratatui 0.30 with crossterm writes for frames.
//! Run from this folder: cargo run --offline --release -- - ..
//! The first argument was the folder for grapheme clusters from unicode-segmentation; the Go
//! code now splits with github.com/rivo/uniseg, so "-" skips them. They are still drawn, so
//! the random frames stay the same.
use ratatui::backend::CrosstermBackend;
use ratatui::buffer::Buffer;
use ratatui::layout::Rect;
use ratatui::style::{Color, Modifier, Style};
use ratatui::text::{Line, Span};
use ratatui::{Terminal, TerminalOptions, Viewport};
use serde_json::{json, Value};
use std::io::Write;
use unicode_segmentation::UnicodeSegmentation;
use std::cell::RefCell;
use std::rc::Rc;

/// A writer whose bytes the generator can take after each frame.
#[derive(Clone, Default)]
struct Shared(Rc<RefCell<Vec<u8>>>);

impl Write for Shared {
    fn write(&mut self, buf: &[u8]) -> std::io::Result<usize> {
        self.0.borrow_mut().extend_from_slice(buf);
        Ok(buf.len())
    }
    fn flush(&mut self) -> std::io::Result<()> {
        Ok(())
    }
}

const POOL: &[&str] = &[
    "a", "b", " ", "x", "\r", "\n", "\t", "\u{1}", "\u{7f}", "\u{301}", "\u{308}", "\u{200d}", "\u{fe0f}",
    "\u{1f468}", "\u{1f469}", "\u{1f467}", "\u{2764}", "\u{1f1fa}", "\u{1f1f8}", "\u{1f1e7}", "\u{1100}",
    "\u{1161}", "\u{11a8}", "\u{ac00}", "\u{ac01}", "\u{915}", "\u{94d}", "\u{937}", "\u{93f}", "\u{903}",
    "\u{600}", "\u{e33}", "漢", "字", "é", "\u{1f44d}", "\u{1f3fb}", "\u{a9}", "\u{ff9e}", "\u{200b}", "\u{ad}",
    "\u{1b44}", "\u{1b13}", "\u{d4d}", "\u{d15}", "\u{200c}", "\u{e0020}", "\u{1f3f4}",
];

fn random_string(len: usize) -> String {
    (0..len).map(|_| POOL[fastrand::usize(..POOL.len())]).collect()
}

fn color_name(c: Color) -> String {
    match c {
        Color::Reset => "Reset".into(),
        Color::Black => "Black".into(),
        Color::Red => "Red".into(),
        Color::Green => "Green".into(),
        Color::Yellow => "Yellow".into(),
        Color::Blue => "Blue".into(),
        Color::Magenta => "Magenta".into(),
        Color::Cyan => "Cyan".into(),
        Color::Gray => "Gray".into(),
        Color::DarkGray => "DarkGray".into(),
        Color::LightRed => "LightRed".into(),
        Color::LightGreen => "LightGreen".into(),
        Color::LightYellow => "LightYellow".into(),
        Color::LightBlue => "LightBlue".into(),
        Color::LightMagenta => "LightMagenta".into(),
        Color::LightCyan => "LightCyan".into(),
        Color::White => "White".into(),
        Color::Indexed(i) => format!("I:{i}"),
        Color::Rgb(r, g, b) => format!("R:{r},{g},{b}"),
    }
}

fn random_color() -> Color {
    let named = [
        Color::Reset, Color::Black, Color::Red, Color::Green, Color::Yellow, Color::Blue, Color::Magenta, Color::Cyan,
        Color::Gray, Color::DarkGray, Color::LightRed, Color::LightGreen, Color::LightYellow, Color::LightBlue,
        Color::LightMagenta, Color::LightCyan, Color::White,
    ];
    match fastrand::u8(..4) {
        0 => Color::Indexed(fastrand::u8(..)),
        1 => Color::Rgb(fastrand::u8(..), fastrand::u8(..), fastrand::u8(..)),
        _ => named[fastrand::usize(..named.len())],
    }
}

fn random_style() -> (Style, Value) {
    let mut style = Style::default();
    let mut v = json!({});
    if fastrand::bool() {
        let c = random_color();
        style = style.fg(c);
        v["fg"] = json!(color_name(c));
    }
    if fastrand::bool() {
        let c = random_color();
        style = style.bg(c);
        v["bg"] = json!(color_name(c));
    }
    if fastrand::u8(..3) == 0 {
        let c = random_color();
        style = style.underline_color(c);
        v["ul"] = json!(color_name(c));
    }
    let add = Modifier::from_bits_truncate(fastrand::u16(..) & fastrand::u16(..));
    let sub = Modifier::from_bits_truncate(fastrand::u16(..) & fastrand::u16(..) & fastrand::u16(..));
    style = style.add_modifier(add).remove_modifier(sub);
    v["add"] = json!(style.add_modifier.bits());
    v["sub"] = json!(style.sub_modifier.bits());
    (style, v)
}

fn text() -> String {
    let words = ["fn", "main", "漢字", "❤️", "👨‍👩‍👧", "é", "a\u{301}", "\tx", "  ", "🇺🇸", "ｶﾞ", "x\ny", "longword_here"];
    let n = fastrand::usize(0..5);
    let mut s: String = (0..n).map(|_| words[fastrand::usize(..words.len())]).collect::<Vec<_>>().join(" ");
    if fastrand::u8(..4) == 0 {
        s.push_str(&random_string(fastrand::usize(0..6)));
    }
    s
}

fn graphemes(dir: &str) {
    let mut out: Box<dyn Write> =
        if dir == "-" { Box::new(std::io::sink()) } else { Box::new(std::fs::File::create(format!("{dir}/graphemes.jsonl")).unwrap()) };
    for i in 0..20000 {
        let s = random_string(if i < 2000 { fastrand::usize(0..4) } else { fastrand::usize(0..12) });
        let g: Vec<&str> = s.graphemes(true).collect();
        writeln!(out, "{}", json!({ "s": s, "g": g })).unwrap();
    }
}

fn frames(dir: &str) {
    let mut out = std::fs::File::create(format!("{dir}/frames.jsonl")).unwrap();
    for _ in 0..1500 {
        let (w, h) = (fastrand::u16(1..30), fastrand::u16(1..8));
        let area = Rect::new(0, 0, w, h);
        let shared = Shared::default();
        let mut term = Terminal::with_options(CrosstermBackend::new(shared.clone()), TerminalOptions { viewport: Viewport::Fixed(area) }).unwrap();
        let mut frames_json = Vec::new();
        for _ in 0..fastrand::usize(1..4) {
            let mut ops = Vec::new();
            for _ in 0..fastrand::usize(0..8) {
                ops.push(random_op(w, h));
            }
            term.draw(|frame| {
                let buf = frame.buffer_mut();
                for (op, _) in &ops {
                    apply(buf, op);
                }
            })
            .unwrap();
            let bytes = std::mem::take(&mut *shared.0.borrow_mut());
            frames_json.push(json!({ "ops": ops.iter().map(|(_, v)| v.clone()).collect::<Vec<_>>(), "out": String::from_utf8(bytes).unwrap() }));
        }
        writeln!(out, "{}", json!({ "w": w, "h": h, "frames": frames_json })).unwrap();
    }
}

enum Op {
    Line(u16, u16, u16, Line<'static>),
    Clear(Rect, Style),
    Bg(u16, u16, Color),
    Mod(u16, u16, Modifier),
}

fn random_op(w: u16, h: u16) -> (Op, Value) {
    let (x, y) = (fastrand::u16(0..w), fastrand::u16(0..h));
    match fastrand::u8(..6) {
        0 | 1 | 2 => {
            let max = fastrand::u16(0..w + 3);
            let (line_style, ls) = random_style();
            let mut spans = Vec::new();
            let mut spans_json = Vec::new();
            for _ in 0..fastrand::usize(0..4) {
                let (style, sv) = random_style();
                let t = text();
                spans_json.push(json!({ "t": t, "s": sv }));
                spans.push(Span::styled(t, style));
            }
            let line = Line::from(spans).style(line_style);
            (Op::Line(x, y, max, line), json!({ "op": "line", "x": x, "y": y, "max": max, "style": ls, "spans": spans_json }))
        }
        3 => {
            let rect = Rect::new(x, y, fastrand::u16(0..=w - x), fastrand::u16(0..=h - y));
            let (style, sv) = random_style();
            (Op::Clear(rect, style), json!({ "op": "clear", "x": rect.x, "y": rect.y, "w": rect.width, "h": rect.height, "style": sv }))
        }
        4 => {
            let c = random_color();
            (Op::Bg(x, y, c), json!({ "op": "bg", "x": x, "y": y, "c": color_name(c) }))
        }
        _ => {
            let m = Modifier::from_bits_truncate(fastrand::u16(..));
            (Op::Mod(x, y, m), json!({ "op": "mod", "x": x, "y": y, "m": m.bits() }))
        }
    }
}

fn apply(buf: &mut Buffer, op: &Op) {
    match op {
        Op::Line(x, y, max, line) => {
            buf.set_line(*x, *y, line, *max);
        }
        Op::Clear(rect, style) => {
            for y in rect.y..rect.y + rect.height {
                for x in rect.x..rect.x + rect.width {
                    if let Some(cell) = buf.cell_mut((x, y)) {
                        cell.set_char(' ');
                        cell.set_style(*style);
                    }
                }
            }
        }
        Op::Bg(x, y, c) => {
            if let Some(cell) = buf.cell_mut((*x, *y)) {
                cell.set_bg(*c);
            }
        }
        Op::Mod(x, y, m) => {
            if let Some(cell) = buf.cell_mut((*x, *y)) {
                cell.modifier.insert(*m);
            }
        }
    }
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    fastrand::seed(7);
    graphemes(&args[1]);
    frames(&args[2]);
}
