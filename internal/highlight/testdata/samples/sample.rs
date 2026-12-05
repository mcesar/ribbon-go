//! The same edit made in many places, such as `fetch(url)` becoming `fetch(url, ctx)` in 30
//! calls: changes whose removed and added words are the same, wherever they are.

use crate::model::Model;
use std::collections::HashMap;

/// One edit and every change that makes it, in stream order: (file, block index).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Group {
    pub places: Vec<(usize, usize)>,
    /// A short description, such as "adds `, ctx`" or "`old` → `new`".
    pub what: String,
}

/// An edit's text: for each changed line pair, the removed and the added words (whole lines,
/// without spacing, when a line has no word changes or the line counts differ).
fn signature(model: &Model, block: &crate::model::Block) -> Vec<(String, String)> {
    let squash = |s: &str| s.split_whitespace().collect::<Vec<_>>().join(" ");
    // Word ranges next to each other (or apart only by spaces) are one piece of the edit.
    let words = |line: &str, ranges: &[std::ops::Range<usize>]| {
        let mut pieces: Vec<std::ops::Range<usize>> = Vec::new();
        for range in ranges {
            match pieces.last_mut() {
                Some(last) if line.get(last.end..range.start).is_some_and(|gap| gap.trim().is_empty()) => last.end = range.end,
                _ => pieces.push(range.clone()),
            }
        }
        pieces.iter().filter_map(|r| line.get(r.clone())).map(squash).collect::<Vec<_>>().join(" … ")
    };
    let (old_count, new_count) = (block.a1 - block.a0, block.b1 - block.b0);
    if old_count == new_count {
        // The same edit on several lines of one change is still that one edit.
        let mut pairs: Vec<(String, String)> = Vec::new();
        for pair in (0..old_count)
            .map(|i| {
                let (old, new) = (block.a0 + i, block.b0 + i);
                let (old_ranges, new_ranges) = (&model.old_inline[old], &model.new_inline[new]);
                if old_ranges.is_empty() && new_ranges.is_empty() {
                    (squash(&model.old[old]), squash(&model.new[new]))
                } else {
                    (words(&model.old[old], old_ranges), words(&model.new[new], new_ranges))
                }
            })
        {
            if !pairs.contains(&pair) {
                pairs.push(pair);
            }
        }
        pairs
    } else {
        let lines = |lines: &[String]| lines.iter().map(|l| squash(l)).filter(|l| !l.is_empty()).collect::<Vec<_>>().join("\n");
        vec![(lines(&model.old[block.a0..block.a1]), lines(&model.new[block.b0..block.b1]))]
    }
}

fn describe(signature: &[(String, String)]) -> String {
    let short = |s: &str| {
        let line = s.lines().next().unwrap_or("");
        if line.chars().count() > 40 { format!("{}…", line.chars().take(40).collect::<String>()) } else { line.to_owned() }
    };
    let (old, new) = &signature[0];
    let first = match (old.is_empty(), new.is_empty()) {
        (true, _) => format!("adds `{}`", short(new)),
        (_, true) => format!("removes `{}`", short(old)),
        _ => format!("`{}` → `{}`", short(old), short(new)),
    };
    match signature.len() {
        1 => first,
        2 => format!("{first} (and one more edit)"),
        n => format!("{first} (and {} more edits)", n - 1),
    }
}

