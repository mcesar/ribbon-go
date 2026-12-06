// Command ribbon is a side-by-side terminal diff viewer with IntelliJ-style ribbons.
//
// Usage:
//
//	ribbon [options] [git diff arguments]     git mode: like `git diff`
//	ribbon [options] OLD NEW                  compare two files or two folders
//	git difftool (cmd = ribbon "$LOCAL" "$REMOTE" --name "$MERGED")
//	GIT_EXTERNAL_DIFF=ribbon git --no-pager diff
//
// When stdout is not a terminal (a pager, a pipe), ribbon prints a unified diff instead.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/dsnet/try"
	"github.com/jessevdk/go-flags"
	"github.com/samber/lo/it"
	"golang.org/x/term"

	"ribbon/internal/config"
	"ribbon/internal/coverage"
	"ribbon/internal/edits"
	"ribbon/internal/git"
	"ribbon/internal/github"
	"ribbon/internal/highlight"
	"ribbon/internal/imports"
	"ribbon/internal/listen"
	"ribbon/internal/model"
	"ribbon/internal/notes"
	"ribbon/internal/patch"
	"ribbon/internal/ui"
)

// skill holds instructions for Claude to act on notes: `ribbon skill`.
//
//go:embed skills/ribbon-notes/SKILL.md
var skill string

// version is the ribbon version.
const version = "0.1.0"

const help = "ribbon - side-by-side diff with IntelliJ-style ribbons (Kitty graphics)\n" +
	"\n" +
	"USAGE:\n" +
	"    ribbon [OPTIONS] [GIT-DIFF-ARGS...]   changes from git, like `git diff` (the default)\n" +
	"    ribbon [OPTIONS] OLD NEW              two files, or two folders (git difftool --dir-diff)\n" +
	"    ribbon show [COMMIT] [-- PATHS]       one commit, like `git show` (default: HEAD)\n" +
	"    ribbon stash [STASH] [-- PATHS]       one stash, like `git stash show -p`\n" +
	"    ribbon browse [PATHS...]              read files with no changes, with tours and notes\n" +
	"                                          (paths are git pathspecs; default: all tracked files)\n" +
	"    ribbon pr [NUMBER|URL|list] [-- PATHS]\n" +
	"                                          a pull request, with `gh`: this branch's, or else\n" +
	"                                          pick one of the open ones (`list` always picks)\n" +
	"    ribbon FILE.patch | ribbon -          a patch file, or a patch on stdin:\n" +
	"                                          git show | ribbon, or as git's pager:\n" +
	"                                          git config pager.diff ribbon\n" +
	"    ribbon PATH OLD-FILE OLD-HEX OLD-MODE NEW-FILE NEW-HEX NEW-MODE [NEW-PATH INFO]\n" +
	"                                          (as GIT_EXTERNAL_DIFF)\n" +
	"    ribbon send COMMAND ...               control a ribbon started with --listen (below)\n" +
	"    ribbon wait [--notes] [--timeout S]   wait for a question asked with ? or an explain\n" +
	"                                          request made with E (for Claude, in the\n" +
	"                                          background), print it, and exit\n" +
	"    ribbon view FILE                      show the file of an explain request: a PNG as an\n" +
	"                                          image, other files with colors in less\n" +
	"\n" +
	"    Git mode passes everything it does not know to `git diff`: commits and ranges,\n" +
	"    --cached, and pathspecs after --. For example:\n" +
	"        ribbon\n" +
	"        ribbon origin/develop...HEAD\n" +
	"        ribbon -w --ignore-comments -- . ':!*.test.ts'\n" +
	"\n" +
	"OPTIONS:\n" +
	"    -w, --ignore-all-space      compare lines without their whitespace\n" +
	"    --ignore-comments           compare lines without their comments; changes to comments or\n" +
	"                                blank lines alone are not highlighted or counted\n" +
	"    --untracked                 also show untracked files (not ignored) as new files, when\n" +
	"                                comparing with the working tree\n" +
	"    --ignore-imports            compare lines without import statements; changes to imports\n" +
	"                                alone are not highlighted or counted\n" +
	"    --watch[=INTERVAL]          reload when the files change (git and two-path modes); checks\n" +
	"                                every second, or every INTERVAL such as 500ms or 2s\n" +
	"    --agent-context FILE        show notes from an agent beside the diff (Hunk's format)\n" +
	"    --listen[=SOCKET]           take commands from `ribbon send` on a local socket\n" +
	"                                (default: .ribbon/ribbon.sock at the top of the repository)\n" +
	"    --layout auto|split|unified two sides, or one column with removed lines above added ones;\n" +
	"                                auto (the default) is unified in terminals under 120 columns\n" +
	"    --wrap                      wrap long lines (the w key switches it)\n" +
	"    --no-moved                  do not show moved code in its own color\n" +
	"    --exclude GLOB              leave out the files that match: *.test.ts, package-lock.json,\n" +
	"                                a folder name (again for more; --no-exclude drops them all,\n" +
	"                                with the ones in the config file)\n" +
	"    --recent-days N             label removed code younger than N days (default: 30; 0: never)\n" +
	"    --coverage FILE             an lcov file: mark added lines no test runs (default:\n" +
	"                                coverage/lcov.info or lcov.info at the top, when there)\n" +
	"    --scroll-off N              rows kept above a change, match, or note the view jumps to,\n" +
	"                                and around the keyboard selection (default: 3)\n" +
	"    -U, --context N             unchanged lines shown around each change (default: 3)\n" +
	"    --theme NAME                terminal (default: the terminal's own colors), or a chroma style\n" +
	"    --graphics auto|kitty|blocks\n" +
	"                                how to draw ribbons (default: auto)\n" +
	"    --name PATH                 name to show and to pick syntax by (two-file mode)\n" +
	"    -h, --help                  show this help\n" +
	"    -V, --version               show the version\n" +
	"\n" +
	"KEYS:\n" +
	"    j/k, arrows, wheel  scroll        space/S-space  page        d/u  half page\n" +
	"    h/l, H/L, 0         scroll sideways\n" +
	"    n/N                 next/prev change         ]/[      next/prev file\n" +
	"    f, Tab              file list (type to filter, arrows move, Enter opens)\n" +
	"    c                   whole file / changes only\n" +
	"    s                   split / unified layout   v        select lines: j/k extend, o other end,\n" +
	"                                                          J/K move the selection\n" +
	"    m                   on moved code (purple), select where it went or came from\n" +
	"    r                   on a repeated edit (n skips its repeats), list every place it is made\n" +
	"    :42, :40-52, :o42   select lines of this file (o: old side); :PATH:42 another file\n" +
	"    click a line number select that line (drag or Shift-click for more), then as with v\n" +
	"    z, click a fold     show the hidden lines    Z        fold them again\n" +
	"    w                   wrap long lines\n" +
	"    g/G                 top/end                  q        quit\n" +
	"    < / >               old side / new side alone (again: both)\n" +
	"    /                   search (then n/N)        drag, y  select and copy\n" +
	"    e                   open in $EDITOR at the selected or first changed line\n" +
	"    i, Ctrl/Alt-click   where the clicked (or selected) name is defined (n/N other places,\n" +
	"                        Enter go there, e edit)\n" +
	"    y (no selection)    copy: p path, a absolute path, f file name, l path:line, c change\n" +
	"    Y                   copy the change as a patch (one side alone: its lines)\n" +
	"    a                   add a note for Claude on the selected or first changed line, in a box:\n" +
	"                        Enter saves, Shift-Enter (or Alt-Enter, Ctrl-J) starts a new line\n" +
	"    P                   (ribbon pr) review: comment, approve, or request changes, with the\n" +
	"                        open notes as comments; Ctrl-P while typing a note posts it at once\n" +
	"    ?                   ask the Claude session that wrote the code about the selected lines\n" +
	"    t / T               next / previous stop of a guided tour (.ribbon/tour.json)\n" +
	"    R                   mark the change reviewed (all places of a repeated edit); n skips it\n" +
	"    B                   who wrote the lines the change removes\n" +
	"    U                   next changed lines no test ran (with a coverage file)\n" +
	"    } / {               next/prev note          A        all notes      x  delete note\n" +
	"    F / D               on a review finding: fix it (Claude does) / dismiss it; then the next\n" +
	"\n" +
	"CONFIG:\n" +
	"    ~/.config/ribbon/config.toml sets defaults with the long option names, such as\n" +
	"    context = 5, ignore-comments = true, layout = \"split\", watch = \"500ms\",\n" +
	"    exclude = [\"*.test.ts\", \"*.spec.ts\"]. A [keys] table\n" +
	"    makes one key act as another: \"ctrl-d\" = \"pagedown\". The command line wins over the file.\n" +
	"\n" +
	"SEND (to a ribbon started with --listen; lines are 1-based, --old means the old version):\n" +
	"    ribbon send navigate PATH[:LINE]          scroll to a file or a line\n" +
	"    ribbon send highlight PATH:FIRST[-LAST]   mark lines and scroll to them\n" +
	"    ribbon send clear                         remove the mark\n" +
	"    ribbon send reload                        read the files and notes again\n" +
	"    ribbon send note PATH:FIRST[-LAST] TEXT [--rationale TEXT] [--author NAME]\n" +
	"                                              add a note (author: claude)\n" +
	"    ribbon send finding PATH:FIRST[-LAST] TEXT [--rationale TEXT]\n" +
	"                                              add a code-review finding to fix or dismiss\n" +
	"    ribbon send status                        where the view is, as JSON\n" +
	"    ribbon send 'JSON'                        one request as JSON\n" +
	"    Options: --old, --socket PATH. With no ribbon listening, note and finding write\n" +
	"    .ribbon/notes.json directly.\n" +
	"\n" +
	"NOTES:\n" +
	"    Notes are kept in .ribbon/notes.json at the top of the repository, and show again when\n" +
	"    the file changes. `ribbon skill` prints instructions that teach Claude to act on them.\n"

