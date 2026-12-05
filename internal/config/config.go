// Package config reads the config file, `~/.config/ribbon/config.toml` (or under
// `$XDG_CONFIG_HOME`):
//
//	context = 5               # the same names as the long options
//	ignore-comments = true
//	watch = "500ms"           # or true
//	layout = "auto"
//	scroll-off = 4
//
//	[keys]                    # a key = the key it acts as
//	"ctrl-d" = "pagedown"
//	"K" = "{"
//
// Options on the command line win over the file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	uv "github.com/charmbracelet/ultraviolet"
)

// Path is the config file's path, and false when neither XDG_CONFIG_HOME nor HOME is set.
func Path() (string, bool) {
	var base string
	if xdg, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok && xdg != "" {
		base = xdg
	} else if home, ok := os.LookupEnv("HOME"); ok {
		base = filepath.Join(home, ".config")
	} else {
		return "", false
	}
	return filepath.Join(base, "ribbon", "config.toml"), true
}

// Load decodes the config file into settings, by their toml names, and gives its path. With
// no file, settings stay as they are. A setting the struct has no field for is an error.
func Load[T any](settings *T) (string, error) {
	path, ok := Path()
	if !ok {
		return "", nil
	}
	meta, err := toml.DecodeFile(path, settings)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return path, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		first := slices.MinFunc(unknown, func(a, b toml.Key) int { return strings.Compare(a.String(), b.String()) })
		return path, fmt.Errorf("in %s: unknown setting %s", path, strconv.Quote(first.String()))
	}
	return path, nil
}

var keyNames = map[string]rune{
	"space": uv.KeySpace, "enter": uv.KeyEnter, "tab": uv.KeyTab, "esc": uv.KeyEscape,
	"backspace": uv.KeyBackspace, "up": uv.KeyUp, "down": uv.KeyDown, "left": uv.KeyLeft,
	"right": uv.KeyRight, "pageup": uv.KeyPgUp, "pagedown": uv.KeyPgDown, "home": uv.KeyHome, "end": uv.KeyEnd,
}

// ParseKey reads a key name: one character (`x`, `{`), a name (`space`, `enter`, `tab`,
// `esc`, `backspace`, `up`, `down`, `left`, `right`, `pageup`, `pagedown`, `home`, `end`),
// with `ctrl-` or `alt-` in front if needed.
func ParseKey(spec string) (uv.Key, error) {
	var key uv.Key
	rest := spec
	for {
		if r, ok := strings.CutPrefix(rest, "ctrl-"); ok && r != "" {
			key.Mod |= uv.ModCtrl
			rest = r
		} else if r, ok := strings.CutPrefix(rest, "alt-"); ok && r != "" {
			key.Mod |= uv.ModAlt
			rest = r
		} else {
			break
		}
	}
	code, ok := keyNames[rest]
	if !ok {
		c, size := utf8.DecodeRuneInString(rest)
		if rest == "" || size != len(rest) {
			return uv.Key{}, fmt.Errorf("unknown key %s", strconv.Quote(spec))
		}
		code = c
	}
	key.Code = code
	// A character typed without Ctrl or Alt is text, as the terminal gives it.
	if key.Mod == 0 && (!ok || code == uv.KeySpace) {
		key.Text = string(code)
	}
	return key, nil
}

// Excluded is true when a path matches an `exclude` pattern: `*` matches any text (`/`
// too), `?` one character. A pattern matches the whole path, its end after a `/`
// (`*.test.ts`, `package-lock.json`), or a folder in it (`generated`, `src/vendor`).
func Excluded(path string, patterns []string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		return regexp.MustCompile(`(?s)(?:^|/)` + glob(pattern) + `(?:/|$)`).MatchString(path)
	})
}

// glob is the regular expression of a pattern: `*` is any text, `?` one character.
func glob(pattern string) string {
	return strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(pattern))
}
