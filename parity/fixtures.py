"""Deterministic fixture repositories for the parity harness.

build_all(base) makes every fixture under base/<name>. Commits have a fixed author, committer
and date, so the commit ids are the same on every build. apply_overlay(name, repo, home) adds
files that only some scenarios want (notes, a tour, coverage data, a config file).
"""
import json
import os
import shutil
import subprocess
import zlib
import struct

# Times for files that overlays write, so mtimes are the same in both runs.
FIXED_MTIME = 1735732800  # 2025-01-01 12:00:00 UTC

ANA = ("Ana Lima", "ana@example.com")
TESTER = ("Parity Tester", "tester@example.com")


def _env(home, author, date):
    env = {
        "PATH": os.environ.get("PARITY_GIT_PATH", "") + ":/usr/bin:/bin",
        "HOME": home,
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_AUTHOR_NAME": author[0],
        "GIT_AUTHOR_EMAIL": author[1],
        "GIT_COMMITTER_NAME": author[0],
        "GIT_COMMITTER_EMAIL": author[1],
        "GIT_AUTHOR_DATE": date,
        "GIT_COMMITTER_DATE": date,
        "TZ": "UTC",
        "LANG": "en_US.UTF-8",
    }
    return env


class Repo:
    def __init__(self, path, home):
        self.path = path
        self.home = home
        os.makedirs(path, exist_ok=True)

    def git(self, *args, author=TESTER, date="2025-03-05T10:00:00Z", stdin=None):
        result = subprocess.run(["git", *args], cwd=self.path, env=_env(self.home, author, date),
                                input=stdin, capture_output=True)
        if result.returncode != 0:
            raise RuntimeError(f"git {' '.join(args)} failed in {self.path}: {result.stderr.decode()}")
        return result.stdout.decode()

    def init(self):
        self.git("init", "-q", "-b", "main")
        for key, value in [("user.name", TESTER[0]), ("user.email", TESTER[1]), ("commit.gpgsign", "false"),
                           ("core.autocrlf", "false"), ("core.quotepath", "false"), ("advice.detachedHead", "false")]:
            self.git("config", key, value)

    def write(self, name, content):
        path = os.path.join(self.path, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        mode = "wb" if isinstance(content, bytes) else "w"
        with open(path, mode) as f:
            f.write(content)

    def remove(self, name):
        os.remove(os.path.join(self.path, name))

    def commit(self, message, author=TESTER, date="2025-03-05T10:00:00Z"):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", message, author=author, date=date)


def png_bytes(width, height, color):
    """A tiny solid PNG, for the binary file."""
    raw = b"".join(b"\x00" + bytes(color) * width for _ in range(height))
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xffffffff)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b""))


# ---------------------------------------------------------------- basic

MAIN_RS_OLD = """use std::collections::HashMap;
use std::fs;

/// Settings read from the config file.
pub struct Config {
    pub name: String,
    pub retries: u32,
    pub verbose: bool,
}

/// Read the config file at `path`.
pub fn parse_config(path: &str) -> Config {
    let text = fs::read_to_string(path).unwrap_or_default();
    let mut values = HashMap::new();
    for line in text.lines() {
        if let Some((key, value)) = line.split_once('=') {
            values.insert(key.trim().to_owned(), value.trim().to_owned());
        }
    }
    Config {
        name: values.get("name").cloned().unwrap_or_default(),
        retries: 3,
        verbose: false,
    }
}

fn greet(config: &Config) -> String {
    format!("hello {}", config.name)
}

fn total(values: &[u32]) -> u32 {
    let mut sum = 0;
    for value in values {
        sum += value;
    }
    sum
}

fn report(config: &Config) {
    // print the greeting once
    println!("{}", greet(config));
    println!("retries: {}", config.retries);
}

fn helper_one() -> u32 {
    1
}

fn helper_two() -> u32 {
    2
}

fn helper_three() -> u32 {
    3
}

fn main() {
    let config = parse_config("app.conf");
    report(&config);
    println!("{}", total(&[1, 2, 3]));
}
"""

