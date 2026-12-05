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
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// KeyKind is the kind of a key.
type KeyKind int

const (
	KeyBackspace KeyKind = iota
	KeyEnter
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyTab
	KeyBackTab
	KeyDelete
	KeyInsert
	// KeyF is a function key; its number is in KeyCode.Char.
	KeyF
	// KeyChar is a character key; the character is in KeyCode.Char.
	KeyChar
	KeyNull
	KeyEsc
	KeyCapsLock
	KeyScrollLock
	KeyNumLock
	KeyPrintScreen
	KeyPause
	KeyMenu
	KeyKeypadBegin
	// KeyMedia is a media key; its index is in KeyCode.Char.
	KeyMedia
	// KeyModifier is a modifier key pressed alone; its index is in KeyCode.Char.
	KeyModifier
)

// KeyCode is a key without its modifiers. Values compare with ==.
type KeyCode struct {
	Kind KeyKind
	// Char is the character of KeyChar, or the number of KeyF; 0 for the others.
	Char rune
}

// Char returns the code of a character key.
func Char(c rune) KeyCode {
	return KeyCode{Kind: KeyChar, Char: c}
}

// Code returns the code of a key with no character, such as KeyEnter.
func Code(kind KeyKind) KeyCode {
	return KeyCode{Kind: kind}
}

// KeyModifiers is a bit set of modifier keys.
type KeyModifiers uint8

const (
	ModNone    KeyModifiers = 0
	ModShift   KeyModifiers = 0b0000_0001
	ModControl KeyModifiers = 0b0000_0010
	ModAlt     KeyModifiers = 0b0000_0100
	ModSuper   KeyModifiers = 0b0000_1000
	ModHyper   KeyModifiers = 0b0001_0000
	ModMeta    KeyModifiers = 0b0010_0000
)

// Key is a key and its modifiers.
type Key struct {
	Code      KeyCode
	Modifiers KeyModifiers
}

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

// File is the config file's settings, each still to be decoded to the type it needs.
type File struct {
	meta     toml.MetaData
	settings map[string]toml.Primitive
}

// Names are the file's setting names, sorted.
func (f File) Names() []string { return slices.Sorted(maps.Keys(f.settings)) }

func decode[T any](f File, name string) (T, bool) {
	var v T
	return v, f.meta.PrimitiveDecode(f.settings[name], &v) == nil
}

// Bool reads a setting that is true or false.
func (f File) Bool(name string) (bool, error) {
	if b, ok := decode[bool](f, name); ok {
		return b, nil
	}
	return false, errors.New(name + " must be true or false")
}

// Number reads a setting that is a number, 0 or more.
func (f File) Number(name string) (int, error) {
	if n, ok := decode[int](f, name); ok && n >= 0 {
		return n, nil
	}
	return 0, errors.New(name + " must be a number")
}

// Text reads a setting that is a string.
func (f File) Text(name string) (string, error) {
	if s, ok := decode[string](f, name); ok {
		return s, nil
	}
	return "", errors.New(name + " must be a string")
}

// Texts reads a setting that is a list of strings.
func (f File) Texts(name string) ([]string, error) {
	if list, ok := decode[[]string](f, name); ok {
		return list, nil
	}
	return nil, fmt.Errorf(`%s must be a list of strings, like ["*.test.ts"]`, name)
}

// Switch reads a setting that is true, false, or a string: text is nil for true or false.
func (f File) Switch(name string) (on bool, text *string, err error) {
	if b, ok := decode[bool](f, name); ok {
		return b, nil, nil
	}
	s, err := f.Text(name)
	return true, &s, err
}

// Keys reads the [keys] table: a key, and the key it acts as.
func (f File) Keys(name string) ([][2]Key, error) {
	table, ok := decode[map[string]string](f, name)
	if !ok || f.meta.Type(name) != "Hash" {
		return nil, errors.New(`keys must be a table of key names, like [keys] "ctrl-d" = "pagedown"`)
	}
	var keys [][2]Key
	for _, from := range slices.Sorted(maps.Keys(table)) {
		fromKey, err := ParseKey(from)
		if err != nil {
			return nil, err
		}
		toKey, err := ParseKey(table[from])
		if err != nil {
			return nil, err
		}
		keys = append(keys, [2]Key{fromKey, toKey})
	}
	return keys, nil
}

// Load reads the config file, or gives an empty one when there is no file.
func Load() (File, error) {
	path, ok := Path()
	if !ok {
		return File{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return File{}, nil
		}
		return File{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	var f File
	if f.meta, err = toml.Decode(string(data), &f.settings); err != nil {
		return File{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	return f, nil
}

var keyNames = map[string]KeyCode{
	"space":     Char(' '),
	"enter":     Code(KeyEnter),
	"tab":       Code(KeyTab),
	"esc":       Code(KeyEsc),
	"backspace": Code(KeyBackspace),
	"up":        Code(KeyUp),
	"down":      Code(KeyDown),
	"left":      Code(KeyLeft),
	"right":     Code(KeyRight),
	"pageup":    Code(KeyPageUp),
	"pagedown":  Code(KeyPageDown),
	"home":      Code(KeyHome),
	"end":       Code(KeyEnd),
}

// ParseKey reads a key name: one character (`x`, `{`), a name (`space`, `enter`, `tab`,
// `esc`, `backspace`, `up`, `down`, `left`, `right`, `pageup`, `pagedown`, `home`, `end`),
// with `ctrl-` or `alt-` in front if needed.
func ParseKey(spec string) (Key, error) {
	modifiers := ModNone
	rest := spec
	for {
		if r, ok := strings.CutPrefix(rest, "ctrl-"); ok && r != "" {
			modifiers |= ModControl
			rest = r
		} else if r, ok := strings.CutPrefix(rest, "alt-"); ok && r != "" {
			modifiers |= ModAlt
			rest = r
		} else {
			break
		}
	}
	code, ok := keyNames[rest]
	if !ok {
		c, size := utf8.DecodeRuneInString(rest)
		if rest == "" || size != len(rest) {
			return Key{}, fmt.Errorf("unknown key %s", strconv.Quote(spec))
		}
		code = Char(c)
	}
	return Key{Code: code, Modifiers: modifiers}, nil
}

// Excluded is true when a path matches an `exclude` pattern: `*` matches any text (`/`
// too), `?` one character. A pattern matches the whole path, its end after a `/`
// (`*.test.ts`, `package-lock.json`), or a folder in it (`generated`, `src/vendor`).
func Excluded(path string, patterns []string) bool {
	for _, pattern := range patterns {
		if regexp.MustCompile(`(?s)(?:^|/)` + glob(pattern) + `(?:/|$)`).MatchString(path) {
			return true
		}
	}
	return false
}

// glob is the regular expression of a pattern: `*` is any text, `?` one character.
func glob(pattern string) string {
	return strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(pattern))
}
