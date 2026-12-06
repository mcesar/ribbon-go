"""Parity scenarios, as data. Each scenario is a dict:

    name      unique name (run.py --only NAME)
    area      the part of the code it exercises (see run.AREAS)
    kind      "tui" (a pty, keys and mouse, screens compared) or "cli" (pipes; stdout, stderr compared)
    fixture   a folder that fixtures.py builds (basic, many, big, pr, empty, plain); the run starts in its repo
    cwd       a folder under the repo to start in (default: the repo)
    args      arguments after the binary, or
    cmd       a full command; {bin} is the binary under test (for sh -c pipelines, git pagers, ...)
    size      (columns, rows) of the pty, default (140, 36)
    profile   what the fake terminal answers: "colors" (default: colors + DA), "plain" (DA only),
              "kitty" (colors + kitty graphics OK + DA)
    overlays  extra files from fixtures.apply_overlay (notes, tour, coverage, config_*, ...)
    env       extra environment (None removes a variable)
    steps     input steps, each a dict (see below); a screen is taken after each one
    quit      keys sent at the end while ribbon runs (default "q"; None: none)
    expect    text the Rust run must show (screen, stdout or stderr), so a scenario that breaks
              (for example a fixture change) fails instead of passing on two empty screens
    known     why Go differs here on purpose: a difference is reported as KNOWN, not a failure
    go_only   Rust has no such feature: only Go runs, and the checks below replace the comparison
    screens   (go_only) {screen index: texts the screen shows}; a text with a leading "!" must not
              show; a "~" after it makes the text a regex over the screen's lines
    untinted  (go_only) on the first screen, no row above the status line has a background color
    mask      regexes; matching text on a row is not compared (time-dependent text only)
    stdin     (cli) a file under the fixture folder for stdin; default /dev/null

Steps: {"keys": "jjk"} text as typed; {"key": ["down", "enter"]} named keys (run.KEYS);
{"mouse": "click"|"press"|"release"|"drag"|"move"|"wheel_up"|"wheel_down"|"wheel_left"|
"wheel_right", "x": 1-based column, "y": 1-based row, "mods": ["shift", "alt", "ctrl"]};
{"paste": "text"}; {"send": ["navigate", "src/main.rs:20"]} runs `{bin} send ...` in the repo;
{"sleep": seconds}; {"resize": [columns, rows]}; {"write": "path", "text": "..."} writes a file
in the repo; {"shell": "command"} runs a command in the repo. Any step can add "snap": False,
"quiet": seconds of no output that count as idle, "max": seconds to wait at most.
"""


def K(keys, **extra):
    return {"keys": keys, **extra}


def KEY(*names, **extra):
    return {"key": list(names), **extra}


def click(x, y, *mods):
    return {"mouse": "click", "x": x, "y": y, "mods": list(mods)}


def press(x, y, *mods):
    return {"mouse": "press", "x": x, "y": y, "mods": list(mods)}


def drag(x, y):
    return {"mouse": "drag", "x": x, "y": y}


def release(x, y):
    return {"mouse": "release", "x": x, "y": y}


def wheel(direction, x, y, *mods):
    return {"mouse": "wheel_" + direction, "x": x, "y": y, "mods": list(mods)}


def send(*args):
    return {"send": list(args)}


def tui(name, area, args=(), steps=(), **rest):
    scenario = {"name": name, "area": area, "kind": "tui", "fixture": "basic", "args": list(args), "steps": list(steps)}
    scenario.update(rest)
    return scenario


def cli(name, area, args=(), **rest):
    scenario = {"name": name, "area": area, "kind": "cli", "fixture": "basic", "args": list(args)}
    scenario.update(rest)
    return scenario


# The basic fixture against HEAD~1 shows every kind of change. On the 140x36 split screen the
# first file is src/api.ts: old line numbers end at column 66 and new ones start at column 75
# (1-based); row 10 is old line 9 and new line 9 (`getUser` at column 100), row 11 is new line
# 10, `const response = await fetch(url, ctx);` (`fetch` at column 103).
B = ["HEAD~1"]
UNIFIED = (100, 30)
EXTERNAL = "GIT_EXTERNAL_DIFF={bin} git --no-pager diff HEAD~1 -- src/main.rs src/util.rs; echo exit=$?"