// Options are the settings from the config file and the command line.
type Options struct {
	settings
	positional []string
	// patch is a patch to show instead of asking git (from stdin, a .patch file, or as a pager).
	patch *string
	// browse is `ribbon browse`: positional holds only its pathspecs.
	browse bool
	// pullRequest is the pull request shown (`ribbon pr`).
	pullRequest *github.PullRequest
	// Read from the settings: the watch interval, the graphics (nil for auto), the layout,
	// and the [keys] remaps as a key and the key it acts as.
	watch    *time.Duration
	graphics *ui.Graphics
	layout   ui.LayoutMode
	keys     [][2]uv.Key
}

// settings are set by the config file, by their toml names, then by the command line. The
// command line's other arguments, in order, are for git.
type settings struct {
	IgnoreWhitespace bool   `toml:"ignore-all-space" short:"w" long:"ignore-all-space"`
	IgnoreComments   bool   `toml:"ignore-comments" long:"ignore-comments"`
	IgnoreImports    bool   `toml:"ignore-imports" long:"ignore-imports"`
	Untracked        bool   `toml:"untracked" long:"untracked"`
	Wrap             bool   `toml:"wrap" long:"wrap"`
	Theme            string `toml:"theme" long:"theme"`
	Graphics         string `toml:"graphics" long:"graphics"`
	Layout           string `toml:"layout" long:"layout"`
	Context          int    `toml:"context" short:"U" long:"context"`
	ScrollOff        int    `toml:"scroll-off" long:"scroll-off"`
	// Moved shows moved code in its own color.
	Moved   bool `toml:"moved"`
	NoMoved bool `toml:"-" long:"no-moved"`
	// RecentDays: removed code younger than this many days gets a label.
	RecentDays int `toml:"recent-days" long:"recent-days"`
	// Coverage is an lcov file, to mark added lines that no test runs; "" to look for one.
	Coverage string `toml:"coverage" long:"coverage"`
	// Exclude holds paths to leave out, as `exclude` patterns (see `config.Excluded`): the
	// file's, which --no-exclude drops, then the command line's.
	Exclude     []string `toml:"exclude"`
	MoreExclude []string `toml:"-" long:"exclude"`
	NoExclude   bool     `toml:"-" long:"no-exclude"`
	// Watch reloads on changes, at an interval.
	Watch onOrValue `toml:"watch" long:"watch" optional:"yes" optional-value:"1s"`
	// Listen is the socket to take commands on; an empty path means the default one.
	Listen       onOrValue `toml:"listen" long:"listen" optional:"yes" optional-value:""`
	Keys         keyTable  `toml:"keys"`
	Name         *string   `toml:"-" long:"name"`
	AgentContext *string   `toml:"-" long:"agent-context"`
	Help         bool      `toml:"-" short:"h" long:"help"`
	Version      bool      `toml:"-" short:"V" long:"version"`
}

// onOrValue is a setting that is true, false or a value in the config file, and a flag with
// an optional value on the command line. It holds the value ("" for true), or nothing when off.
type onOrValue []string

func (o *onOrValue) UnmarshalFlag(value string) error {
	*o = onOrValue{value}
	return nil
}

func (o *onOrValue) UnmarshalTOML(value any) error {
	switch v := value.(type) {
	case bool:
		*o = nil
		if v {
			*o = onOrValue{""}
		}
	case string:
		*o = onOrValue{v}
	default:
		return errors.New("must be true, false or a string")
	}
	return nil
}

// keyTable is the [keys] table: a key name, and the name of the key it acts as.
type keyTable map[string]string

func (k *keyTable) UnmarshalTOML(value any) error {
	table, ok := value.(map[string]any)
	*k = keyTable{}
	for from, to := range table {
		if (*k)[from], ok = to.(string); !ok {
			break
		}
	}
	if !ok {
		return errors.New(`keys must be a table of key names, like [keys] "ctrl-d" = "pagedown"`)
	}
	return nil
}

// clone returns a copy of the options that shares no slices with them.
func (o *Options) clone() *Options {
	c := *o
	c.positional = slices.Clone(o.positional)
	c.keys = slices.Clone(o.keys)
	c.Exclude = slices.Clone(o.Exclude)
	return &c
}

// read reads the settings that need parsing. Errors name the flag when flag is true.
func (o *Options) read(flag bool) (err error) {
	named := func(name string, err error) error {
		if err != nil && flag {
			return fmt.Errorf("--%s: %w", name, err)
		}
		return err
	}
	for _, n := range []struct {
		name  string
		value int
	}{{"context", o.Context}, {"scroll-off", o.ScrollOff}, {"recent-days", o.RecentDays}} {
		if n.value < 0 {
			return named(n.name, errors.New(n.name+" must be a number"))
		}
	}
	if o.graphics, err = parseGraphics(o.Graphics); err != nil {
		return named("graphics", err)
	}
	if o.layout, err = parseLayout(o.Layout); err != nil {
		return named("layout", err)
	}
	o.watch = nil
	if len(o.Watch) > 0 {
		d, err := parseInterval(cmp.Or(o.Watch[0], "1s"))
		if err != nil {
			return err
		}
		o.watch = &d
	}
	o.keys = nil
	for _, from := range slices.Sorted(maps.Keys(o.Keys)) {
		fromKey, err := config.ParseKey(from)
		if err != nil {
			return err
		}
		toKey, err := config.ParseKey(o.Keys[from])
		if err != nil {
			return err
		}
		o.keys = append(o.keys, [2]uv.Key{fromKey, toKey})
	}
	return nil
}

func parseLayout(text string) (ui.LayoutMode, error) {
	switch text {
	case "auto":
		return ui.Auto, nil
	case "split":
		return ui.Split, nil
	case "unified":
		return ui.Unified, nil
	}
	return 0, fmt.Errorf("layout must be auto, split, or unified, not %s", strconv.Quote(text))
}

func parseGraphics(text string) (*ui.Graphics, error) {
	switch text {
	case "kitty":
		return new(ui.Kitty), nil
	case "blocks":
		return new(ui.Blocks), nil
	case "auto":
		return nil, nil
	}
	return nil, fmt.Errorf("graphics must be auto, kitty, or blocks, not %s", strconv.Quote(text))
}

