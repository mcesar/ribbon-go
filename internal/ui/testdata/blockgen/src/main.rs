//! Writes ../blocks.jsonl: random Block::bordered() renders (border style, top and bottom
//! titles) from ratatui-widgets 0.3.2, cell by cell. Run: cargo run --offline --release
use ratatui::buffer::Buffer;
use ratatui::layout::Rect;
use ratatui::style::{Color, Modifier, Style};
use ratatui::text::Line;
use ratatui::widgets::{Block, Widget};
use serde_json::{json, Value};
use std::io::Write;

const PIECES: &[&str] = &["a", "b", " ", "─", "x", "é", "e\u{301}", "漢", "字", "👍", "👨‍👩‍👧", "\u{200b}", "\t", "\u{7}", "·", "–", "1", ":", "❤\u{fe0f}"];

fn color(rng: &mut fastrand::Rng) -> Color {
    match rng.u8(0..6) {
        0 => Color::Reset,
        1 => Color::Black,
        2 => Color::Yellow,
        3 => Color::DarkGray,
        4 => Color::Rgb(rng.u8(..), rng.u8(..), rng.u8(..)),
        _ => Color::Red,
    }
}

fn color_name(c: Color) -> String {
    match c {
        Color::Rgb(r, g, b) => format!("R:{r},{g},{b}"),
        Color::Indexed(n) => format!("I:{n}"),
        other => format!("{other:?}"),
    }
}

fn style(rng: &mut fastrand::Rng) -> Style {
    let mut s = Style::default();
    if rng.bool() { s = s.fg(color(rng)); }
    if rng.bool() { s = s.bg(color(rng)); }
    if rng.bool() { s = s.add_modifier(Modifier::from_bits_truncate(rng.u16(0..0x200))); }
    s
}

fn style_json(s: Style) -> Value {
    json!({"fg": s.fg.map(color_name), "bg": s.bg.map(color_name), "ul": null, "add": s.add_modifier.bits(), "sub": s.sub_modifier.bits()})
}

fn text(rng: &mut fastrand::Rng, n: usize) -> String {
    (0..rng.usize(0..=n)).map(|_| PIECES[rng.usize(..PIECES.len())]).collect()
}

fn main() {
    let mut rng = fastrand::Rng::with_seed(7);
    let mut out = std::fs::File::create("../blocks.jsonl").unwrap();
    for _ in 0..300 {
        let bw = rng.u16(1..30);
        let bh = rng.u16(1..8);
        let bx = rng.u16(0..3);
        let by = rng.u16(0..3);
        let buf_area = Rect::new(bx, by, bw, bh);
        let mut buf = Buffer::empty(buf_area);
        let fill = text(&mut rng, (bw * bh) as usize);
        for (i, line) in fill.chars().collect::<Vec<_>>().chunks(bw as usize).enumerate().take(bh as usize) {
            let s: String = line.iter().collect();
            buf.set_stringn(bx, by + i as u16, &s, bw as usize, style(&mut rng));
        }
        let before: Vec<Value> = buf.content.iter().map(|c| json!([c.symbol(), color_name(c.fg), color_name(c.bg), c.modifier.bits()])).collect();
        let area = Rect::new(rng.u16(0..bx + bw + 2), rng.u16(0..by + bh + 2), rng.u16(0..bw + 4), rng.u16(0..bh + 3));
        let border = style(&mut rng);
        let (top, top_style) = (text(&mut rng, 30), style(&mut rng));
        let (bottom, bottom_style) = (text(&mut rng, 30), style(&mut rng));
        Block::bordered()
            .border_style(border)
            .title(Line::styled(top.clone(), top_style))
            .title_bottom(Line::styled(bottom.clone(), bottom_style))
            .render(area, &mut buf);
        let after: Vec<Value> = buf.content.iter().map(|c| json!([c.symbol(), color_name(c.fg), color_name(c.bg), c.modifier.bits()])).collect();
        let case = json!({
            "buffer": [bx, by, bw, bh], "before": before, "area": [area.x, area.y, area.width, area.height],
            "border": style_json(border), "top": top, "top_style": style_json(top_style),
            "bottom": bottom, "bottom_style": style_json(bottom_style), "after": after,
        });
        writeln!(out, "{case}").unwrap();
    }
}