MAIN_RS_COMMIT = """use std::collections::HashMap;
use std::fs;

/// Settings read from the config file.
pub struct Config {
    pub name: String,
    pub retries: u32,
    pub verbose: bool,
    pub timeout_ms: u64,
}

/// Read the config file at `path`.
pub fn parse_config(path: &str) -> Config {
    let text = fs::read_to_string(path).unwrap_or_default();
    let mut values = HashMap::new();
    for line in text.lines().filter(|line| !line.starts_with('#')) {
        if let Some((key, value)) = line.split_once('=') {
            values.insert(key.trim().to_owned(), value.trim().to_owned());
        }
    }
    Config {
        name: values.get("name").cloned().unwrap_or_default(),
        retries: values.get("retries").and_then(|r| r.parse().ok()).unwrap_or(3),
        verbose: values.contains_key("verbose"),
        timeout_ms: 5000,
    }
}

fn greet(config: &Config) -> String {
    format!("hello, {}!", config.name)
}

fn total(values: &[u32]) -> u32 {
    values.iter().sum()
}

fn report(config: &Config) {
    // print the greeting one time
    println!("{}", greet(config));
    println!("retries: {}", config.retries);
}

fn helper_one() -> u32 {
    1
}

fn helper_two() -> u32 {
    2
}

fn helper_three() -> u32 {
    3
}

fn main() {
    let config = parse_config("app.conf");
    report(&config);
    println!("{}", total(&[1, 2, 3]));
    println!("timeout: {}", config.timeout_ms);
}
"""

# The working tree adds one more change on top of the commit.
MAIN_RS_WORK = MAIN_RS_COMMIT.replace(
    'fn helper_two() -> u32 {\n    2\n}',
    'fn helper_two() -> u32 {\n    let two = helper_one() + helper_one();\n    two\n}',
)


def api_ts(ctx):
    call = "fetch(url, ctx)" if ctx else "fetch(url)"
    ctx_import = "import { Context } from './context';\n" if ctx else ""
    long_line = "export const LONG_MESSAGE = '" + " ".join(f"word{i:03d}" for i in range(60)) + ("' + ' and more';" if ctx else "';")
    return f"""import {{ Options }} from './options';
{ctx_import}
export interface Request {{
  url: string;
  method: string;
}}

export async function getUser(url: string, ctx?: Context) {{
  const response = await {call};
  return response.json();
}}

export async function getOrders(url: string, ctx?: Context) {{
  const response = await {call};
  return response.json();
}}

export async function getInvoices(url: string, ctx?: Context) {{
  const response = await {call};
  return response.json();
}}

export async function getPayments(url: string, ctx?: Context) {{
  const response = await {call};
  return response.json();
}}

{long_line}

export function describe(options: Options): string {{
  return `${{options.name}} (${{options.retries}})`;
}}
"""


def client_ts(ctx):
    call = "fetch(url, ctx)" if ctx else "fetch(url)"
    return f"""// Client helpers.
export async function ping(url: string, ctx?: unknown) {{
  return {call};
}}

export async function health(url: string, ctx?: unknown) {{
  return {call};
}}

export async function version(url: string, ctx?: unknown) {{
  return {call};
}}
"""


MOVED_BLOCK = '''def normalize_record(record):
    """Lowercase the keys and strip the values of one record."""
    cleaned = {}
    for key, value in record.items():
        cleaned[key.lower()] = value.strip() if isinstance(value, str) else value
    return cleaned
'''

FROM_PY_OLD = f'''import json


def load(path):
    with open(path) as f:
        return json.load(f)


{MOVED_BLOCK}

def save(path, data):
    with open(path, "w") as f:
        json.dump(data, f)
'''

FROM_PY_NEW = '''import json


def load(path):
    with open(path) as f:
        return json.load(f)


def save(path, data):
    with open(path, "w") as f:
        json.dump(data, f)
'''

TO_PY_OLD = '''from records import load


def run(path):
    return [r for r in load(path)]
'''

TO_PY_NEW = f'''from records import load


{MOVED_BLOCK}

def run(path):
    return [normalize_record(r) for r in load(path)]
'''

IMPORTS_OLD = """import { a } from './a';
import { b } from './b';

export function combine() {
  return a() + b();
}
"""

IMPORTS_NEW = """import { a } from './a';
import { b } from './b';
import { c } from './c';

export function combine() {
  return a() + b();
}
"""

WIDE_OLD = """Greeting list
日本語のテキスト: こんにちは世界
中文: 你好，世界
emoji: 🎉 party 🎉
plain ascii line
한국어: 안녕하세요
"""

WIDE_NEW = """Greeting list
日本語のテキスト: こんばんは世界
中文: 你好，朋友们
emoji: 🎉 party 🎊 time
plain ascii line
한국어: 안녕하세요
"""