// parseCount reads a non-negative decimal count that fits in an int.
func parseCount(text string) (int, error) {
	n, err := strconv.ParseUint(text, 10, 63)
	return int(n), err
}

// parseArgs reads the config file and the command line. Nil options mean that the help or
// the version was printed.
func parseArgs() (_ *Options, err error) {
	defer try.Handle(&err)
	options := new(Options)
	options.settings = settings{
		Theme: highlight.DefaultTheme, Graphics: "auto", Layout: "auto",
		Context: 3, ScrollOff: 3, Moved: true, RecentDays: 30,
	}
	path := try.E1(config.Load(&options.settings))
	if err := options.read(false); err != nil {
		return nil, fmt.Errorf("in %s: %w", path, err)
	}
	// Arguments after "--" go to git as they are; go-flags would read them and drop the "--".
	args, rest := os.Args[1:], []string(nil)
	if i := slices.Index(args, "--"); i >= 0 {
		args, rest = args[:i], args[i:]
	}
	options.positional = append(try.E1(flags.NewParser(&options.settings, flags.IgnoreUnknown).ParseArgs(args)), rest...)
	switch {
	case options.Help:
		fmt.Print(help)
		return nil, nil
	case options.Version:
		fmt.Printf("ribbon %s\n", version)
		return nil, nil
	}
	if options.NoExclude {
		options.Exclude = nil
	}
	options.Exclude = append(options.Exclude, options.MoreExclude...)
	options.Moved = options.Moved && !options.NoMoved
	return options, options.read(true)
}

// parseInterval reads a Go duration such as `500ms` or `2s`, or a number of seconds. Intervals
// under 50ms become 50ms.
func parseInterval(text string) (time.Duration, error) {
	bad := fmt.Errorf("--watch needs an interval like 500ms or 2s, not %s", strconv.Quote(text))
	d, err := time.ParseDuration(text)
	if err != nil {
		seconds, err := strconv.ParseFloat(text, 64)
		if err != nil || !(seconds > 0) {
			return 0, bad
		}
		d = math.MaxInt64
		if seconds < math.MaxInt64/float64(time.Second) {
			d = time.Duration(seconds * float64(time.Second))
		}
	}
	if d <= 0 {
		return 0, bad
	}
	return max(d, 50*time.Millisecond), nil
}

// autoGraphics is auto mode: nil lets the viewer ask the terminal. Inside tmux the graphics
// do not reach the outer terminal, so it is blocks.
func autoGraphics() *ui.Graphics {
	if os.Getenv("TMUX") != "" {
		return new(ui.Blocks)
	}
	return nil
}

// kittyHint is true when the environment names a terminal known to show Kitty graphics.
func kittyHint() bool {
	v := func(name string) string { return strings.ToLower(os.Getenv(name)) }
	term := v("TERM")
	program := v("TERM_PROGRAM")
	return v("KITTY_WINDOW_ID") != "" ||
		strings.Contains(term, "kitty") ||
		strings.Contains(term, "ghostty") ||
		program == "ghostty" ||
		program == "wezterm"
}

func read(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", "cannot read "+path, err)
	}
	return data, nil
}

func isBinary(data []byte) bool {
	return slices.Contains(data[:min(len(data), 8000)], 0)
}

// sigpipe takes SIGPIPE, so a write to a closed pipe fails with EPIPE instead of ending the
// program.
var sigpipe = make(chan os.Signal, 1)

func main() {
	signal.Notify(sigpipe, syscall.SIGPIPE)
	code, err := run()
	if err == nil && restart != nil {
		err = runAgain(*restart)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "ribbon: %s\n", err)
		os.Exit(2)
	}
	os.Exit(code)
}

// Pair is both sides of one changed path, read into memory.
type Pair struct {
	oldName string
	newName string
	old     []byte
	new     []byte
	// path is the new side on disk, for the editor; "" when there is none.
	path string
}

var isFile = git.IsFile

// isDir is true when path is a directory, after symlinks.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// exists is true when path exists, after symlinks.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// walk lists every file under a directory, relative to it, sorted. Links to files count as
// files: git difftool --dir-diff links working-tree files into its temporary directory.
func walk(root string) ([]string, error) {
	var names []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isFile(path) {
			return err
		}
		relative, err := filepath.Rel(root, path)
		names = append(names, strings.ToValidUTF8(filepath.ToSlash(relative), "\uFFFD"))
		return err
	})
	slices.Sort(names)
	return names, err
}

func readDirs(oldRoot, newRoot string) (_ []Pair, err error) {
	defer try.Handle(&err)
	oldNames := try.E1(walk(oldRoot))
	newNames := try.E1(walk(newRoot))
	names := slices.Concat(oldNames, newNames)
	slices.Sort(names)
	names = slices.Compact(names)
	readOrEmpty := func(root, name string) []byte {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return []byte{}
		}
		return data
	}
	pairs := make([]Pair, 0, len(names))
	for _, name := range names {
		path := filepath.Join(newRoot, name)
		if !isFile(path) {
			path = ""
		}
		pairs = append(pairs, Pair{
			old:     readOrEmpty(oldRoot, name),
			new:     readOrEmpty(newRoot, name),
			path:    path,
			oldName: name,
			newName: name,
		})
	}
	return pairs, nil
}

func plainDiff(out io.Writer, pair *Pair) error {
	old := strings.ToValidUTF8(string(pair.old), "\uFFFD")
	new := strings.ToValidUTF8(string(pair.new), "\uFFFD")
	return edits.WriteUnified(out, old, new, "a/"+pair.oldName, "b/"+pair.newName, 3)
}

// Source is where the files come from.
type Source int

const (
	// SourcePatch is a patch, read before anything else.
	SourcePatch Source = iota
	// SourceExternal is when git calls ribbon as GIT_EXTERNAL_DIFF: 1, 7, or 9 arguments for
	// one path.
	SourceExternal
	// SourcePaths is two existing files or folders.
	SourcePaths
	// SourceGit sends anything else to `git diff`.
	SourceGit
	// SourceBrowse is `ribbon browse`: tracked files, the same on both sides.
	SourceBrowse
)

func source(options *Options) Source {
	if options.patch != nil {
		return SourcePatch
	}
	if options.browse {
		return SourceBrowse
	}
	positional := options.positional
	_, counter := os.LookupEnv("GIT_DIFF_PATH_COUNTER")
	_, total := os.LookupEnv("GIT_DIFF_PATH_TOTAL")
	if (counter || total) && (len(positional) == 1 || len(positional) == 7 || len(positional) == 9) {
		return SourceExternal
	}
	if len(positional) == 2 && exists(positional[0]) && exists(positional[1]) {
		return SourcePaths
	}
	return SourceGit
}

func readPairs(options *Options) (_ []Pair, err error) {
	defer try.Handle(&err)
	p := options.positional
	// As GIT_EXTERNAL_DIFF, git runs us at the top of the work tree.
	inTree := func(name string) string {
		if isFile(name) {
			return name
		}
		return ""
	}
	switch source(options) {
	case SourcePatch:
		text := ""
		if options.patch != nil {
			text = *options.patch
		}
		return patchPairs(text), nil
	case SourceExternal:
		switch len(p) {
		case 1:
			fmt.Printf("* Unmerged path %s\n", p[0])
			return []Pair{}, nil
		case 7:
			old := try.E1(read(p[1]))
			new := try.E1(read(p[4]))
			return []Pair{{oldName: p[0], newName: p[0], old: old, new: new, path: inTree(p[0])}}, nil
		default:
			old := try.E1(read(p[1]))
			new := try.E1(read(p[4]))
			return []Pair{{oldName: p[0], newName: p[7], old: old, new: new, path: inTree(p[7])}}, nil
		}
	case SourcePaths:
		if isDir(p[0]) {
			return readDirs(p[0], p[1])
		}
		name := func(path string) string {
			if options.Name != nil {
				return *options.Name
			}
			return path
		}
		old := try.E1(read(p[0]))
		new := try.E1(read(p[1]))
		return []Pair{{oldName: name(p[0]), newName: name(p[1]), old: old, new: new, path: p[1]}}, nil
	}
	var changes []git.Change
	if options.browse {
		changes = try.E1(git.Tracked(p))
	} else {
		changes = try.E1(git.Changes(p))
	}
	if options.Untracked && !options.browse {
		untracked := try.E1(git.Untracked(p))
		changes = append(changes, untracked...)
		slices.SortStableFunc(changes, func(a, b git.Change) int { return strings.Compare(a.NewName, b.NewName) })
	}
	pairs := make([]Pair, 0, len(changes))
	for _, c := range changes {
		pairs = append(pairs, Pair{oldName: c.OldName, newName: c.NewName, old: c.Old, new: c.New, path: c.Path})
	}
	return pairs, nil
}

