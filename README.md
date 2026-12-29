# ribbon

A side-by-side terminal diff viewer in the style of IntelliJ. Curved ribbons join the changed
blocks on the two sides. The two sides scroll together, so unchanged lines always sit on the
same row.

The ribbons use the Kitty graphics protocol (Kitty, Ghostty, WezTerm, Rex). Other terminals and
tmux get a half-block approximation.

This is the Go version of [ribbon-diff](https://github.com/mcesar/ribbon-diff), which is
written in Rust.

## Build

```sh
go build -o ~/.local/bin/ribbon .
```

## Use

Inside a git repository, `ribbon` takes the same arguments as `git diff`:

```sh
ribbon                                   # uncommitted changes
ribbon --cached                          # staged changes
ribbon origin/develop...HEAD             # this branch
ribbon -w --ignore-comments -- . ':!*.test.ts'
```

Other sources:

```sh
ribbon show [COMMIT]                     # one commit, like git show (default: HEAD)
ribbon stash [STASH]                     # one stash, like git stash show -p
ribbon pr [NUMBER|URL|list]              # a pull request, with the gh command
ribbon browse [PATHS...]                 # read files with no changes, with tours and notes
ribbon OLD NEW                           # two files, or two folders
git show abc123 | ribbon                 # a patch on stdin (also: ribbon FILE.patch)
git config pager.diff ribbon             # use ribbon as git's pager
```

When stdout is not a terminal, ribbon prints a plain unified diff.

`ribbon --help` lists every option. Some options that are used frequently:

- `--watch`: reload when the files change.
- `--untracked`: also show untracked files.
- `--ignore-imports`, `--ignore-comments`, `-w`: ignore changes to imports, comments, or
  whitespace.
- `--layout split|unified`: two sides or one column. Terminals under 120 columns get one column.
- `--coverage FILE`: mark the added lines that no test runs (an lcov file).

## Keys

Press `K` or `F1` in ribbon to see every key. Type to filter the list.

| Key | Action |
| --- | --- |
| `j` / `k`, `space`, `d` / `u`, `g` / `G` | scroll |
| `n` / `N`, `]` / `[` | next / previous change, file |
| `f`, `Tab` | file list |
| `:` | go to lines: `42`, `40-52`, `o42` (old side), `main.go:42` |
| `/` | search |
| `c`, `z` / `Z`, `w`, `s` | whole file, folds, wrap, layout |
| `v`, click a line number | select lines |
| `y`, `Y` | copy the selection, the change |
| `e` | open the editor at the line |
| `i`, Ctrl-click | where the name is defined |
| `R` | mark the change reviewed |
| `a`, `?`, `E` | note, question, explain (see below) |
| `S` | send the open notes to Claude |
| `P` | in `ribbon pr`: post a review |
| `Ctrl-R` | restart ribbon with a new build |
| `Esc`, `q` | clear the selection, quit |

## Notes for Claude

Select lines and press `a` to write a note for Claude, such as "use a constant here". ribbon
keeps notes in `.ribbon/notes.json` at the top of the repository. It reads the file again every
second, so replies from Claude show at once.

`ribbon skill` prints a Claude Code skill that teaches Claude the file. Install it:

```sh
mkdir -p ~/.claude/skills/ribbon-notes && ribbon skill > ~/.claude/skills/ribbon-notes/SKILL.md
```

With the skill, Claude:

- does what each note asks, then sets the note to `done` with a reply;
- adds its own notes that tell why it changed the code;
- writes code-review findings as notes. Press `F` to have Claude fix one, or `D` to dismiss it;
- writes guided tours in `.ribbon/tour.json`. `t` and `T` go through the stops.

### Claude in Rex

When ribbon runs in Rex, it finds the Claude Code pane in the same Rex
session. If there is more than one, ribbon asks which to use.

- `?` asks a question about the selected lines. ribbon pastes it into the Claude pane, and the
  answer shows under the lines.
- `E` asks for pseudo code or a diagram of the selected lines. A headless `claude` writes pseudo
  code when the `claude` command is installed. Diagrams go to the Claude pane.
- `S` sends all the open notes to the Claude pane.

A spinner shows on a note while Claude works on it. Set `RIBBON_AGENT_PANE=off` to stop ribbon
from using the Claude pane.

Claude can move your view with `rex send` to the ribbon pane: for example, `:src/main.go:40-52`
selects those lines, and `Esc` clears the selection.

## Config file

`~/.config/ribbon/config.toml` sets defaults with the long option names. The command line
overrides it.

```toml
context = 5
ignore-comments = true
layout = "split"
watch = "500ms"
exclude = ["*.test.ts", "*.spec.ts"]

[keys]            # a key = the key it acts as
"ctrl-d" = "pagedown"
```

## Tests

```sh
go test ./...
```

The `parity` folder has scenarios that compare ribbon-go with the Rust ribbon.

## License

MIT. See [LICENSE](LICENSE).
