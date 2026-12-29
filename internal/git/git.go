// Package git is git mode: ask git which files changed for a set of `git diff` arguments,
// then read both versions of each file from git's object store or the working tree.
package git

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samber/lo/it"
)

// Change is both sides of one changed path.
type Change struct {
	OldName string
	NewName string
	Old     []byte
	New     []byte
	// The new side in the working tree, when it is there; "" when it is not.
	Path string
}

const zero = "0000000000000000000000000000000000000000"
const submoduleMode = "160000"

func git(args ...string) ([]byte, error) {
	out, err := exec.Command("git", args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil, errors.New(strings.TrimSpace(strings.ToValidUTF8(string(exit.Stderr), "\uFFFD")))
	}
	if err != nil {
		return nil, fmt.Errorf("cannot run git: %w", err)
	}
	return out, nil
}

// entry is one record of `git diff --raw -z`.
type entry struct {
	oldMode string
	newMode string
	oldID   string
	newID   string
	oldPath string
	newPath string
}

// parseRaw parses `:old_mode new_mode old_id new_id status NUL path NUL [new_path NUL]`.
func parseRaw(raw []byte) []entry {
	fields := slices.DeleteFunc(strings.Split(strings.ToValidUTF8(string(raw), "\uFFFD"), "\x00"), func(f string) bool { return f == "" })
	var entries []entry
	for i := 0; i < len(fields); {
		meta := fields[i]
		i++
		parts := strings.Split(strings.TrimLeft(meta, ":"), " ")
		if len(parts) != 5 {
			continue
		}
		if i >= len(fields) {
			break
		}
		oldPath := fields[i]
		i++
		status := parts[4]
		renamed := strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C")
		newPath := oldPath
		if renamed && i < len(fields) {
			newPath = fields[i]
			i++
		}
		entries = append(entries, entry{
			oldMode: parts[0],
			newMode: parts[1],
			oldID:   parts[2],
			newID:   parts[3],
			oldPath: oldPath,
			newPath: newPath,
		})
	}
	return entries
}

// ReadBlobs reads many blobs with one `git cat-file --batch`.
func ReadBlobs(ids []string) (map[string][]byte, error) {
	if len(ids) == 0 {
		return map[string][]byte{}, nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if _, exit := errors.AsType[*exec.ExitError](err); err != nil && !exit {
		return nil, fmt.Errorf("cannot run git cat-file: %w", err)
	}

	blobs := map[string][]byte{}
	rest := out
	for _, id := range ids {
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			break
		}
		header := strings.ToValidUTF8(string(rest[:end]), "\uFFFD")
		rest = rest[end+1:]
		parts := strings.Split(header, " ")
		if len(parts) < 3 {
			continue // "<id> missing"
		}
		size64, err := strconv.ParseUint(parts[2], 10, 64)
		if err != nil {
			continue
		}
		size := int(size64)
		blobs[id] = append([]byte(nil), rest[:min(size, len(rest))]...)
		rest = rest[min(size+1, len(rest)):]
	}
	return blobs, nil
}

// rawDiff is the `git diff --raw` output for the user's arguments.
func rawDiff(args []string) ([]byte, error) {
	// Our format options come first so the user's pathspecs, after "--", stay last.
	command := []string{"-c", "core.quotepath=false", "diff", "--raw", "-z", "--no-abbrev", "-M", "--no-ext-diff", "--no-textconv", "--no-color"}
	command = append(command, args...)
	return git(command...)
}

// TopLevel is the top folder of the repository.
func TopLevel() (string, error) {
	out, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(out), "\uFFFD")), nil
}

// Stamp is the modification time and size of a file, or "missing".
func Stamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	var nanos int64
	if t := info.ModTime(); !t.Before(time.Unix(0, 0)) {
		nanos = t.UnixNano()
	}
	return fmt.Sprintf("%d:%d", nanos, info.Size())
}

// Listing is what git lists for `git diff <args>`, before any file is read.
type Listing struct {
	root string
	// raw is the `git diff --raw` output.
	raw       []byte
	untracked []string
}

// List asks git which files changed. The commands do not need each other, so they run together.
func List(args []string, withUntracked bool) (*Listing, error) {
	var l Listing
	var rootErr, rawErr, untrackedErr error
	var wg sync.WaitGroup
	wg.Go(func() { l.root, rootErr = TopLevel() })
	wg.Go(func() { l.raw, rawErr = rawDiff(args) })
	if withUntracked {
		wg.Go(func() { l.untracked, untrackedErr = untrackedNames(args) })
	}
	wg.Wait()
	// With more than one failure, the same one is always told.
	if err := cmp.Or(rootErr, rawErr, untrackedErr); err != nil {
		return nil, err
	}
	return &l, nil
}

// Signature is something that changes whenever the files would: git's list of changed files,
// plus the time and size of each working-tree file in it. Editing a file that is already
// changed does not change git's list, so the times are needed too.
func (l *Listing) Signature() []byte {
	signature := slices.Clone(l.raw)
	stampPath := func(path string) {
		signature = append(signature, fmt.Sprintf("\x00%s=%s", path, Stamp(filepath.Join(l.root, path)))...)
	}
	for _, e := range parseRaw(l.raw) {
		if e.newID == zero {
			stampPath(e.newPath)
		}
	}
	for _, name := range l.untracked {
		stampPath(name)
	}
	return signature
}