// patchPairs gives both sides of each file in a patch. Full files come from git when its
// `index` lines name objects git has; the new side can also be the working-tree file, when it
// hashes the same. Otherwise both sides are built from the patch.
func patchPairs(text string) []Pair {
	files := slices.Collect(it.Filter(slices.Values(patch.Parse(text)), func(f *patch.FilePatch) bool { return !f.Binary }))
	root, rootErr := git.TopLevel()
	var ids []string
	for _, f := range files {
		for _, id := range []string{f.OldID, f.NewID} {
			if id != "" {
				ids = append(ids, id)
			}
		}
	}
	blobs := map[string][]byte{}
	if rootErr == nil {
		if found, err := git.ReadBlobs(ids); err == nil {
			blobs = found
		}
	} else {
		root = ""
	}
	onDisk := func(name string) string {
		path := filepath.Join(root, name)
		if isFile(path) {
			return path
		}
		return ""
	}
	pairs := make([]Pair, 0, len(files))
	for _, f := range files {
		var old []byte
		haveOld := true
		if f.OldMissing {
			old = []byte{}
		} else {
			old, haveOld = blobs[f.OldID]
		}
		path := onDisk(f.NewName)
		var new []byte
		haveNew := true
		if f.NewMissing {
			new = []byte{}
		} else if new, haveNew = blobs[f.NewID]; !haveNew && f.NewID != "" && path != "" {
			out, err := exec.Command("git", "hash-object", path).Output()
			if _, exit := errors.AsType[*exec.ExitError](err); err == nil || exit {
				if strings.HasPrefix(strings.ToValidUTF8(string(out), "\uFFFD"), f.NewID) {
					if data, err := os.ReadFile(path); err == nil {
						new, haveNew = data, true
					}
				}
			}
		}
		if !haveOld || !haveNew {
			o, n := f.Sides()
			old, new = []byte(o), []byte(n)
		}
		pairs = append(pairs, Pair{oldName: f.OldName, newName: f.NewName, old: old, new: new, path: path})
	}
	return pairs
}

// readPatch gives a patch to read, if the arguments or stdin give one: `-` or nothing with a
// pipe or file on stdin, or one `.patch` or `.diff` file.
func readPatch(positional []string) (_ *string, err error) {
	defer try.Handle(&err)
	fromStdin := false
	switch {
	case len(positional) == 1 && positional[0] == "-":
		fromStdin = true
	case len(positional) == 0:
		// Only a pipe or a file: a terminal, /dev/null, or a closed stdin is not a patch.
		info, err := os.Stat("/dev/stdin")
		fromStdin = err == nil && (info.Mode()&os.ModeNamedPipe != 0 || info.Mode().IsRegular())
	case len(positional) == 1 && (strings.HasSuffix(positional[0], ".patch") || strings.HasSuffix(positional[0], ".diff")) && isFile(positional[0]):
		data := try.E1(read(positional[0]))
		return new(strings.ToValidUTF8(string(data), "\uFFFD")), nil
	}
	if !fromStdin {
		return nil, nil
	}
	data := try.E1(io.ReadAll(os.Stdin))
	return new(strings.ToValidUTF8(string(data), "\uFFFD")), nil
}

// gitOutput runs git and gives its output, trimmed, when it succeeds.
func gitOutput(args ...string) (string, bool) {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(out), "\uFFFD")), true
}

// subcommand handles `ribbon show [COMMIT]` and `ribbon stash [STASH]`: the git diff
// arguments for them, and a line about the commit for the status line.
func subcommand(positional []string) ([]string, *string, bool) {
	if len(positional) == 0 {
		return nil, nil, false
	}
	command := positional[0]
	if command != "show" && command != "stash" {
		return nil, nil, false
	}
	rest := positional[1:]
	var revision string
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		revision, rest = rest[0], rest[1:]
	} else if command == "show" {
		revision = "HEAD"
	} else {
		revision = "stash@{0}"
	}
	// A root commit has no parent: compare with the empty tree.
	parent := revision + "^"
	base := "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	if _, ok := gitOutput("rev-parse", "--verify", "--quiet", parent); ok {
		base = parent
	}
	var notice *string
	if line, ok := gitOutput("log", "-1", "--format=%h %s", revision); ok {
		notice = &line
	}
	args := []string{base, revision}
	args = append(args, rest...)
	return args, notice, true
}

// looksLikeRevision is true when an argument after `--` names a commit rather than a path
// that exists.
func looksLikeRevision(arg string) bool {
	return !strings.HasPrefix(arg, ":") &&
		!exists(arg) &&
		git.IsCommit(arg)
}

// commentLookback is the lines parsed before each change for `--ignore-comments`, so a
// comment that starts above the change is still seen.
const commentLookback = 100

// modelFor diffs one file, comparing by keys when whitespace or comments are ignored.
func modelFor(pair *Pair, options *Options, highlighter *highlight.Highlighter) *model.Model {
	old := model.SplitLines(strings.ToValidUTF8(string(pair.old), "\uFFFD"))
	new := model.SplitLines(strings.ToValidUTF8(string(pair.new), "\uFFFD"))
	// Browsed files have no changes to ignore.
	if options.browse || !options.IgnoreWhitespace && !options.IgnoreComments && !options.IgnoreImports {
		return model.FromLines(old, new, nil)
	}
	// Finding comments needs a syntax parse, so it is done only near the changes.
	var oldNear, newNear []bool
	if options.IgnoreComments {
		oldNear, newNear = model.NearChanges(old, new, commentLookback)
	}
	keys := func(lines []string, name string, near []bool) []string {
		var comments [][]edits.Range
		if options.IgnoreComments {
			comments = highlighter.CommentRanges(name, lines, near)
		} else {
			comments = make([][]edits.Range, len(lines))
		}
		var importLines []bool
		if options.IgnoreImports {
			importLines = imports.ImportLines(lines)
		} else {
			importLines = make([]bool, len(lines))
		}
		// An empty key makes a line count as unchanged, like a blank line.
		n := min(len(lines), len(comments), len(importLines))
		out := make([]string, 0, n)
		for i := range n {
			if importLines[i] {
				out = append(out, "")
			} else {
				out = append(out, model.LineKey(lines[i], comments[i], options.IgnoreWhitespace))
			}
		}
		return out
	}
	oldKeys, newKeys := keys(old, pair.oldName, oldNear), keys(new, pair.newName, newNear)
	return model.FromLines(old, new, &model.Keys{Old: oldKeys, New: newKeys})
}

// diffed is one pair and its model.
type diffed struct {
	pair  Pair
	model *model.Model
}