UTIL_OLD = """/// Small helpers.
pub fn clamp(value: i32, low: i32, high: i32) -> i32 {
    if value < low {
        low
    } else if value > high {
        high
    } else {
        value
    }
}

pub fn double(value: i32) -> i32 {
    value * 2
}
"""

UTIL_NEW = UTIL_OLD.replace("value * 2", "value.saturating_mul(2)")

LEGACY_RS = """// Old code, removed in the change.
pub fn legacy_sum(a: i32, b: i32) -> i32 {
    a + b
}

pub fn legacy_name() -> &'static str {
    "legacy"
}
"""

FEATURE_RS = """/// A new feature flag store.
pub struct Flags {
    enabled: Vec<String>,
}

impl Flags {
    pub fn new() -> Self {
        Flags { enabled: Vec::new() }
    }

    pub fn enable(&mut self, name: &str) {
        self.enabled.push(name.to_owned());
    }

    pub fn is_enabled(&self, name: &str) -> bool {
        self.enabled.iter().any(|n| n == name)
    }
}
"""

COMMENTS_OLD = """def area(width, height):
    # compute the area
    return width * height


def perimeter(width, height):
    return 2 * (width + height)
"""

COMMENTS_NEW = """def area(width, height):
    # compute the area of the rectangle
    return width * height


def perimeter(width, height):
    return 2 * (width + height)
"""

SPACES_OLD = """def scale(values, factor):
    return [v * factor for v in values]


def shift(values, offset):
    return [v + offset for v in values]
"""

SPACES_NEW = """def scale(values, factor):
    return [v  *  factor for v in values]


def shift(values, offset):
    return [v + offset for v in values]
"""

DOC_MD = """# Notes

Some documentation that only moves to a new name.

- one
- two
"""

README_OLD = "# Demo\n\nA demo project for the parity tests.\n"


def build_basic(path, home):
    repo = Repo(path, home)
    repo.init()
    repo.write(".gitignore", "coverage/\n")
    repo.write("README.md", README_OLD)
    repo.write("src/main.rs", MAIN_RS_OLD)
    repo.write("src/api.ts", api_ts(False))
    repo.write("src/client.ts", client_ts(False))
    repo.write("src/records.py", FROM_PY_OLD)
    repo.write("src/runner.py", TO_PY_OLD)
    repo.write("src/imports_only.ts", IMPORTS_OLD)
    repo.write("src/wide.txt", WIDE_OLD)
    repo.write("src/renamed_util.rs", UTIL_OLD)
    repo.write("src/legacy.rs", LEGACY_RS)
    repo.write("src/comments.py", COMMENTS_OLD)
    repo.write("src/spaces.py", SPACES_OLD)
    repo.write("docs/old_name.md", DOC_MD)
    repo.write("assets/logo.png", png_bytes(4, 4, (200, 30, 30)))
    repo.commit("Start the demo project", author=ANA, date="2025-03-01T09:00:00Z")

    repo.write("src/main.rs", MAIN_RS_COMMIT)
    repo.write("src/api.ts", api_ts(True))
    repo.write("src/client.ts", client_ts(True))
    repo.write("src/records.py", FROM_PY_NEW)
    repo.write("src/runner.py", TO_PY_NEW)
    repo.write("src/imports_only.ts", IMPORTS_NEW)
    repo.write("src/wide.txt", WIDE_NEW)
    repo.remove("src/renamed_util.rs")
    repo.write("src/util.rs", UTIL_NEW)
    repo.remove("src/legacy.rs")
    repo.write("src/feature.rs", FEATURE_RS)
    repo.write("src/comments.py", COMMENTS_NEW)
    repo.write("src/spaces.py", SPACES_NEW)
    repo.remove("docs/old_name.md")
    repo.write("docs/new_name.md", DOC_MD)
    repo.write("assets/logo.png", png_bytes(4, 4, (30, 200, 30)))
    repo.commit("Add timeouts, retries, and context to requests")

    # A stash, made before the working-tree changes.
    repo.write("README.md", README_OLD + "\nStashed line.\n")
    repo.git("stash", "-q", date="2025-03-06T10:00:00Z")

    # Staged: one more line in feature.rs. Unstaged: helper_two in main.rs.
    repo.write("src/feature.rs", FEATURE_RS + "\n// Staged comment.\n")
    repo.git("add", "src/feature.rs")
    repo.write("src/main.rs", MAIN_RS_WORK)
    repo.write("src/untracked.rs", "pub fn untracked() -> u8 {\n    7\n}\n")
    # A patch file at the top, for `ribbon fix.patch`.
    patch = repo.git("show", "--format=", "HEAD", "--", "src/util.rs")
    repo.write("../basic-util.patch", patch)
    return repo


