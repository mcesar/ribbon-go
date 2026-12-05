// Package history finds who wrote the lines a change removes, and when: `git blame` on the
// old side, run in the background. Removing code that was added recently, often as a fix, is
// worth a second look.
package history

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os/exec"
	"ribbon/internal/model"
	"strconv"
	"strings"
	"time"
)

// Commit is one commit from `git blame`.
type Commit struct {
	ID      string
	Author  string
	Time    time.Time
	Summary string
}

// IsCommitted is false for lines that are only in the index or the working tree: they have
// no commit yet.
func (c Commit) IsCommitted() bool {
	return strings.ContainsFunc(c.ID, func(r rune) bool { return r != '0' })
}

// ShortID is the first 8 characters of the id.
func (c Commit) ShortID() string {
	return c.ID[:min(len(c.ID), 8)]
}

// Blame is the commit that wrote each line, by zero-based line, for the lines asked about.
type Blame struct {
	Lines   map[int]string
	Commits map[string]Commit
}

// Range is a half-open range of zero-based lines.
type Range struct {
	Start, End int
}

// ParsePorcelain reads `git blame --porcelain` output.
func ParsePorcelain(text string) Blame {
	blame := Blame{Lines: map[int]string{}, Commits: map[string]Commit{}}
	// The commit and final line (1-based) of the line being read, and the details of a commit
	// seen for the first time.
	id, line := "", 0
	var commit *Commit
	for _, text := range model.SplitLines(text) {
		if strings.HasPrefix(text, "\t") {
			if commit != nil {
				blame.Commits[commit.ID] = *commit
				commit = nil
			}
			if id != "" {
				blame.Lines[line-1] = id
				id = ""
			}
			continue
		}
		words := strings.Split(text, " ")
		if _, err := hex.DecodeString(words[0]); err == nil && len(words[0]) == 40 {
			id, line = words[0], 1
			if len(words) > 2 {
				if n, err := strconv.Atoi(words[2]); err == nil {
					line = n
				}
			}
			if _, seen := blame.Commits[id]; !seen {
				commit = &Commit{ID: id}
			}
			continue
		}
		if commit == nil {
			continue
		}
		_, value, _ := strings.Cut(text, " ")
		switch words[0] {
		case "author":
			commit.Author = value
		case "author-time":
			seconds, _ := strconv.ParseInt(value, 10, 64)
			commit.Time = time.Unix(seconds, 0)
		case "summary":
			commit.Summary = value
		}
	}
	return blame
}

// BlameLines blames some lines of the old version of a file. `text` is that
// version, so the line numbers match it even when it is the index; `revision` is the commit
// it came from. It gives false when there are no ranges or git fails.
func BlameLines(path, text, revision string, ranges []Range) (Blame, bool) {
	if len(ranges) == 0 {
		return Blame{}, false
	}
	args := []string{"blame", "--porcelain", "--contents", "-"}
	for _, r := range ranges {
		args = append(args, "-L", fmt.Sprintf("%d,%d", r.Start+1, r.End))
	}
	args = append(args, revision, "--", path)
	cmd := exec.Command("git", args...)
	cmd.Stdin = strings.NewReader(text)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return Blame{}, false
	}
	return ParsePorcelain(strings.ToValidUTF8(out.String(), "\uFFFD")), true
}

// LastChange is the newest commit among lines `first..=last` (1-based) of a file in
// `revision`, or in the working tree when revision is "". Lines not committed yet give a
// commit whose id is all zeros.
func LastChange(top, path, revision string, first, last int) (Commit, bool) {
	args := []string{"blame", "--porcelain", "-L", fmt.Sprintf("%d,%d", first, last)}
	if revision != "" {
		args = append(args, revision)
	}
	args = append(args, "--", path)
	cmd := exec.Command("git", args...)
	cmd.Dir = top
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return Commit{}, false
	}
	blame := ParsePorcelain(strings.ToValidUTF8(out.String(), "\uFFFD"))
	// Lines not committed yet are the newest of all. Of equal times the last wins; map order is
	// random.
	newer := func(c, than Commit) bool {
		return !c.IsCommitted() || than.IsCommitted() && !c.Time.Before(than.Time)
	}
	var best Commit
	found := false
	for _, c := range blame.Commits {
		if !found || newer(c, best) {
			best, found = c, true
		}
	}
	return best, found
}

// Age is "9 days ago", "3 months ago".
func Age(t, now time.Time) string {
	days := max(now.Unix()-t.Unix(), 0) / 86_400
	switch {
	case days == 0:
		return "today"
	case days == 1:
		return "yesterday"
	case days <= 59:
		return fmt.Sprintf("%d days ago", days)
	case days <= 729:
		return fmt.Sprintf("%d months ago", days/30)
	}
	return fmt.Sprintf("%d years ago", days/365)
}