// load reads the changed files and diffs them. `report` prints renames and binary files,
// which only the first load does: later loads happen while the viewer is on screen.
func load(options *Options, highlighter *highlight.Highlighter, report bool) (_ []diffed, err error) {
	defer try.Handle(&err)
	// Read both sides now: git deletes its temporary files when this process exits.
	pairs := try.E1(readPairs(options))
	// By the new name; a deleted file by its old one.
	kept := slices.DeleteFunc(pairs, func(pair Pair) bool {
		name := pair.newName
		if pair.newName == "" || pair.newName == "/dev/null" {
			name = pair.oldName
		}
		return config.Excluded(name, options.Exclude)
	})

	var textPairs []Pair
	for _, pair := range kept {
		if string(pair.old) == string(pair.new) && (!options.browse || isBinary(pair.new)) {
			if pair.oldName != pair.newName && report {
				fmt.Printf("renamed %s -> %s\n", pair.oldName, pair.newName)
			}
		} else if isBinary(pair.old) || isBinary(pair.new) {
			if report {
				fmt.Printf("Binary files %s and %s differ\n", pair.oldName, pair.newName)
			}
		} else {
			textPairs = append(textPairs, pair)
		}
	}

	// Files whose only changes are ignored (whitespace, comments) drop out, as with `git diff -w`.
	models := parallelMap(textPairs, func(pair *Pair) *model.Model { return modelFor(pair, options, highlighter) })
	diffs := []diffed{}
	for i, pair := range textPairs {
		if len(models[i].Blocks) > 0 || options.browse {
			diffs = append(diffs, diffed{pair: pair, model: models[i]})
		}
	}
	return diffs, nil
}

// parallelMap is `items.iter().map(f)` on all cores, in order. Each goroutine takes the next
// item when it is done, so one large file does not hold up the others.
func parallelMap[T, R any](items []T, f func(*T) R) []R {
	results := make([]R, len(items))
	var next atomic.Int64
	threads := min(runtime.NumCPU(), len(items))
	var wg sync.WaitGroup
	for range threads {
		wg.Go(func() {
			for {
				index := int(next.Add(1) - 1)
				if index >= len(items) {
					return
				}
				results[index] = f(&items[index])
			}
		})
	}
	wg.Wait()
	return results
}

func fileDiffs(diffs []diffed) []ui.FileDiff {
	files := make([]ui.FileDiff, 0, len(diffs))
	for _, d := range diffs {
		files = append(files, ui.FileDiff{OldName: d.pair.oldName, NewName: d.pair.newName, Model: d.model, Path: d.pair.path})
	}
	return files
}

// signature is something that changes when the files to compare change, for `--watch`. It is
// empty when the source can't be watched (git's temporary files in external-diff mode).
func signature(options *Options) string {
	p := options.positional
	switch source(options) {
	case SourceExternal, SourcePatch:
		return ""
	case SourceGit:
		b, err := git.Signature(p, options.Untracked)
		if err != nil {
			return ""
		}
		return string(b)
	case SourceBrowse:
		b, _ := git.TrackedSignature(p)
		return string(b)
	}
	var signature strings.Builder
	for _, root := range []string{p[0], p[1]} {
		var files []string
		if isDir(root) {
			names, _ := walk(root)
			for _, name := range names {
				files = append(files, filepath.Join(root, name))
			}
		} else {
			files = []string{root}
		}
		for _, file := range files {
			fmt.Fprintf(&signature, "%s=%s\x00", file, git.Stamp(file))
		}
	}
	return signature.String()
}

// unbounded returns a channel whose sends never block: a goroutine queues the items.
func unbounded[T any]() (chan<- T, <-chan T) {
	in, out := make(chan T), make(chan T)
	go listen.Queue(in, out)
	return in, out
}

// spawnWatcher checks for changes every `interval` and sends each new set of changed files to
// the viewer.
func spawnWatcher(options *Options, highlighter *highlight.Highlighter, interval time.Duration, last string) <-chan []ui.FileDiff {
	sender, reloads := unbounded[[]ui.FileDiff]()
	go func() {
		for {
			time.Sleep(interval)
			now := signature(options)
			if now == last {
				continue
			}
			last = now
			// A file caught in the middle of a save can fail to read; the next check tries again.
			if diffs, err := load(options, highlighter, false); err == nil {
				sender <- fileDiffs(diffs)
			}
		}
	}()
	return reloads
}

// pickPullRequest picks an open pull request from a list. Nil when nothing is picked. `why`
// is the reason to show when there is nothing to pick.
func pickPullRequest(why error) (_ *github.PullRequest, err error) {
	defer try.Handle(&err)
	open := try.E1(github.ListOpen())
	if len(open) == 0 {
		if why != nil {
			return nil, fmt.Errorf("%s; and the repository has no open pull requests", why)
		}
		return nil, errors.New("the repository has no open pull requests")
	}
	if !isTerminal(os.Stdout) {
		return nil, errors.New("give a pull request number: ribbon pr NUMBER")
	}
	lines := make([]string, len(open))
	for i, o := range open {
		lines[i] = o.Line
	}
	index, ok := try.E2(ui.Pick(fmt.Sprintf("%d open pull requests", len(open)), lines))
	if !ok {
		return nil, nil
	}
	pr := try.E1(github.View(new(strconv.FormatUint(open[index].Number, 10))))
	return &pr, nil
}

// comparedLabel is what the diff compares, for the status line: "unstaged changes",
// "main → working tree", "main...HEAD", or the two paths.
func comparedLabel(options *Options) *string {
	switch source(options) {
	case SourcePatch:
		return new("a patch")
	case SourceExternal:
		return nil
	case SourceBrowse:
		return new("browse")
	case SourcePaths:
		return new(fmt.Sprintf("%s → %s", options.positional[0], options.positional[1]))
	}
	beforePaths := beforeDash(options.positional)
	staged := slices.Contains(beforePaths, "--cached") || slices.Contains(beforePaths, "--staged")
	revisions := slices.Collect(it.Filter(slices.Values(beforePaths), func(a string) bool { return !strings.HasPrefix(a, "-") && !exists(a) }))
	switch {
	case len(revisions) == 0 && !staged:
		return new("unstaged changes")
	case len(revisions) == 0:
		return new("staged changes")
	case len(revisions) == 1 && strings.Contains(revisions[0], ".."):
		return new(revisions[0])
	case len(revisions) == 1 && staged:
		return new(fmt.Sprintf("%s → staged", revisions[0]))
	case len(revisions) == 1:
		return new(fmt.Sprintf("%s → working tree", revisions[0]))
	}
	return new(fmt.Sprintf("%s → %s", revisions[0], revisions[1]))
}

// revisionArgs are the arguments before `--` that do not start with `-`.
func revisionArgs(options *Options) []string {
	return slices.DeleteFunc(slices.Clone(beforeDash(options.positional)), func(a string) bool { return strings.HasPrefix(a, "-") })
}

// beforeDash is the arguments before `--`.
func beforeDash(args []string) []string {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[:i]
	}
	return args
}

// oldRevision is the commit the old side comes from, for `git blame`: the first commit of the
// arguments, the start of a range, or the merge base for `A...B`; HEAD for changes not
// committed. Nil when the diff does not come from git.
func oldRevision(options *Options) *string {
	if source(options) != SourceGit {
		return nil
	}
	orHead := func(name string) string { return cmp.Or(name, "HEAD") }
	for _, arg := range revisionArgs(options) {
		if a, b, ok := strings.Cut(arg, "..."); ok {
			if base, ok := gitOutput("merge-base", orHead(a), orHead(b)); ok {
				return &base
			}
			return nil
		}
		if a, _, ok := strings.Cut(arg, ".."); ok {
			return new(orHead(a))
		}
		if git.IsCommit(arg) {
			return new(arg)
		}
	}
	return new("HEAD")
}

// newRevision is the commit the new side comes from, to look up definitions in it. Nil for
// the working tree (or the index).
func newRevision(options *Options) *string {
	if source(options) != SourceGit {
		return nil
	}
	var revisions []string
	for _, arg := range revisionArgs(options) {
		_, head, ok := strings.Cut(arg, "...")
		if !ok {
			_, head, ok = strings.Cut(arg, "..")
		}
		if ok {
			if head == "" {
				return new("HEAD")
			}
			return new(head)
		}
		if git.IsCommit(arg) {
			revisions = append(revisions, arg)
		}
	}
	if len(revisions) > 1 {
		return new(revisions[1])
	}
	return nil
}