// IsFile is true when path is a regular file, after symlinks.
func IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Changes are the changed files, with both versions read into memory.
func (l *Listing) Changes() ([]Change, error) {
	root := l.root
	entries := slices.Collect(it.Filter(slices.Values(parseRaw(l.raw)), func(e entry) bool {
		return e.oldMode != submoduleMode && e.newMode != submoduleMode
	}))

	var ids []string
	for _, e := range entries {
		for _, id := range []string{e.oldID, e.newID} {
			if id != zero {
				ids = append(ids, id)
			}
		}
	}
	blobs, err := ReadBlobs(ids)
	if err != nil {
		return nil, err
	}
	blob := func(id string) []byte { return append([]byte{}, blobs[id]...) }
	// A zero id on the new side means the working tree (or nothing, for a deleted file).
	worktree := func(path string) []byte {
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			return []byte{}
		}
		return data
	}

	changes := make([]Change, 0, len(entries))
	for _, e := range entries {
		c := Change{OldName: e.oldPath, NewName: e.newPath, Old: []byte{}}
		if e.oldID != zero {
			c.Old = blob(e.oldID)
		}
		switch {
		case e.newID != zero:
			c.New = blob(e.newID)
		case e.newMode == "000000":
			c.New = []byte{}
		default:
			c.New = worktree(e.newPath)
		}
		if p := filepath.Join(root, e.newPath); IsFile(p) {
			c.Path = p
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// IsCommit is true when arg names a commit.
func IsCommit(arg string) bool {
	_, err := git("rev-parse", "--verify", "--quiet", arg+"^{commit}")
	return err == nil
}

// worktreeAndPathspecs tells what `git diff <args>` compares: true when the new side is the
// working tree, and the pathspecs, given after `--` or, as git allows, without it.
func worktreeAndPathspecs(args []string) (bool, []string) {
	dash := len(args)
	if i := slices.Index(args, "--"); i >= 0 {
		dash = i
	}
	revisions := 0
	var pathspecs []string
	indexOnly := false
	for _, arg := range args[:dash] {
		switch {
		case arg == "--cached" || arg == "--staged":
			indexOnly = true
		case strings.HasPrefix(arg, "-"):
			continue
		case strings.Contains(arg, ".."):
			revisions += 2
		case IsCommit(arg):
			revisions++
		default:
			pathspecs = append(pathspecs, arg)
		}
	}
	if dash < len(args) {
		pathspecs = append(pathspecs, args[dash+1:]...)
	}
	return !indexOnly && revisions <= 1, pathspecs
}

// Untracked are the untracked files, as new files.
func (l *Listing) Untracked() []Change {
	var changes []Change
	for _, name := range l.untracked {
		path := filepath.Join(l.root, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		changes = append(changes, Change{OldName: name, NewName: name, Old: []byte{}, New: data, Path: path})
	}
	return changes
}

// untrackedNames are the untracked, not ignored paths from the top of the repository, when
// `git diff <args>` compares with the working tree. Other comparisons get none. The same
// pathspecs apply.
func untrackedNames(args []string) ([]string, error) {
	worktree, pathspecs := worktreeAndPathspecs(args)
	if !worktree {
		return nil, nil
	}
	// --full-name gives paths from the top of the repository, like `git diff --raw`.
	command := []string{"-c", "core.quotepath=false", "ls-files", "-z", "--others", "--exclude-standard", "--full-name", "--"}
	command = append(command, pathspecs...)
	listed, err := git(command...)
	if err != nil {
		return nil, err
	}
	// Ribbon's own folder (notes, explain files, markers) is never a change to read.
	names := slices.DeleteFunc(strings.Split(strings.ToValidUTF8(string(listed), "\uFFFD"), "\x00"), func(name string) bool {
		return name == "" || strings.HasPrefix(name, ".ribbon/")
	})
	return names, nil
}

// trackedNames are the tracked paths that match the pathspecs (all with none), from the top of
// the repository.
func trackedNames(pathspecs []string) ([]string, error) {
	listed, err := git(append([]string{"-c", "core.quotepath=false", "ls-files", "-z", "--full-name", "--"}, pathspecs...)...)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(strings.Split(strings.ToValidUTF8(string(listed), "�"), "\x00"), func(name string) bool { return name == "" }), nil
}

// Tracked are the tracked files that match the pathspecs, read from the working tree, with
// the same text on both sides. Files missing from the working tree are left out.
func Tracked(pathspecs []string) ([]Change, error) {
	root, err := TopLevel()
	if err != nil {
		return nil, err
	}
	names, err := trackedNames(pathspecs)
	if err != nil {
		return nil, err
	}
	var changes []Change
	for _, name := range names {
		path := filepath.Join(root, name)
		data, err := os.ReadFile(path)
		if err != nil || !IsFile(path) {
			continue
		}
		changes = append(changes, Change{OldName: name, NewName: name, Old: data, New: data, Path: path})
	}
	return changes, nil
}

// TrackedSignature changes whenever `Tracked(pathspecs)` would: the list of files, and the
// time and size of each.
func TrackedSignature(pathspecs []string) ([]byte, error) {
	root, err := TopLevel()
	if err != nil {
		return nil, err
	}
	names, err := trackedNames(pathspecs)
	if err != nil {
		return nil, err
	}
	var signature []byte
	for _, name := range names {
		signature = fmt.Appendf(signature, "%s=%s\x00", name, Stamp(filepath.Join(root, name)))
	}
	return signature, nil
}