# ---------------------------------------------------------------- many


def build_many(path, home):
    repo = Repo(path, home)
    repo.init()
    names = [f"pkg/{group}/file_{i:02d}.go" for group in ("alpha", "beta", "gamma") for i in range(15)]
    for i, name in enumerate(names):
        repo.write(name, f"package {name.split('/')[1]}\n\n// Value {i}.\nfunc Value{i}() int {{\n\treturn {i}\n}}\n")
    repo.commit("Add many files", date="2025-02-01T09:00:00Z")
    for i, name in enumerate(names):
        repo.write(name, f"package {name.split('/')[1]}\n\n// Value {i}, doubled.\nfunc Value{i}() int {{\n\treturn {i} * 2\n}}\n")
    return repo


# ---------------------------------------------------------------- big


def big_text(changed):
    lines = []
    for i in range(1, 401):
        if changed and i in (20, 21):
            lines.append(f"    let value_{i} = compute({i}, \"changed\");")
        elif changed and i == 200:
            lines.append(f"    let value_{i} = compute_fast({i});")
        elif changed and i == 380:
            continue
        elif i % 50 == 0:
            lines.append(f"fn section_{i // 50}() {{")
        else:
            lines.append(f"    let value_{i} = compute({i});")
    if changed:
        lines.insert(300, "    // A long line that needs wrapping: " + "lorem ipsum dolor sit amet " * 8)
    return "\n".join(lines) + "\n"


def build_big(path, home):
    repo = Repo(path, home)
    repo.init()
    repo.write("src/big.rs", big_text(False))
    repo.write("src/second.rs", "fn second() {\n    let x = 1;\n}\n")
    repo.commit("Add the big file", date="2025-02-01T09:00:00Z")
    repo.write("src/big.rs", big_text(True))
    repo.write("src/second.rs", "fn second() {\n    let x = 2;\n}\n")
    return repo


# ---------------------------------------------------------------- pr


def build_pr(path, home):
    repo = Repo(path, home)
    repo.init()
    repo.write("upload.py", "def upload(data):\n    send(data)\n    return True\n")
    repo.write("config.py", "TIMEOUT = 10\nRETRIES = 0\n")
    repo.commit("Start", date="2025-02-01T09:00:00Z")
    base = repo.git("rev-parse", "HEAD").strip()
    repo.git("checkout", "-q", "-b", "feature/retry")
    repo.write("upload.py", "def upload(data):\n    for attempt in range(RETRIES + 1):\n        if send(data):\n            return True\n    return False\n")
    repo.write("config.py", "TIMEOUT = 10\nRETRIES = 3\n")
    repo.commit("Retry uploads", date="2025-02-02T09:00:00Z")
    head = repo.git("rev-parse", "HEAD").strip()
    gh = {
        "pr": {"number": 7, "title": "Retry uploads", "url": "https://github.com/acme/widgets/pull/7",
               "baseRefOid": base, "headRefOid": head, "baseRefName": "main"},
        "list": [
            {"number": 7, "title": "Retry uploads", "author": {"login": "ana"}, "headRefName": "feature/retry", "isDraft": False},
            {"number": 9, "title": "Draft docs", "author": {"login": "bo"}, "headRefName": "docs", "isDraft": True},
        ],
        "checks": [{"name": "lint", "bucket": "fail"}, {"name": "test", "bucket": "pass"}, {"name": "build", "bucket": "pass"}],
    }
    with open(os.path.join(os.path.dirname(path), "pr-gh.json"), "w") as f:
        json.dump(gh, f, indent=2)
    return repo


# ---------------------------------------------------------------- empty and plain


def build_empty(path, home):
    repo = Repo(path, home)
    repo.init()
    repo.write("a.txt", "nothing changes\n")
    repo.commit("Only commit", date="2025-02-01T09:00:00Z")
    return repo