// canonicalize is the absolute path with symlinks resolved.
func canonicalize(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// repoPath is a path from the command line as the diff names it: relative to the top of the
// repository.
func repoPath(arg, top string) string {
	absolute, err := filepath.Abs(arg)
	if err != nil {
		return arg
	}
	// Resolve symlinks (/tmp is /private/tmp on macOS) on the longest part that exists.
	resolved, err := canonicalize(absolute)
	if err != nil {
		dir, err := canonicalize(filepath.Dir(absolute))
		if err != nil {
			return arg
		}
		resolved = filepath.Join(dir, filepath.Base(absolute))
	}
	if t, err := canonicalize(top); err == nil {
		top = t
	}
	relative, err := filepath.Rel(top, resolved)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, "../") {
		return arg
	}
	return relative
}

// lineRange is a first and a last line, 1-based.
type lineRange struct {
	first, last int
}

// pathAndLines reads `PATH`, `PATH:LINE`, or `PATH:FIRST-LAST`.
func pathAndLines(arg string) (_ string, _ *lineRange, err error) {
	defer try.Handle(&err)
	i := strings.LastIndexByte(arg, ':')
	if i < 0 || i+1 >= len(arg) || arg[i+1] < '0' || arg[i+1] > '9' {
		return arg, nil, nil
	}
	path, lines := arg[:i], arg[i+1:]
	number := func(n string) (int, error) {
		v, err := parseCount(n)
		if err != nil || v < 1 {
			return 0, fmt.Errorf("%s: lines are 1-based numbers, like %s:12 or %s:12-20", strconv.Quote(arg), path, path)
		}
		return v, nil
	}
	var first, last int
	if a, b, ok := strings.Cut(lines, "-"); ok {
		first = try.E1(number(a))
		last = try.E1(number(b))
	} else {
		first = try.E1(number(lines))
		last = try.E1(number(lines))
	}
	if first > last {
		return "", nil, fmt.Errorf("%s: the first line comes after the last", strconv.Quote(arg))
	}
	return path, &lineRange{first, last}, nil
}

// topOrDot is the top of the repository, or "." outside one.
func topOrDot() string {
	top, err := git.TopLevel()
	if err != nil {
		return "."
	}
	return top
}

// explainFormat says what to write into an explain request's file.
func explainFormat(top, artifact string) string {
	if strings.HasSuffix(artifact, "-diagram.png") {
		return "a diagram of the lines (for example Graphviz: dot -Tpng)"
	}
	template := filepath.Join(top, notes.ExplainDir, notes.TemplateName)
	return fmt.Sprintf("high-level pseudo code of the lines in the style of Cormen's Introduction to Algorithms: the idea in 5 to 15 lines, not a translation of the code; "+
		"say what a step is for in a // comment where it helps; write English phrases in double quotes. Typeset it with Typst: "+
		"write a .typ file next to the PNG that imports %s (its first lines show the syntax), then run typst compile --ppi 200 FILE.typ on it to this PNG", template)
}

// writeTemplate writes the pseudo code template into the explain folder, for an explain
// request that asks for pseudo code.
func writeTemplate(top, artifact string) {
	if !strings.HasSuffix(artifact, "-pseudo.png") {
		return
	}
	template := filepath.Join(top, notes.ExplainDir, notes.TemplateName)
	if os.MkdirAll(filepath.Dir(template), 0o777) == nil {
		_ = os.WriteFile(template, notes.PseudoTemplate, 0o666)
	}
}

// noteLines is a note's lines as "12" or "12-14", with " (old side)" for the old version.
func noteLines(note *notes.Note) string {
	first, last := note.Range[0], note.Range[1]
	lines := fmt.Sprintf("%d-%d", first, last)
	if first == last {
		lines = strconv.Itoa(first)
	}
	if note.OldSide {
		lines += " (old side)"
	}
	return lines
}

// explainModel is the model and effort of the headless Claude that writes pseudo code, from
// RIBBON_EXPLAIN_MODEL and RIBBON_EXPLAIN_EFFORT. In a comparison of five requests, Sonnet at
// low effort took about 11 seconds and was as correct as the Claude session that wrote the
// code; Haiku was slower and worse.
func explainModel() (string, string) {
	return cmp.Or(os.Getenv("RIBBON_EXPLAIN_MODEL"), "sonnet"), cmp.Or(os.Getenv("RIBBON_EXPLAIN_EFFORT"), "low")
}

// explainCommand is `ribbon explain ID`: a headless Claude (`claude -p`) writes the file of
// an explain request, and its one-sentence reply goes into the note. ribbon starts it on `E`
// for pseudo code, so the answer needs no Claude session. If it fails, the request stays
// open for a session that runs `ribbon wait`, and the error is in .ribbon/explaining/ID.log.
func explainCommand(arguments []string) (_ int, err error) {
	defer try.Handle(&err)
	if len(arguments) != 1 {
		return 0, errors.New("usage: ribbon explain ID")
	}
	id := arguments[0]
	top := topOrDot()
	file := notes.NotesFile(top)
	all := try.E1(notes.Load(file, true))
	index := slices.IndexFunc(all, func(n notes.Note) bool { return n.ID == id && n.IsExplain() && n.Artifact != "" })
	if index < 0 {
		return 0, fmt.Errorf("no explain request %s in %s", id, file)
	}
	note := &all[index]
	if !note.IsOpen() {
		return 0, nil
	}
	try.E(notes.MarkExplaining(file, id, os.Getpid()))
	marker := filepath.Join(notes.ExplainingDir(file), id)
	defer os.Remove(marker)
	writeTemplate(top, note.Artifact)
	artifact := filepath.Join(top, note.Artifact)
	prompt := fmt.Sprintf("Explain request on %s:%s: %s\nWrite %s: %s.\n"+
		"Read only the code you need. When the PNG is written, answer with one sentence that says what the lines do, and nothing else.",
		note.Path, noteLines(note), note.Summary, artifact, explainFormat(top, note.Artifact))
	model, effort := explainModel()
	started := time.Now()
	command := exec.Command("claude", "-p", prompt, "--model", model, "--effort", effort,
		"--no-session-persistence", "--output-format", "json",
		"--allowedTools", "Read", "Write", "Bash(typst compile:*)")
	command.Dir = top
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, runErr := command.Output()
	var result struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	failure := ""
	if runErr != nil {
		failure = fmt.Sprintf("claude -p failed: %v\n%s", runErr, stderr.String())
	} else if json.Unmarshal(output, &result) != nil || result.IsError {
		failure = "claude -p gave no answer:\n" + string(output)
	} else if info, err := os.Stat(artifact); err != nil || info.ModTime().Before(started) {
		failure = "claude -p did not write " + artifact + ":\n" + result.Result
	}
	if failure != "" {
		_ = os.WriteFile(marker+".log", []byte(failure), 0o666)
		return 1, errors.New(failure)
	}
	_ = os.Remove(marker + ".log")
	try.E(notes.Answer(file, id, strings.TrimSpace(result.Result)))
	return 0, nil
}