/// Edits made in more than one place. `skip(file, block)` leaves out changes that are
/// already explained, such as moved code.
pub fn find(models: &[&Model], skip: impl Fn(usize, usize) -> bool) -> Vec<Group> {
    let mut groups: HashMap<Vec<(String, String)>, Vec<(usize, usize)>> = HashMap::new();
    let mut order = Vec::new();
    for (file, model) in models.iter().enumerate() {
        for (index, block) in model.blocks.iter().enumerate() {
            if skip(file, index) {
                continue;
            }
            let key = signature(model, block);
            // Too little text to tell one edit from a coincidence, like `1` → `2`.
            let letters: usize = key.iter().map(|(old, new)| old.chars().chain(new.chars()).filter(|c| !c.is_whitespace()).count()).sum();
            if letters < 4 {
                continue;
            }
            let places = groups.entry(key.clone()).or_default();
            if places.is_empty() {
                order.push(key);
            }
            places.push((file, index));
        }
    }
    order
        .into_iter()
        .filter_map(|key| {
            let places = groups.remove(&key)?;
            (places.len() > 1).then(|| Group { what: describe(&key), places })
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn groups_the_same_edit_in_different_lines_and_files() {
        let a = Model::new("let a = fetch(url);\nkeep\nreturn fetch(url);\n", "let a = fetch(url, ctx);\nkeep\nreturn fetch(url, ctx);\n");
        // Two lines in one change, each with the edit: one more place, not a new edit.
        let b = Model::new("x\nfoo(fetch(url))\nbar(fetch(url))\ny\n", "x\nfoo(fetch(url, ctx))\nbar(fetch(url, ctx))\ny\n");
        let c = Model::new("count = 1\n", "count = 2\n");
        let groups = find(&[&a, &b, &c], |_, _| false);
        assert_eq!(groups.len(), 1, "{groups:?}");
        assert_eq!(groups[0].places, [(0, 0), (0, 1), (1, 0)]);
        assert_eq!(groups[0].what, "adds `, ctx`");
        // Left out (moved code, for example), the rest is still a group of two.
        assert_eq!(find(&[&a, &b], |file, _| file == 1)[0].places, [(0, 0), (0, 1)]);
        assert!(find(&[&a, &b], |file, block| file == 1 || block == 1).is_empty());
    }

    #[test]
    fn whole_lines_added_in_many_files() {
        let a = Model::new("use std::io;\nfn a() {}\n", "use std::io;\nuse tracing::info;\nfn a() {}\n");
        let b = Model::new("fn b() {}\n", "use tracing::info;\nfn b() {}\n");
        let groups = find(&[&a, &b], |_, _| false);
        assert_eq!(groups.len(), 1);
        assert_eq!(groups[0].what, "adds `use tracing::info;`");
    }
}
//! The interactive two-pane view over one or more changed files.

use crate::ribbons::{self, RibbonColors, View};
use crate::highlight::{Highlighter, Paint, Rgb, Tokens};
use crate::termcolors::{self, TermColors};
use crate::model::{Block, BlockKind, Display, Item, Keep, Model, ScrollMap};
use crate::notes::{self, Note};
use std::collections::{HashMap, HashSet};
use std::path::PathBuf;
use crate::search::{self, Match, Search};
use crate::select::{self, Selection};
use crossterm::event::{self, Event, KeyCode, KeyEvent, KeyEventKind, KeyModifiers, MouseButton, MouseEvent, MouseEventKind};
use crossterm::{cursor, execute, terminal};
use ratatui::backend::CrosstermBackend;
use ratatui::buffer::{Buffer, Cell};
use ratatui::layout::Rect;
use ratatui::style::{Color, Modifier, Style};
use ratatui::text::{Line, Span};
use ratatui::Terminal;
use std::io::{self, Write};
use std::ops::Range;
use std::sync::mpsc;
use std::sync::Arc;
use std::thread;
use std::time::Duration;
use unicode_width::{UnicodeWidthChar, UnicodeWidthStr};

const RIBBON_COLUMNS: u16 = 6;
const TAB: &str = "    ";

/// How much of the change color goes into a changed row and into its changed words. A faint
/// row with clearly stronger words keeps the edit itself easy to spot.
const ROW_TINT: f32 = 0.10;
/// How much of the text color lightens selected text.
const SELECTION_TINT: f32 = 0.22;
/// A clicked word's uses: a little of a warm yellow over the background, lighter than a
/// search match, so change colors still show through.
const CLICKED_COLOR: [u8; 3] = [229, 192, 123];
const CLICKED_TINT: f32 = 0.28;
const WORD_TINT: f32 = 0.42;

const INSERT: Rgb = [98, 186, 108];
const DELETE: Rgb = [224, 98, 88];
/// Moved lines, on both sides.
const MOVED: Rgb = [150, 125, 230];

/// Button, wheel, and drag reports (SGR encoding). Motion is reported only while a button is
/// down. crossterm's EnableMouseCapture also turns on "report every motion", which can flood the
/// tty input queue while a frame is being written.
const MOUSE_ON: &str = "\x1b[?1000h\x1b[?1002h\x1b[?1006h";
const MOUSE_OFF: &str = "\x1b[?1006l\x1b[?1002l\x1b[?1000l";

/// Kitty keyboard protocol: report every key as an escape code (8) with its shifted form (4),
/// so Shift+Space differs from Space. Terminals without the protocol ignore it. Pushed on the
/// alternate screen and popped before leaving it, since each screen keeps its own flags.
const KEYS_ON: &str = "\x1b[>13u";
const KEYS_OFF: &str = "\x1b[<u";
/// While typing: only "disambiguate" from the Kitty keyboard protocol, so Shift-Enter can be
/// told from Enter while text still arrives as text (composed characters stay whole).
const KEYS_TYPING: &str = "\x1b[<u\x1b[>1u\x1b[?2004h";
/// Back from typing: bracketed paste off, and the full key reports again.
const KEYS_TYPED: &str = "\x1b[?2004l\x1b[<u\x1b[>13u";

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Graphics {
    Kitty,
    Blocks,
}

/// How the two versions are laid out.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum LayoutMode {
    /// Unified in narrow terminals, split otherwise.
    Auto,
    /// Two sides with ribbons between them.
    Split,
    /// One column: removed lines above the lines that replace them.
    Unified,
}

/// Auto layout is unified below this many columns.
const AUTO_UNIFIED_BELOW: u16 = 120;

/// The selection column for "the whole line", with room to add one.
const LINE_END: usize = usize::MAX / 4;

pub enum Outcome {
    Quit,
    QuitAll,
}

/// One changed file, as given to the viewer.
pub struct FileDiff {
    pub old_name: String,
    pub new_name: String,
    pub model: Model,
    /// The new side on disk, for opening it in an editor. None when there is no such file.
    pub path: Option<PathBuf>,
}

pub struct Settings {
    /// None: use Kitty graphics when the terminal answers the Kitty query, or `kitty_hint` is set.
    pub graphics: Option<Graphics>,
    /// The environment names a terminal known to show Kitty graphics.
    pub kitty_hint: bool,
    /// Unchanged lines kept around each change; the `c` key shows the whole file instead.
    pub context: usize,
    pub highlighter: Arc<Highlighter>,
    /// With `--watch`: a fresh set of changed files whenever they change on disk.
    pub reloads: Option<mpsc::Receiver<Vec<FileDiff>>>,
    /// Read the changed files again, after the editor closes (without `--watch`).
    pub load_again: Option<Box<dyn Fn() -> Vec<FileDiff>>>,
    /// Rows kept above a change, a match, or a note the view jumps to, and around the cursor
    /// of a keyboard selection.
    pub scroll_off: usize,
    /// Start with long lines wrapped.
    pub wrap: bool,
    pub layout: LayoutMode,
    /// Keys from the config file: a key, and the key it acts as.
    pub keys: Vec<(crate::config::Key, crate::config::Key)>,
    /// Where notes for Claude are kept: `.ribbon/notes.json`.
    pub notes_file: PathBuf,
    /// Notes from an agent to show, read-only (`--agent-context`).
    pub agent_context: Option<PathBuf>,
    /// Shown in the status line at the start, such as the commit for `ribbon show`.
    pub notice: Option<String>,
    /// Show moved blocks of code in their own color (`--no-moved` turns it off).
    pub moved: bool,
    /// The commit the old side comes from, to blame removed lines. None outside git.
    pub old_revision: Option<String>,
    /// The commit the new side comes from, to look up definitions. None: the working tree.
    pub new_revision: Option<String>,
    /// Removed code younger than this many days gets a label (0: never).
    pub recent_days: u64,
    /// An lcov file: added lines no test runs are marked.
    pub coverage: Option<PathBuf>,
    /// The top of the repository, which file names are relative to.
    pub top: PathBuf,
    /// With `--listen`: commands from `ribbon send`.
    pub commands: Option<mpsc::Receiver<crate::listen::Request>>,
    /// `ribbon pr`: the pull request, and its checks in one line whenever they are read.
    pub pull_request: Option<crate::github::PullRequest>,
    pub checks: Option<mpsc::Receiver<String>>,
    /// What the two sides are, such as "main → working tree", for the status line.
    pub compared: Option<String>,
}

/// Color files in stream order on a background thread; each result redraws. Dropping the
/// receiver stops the thread.
fn spawn_highlighting(files: &[FileState], highlighter: &Arc<Highlighter>) -> mpsc::Receiver<Highlighted> {