def build_plain(path, home):
    os.makedirs(path, exist_ok=True)
    def write(name, text):
        full = os.path.join(path, name)
        os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "w") as f:
            f.write(text)
    write("old.txt", "alpha\nbeta\ngamma\ndelta\n")
    write("new.txt", "alpha\nbeta two\ngamma\ndelta\nepsilon\n")
    write("same.txt", "alpha\nbeta\ngamma\ndelta\n")
    write("olddir/a.py", "x = 1\ny = 2\n")
    write("olddir/gone.py", "print('bye')\n")
    write("olddir/sub/c.py", "def c():\n    return 3\n")
    write("newdir/a.py", "x = 1\ny = 3\n")
    write("newdir/added.py", "print('hi')\n")
    write("newdir/sub/c.py", "def c():\n    return 4\n")
    write("fix.patch", """diff --git a/hello.c b/hello.c
--- a/hello.c
+++ b/hello.c
@@ -1,5 +1,6 @@
 #include <stdio.h>
 int main(void) {
-    printf("hello\\n");
+    printf("hello, world\\n");
+    fflush(stdout);
     return 0;
 }
""")
    write("notadiff.txt", "just some text\nthat is not a diff\n")


def build_all(base):
    """Build every fixture under base. Returns {name: path}."""
    home = os.path.join(base, "_home")
    os.makedirs(home, exist_ok=True)
    out = {}
    for name, builder in [("basic", build_basic), ("many", build_many), ("big", build_big), ("pr", build_pr),
                          ("empty", build_empty), ("plain", build_plain)]:
        path = os.path.join(base, name, "repo")
        if os.path.exists(os.path.join(base, name)):
            shutil.rmtree(os.path.join(base, name))
        builder(path, home)
        out[name] = path
    return out


# ---------------------------------------------------------------- overlays