SCENARIOS = [
    # ---------------------------------------------------------------- browse (Go only)
    tui("browse-keys", "keys-navigation", ["browse"], [K("n"), K("]"), K("["), K("f"), K("util"), KEY("enter"), K("R")],
        go_only=True, untinted=True, expect=["src/util.rs"],
        screens={0: [".gitignore", "browse", "!NEW SIDE ONLY", "!change 1/"], 1: ["no changes: browsing files"],
                 2: ["README.md 2/"], 3: [".gitignore 1/"], 6: ["src/util.rs"], 7: ["no changes: browsing files"]}),
    tui("browse-tour-send", "review-tour-coverage", ["--listen", "browse", "--", "src/*.rs", "src/*.ts"],
        [K("t"), K("t"), K("t"), K("T"), send("navigate", "src/util.rs:13"), K("j")], overlays=["tour"],
        go_only=True, untinted=True, expect=["Start here", "Each request passes the context on.", "src/util.rs"],
        screens={0: ["src/api.ts", "!.gitignore", "!README.md"], 1: ["tour 1/4"], 3: ["tour 3/4"]}),
    tui("browse-notes-copy", "notes-claude", ["--listen", "browse", "--", "src/api.ts", "src/util.rs"],
        [send("highlight", "src/util.rs:12-14"), K("a"), K("Read this first."), KEY("enter"), K("y"), K("p"),
         send("navigate", "src/util.rs:13", "--old"), K("g"), click(30, 10), K("i"), KEY("esc"), K("e", quiet=1.2)],
        go_only=True, expect=["Read this first.", "getUser   src/api.ts:9", "editor.log"],
        screens={3: ["Read this first."], 6: ["copied path: src/api.ts"], 7: ["!~^ *src/\\S+ .* src/"]}),
    tui("browse-no-match", "cli", ["browse", "--", "*.nope"], quit=None, go_only=True, expect=["ribbon: no tracked text files match"]),
    # ---------------------------------------------------------------- render
    tui("render-split-start", "render", B, expect=["src/api.ts", "same edit in 7 places", "HEAD~1 → working tree"]),
    tui("render-unified-start", "render", B, size=UNIFIED, expect=["UNIFIED", "src/api.ts -5 +6"]),
    tui("render-layout-toggle", "render", B, [K("s"), K("s")], size=UNIFIED, expect=["UNIFIED"]),
    tui("render-layout-flag", "render", ["--layout", "unified", "HEAD~1"], [K("s")], expect=["UNIFIED"]),
    tui("render-whole-file", "render", [], [K("c"), K("j" * 5), K("c"), K("c"), K("c")], fixture="big", expect=["value_40 = compute(40)"]),
    tui("render-panes", "render", B, [K("<"), K("<"), K(">"), K("j"), K(">")], expect=["src/api.ts"]),
    tui("render-wide-chars", "render", B, [K("f"), K("wide"), KEY("enter"), K("l")], expect=["こんばんは世界", "🎊"]),
    tui("render-small-terminal", "render", B, [K("n"), K("]")], size=(60, 15), expect=["api.ts"]),
    tui("render-plain-profile", "render", B, [K("v"), K("j")], profile="plain", expect=["src/api.ts"]),
    tui("render-theme-rgb", "render", ["--theme", "base16-ocean.dark", "HEAD~1"], [K("v"), K("j")], expect=["src/api.ts"], known="Go colors code with chroma styles, not syntect themes, so Rust theme names do not exist in Go"),
    tui("render-resize", "render", B, [{"resize": [100, 30]}, {"resize": [160, 40]}, K("n")], expect=["src/api.ts"]),
    tui("render-wrap", "render", ["--wrap"], [K("G"), K("w"), K("w")], fixture="big", expect=["lorem ipsum"]),
    tui("render-folds", "render", [], [K("z"), K("z"), K("Z"), K("c"), K("c")], fixture="big", expect=["unchanged"]),
    tui("render-fold-click", "render", [], [click(20, 9), K("j")], fixture="big", expect=["value_45 = compute(45)"]),
    tui("render-context", "render", ["-U", "1", "HEAD~1"], [K("]"), K("]")], expect=["src/"]),
    tui("render-context-large", "render", ["--context", "10"], [K("n")], fixture="big", expect=["src/big.rs"]),
    tui("render-moved", "render", B, [K(":records.py:9"), KEY("enter"), K("m"), K("m")], expect=["moved from src/records.py:9–14"]),
    tui("render-no-moved", "render", ["--no-moved", "HEAD~1"], [K(":records.py:9"), KEY("enter")], expect=["records.py"]),
    tui("render-scroll-off", "render", ["--scroll-off", "0", "HEAD~1"], [K("n"), K("n")], expect=["src/api.ts"]),

    # ---------------------------------------------------------------- syntax colors
    tui("syntax-rust", "syntax", B, [K("f"), K("main.rs"), KEY("enter"), K("c"), K("d")], expect=["pub fn parse_config"]),
    tui("syntax-typescript", "syntax", B, [K("c"), K("G")], expect=["export function describe"]),
    tui("syntax-python", "syntax", B, [K("f"), K("runner"), KEY("enter"), K("c")], expect=["def normalize_record"]),
    tui("syntax-comments", "syntax", B, [K("f"), K("comments"), KEY("enter"), K("c")], expect=["# compute the area"]),
    tui("syntax-go", "syntax", [], [K("c"), K("]")], fixture="many", expect=["func Value"]),
    tui("syntax-theme-rgb", "syntax", ["--theme", "base16-ocean.dark", "HEAD~1"], [K("f"), K("main.rs"), KEY("enter")], expect=["pub fn parse_config"], known="Go colors code with chroma styles, not syntect themes, so Rust theme names do not exist in Go"),
    tui("syntax-unified", "syntax", B, [K("f"), K("feature"), KEY("enter")], size=UNIFIED, expect=["impl Flags"]),

    # ---------------------------------------------------------------- model
    tui("model-ignore-whitespace", "model", ["-w", "HEAD~1"], [K("f")], expect=["src/api.ts"],
        known="Go diffs with github.com/pkg/diff, not the Rust crate similar: in src/main.rs it keeps another "
              "line of total() unchanged, so it counts 27 changes where Rust counts 26"),
    tui("model-ignore-comments", "model", ["--ignore-comments", "HEAD~1"], [K("f")], expect=["src/api.ts"]),
    tui("model-ignore-imports", "model", ["--ignore-imports", "HEAD~1"], [K("f")], expect=["src/api.ts"]),
    tui("model-untracked", "model", ["--untracked"], [K("f")], expect=["untracked.rs"]),
    tui("model-unstaged", "model", [], [K("f")], expect=["unstaged changes"]),
    tui("model-cached", "model", ["--cached"], [], expect=["staged changes"]),
    tui("model-range", "model", ["HEAD~1..HEAD"], [K("f")], expect=["HEAD~1..HEAD"]),
    tui("model-show", "model", ["show"], [K("f")], expect=["commit"]),
    tui("model-show-root", "model", ["show", "HEAD~1"], [K("f")], expect=["Start the demo project"]),
    tui("model-stash", "model", ["stash"], [], expect=["Stashed line."]),
    tui("model-exclude", "model", ["--exclude", "*.ts", "--exclude=docs", "HEAD~1"], [K("f")], expect=["src/main.rs"]),
    tui("model-pathspec", "model", ["HEAD~1", "--", "src/main.rs", "src/util.rs"], [K("f")], expect=["src/main.rs"]),
    tui("model-two-files", "model", ["old.txt", "new.txt"], [K("n")], fixture="plain", expect=["beta two"]),
    tui("model-two-files-name", "model", ["--name", "shown.py", "old.txt", "new.txt"], fixture="plain", expect=["shown.py"]),
    tui("model-two-dirs", "model", ["olddir", "newdir"], [K("f")], fixture="plain", expect=["added.py"]),
    tui("model-patch-file", "model", ["fix.patch"], [K("c")], fixture="plain", expect=["hello, world"]),
    tui("model-patch-stdin-git", "model", cmd=["sh", "-c", "git show HEAD | {bin}"], steps=[K("c"), K("f")], expect=["a patch"]),
    tui("model-patch-dash", "model", cmd=["sh", "-c", "{bin} - < ../basic-util.patch"], steps=[K("c")], expect=["saturating_mul"]),
    tui("model-pager", "model", cmd=["git", "-c", "pager.diff={bin}", "diff", "HEAD~1"], steps=[K("]")],
        env={"GIT_PAGER": None}, expect=["src/api.ts"]),
    tui("model-pager-not-diff", "model", cmd=["git", "-c", "pager.log={bin}", "log", "--format=%s"], quit=None,
        env={"GIT_PAGER": None}, expect=["Start the demo project"]),
    tui("model-external-diff", "model", cmd=["sh", "-c", EXTERNAL], steps=[K("j"), K("q")], expect=["src/main.rs"]),
    tui("model-external-diff-quit-all", "model", cmd=["sh", "-c", EXTERNAL], steps=[K("Q")], quit=None, expect=["exit="]),
    tui("model-difftool", "model", cmd=["git", "difftool", "-y", "--dir-diff", "--extcmd={bin}", "HEAD~1", "--", "src/main.rs", "src/util.rs"],
        steps=[K("f")], expect=["main.rs"]),
    tui("model-repeats", "model", B, [K("r"), K("n"), K("r"), KEY("down"), KEY("down"), KEY("enter"), K("n"), K("n")],
        expect=["same edit in 7 places", "this change is not repeated", "adds `, ctx` in 7 places"]),

    # ---------------------------------------------------------------- ribbons and images
    tui("kitty-start", "ribbons-images", B, [K("j")], profile="kitty", expect=["src/api.ts"]),
    tui("kitty-scroll", "ribbons-images", B, [K("n"), K("]"), K("G")], profile="kitty", expect=["src/"]),
    tui("kitty-overlay", "ribbons-images", B, [K("f"), KEY("esc"), K("K"), KEY("esc")], profile="kitty", expect=["src/api.ts"]),
    tui("kitty-forced", "ribbons-images", ["--graphics", "kitty", "HEAD~1"], [K("c")], expect=["src/api.ts"]),
    tui("kitty-reviewed", "ribbons-images", B, [K("R"), K("g")], profile="kitty", expect=["reviewed"]),
    tui("kitty-resize", "ribbons-images", B, [{"resize": [150, 40]}], profile="kitty", expect=["src/api.ts"]),
    tui("blocks-forced", "ribbons-images", ["--graphics", "blocks", "HEAD~1"], [K("j")], profile="kitty", expect=["src/api.ts"]),
    tui("blocks-coverage-recent", "ribbons-images", ["--recent-days", "100000", "HEAD~1"], [K(":main.rs:20"), KEY("enter")],
        overlays=["coverage"], expect=["main.rs"]),

    # ---------------------------------------------------------------- keys and navigation
    tui("nav-scroll", "keys-navigation", B, [K("j"), K("jj"), K("k"), KEY("down"), KEY("up")], expect=["src/api.ts"]),
    tui("nav-page", "keys-navigation", B, [K(" "), KEY("shift-space"), KEY("pagedown"), KEY("pageup")], expect=["src/"]),
    tui("nav-half-page", "keys-navigation", B, [K("d"), K("d"), K("u")], expect=["src/"]),
    tui("nav-top-end", "keys-navigation", B, [K("G"), K("g")], expect=["src/"]),
    tui("nav-sideways", "keys-navigation", B, [K("j" * 18), K("l"), K("ll"), K("h"), K("L"), K("H"), K("0")], expect=["LONG_MESSAGE"]),
    tui("nav-changes", "keys-navigation", B, [K("n"), K("n"), K("n"), K("N"), K("nnnnnnnn"), K("N")], expect=["change"]),
    tui("nav-files", "keys-navigation", B, [K("]"), K("]"), K("["), K("]]]]]]]]]]]]")], expect=["src/"]),
    tui("nav-wheel", "keys-navigation", B, [wheel("down", 30, 10), wheel("down", 30, 10), wheel("up", 30, 10),
                                           wheel("down", 30, 10, "shift"), wheel("right", 30, 10), wheel("left", 30, 10)], expect=["src/api.ts"]),
    tui("nav-goto", "keys-navigation", B, [K(":"), K("12"), KEY("enter"), K(":o5"), KEY("enter"), K(":main.rs:20"), KEY("enter"),
                                          K(":40-45"), KEY("enter"), KEY("esc")], expect=["main.rs"]),
    tui("nav-goto-bad", "keys-navigation", B, [K(":nosuchfile.rs:3"), KEY("enter"), K(":abc"), KEY("enter"), K(":9"), KEY("esc")], expect=["src/api.ts"]),
    tui("nav-help", "keys-navigation", B, [K("K"), KEY("down"), K("copy"), KEY("backspace"), KEY("esc"), KEY("f1"), KEY("esc")], expect=["Select and copy"]),
    tui("nav-unified", "keys-navigation", B, [K("j"), K("n"), K("]"), K("d"), K("G")], size=UNIFIED, expect=["UNIFIED"]),
    tui("nav-esc-csi-u", "keys-navigation", B, [K("/fetch"), KEY("esc-u"), K("v"), KEY("esc-u")], expect=["src/api.ts"]),

    # ---------------------------------------------------------------- files and search
    tui("search", "files-search", B, [K("/"), K("fetch"), KEY("enter"), K("n"), K("n"), K("N"), KEY("esc")], expect=["fetch"]),
    tui("search-case-cancel", "files-search", B, [K("/Fetch"), KEY("enter"), K("/res"), KEY("backspace"), KEY("esc"), K("/zzzz"), KEY("enter")], expect=["src/api.ts"]),
    tui("search-across-files", "files-search", B, [K("/helper"), KEY("enter"), K("n"), K("n"), K("n")], expect=["helper"]),
    tui("filelist", "files-search", B, [K("f"), KEY("down"), KEY("down"), KEY("up"), KEY("enter"), KEY("tab"), K("rs"), KEY("enter")], expect=["src/"]),
    tui("filelist-words", "files-search", B, [K("f"), K("rs src"), KEY("down"), KEY("enter")], expect=["src/"]),
    tui("filelist-esc", "files-search", B, [KEY("tab"), K("zzz"), KEY("esc")], expect=["src/api.ts"]),
    tui("filelist-many", "files-search", [], [K("f"), KEY(*["down"] * 20), KEY("enter"), K("]"), K("["), K("f"), K("gamma 1"), KEY("enter")],
        fixture="many", expect=["pkg/"]),

    # ---------------------------------------------------------------- select and copy
    tui("select-visual", "select-copy", B, [K("v"), K("j"), K("j"), K("o"), K("K"), K("J"), K("y"), KEY("esc")], expect=["src/api.ts"]),
    tui("select-click-number", "select-copy", B, [click(75, 11), click(75, 15, "shift"), K("y"), KEY("esc")], expect=["src/api.ts"]),
    tui("select-drag-numbers", "select-copy", B, [press(66, 10), drag(66, 12), drag(66, 14), release(66, 14), K("Y")], expect=["src/api.ts"]),
    tui("select-drag-text", "select-copy", B, [press(78, 11), drag(90, 11), drag(100, 12), release(100, 12), K("y")], expect=["src/api.ts"]),
    tui("copy-menu", "select-copy", B, [K("y"), K("p"), K("y"), K("a"), K("y"), K("f"), K("y"), K("l"), K("y"), K("c"), K("y"), KEY("esc")], expect=["src/api.ts"]),
    tui("copy-change", "select-copy", B, [K("Y"), K("n"), K("Y"), K("<"), K("Y"), K(">"), K(">"), K("Y")], expect=["src/api.ts"]),
    tui("select-word", "select-copy", B, [click(103, 11), click(27, 10), click(27, 10), click(103, 11), KEY("esc")], expect=["fetch"]),
    tui("select-title-copy", "select-copy", B, [click(4, 1), press(4, 1), drag(9, 1), release(9, 1), press(80, 1), drag(85, 1), release(85, 1)],
        expect=["src/api.ts"]),
    tui("editor", "select-copy", B, [K("e", quiet=1.2), K("v"), K("j"), K("e", quiet=1.2), K("n"), K("e", quiet=1.2)], expect=["src/api.ts"]),

    # ---------------------------------------------------------------- notes and Claude
    tui("notes-show", "notes-claude", B, [K("}"), K("}"), K("{"), K("A"), KEY("down"), KEY("enter"), K("A"), KEY("down"), K("x"), KEY("esc")],
        overlays=["notes"], expect=["Keep the loop"]),
    tui("notes-delete", "notes-claude", B, [K("}"), K("x"), K("}"), K("}"), K("x")], overlays=["notes"], expect=["Keep the loop"]),
    tui("notes-add", "notes-claude", B, [K("v"), K("j"), K("a"), K("Use a constant here."), KEY("enter")], expect=["Use a constant here."]),
    tui("notes-add-multiline", "notes-claude", B, [click(75, 11), K("a"), K("first"), KEY("shift-enter"), K("second"), KEY("alt-enter"),
                                                   K("third"), KEY("ctrl-j"), {"paste": "pasted one\npasted two"}, KEY("left", "left", "up", "right"),
                                                   K("X"), KEY("backspace"), KEY("enter")], expect=["pasted two"]),
    tui("notes-add-cancel", "notes-claude", B, [K("a"), K("never saved"), KEY("esc"), K("a"), KEY("enter")], expect=["src/api.ts"]),
    tui("notes-findings", "notes-claude", B, [K("F"), K("F"), K("D"), K("F"), K("D")], overlays=["notes"], expect=["finding"]),
    tui("notes-question", "notes-claude", B, [click(75, 11), K("?"), K("Why ctx?"), KEY("enter")], expect=["Why ctx?"]),
    tui("notes-claude-listening", "notes-claude", B, [K(":main.rs:40"), KEY("enter"), KEY("esc"), {"write": ".ribbon/waiting", "text": "123", "snap": False}, {"sleep": 1.6},
                                                      {"write": ".ribbon/answering", "text": "q1\n", "snap": False}, {"sleep": 1.4}],
        overlays=["question"], expect=["Claude is answering"]),
    tui("notes-refresh", "notes-claude", B, [K(":main.rs:30"), KEY("enter"),
                                             {"shell": "sed -i.bak 's/\"status\": \"open\"/\"status\": \"done\", \"reply\": \"Kept it.\"/' .ribbon/notes.json && rm .ribbon/notes.json.bak", "snap": False},
                                             {"sleep": 1.6}], overlays=["notes"], expect=["Kept it."]),
    tui("notes-agent-context", "notes-claude", ["--agent-context", "../agent.json", "HEAD~1"], [K(":util.rs:13"), KEY("enter"), K("}")],
        overlays=["agent_context"], expect=["Agent says"]),
    tui("notes-bad-file", "notes-claude", B, [K("a"), K("note"), KEY("enter")], overlays=["bad_notes"], expect=["notes"],
        known="Go reads JSON with encoding/json/jsontext, so the syntax error after \"not valid JSON: \" is Go's own text, not serde_json's"),
    tui("listen-send", "notes-claude", ["--listen", "HEAD~1"],
        [send("navigate", "src/main.rs:20"), send("highlight", "src/main.rs:12-14"), send("status"), send("clear"),
         send("note", "src/main.rs:14", "Why", "this?", "--rationale", "Because."),
         send("finding", "src/util.rs:13", "Overflow", "hidden", "--rationale", "It saturates."),
         send("navigate", "src/legacy.rs:2", "--old"), send("reload"), send("status"), send('{"command":"bogus"}')],
        expect=["Why this?"]),
    tui("listen-config", "notes-claude", B, [send("status"), send("navigate", "src/util.rs:13")], overlays=["config_listen"], expect=["src/"]),

    # ---------------------------------------------------------------- definitions and history
    tui("define-click-i", "definitions-history", B, [click(100, 10), K("i"), K("n"), K("N"), KEY("enter")], expect=["getUser   src/api.ts:9", "last changed"]),
    tui("define-ctrl-alt-click", "definitions-history", B, [click(100, 10, "ctrl"), KEY("esc"), click(100, 10, "alt"), K("e", quiet=1.2)], expect=["getUser   src/api.ts:9", "editor.log"]),
    tui("define-in-box", "definitions-history", B, [K("f"), K("main.rs"), KEY("enter"), click(12, 10), K("i"), click(51, 13), KEY("backspace"),
                                                                    click(51, 13), K("b"), click(51, 13), KEY("ctrl-o"), click(51, 13), KEY("enter")],
        expect=["parse_config   src/main.rs:12", "Config   src/main.rs"]),
    tui("blame", "definitions-history", B, [K(":main.rs:33"), KEY("enter"), K("B"), KEY("down"), KEY("enter"), KEY("esc")], expect=["who wrote the removed lines", "copied commit id"]),
    tui("recent-label", "definitions-history", ["--recent-days", "100000", "HEAD~1"], [K(":main.rs:33"), KEY("enter")], expect=["Removes code added"]),

    # ---------------------------------------------------------------- GitHub pull requests
    tui("pr-number", "github-pr", ["pr", "7"], [K("j")], fixture="pr", expect=["PR #7 Retry uploads", "CI ✗ 1 failed (lint)"]),
    tui("pr-url", "github-pr", ["pr", "https://github.com/acme/widgets/pull/7", "--", "config.py"], fixture="pr", expect=["PR #7 Retry uploads", "config.py"]),
    tui("pr-current-branch", "github-pr", ["pr"], [K("e", quiet=1.2)], fixture="pr", expect=["PR #7"]),
    # After Enter the picker closes and the screen stays still while gh and git fetch run, so wait longer.
    tui("pr-list-pick", "github-pr", ["pr", "list"], [K("dr"), KEY("backspace", "backspace"), KEY("down", "up"), KEY("enter", quiet=1.5)],
        fixture="pr", expect=["open pull requests"]),
    tui("pr-list-esc", "github-pr", ["pr", "list"], [KEY("esc")], fixture="pr", quit=None, expect=["open pull requests"]),
    tui("pr-no-branch-pick", "github-pr", ["pr"], [KEY("enter", quiet=1.5)], fixture="pr", env={"PARITY_GH_NO_BRANCH_PR": "1"}, expect=["open pull requests"]),
    tui("pr-comment-now", "github-pr", ["pr", "7"], [click(75, 3), K("a"), K("Looks off."), KEY("ctrl-p")], fixture="pr", expect=["pulls/7/comments", "Looks off."]),
    tui("pr-review", "github-pr", ["pr", "7"], [click(75, 3), K("a"), K("Rename attempt."), KEY("enter"), K("P"), K("r"), K("Please fix."), KEY("enter")],
        fixture="pr", expect=["pulls/7/reviews", "REQUEST_CHANGES"]),
    tui("pr-review-refused", "github-pr", ["pr", "7"], [K("P"), K("a"), KEY("enter")], fixture="pr", env={"PARITY_GH_REFUSE": "1"}, expect=["PR #7"]),
    tui("pr-review-cancel", "github-pr", ["pr", "7"], [K("P"), KEY("esc"), K("P"), K("c"), K("x"), KEY("esc")], fixture="pr", expect=["PR #7"]),

    # ---------------------------------------------------------------- review, tour, coverage
    tui("review-mark", "review-tour-coverage", B, [K("R"), K("R"), K("g"), K("R"), K("n"), K("N")], expect=["reviewed"]),
    tui("review-selection", "review-tour-coverage", B, [K(":main.rs:10-30"), KEY("enter"), K("R")], expect=["reviewed"]),
    tui("tour", "review-tour-coverage", B, [K("t"), K("t"), K("t"), K("t"), K("T"), K("T")], overlays=["tour"], expect=["Start here"],
        known="Go frames the tour stop in yellow instead of selecting its lines"),
    tui("coverage", "review-tour-coverage", B, [K("U"), K("U"), K("U")], overlays=["coverage"], expect=["no test ran these lines"]),
    tui("coverage-flag-missing", "review-tour-coverage", ["--coverage", "nope.info", "HEAD~1"], [K("U")], expect=["src/api.ts"],
        known="Go shows file and socket errors in its own words (open nope.info: no such file or directory), not Rust's io::Error text"),
    # The watcher can reload once at the start (git refreshes its index), so "reloaded" is masked.
    tui("watch", "review-tour-coverage", ["--watch=500ms", "HEAD~1"],
        [K(":src/main.rs:20"), KEY("enter"), KEY("esc"), {"shell": "printf '// added by the watch test\\n' >> src/main.rs", "snap": False}, {"sleep": 3.0},
         K(":src/main.rs:62"), KEY("enter")],
        expect=["added by the watch test"], mask=[r"updated (just now|\d+s ago)", r"reloaded"]),

    # ---------------------------------------------------------------- config
    tui("config-keys", "config", B, [KEY("ctrl-d"), KEY("ctrl-u"), KEY("alt-n"), K("9")], overlays=["config_keys"], size=UNIFIED, expect=["src/"]),
    tui("config-exclude", "config", B, [K("f")], overlays=["config_exclude"], expect=["src/api.ts"]),
    tui("config-no-exclude", "config", ["--no-exclude", "HEAD~1"], [K("f")], overlays=["config_exclude"], expect=["records.py"]),
    tui("config-moved-off", "config", B, [K(":records.py:9"), KEY("enter")], overlays=["config_moved_off"], expect=["records.py"]),
    tui("config-xdg", "config", B, overlays=["config_keys"], env={"XDG_CONFIG_HOME": "/nonexistent-parity"}, size=UNIFIED, expect=["UNIFIED"]),
    cli("config-unknown", "config", ["--version"], overlays=["config_unknown"], expect=["unknown setting"]),
    cli("config-bad-toml", "config", ["--version"], overlays=["config_bad_toml"], expect=["cannot read"],
        known="Go reads TOML with BurntSushi/toml, so the parse error is its own text"),
    cli("config-bad-key", "config", ["--version"], overlays=["config_bad_key"], expect=["unknown key"]),
    cli("config-bad-type", "config", ["--version"], overlays=["config_bad_type"], expect=["context"],
        known="Go decodes the config file into a struct with BurntSushi/toml, so a wrong type is its own text"),
    cli("config-bad-layout", "config", ["--version"], overlays=["config_bad_layout"], expect=["layout must be"]),

    # ---------------------------------------------------------------- CLI
    cli("cli-help", "cli", ["--help"], expect=["USAGE:"], known="Go colors code with chroma, so --theme names a chroma style"),
    cli("cli-help-short", "cli", ["-h"], expect=["USAGE:"], known="Go colors code with chroma, so --theme names a chroma style"),
    cli("cli-version", "cli", ["-V"], expect=["ribbon "]),
    cli("cli-skill", "cli", ["skill"], expect=["name: ribbon-notes"], known="the Go skill says tours and notes work in ribbon browse, which Rust does not have"),
    cli("cli-plain-diff", "cli", ["HEAD~1"], expect=["--- a/src/api.ts", "renamed docs/old_name.md -> docs/new_name.md", "Binary files"]),
    cli("cli-plain-diff-ignore", "cli", ["-w", "--ignore-comments", "--ignore-imports", "HEAD~1"], expect=["src/main.rs"]),
    cli("cli-plain-two-files", "cli", ["old.txt", "new.txt"], fixture="plain", expect=["+beta two"]),
    cli("cli-plain-two-dirs", "cli", ["olddir", "newdir"], fixture="plain", expect=["added.py"]),
    cli("cli-plain-same-files", "cli", ["old.txt", "same.txt"], fixture="plain"),
    cli("cli-no-changes-pipe", "cli", [], fixture="empty"),
    tui("cli-no-changes-tty", "cli", [], fixture="empty", quit=None, expect=["ribbon: no changes"]),
    tui("cli-no-changes-hint", "cli", ["--", "HEAD"], fixture="empty", quit=None, expect=["put commits before --"]),
    cli("cli-stdin-not-diff", "cli", [], fixture="plain", stdin="repo/notadiff.txt", expect=["just some text"]),
    cli("cli-stdin-patch", "cli", [], stdin="basic-util.patch", expect=["saturating_mul"]),
    cli("cli-patch-file-pipe", "cli", ["fix.patch"], fixture="plain", expect=["hello, world"]),
    cli("cli-bad-layout", "cli", ["--layout", "diagonal"], expect=["layout must be"]),
    cli("cli-bad-graphics", "cli", ["--graphics", "sixel"], expect=["graphics must be"]),
    cli("cli-bad-context", "cli", ["--context", "abc"], expect=["--context"],
        known="go-flags words a bad flag number its own way"),
    cli("cli-bad-watch", "cli", ["--watch=0"], expect=["--watch needs an interval"]),
    cli("cli-missing-name", "cli", ["--name"], expect=["--name"],
        known="go-flags words a missing flag value its own way"),
    cli("cli-bad-theme", "cli", ["--theme", "nope", "HEAD~1"], expect=["unknown theme"], known="Go colors code with chroma styles, not syntect themes, so Rust theme names do not exist in Go"),
    cli("cli-bad-revision", "cli", ["no-such-branch"]),
    cli("cli-not-git", "cli", [], fixture="plain"),
    cli("cli-external-unmerged", "cli", ["src/main.rs"], env={"GIT_DIFF_PATH_TOTAL": "1"}, expect=["* Unmerged path src/main.rs"]),
    cli("cli-external-seven", "cli", ["shown.txt", "old.txt", "abc", "100644", "new.txt", "def", "100644"], fixture="plain",
        env={"GIT_DIFF_PATH_COUNTER": "1"}, expect=["beta two"]),
    cli("cli-show-pipe", "cli", ["show", "HEAD", "--", "src/util.rs"], expect=["saturating_mul"]),
    cli("cli-pr-unknown", "cli", ["pr", "99"], fixture="pr", expect=["Could not resolve"]),
    cli("cli-pr-list-pipe", "cli", ["pr", "list"], fixture="pr", expect=["give a pull request number"]),
    cli("cli-pr-empty-list", "cli", ["pr"], fixture="pr", env={"PARITY_GH_NO_BRANCH_PR": "1", "PARITY_GH_EMPTY_LIST": "1"}, expect=["no open pull requests"]),
    cli("cli-pr-pipe", "cli", ["pr", "7"], fixture="pr", expect=["RETRIES = 3"]),
    cli("cli-wait-question", "cli", ["wait"], overlays=["question"], expect=["question q1 on src/main.rs"]),
    cli("cli-wait-notes", "cli", ["wait", "--notes", "--timeout", "2"], overlays=["question"], expect=["Rename two."]),
    cli("cli-wait-all-notes", "cli", ["wait", "--questions", "--timeout", "2"], overlays=["notes"], expect=["question q1"]),
    cli("cli-wait-empty-timeout", "cli", ["wait", "--timeout", "1"], expect=["no questions yet"]),
    cli("cli-wait-bad-arg", "cli", ["wait", "--forever"], expect=["ribbon wait takes"]),
    cli("cli-send-note", "cli", ["send", "note", "src/main.rs:20", "Use", "a", "constant", "--rationale", "Magic number.", "--author", "bob"],
        expect=["no ribbon listening"]),
    cli("cli-send-finding-old", "cli", ["send", "finding", "src/legacy.rs:2-4", "Removed", "API", "--old", "--rationale", "Callers break."],
        expect=["no ribbon listening"]),
    cli("cli-send-json", "cli", ["send", '{"command":"note","path":"src/util.rs","range":[13,13],"summary":"From JSON"}'], expect=["no ribbon listening"]),
    cli("cli-send-navigate-none", "cli", ["send", "navigate", "src/main.rs:20"],
        known="Go shows file and socket errors in its own words (open nope.info: no such file or directory), not Rust's io::Error text"),
    cli("cli-send-usage", "cli", ["send", "dance"], expect=["usage: ribbon send"]),
    cli("cli-send-bare", "cli", ["send"], expect=["usage: ribbon send"]),
    cli("cli-dash-version", "cli", ["--", "--version"]),
    cli("cli-send-needs-lines", "cli", ["send", "highlight", "src/main.rs"], expect=["needs lines"]),
    cli("cli-send-bad-range", "cli", ["send", "note", "src/main.rs:9-3", "x"], expect=["the first line comes after the last"]),
    cli("cli-send-bad-json", "cli", ["send", "{nope"], expect=["not valid JSON"],
        known="Go reads JSON with encoding/json/jsontext, so the syntax error after \"not valid JSON: \" is Go's own text, not serde_json's"),
    cli("cli-send-subdir", "cli", ["send", "note", "main.rs:14", "From", "a", "subfolder"], cwd="src", expect=["no ribbon listening"]),
]