// wait is `ribbon wait [--notes] [--timeout SECONDS]`: block until the person asks a question
// in ribbon (`?`), then print the open questions and exit. A Claude session runs it in the
// background, so a question wakes it with the context of the code it wrote. `--notes` also
// wakes on any open note from the person. Exits with 3 at the timeout.
func wait(arguments []string) (_ int, err error) {
	defer try.Handle(&err)
	var f struct {
		Notes     bool  `long:"notes"`
		Questions bool  `long:"questions"`
		Timeout   *uint `long:"timeout"`
	}
	rest, err := flags.NewParser(&f, flags.IgnoreUnknown).ParseArgs(arguments)
	if err != nil {
		return 0, err
	}
	if len(rest) > 0 {
		return 0, fmt.Errorf("ribbon wait takes --notes and --timeout SECONDS, not %s", strconv.Quote(rest[0]))
	}
	anyNote := f.Notes
	var timeout *time.Duration
	if f.Timeout != nil {
		timeout = new(time.Duration(min(*f.Timeout, math.MaxInt64/uint(time.Second))) * time.Second)
	}
	file := notes.NotesFile(topOrDot())
	started := time.Now()
	// A viewer shows "Claude listening" while this file was touched in the last seconds.
	heartbeat := notes.WaitingFile(file)
	defer os.Remove(heartbeat)
	for {
		if os.MkdirAll(filepath.Dir(heartbeat), 0o777) == nil {
			_ = os.WriteFile(heartbeat, []byte(strconv.Itoa(os.Getpid())), 0o666)
		}
		all, _ := notes.Load(file, true)
		// A headless Claude writes these (`ribbon explain`); if it fails, they come back.
		explaining := notes.Explaining(file)
		open := slices.Collect(it.Filter(slices.Values(all), func(n notes.Note) bool {
			return n.IsOpen() && (anyNote || n.IsAsk()) && !explaining[n.ID]
		}))
		if len(open) > 0 {
			for i := range open {
				note := &open[i]
				what := "note"
				if note.IsAsk() {
					what = note.Kind
				}
				id := cmp.Or(note.ID, "?")
				fmt.Printf("%s %s on %s:%s: %s\n", what, id, note.Path, noteLines(note), note.Summary)
				if followUp := note.Waiting(); followUp != "" {
					// A conversation: what was said, then the follow-up to answer.
					fmt.Printf("  you answered: %s\n", note.Reply)
					for _, m := range note.Thread[:len(note.Thread)-1] {
						said := "they asked"
						if m.FromClaude() {
							said = "you answered"
						}
						fmt.Printf("  %s: %s\n", said, m.Text)
					}
					fmt.Printf("  Follow-up: %s\n", followUp)
					fmt.Printf("  Answer it: add {\"author\": \"claude\", \"text\": \"...\"} to the note's \"thread\" and set \"status\": \"done\"; keep \"reply\" as it is.\n")
				}
				if note.IsExplain() && note.Artifact != "" {
					top := topOrDot()
					writeTemplate(top, note.Artifact)
					fmt.Printf("  First write %s: %s. Then set a one-sentence reply and \"status\": \"done\". ribbon opens it in a Rex popup.\n",
						filepath.Join(top, note.Artifact), explainFormat(top, note.Artifact))
				}
			}
			// A viewer shows these as being answered after this process (and its heartbeat) ends.
			ids := slices.Collect(it.FilterMap(slices.Values(open), func(n notes.Note) (string, bool) { return n.ID, n.IsAsk() && n.ID != "" }))
			_ = os.WriteFile(notes.AnsweringFile(file), []byte(strings.Join(ids, "\n")), 0o666)
			fmt.Printf("Answer in %s: set the reply and \"status\": \"done\", then run ribbon wait again.\n", file)
			return 0, nil
		}
		if timeout != nil && time.Since(started) >= *timeout {
			fmt.Println("no questions yet; run ribbon wait again to keep waiting")
			return 3, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

var errSendUsage = errors.New("usage: ribbon send navigate|highlight|clear|reload|note|finding|status ... (see ribbon --help)")

// send is `ribbon send ...`: one request to a listening ribbon. Prints the reply as JSON.
func send(arguments []string) (_ int, err error) {
	defer try.Handle(&err)
	top := topOrDot()
	var f struct {
		Socket    *string `long:"socket"`
		Old       bool    `long:"old"`
		Rationale string  `long:"rationale"`
		Author    string  `long:"author"`
	}
	words := try.E1(flags.NewParser(&f, flags.IgnoreUnknown).ParseArgs(arguments))
	socket, old := f.Socket, f.Old
	var socketPath string
	if socket != nil {
		socketPath = *socket
	} else if env, ok := os.LookupEnv("RIBBON_SOCKET"); ok {
		socketPath = env
	} else {
		socketPath = listen.SocketFile(top)
	}
	side := "new"
	if old {
		side = "old"
	}
	lines := func(arg string, needed bool) (string, *lineRange, error) {
		path, lines := try.E2(pathAndLines(arg))
		if needed && lines == nil {
			return "", nil, fmt.Errorf("%s needs lines, like %s:12 or %s:12-20", strconv.Quote(arg), arg, arg)
		}
		return repoPath(path, top), lines, nil
	}
	if len(words) == 0 {
		return 0, errSendUsage
	}
	request := listen.Message{Command: words[0], Side: side}
	switch {
	case len(words) == 1 && strings.HasPrefix(strings.TrimLeftFunc(words[0], unicode.IsSpace), "{"):
		request = listen.Message{}
		if err := json.Unmarshal([]byte(words[0]), &request); err != nil {
			return 0, fmt.Errorf("not valid JSON: %w", err)
		}
	case len(words) == 2 && words[0] == "navigate":
		path, lr := try.E2(lines(words[1], false))
		request.Path = path
		if lr != nil {
			request.Line = &lr.first
		}
	case len(words) == 2 && words[0] == "highlight":
		path, lr := try.E2(lines(words[1], true))
		request.Path, request.Range = path, &[2]int{lr.first, lr.last}
	case len(words) == 1 && (words[0] == "clear" || words[0] == "reload" || words[0] == "status"):
		request.Side = ""
	case len(words) >= 3 && (words[0] == "note" || words[0] == "finding"):
		path, lr := try.E2(lines(words[1], true))
		request.Path, request.Range = path, &[2]int{lr.first, lr.last}
		request.Summary = strings.Join(words[2:], " ")
		request.Rationale, request.Author = f.Rationale, f.Author
	default:
		return 0, errSendUsage
	}
	reply, err := listen.Send(socketPath, request)
	if err != nil {
		// Without a viewer, a note still goes into the notes file; ribbon shows it when it opens.
		if request.Command != "note" && request.Command != "finding" {
			return 0, err
		}
		reply = try.E1(writeNote(top, request))
	}
	fmt.Println(string(try.E1(json.Marshal(reply))))
	if reply.OK {
		return 0, nil
	}
	return 1, nil
}

// writeNote adds a note to `.ribbon/notes.json` when no ribbon listens. The anchor comes from
// the file on disk, so it is only set for the new side.
func writeNote(top string, request listen.Message) (_ listen.Reply, err error) {
	defer try.Handle(&err)
	command := try.E1(listen.Check(request))
	if command.Kind != listen.Note {
		return listen.Reply{}, errors.New("not a note")
	}
	var anchor *string
	if !command.OldSide {
		if data, err := os.ReadFile(filepath.Join(top, command.Path)); err == nil {
			lines := model.SplitLines(string(data))
			if i := command.Range[1] - 1; i >= 0 && i < len(lines) {
				anchor = &lines[i]
			}
		}
	}
	id := notes.NewID()
	note := notes.Note{
		ID:        id,
		Path:      command.Path,
		OldSide:   command.OldSide,
		Range:     command.Range,
		Anchor:    anchor,
		Summary:   command.Summary,
		Rationale: command.Rationale,
		Author:    command.Author,
		Status:    command.Status,
		Editable:  true,
	}
	try.E(notes.Add(notes.NotesFile(top), &note))
	return listen.Ok(struct {
		ID      string `json:"id"`
		Written string `json:"written"`
	}{id, "notes file (no ribbon listening)"}), nil
}

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

func run() (_ int, err error) {
	defer try.Handle(&err)
	// Before the options: `ribbon send` has its own, and its stdin is not a patch.
	arguments := os.Args[1:]
	if len(arguments) > 0 && arguments[0] == "send" {
		return send(arguments[1:])
	}
	if len(arguments) > 0 && arguments[0] == "wait" {
		return wait(arguments[1:])
	}
	if len(arguments) > 0 && arguments[0] == "explain" {
		return explainCommand(arguments[1:])
	}
	if len(arguments) > 0 && arguments[0] == "view" {
		return view(arguments[1:])
	}
	options := try.E1(parseArgs())
	if options == nil {
		return 0, nil
	}
	var notice *string
	// What the two sides are, for the status line; nil: work it out from the arguments.
	var compared *string
	if len(options.positional) > 0 && options.positional[0] == "skill" {
		fmt.Print(skill)
		return 0, nil
	}
	if len(options.positional) > 0 && options.positional[0] == "pr" {
		rest := options.positional[1:]
		var which *string
		if len(rest) > 0 && rest[0] != "--" {
			which, rest = &rest[0], rest[1:]
		}
		var pr *github.PullRequest
		switch {
		case which != nil && *which == "list":
			pr = try.E1(pickPullRequest(nil))
		case which != nil:
			viewed := try.E1(github.View(which))
			pr = &viewed
		default:
			// No pull request for this branch: pick one of the open ones.
			viewed, viewErr := github.View(nil)
			if viewErr == nil {
				pr = &viewed
			} else if pr, err = pickPullRequest(viewErr); err != nil {
				return 0, err
			}
		}
		if pr == nil {
			return 0, nil
		}
		try.E(github.Fetch(pr))
		args := github.DiffArgs(pr)
		args = append(args, rest...)
		options.positional = args
		notice = new(fmt.Sprintf("PR #%d %s", pr.Number, pr.Title))
		compared = new("into " + pr.BaseRef)
		options.pullRequest = pr
	} else if len(options.positional) > 0 && options.positional[0] == "browse" {
		options.browse = true
		// The pathspecs, with or without a `--` before them.
		options.positional = options.positional[1:]
		if len(options.positional) > 0 && options.positional[0] == "--" {
			options.positional = options.positional[1:]
		}
	} else if args, about, ok := subcommand(options.positional); ok {
		if options.positional[0] == "show" && about != nil {
			first, _, _ := strings.Cut(*about, " ")
			compared = new("commit " + first)
		} else if len(args) > 1 {
			compared = new(args[1])
		} else {
			compared = new("")
		}
		options.positional = args
		notice = about
	} else {
		text := try.E1(readPatch(options.positional))
		if text != nil {
			// Nothing to show, for example git's pager after an empty `git diff`.
			if *text == "" {
				return 0, nil
			}
			stripped := patch.StripEscapes(*text)
			if len(patch.Parse(stripped)) == 0 {
				// Not a diff (ribbon as the pager for another git command): show it as it is.
				fmt.Print(stripped)
				return 0, nil
			}
			options.patch = &stripped
		}
	}
	highlighter := try.E1(highlight.New(options.Theme))
	var watch *time.Duration
	if options.watch != nil && isTerminal(os.Stdout) {
		if s := source(options); s != SourceExternal && s != SourcePatch {
			watch = options.watch
		}
	}
	// Take the signature before reading, so a change made while reading is not missed.
	var last string
	if watch != nil {
		last = signature(options)
	}
	diffs := try.E1(load(options, highlighter, true))
	if len(diffs) == 0 && watch != nil && !options.browse {
		fmt.Fprintln(os.Stderr, "ribbon: no changes; watching for changes (Ctrl-C to stop)")
		for len(diffs) == 0 {
			time.Sleep(*watch)
			now := signature(options)
			if now != last {
				last = now
				diffs, _ = load(options, highlighter, false)
			}
		}
	}
	if len(diffs) == 0 {
		// Say so on a terminal; git and pipes expect silence for "no changes".
		if s := source(options); isTerminal(os.Stderr) && s != SourceExternal && s != SourcePatch {
			hint := ""
			if d := slices.Index(options.positional, "--"); d >= 0 && slices.ContainsFunc(options.positional[d+1:], looksLikeRevision) {
				hint = " (arguments after -- are paths; put commits before --)"
			}
			if options.browse {
				fmt.Fprintln(os.Stderr, "ribbon: no tracked text files match")
			} else {
				fmt.Fprintf(os.Stderr, "ribbon: no changes%s\n", hint)
			}
		}
		return 0, nil
	}

	if !isTerminal(os.Stdout) {
		out := bufio.NewWriter(os.Stdout)
		var written error
		for i := range diffs {
			if written = plainDiff(out, &diffs[i].pair); written != nil {
				break
			}
		}
		if written == nil {
			written = out.Flush()
		}
		// A reader that stops early (head, a closed pager) is not an error.
		if written != nil && !errors.Is(written, syscall.EPIPE) {
			return 0, written
		}
		return 0, nil
	}

	// A ribbon that can't listen (another one does already) still shows the diff, and says so.
	top := topOrDot()
	var commands <-chan listen.Request
	if len(options.Listen) > 0 {
		path := cmp.Or(options.Listen[0], listen.SocketFile(top))
		requests, listening, err := listen.Listen(path)
		if err != nil {
			notice = new(fmt.Sprintf("not listening: %s", err))
		} else {
			commands = requests
			defer listening.Close()
		}
	}
	var reloads <-chan []ui.FileDiff
	if watch != nil {
		reloads = spawnWatcher(options.clone(), highlighter, *watch, last)
	}
	// After the editor closes, read the files again (a patch or git's temporary files can't be).
	var loadAgain func() []ui.FileDiff
	if s := source(options); s != SourcePatch && s != SourceExternal {
		again := options.clone()
		loadAgain = func() []ui.FileDiff {
			diffs, err := load(again, highlighter, false)
			if err != nil {
				return []ui.FileDiff{}
			}
			return fileDiffs(diffs)
		}
	}
	// Checks change while the view is open: ask every 30 seconds.
	var checks <-chan string
	if options.pullRequest != nil {
		pr := *options.pullRequest
		sender, received := unbounded[string]()
		checks = received
		go func() {
			for {
				if line, ok := github.Checks(&pr); ok {
					sender <- line
				}
				time.Sleep(30 * time.Second)
			}
		}()
	}
	graphics := options.graphics
	if graphics == nil {
		graphics = autoGraphics()
	}
	if compared == nil {
		compared = comparedLabel(options)
	}
	var coverageFile *string
	if path, ok := coverage.Find(options.Coverage, top); ok {
		coverageFile = &path
	}
	var pullRequest *github.PullRequest
	if options.pullRequest != nil {
		pr := *options.pullRequest
		pullRequest = &pr
	}
	settings := ui.Settings{
		Graphics:    graphics,
		KittyHint:   kittyHint(),
		Context:     options.Context,
		Highlighter: highlighter,
		Reloads:     reloads,
		LoadAgain:   loadAgain,
		Notice:      notice,
		// Notes live at the top of the repository, or in the current folder outside git.
		ScrollOff:    options.ScrollOff,
		Wrap:         options.Wrap,
		Layout:       options.layout,
		Keys:         append([][2]uv.Key(nil), options.keys...),
		NotesFile:    notes.NotesFile(top),
		Commands:     commands,
		Checks:       checks,
		PullRequest:  pullRequest,
		Moved:        options.Moved,
		OldRevision:  oldRevision(options),
		NewRevision:  newRevision(options),
		Compared:     compared,
		RecentDays:   uint64(options.RecentDays),
		Coverage:     coverageFile,
		Top:          top,
		AgentContext: options.AgentContext,
		Browse:       options.browse,
	}
	files := fileDiffs(diffs)
	// The editor opens the working-tree file: only when it is the pull request's version.
	if pr := options.pullRequest; pr != nil {
		head, _ := gitOutput("rev-parse", "HEAD")
		checkedOut := head == pr.Head
		quiet := exec.Command("git", "diff", "--quiet", "HEAD")
		quiet.Stdin, quiet.Stdout, quiet.Stderr = os.Stdin, os.Stdout, os.Stderr
		clean := quiet.Run() == nil
		if !checkedOut || !clean {
			for i := range files {
				files[i].Path = ""
			}
		}
	}
	outcome := try.E1(ui.Run(files, settings))
	switch outcome {
	case ui.QuitAll:
		return 1, nil
	case ui.Restart:
		restart = new(ui.RestartFile(settings.NotesFile))
	}
	return 0, nil
}

// restart is set by `Ctrl-R`: the file with the state to restore. main runs ribbon again
// once run has cleaned up (the --listen socket is closed).
var restart *string

// runAgain replaces this process with the binary on disk, with the same arguments, to
// restore the state in `file`.
func runAgain(file string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(self, os.Args, append(os.Environ(), ui.RestoreEnv+"="+file))
}