def _write_fixed(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(text)
    os.utime(path, (FIXED_MTIME, FIXED_MTIME))


def _main_line(text, needle):
    for number, line in enumerate(text.splitlines(), 1):
        if needle in line:
            return number, line
    raise KeyError(needle)


def notes_json():
    """Notes of every kind on the basic fixture."""
    n_total, total_line = _main_line(MAIN_RS_WORK, "values.iter().sum()")
    n_two, two_line = _main_line(MAIN_RS_WORK, "let two = helper_one()")
    n_greet, greet_line = _main_line(MAIN_RS_WORK, 'format!("hello, {}!"')
    n_timeout, timeout_line = _main_line(MAIN_RS_WORK, "timeout_ms: 5000,")
    n_retries, retries_line = _main_line(MAIN_RS_WORK, "retries: values.get")
    o_sum, o_sum_line = _main_line(MAIN_RS_OLD, "sum += value;")
    return {
        "version": 1,
        "files": [
            {"path": "src/main.rs", "annotations": [
                {"id": "n1000000000001", "newRange": [n_total, n_total], "anchor": total_line,
                 "summary": "Keep the loop: the sum can overflow.", "author": "you", "status": "open"},
                {"id": "n1000000000002", "newRange": [n_greet, n_greet], "anchor": greet_line,
                 "summary": "Why the comma?", "author": "you", "status": "done",
                 "reply": "The style guide asks for it in greetings."},
                {"id": "c1", "newRange": [n_timeout, n_timeout], "anchor": timeout_line,
                 "summary": "Adds a default timeout.", "rationale": "Requests hung forever without one.", "author": "claude"},
                {"id": "f1", "newRange": [n_retries, n_retries], "anchor": retries_line,
                 "summary": "A bad retries value is ignored silently.", "rationale": "retries=abc gives 3 with no warning.",
                 "author": "review", "status": "new"},
                {"id": "f2", "newRange": [n_two, n_two], "anchor": two_line,
                 "summary": "helper_one is called twice.", "rationale": "Call it once.", "author": "review", "status": "new"},
                {"id": "q1", "newRange": [n_two, n_two], "anchor": two_line,
                 "summary": "What does two mean here?", "author": "you", "status": "open", "kind": "question"},
                {"id": "n1000000000003", "oldRange": [o_sum, o_sum], "anchor": o_sum_line,
                 "summary": "Old side note on the loop.", "author": "you", "status": "open"},
            ]},
            {"path": "src/util.rs", "annotations": [
                {"id": "f3", "newRange": [13, 13], "summary": "saturating_mul hides overflow.", "author": "review", "status": "open"},
            ]},
        ],
    }


def question_only_json():
    n_two, two_line = _main_line(MAIN_RS_WORK, "let two = helper_one()")
    return {"version": 1, "files": [{"path": "src/main.rs", "annotations": [
        {"id": "q1", "newRange": [n_two, n_two], "anchor": two_line, "summary": "What does two mean here?",
         "author": "you", "status": "open", "kind": "question"},
        {"id": "n1000000000009", "newRange": [n_two, n_two], "anchor": two_line, "summary": "Rename two.",
         "author": "you", "status": "open"}]}]}


def tour_json():
    n_struct, _ = _main_line(MAIN_RS_WORK, "pub timeout_ms: u64,")
    n_parse, _ = _main_line(MAIN_RS_WORK, "for line in text.lines().filter")
    return {"version": 1, "title": "How timeouts arrive", "stops": [
        {"path": "src/main.rs", "newRange": [n_struct, n_struct], "text": "Start here: the config gets a timeout."},
        {"path": "src/main.rs", "newRange": [n_parse, n_parse + 3], "text": "Comment lines are skipped now."},
        {"path": "src/api.ts", "newRange": [9, 11], "text": "Each request passes the context on."},
        {"path": "src/legacy.rs", "oldRange": [2, 4], "text": "This helper is gone."},
    ]}


def lcov_text():
    lines = MAIN_RS_WORK.splitlines()
    records = ["TN:", "SF:src/main.rs"]
    for number, line in enumerate(lines, 1):
        if not line.strip() or line.strip() in ("}", "{"):
            continue
        hit = 0 if ("timeout" in line or "helper_one() + helper_one()" in line or "values.iter().sum()" in line) else 1
        records.append(f"DA:{number},{hit}")
    records.append("end_of_record")
    records += ["SF:src/feature.rs", "DA:7,0", "DA:8,0", "DA:11,1", "end_of_record"]
    return "\n".join(records) + "\n"


CONFIGS = {
    "config_keys": """context = 1
layout = "split"
scroll-off = 4

[keys]
"ctrl-d" = "pagedown"
"ctrl-u" = "pageup"
"alt-n" = "]"
"9" = "G"
""",
    "config_exclude": 'exclude = ["*.py", "docs"]\nwrap = true\n',
    "config_unknown": 'colour = "blue"\n',
    "config_bad_toml": 'context = = 3\n',
    "config_bad_key": '[keys]\n"ctrl-shift-zz" = "j"\n',
    "config_bad_type": 'context = "five"\n',
    "config_bad_layout": 'layout = "diagonal"\n',
    "config_moved_off": 'moved = false\nignore-comments = true\nrecent-days = 0\n',
    "config_listen": 'listen = true\n',
}


def apply_overlay(name, repo, home, work):
    """Add the files of one overlay. `work` holds files outside the repository."""
    if name == "notes":
        _write_fixed(os.path.join(repo, ".ribbon/notes.json"), json.dumps(notes_json(), indent=2) + "\n")
        _write_fixed(os.path.join(repo, ".ribbon/.gitignore"), "*\n")
    elif name == "question":
        _write_fixed(os.path.join(repo, ".ribbon/notes.json"), json.dumps(question_only_json(), indent=2) + "\n")
        _write_fixed(os.path.join(repo, ".ribbon/.gitignore"), "*\n")
    elif name == "bad_notes":
        _write_fixed(os.path.join(repo, ".ribbon/notes.json"), "{ not json\n")
    elif name == "tour":
        _write_fixed(os.path.join(repo, ".ribbon/tour.json"), json.dumps(tour_json(), indent=2) + "\n")
        _write_fixed(os.path.join(repo, ".ribbon/.gitignore"), "*\n")
    elif name == "coverage":
        _write_fixed(os.path.join(repo, "coverage/lcov.info"), lcov_text())
    elif name == "agent_context":
        _write_fixed(os.path.join(work, "agent.json"), json.dumps({"version": 1, "files": [
            {"path": "src/util.rs", "annotations": [
                {"newRange": [13, 13], "summary": "Agent says: saturating on purpose.", "rationale": "Inputs come from users.", "author": "other-agent"}]}]}, indent=2) + "\n")
    elif name in CONFIGS:
        _write_fixed(os.path.join(home, ".config/ribbon/config.toml"), CONFIGS[name])
    else:
        raise KeyError(f"unknown overlay {name}")


if __name__ == "__main__":
    import sys
    if len(sys.argv) != 2:
        sys.exit("usage: fixtures.py FOLDER   (builds every fixture repository under FOLDER)")
    import shutil as _shutil
    os.environ.setdefault("PARITY_GIT_PATH", os.path.dirname(_shutil.which("git")))
    for name, path in build_all(os.path.abspath(sys.argv[1])).items():
        print(f"{name:8s} {path}")