# Behavior the first suite did not reach: extra keys, PR and listen cases, themes, the
# unified layout, and content edge cases (CRLF, Latin-1, wide characters, big files).
def mk(name, setup, args, steps=(), size=(140,36), **rest):
    return tui(name, "render", cmd=["sh", "-c", setup + "; exec {bin} " + args], steps=list(steps), fixture="plain", size=size, **rest)


SCENARIOS += [
    tui("more-home-end", "keys-navigation", B, [KEY("end"), KEY("home")], expect=["src/"]),
    tui("more-ctrl-f-b", "keys-navigation", B, [KEY("ctrl-d"), K("\x06"), K("\x02")], expect=["src/"]),
    tui("more-p-prev", "keys-navigation", B, [K("nnn"), K("p"), K("/fetch"), KEY("enter"), K("p"), K("p")], expect=["src/"]),
    tui("more-ctrl-c", "keys-navigation", B, [KEY("ctrl-c")], quit=None, expect=["src/"]),
    tui("more-esc-quit", "keys-navigation", B, [KEY("esc")], quit=None, expect=["src/"]),
    tui("more-backtab-shift", "keys-navigation", B, [KEY("backtab"), KEY("shift-down"), KEY("shift-up"), KEY("esc")], expect=["src/"]),
    tui("more-help-filter", "keys-navigation", B, [K("K"), K("note"), KEY("down", "down"), KEY("pagedown"), KEY("esc")], expect=["note"]),
    tui("more-note-editor-keys", "notes-claude", B, [click(75, 11), K("a"), K("hello world"), KEY("home"), KEY("delete"), KEY("end"), KEY("backspace"),
                                                 K(" " + "long words " * 20), KEY("up"), KEY("enter")], expect=["ello"]),
    tui("more-define-wheel", "definitions-history", B, [K("f"), K("main.rs"), KEY("enter"), click(12, 10), K("i"), wheel("down", 60, 15), wheel("up", 60, 15), KEY("esc")], expect=["parse_config"]),
    tui("more-pr-edit-not-checked-out", "github-pr", ["pr", "7"], [K("e", quiet=1.2)], fixture="pr", expect=["PR #7"]),
    tui("more-pr-picker-ctrl", "github-pr", ["pr", "list"], [KEY("ctrl-j"), K("\x0e"), K("\x10"), K("\x0b"), KEY("ctrl-c")], fixture="pr", quit=None, expect=["open pull requests"]),
    tui("more-pr-review-offdiff", "github-pr", ["pr", "7", "--", "config.py"], [K("c"), K("g"), click(75, 3), K("a"), K("Top note."), KEY("enter"), K("P"), K("c"), KEY("enter")], fixture="pr", expect=["PR #7"]),
    tui("more-listen-path", "notes-claude", ["--listen=../sock", "HEAD~1"], [send("--socket", "../sock", "navigate", "src/main.rs"), send("--socket", "../sock", "status")], expect=["src/"]),
    tui("more-listen-env", "notes-claude", ["--listen=../sock2", "HEAD~1"], [send("highlight", "src/util.rs:13-14")], env={"RIBBON_SOCKET": "../sock2"}, expect=["src/"]),
    tui("more-listen-twice", "notes-claude", ["--listen", "HEAD~1"], [send("status")], overlays=["config_listen"], expect=["src/"]),
    tui("more-watch-two-files", "review-tour-coverage", ["--watch=500ms", "old.txt", "new.txt"], [{"shell": "printf 'zeta\\n' >> new.txt", "snap": False}, {"sleep": 2.5}, K("G")],
        fixture="plain", expect=["zeta"], mask=[r"updated (just now|\d+s ago)", r"reloaded"]),
    tui("more-theme-solarized", "syntax", ["--theme", "Solarized (dark)", "HEAD~1"], [K("f"), K("main.rs"), KEY("enter")], expect=["parse_config"], known="Go colors code with chroma styles, not syntect themes, so Rust theme names do not exist in Go"),
    tui("more-theme-github", "syntax", ["--theme", "InspiredGitHub", "HEAD~1"], [K("c")], expect=["src/api.ts"], known="Go colors code with chroma styles, not syntect themes, so Rust theme names do not exist in Go"),
    tui("more-tmux", "ribbons-images", B, [K("j")], profile="kitty", env={"TMUX": "/tmp/x,1,0"}, expect=["src/api.ts"]),
    tui("more-split-small", "render", ["--layout", "split", "HEAD~1"], [K("n")], size=UNIFIED, expect=["src/api.ts"]),
    tui("more-coverage-file", "review-tour-coverage", ["--coverage", "coverage/lcov.info", "HEAD~1"], [K("U")], overlays=["coverage"], expect=["src/"]),
    tui("more-stash-explicit", "model", ["stash", "stash@{0}"], [], expect=["Stashed line."]),
    tui("more-job-esc", "definitions-history", B, [click(100, 10), K("i"), KEY("esc")], first_quiet=0.7, expect=["src/"]),
    tui("more-copy-visual-Y", "select-copy", B, [K("v"), K("jj"), K("Y"), K("a"), KEY("esc"), KEY("esc")], expect=["src/"]),
    tui("more-unified-select", "select-copy", B, [click(10, 11), K("y"), K("v"), K("j"), K("y"), K("R")], size=UNIFIED, expect=["src/"]),
    tui("more-unified-wrap-notes", "render", ["--wrap", "HEAD~1"], [K(":main.rs:30"), KEY("enter"), K("w"), K("Z")], overlays=["notes"], size=UNIFIED, expect=["src/"]),
    tui("more-goto-esc-backspace", "keys-navigation", B, [K(":12"), KEY("backspace", "backspace", "backspace"), K("x"), KEY("esc")], expect=["src/"]),
    tui("more-search-unified", "files-search", B, [K("/const"), KEY("enter"), K("nnN")], size=UNIFIED, expect=["src/"]),
    tui("more-mouse-unified-word", "select-copy", B, [click(40, 11), click(40, 11, "alt"), KEY("esc")], size=UNIFIED, expect=["src/"]),
    tui("more-note-list-delete", "notes-claude", B, [K("A"), K("x"), K("x"), KEY("up"), KEY("enter")], overlays=["notes"], expect=["src/"]),
    tui("more-history-copy", "definitions-history", B, [K(":legacy.rs"), KEY("enter"), K("B"), KEY("enter")], expect=["src/"]),
    mk("edge-crlf", "printf 'a\\r\\nb\\r\\nc\\r\\n' > o1; printf 'a\\r\\nB\\r\\nc\\n' > n1", "o1 n1", [K("c")], expect=["n1"]),
    mk("edge-indic", "printf 'greet = \"\340\244\250\340\244\256\340\244\270\340\245\215\340\244\244\340\245\207\" # hi\n' > o10.py; printf 'greet = \"hello\" # hi\n' > n10.py", "o10.py n10.py", [K("w")], expect=["n10.py"]),
    # The conjunct ends exactly at the edge of the old side, so a cut through it would show.
    mk("edge-indic-cut", "printf 'abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMN\340\244\270\340\245\215\340\244\244\340\245\207 tail\n' > o11.txt; printf 'x\n' > n11.txt", "o11.txt n11.txt", [K("l"), K("l"), K("w")], size=(120, 10), expect=["n11.txt"]),
    mk("edge-latin1", "printf 'caf\\351 ok\\nline2\\n' > o2; printf 'caf\\351 OK\\nline2\\n' > n2", "o2 n2", [K("y"), K("c")], expect=["n2"]),
    mk("edge-nonl", "printf 'one\\ntwo' > o3; printf 'one\\ntwo\\nthree' > n3", "o3 n3", [K("Y")], expect=["three"]),
    mk("edge-emoji", "printf 'x = \"\\360\\237\\221\\250\\342\\200\\215\\360\\237\\221\\251\\342\\200\\215\\360\\237\\221\\247 e\\314\\201 \\344\\275\\240\\345\\245\\275 \\342\\221\\240\\\"\\n' > o4.py; printf 'y = 1\\n' > n4.py", "o4.py n4.py", [K("l"), K("w")], expect=["n4.py"], known="Go turns on grapheme width mode 2027 instead of re-placing the cursor after each wide cell; the harness terminal (pyte) does not support the mode"),
    mk("edge-ctrlchars", "printf 'a\\tb\\033[31mred\\001\\n' > o5; printf 'a\\tb\\033[32mgrn\\177\\n' > n5", "o5 n5", [K("j")], expect=["n5"]),
    mk("edge-longline", "python3 -c \"print('x'*3000)\" > o6; python3 -c \"print('x'*2990+'y'*10)\" > n6", "o6 n6", [K("L"*5), K("w"), K("G")], expect=["n6"]),
    mk("edge-empty-to-text", ": > o7; printf 'new\\n' > n7", "o7 n7", [], expect=["new"]),
    mk("edge-big", "seq 1 20000 > o8; seq 1 20000 | sed 's/^1234$/X/; s/^19999$/Y/' > n8", "o8 n8", [K("n"), K("n"), K("G"), K("c")], expect=["n8"]),
    mk("edge-tabs-wide", "printf '\\t\\tint x;\\n\\t\\xe6\\xbc\\xa2\\t1\\n' > o9.c; printf '\\t\\tint y;\\n\\t\\xe6\\xbc\\xa2\\t2\\n' > n9.c", "o9.c n9.c", [K("w")], size=(60, 15), expect=["n9.c"]),
    tui("edge-git-modes", "model", cmd=["sh", "-c", "git mv src/util.rs src/utils.rs; chmod +x src/main.rs; ln -s src/api.ts link.ts; git add -A; exec {bin} --cached"], steps=[K("f"), KEY("esc"), K("]]]")], expect=["utils"]),
    # Text where Go width and grapheme libraries disagree with the Rust crates.
    mk("edge-width-vs16", "printf 'ok \\342\\235\\244\\357\\270\\217 \\342\\234\\224\\357\\270\\217 \\342\\232\\240\\357\\270\\217 end\\n' > ow0.txt; printf 's 1\\n' > nw0.txt", "ow0.txt nw0.txt", [K("w")], expect=["nw0.txt"], known="Go turns on grapheme width mode 2027 instead of re-placing the cursor after each wide cell; the harness terminal (pyte) does not support the mode"),
    mk("edge-width-keycap", "printf 'n 1\\357\\270\\217\\342\\203\\243 2\\357\\270\\217\\342\\203\\243 end\\n' > ow1.txt; printf 's 1\\n' > nw1.txt", "ow1.txt nw1.txt", [K("w")], expect=["nw1.txt"], known="Go turns on grapheme width mode 2027 instead of re-placing the cursor after each wide cell; the harness terminal (pyte) does not support the mode"),
    mk("edge-width-deva", "printf 's \\340\\244\\225\\340\\245\\215\\340\\244\\267\\340\\244\\277 \\340\\244\\250\\340\\244\\256\\340\\244\\270\\340\\245\\215\\340\\244\\244\\340\\245\\207 end\\n' > ow2.txt; printf 's 1\\n' > nw2.txt", "ow2.txt nw2.txt", [K("w")], expect=["nw2.txt"], known="Go measures character width with displaywidth (grapheme clusters), not the Rust crate unicode-width, so some scripts and symbols take other widths"),
    mk("edge-width-thai", "printf 's \\340\\270\\201\\340\\270\\263\\340\\270\\245\\340\\270\\261\\340\\270\\207 end\\n' > ow3.txt; printf 's 1\\n' > nw3.txt", "ow3.txt nw3.txt", [K("w")], expect=["nw3.txt"]),
    mk("edge-width-arabic", "printf 's \\331\\204\\330\\247 \\330\\263\\331\\204\\330\\247\\331\\205 end\\n' > ow4.txt; printf 's 1\\n' > nw4.txt", "ow4.txt nw4.txt", [K("w")], expect=["nw4.txt"]),
    mk("edge-width-symbols", "printf 's \\342\\230\\260 \\342\\230\\261 \\343\\200\\260 \\341\\236\\244 end\\n' > ow5.txt; printf 's 1\\n' > nw5.txt", "ow5.txt nw5.txt", [K("w")], expect=["nw5.txt"], known="Go measures character width with displaywidth (grapheme clusters), not the Rust crate unicode-width, so some scripts and symbols take other widths"),
    mk("edge-width-jamo", "printf 's \\341\\205\\240\\341\\205\\241x end\\n' > ow6.txt; printf 's 1\\n' > nw6.txt", "ow6.txt nw6.txt", [K("w")], expect=["nw6.txt"], known="Go measures character width with displaywidth (grapheme clusters), not the Rust crate unicode-width, so some scripts and symbols take other widths"),
]
