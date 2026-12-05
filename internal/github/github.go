// Package github reads pull requests through the `gh` command: `ribbon pr [NUMBER]` reads
// one, the status line shows its checks, and `P` posts the notes as a review.
package github

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"ribbon/internal/model"
	"ribbon/internal/notes"
	"ribbon/internal/patch"

	"github.com/samber/lo/it"
)

// PullRequest is one pull request.
type PullRequest struct {
	Number uint64
	Title  string
	URL    string
	// `owner/name` of the repository the pull request is in.
	Repo    string
	Base    string
	Head    string
	BaseRef string
}

func run(name string, args []string, stdin []byte) (stdout, stderr []byte, exited bool, err error) {
	cmd := exec.Command(name, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, false, err
	}
	werr := cmd.Wait()
	if werr != nil {
		if _, ok := werr.(*exec.ExitError); !ok {
			return nil, nil, false, werr
		}
	}
	return out.Bytes(), errOut.Bytes(), werr == nil, nil
}

func gh(args ...string) (string, error) {
	out, errOut, success, err := run("gh", args, nil)
	if err != nil {
		return "", fmt.Errorf("cannot run gh (install the GitHub CLI: https://cli.github.com): %w", err)
	}
	if !success {
		first := ""
		if len(args) > 0 {
			first = args[0]
		}
		return "", fmt.Errorf("gh %s: %s", first, strings.TrimSpace(strings.ToValidUTF8(string(errOut), "\uFFFD")))
	}
	return strings.ToValidUTF8(string(out), "\uFFFD"), nil
}

func git(args ...string) (string, error) {
	out, errOut, success, err := run("git", args, nil)
	if err != nil {
		return "", err
	}
	if !success {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(strings.ToValidUTF8(string(errOut), "\uFFFD")))
	}
	return strings.ToValidUTF8(string(out), "\uFFFD"), nil
}

// repoOf reads `owner/name` from a pull request URL: `https://github.com/owner/name/pull/12`.
func repoOf(url string) (string, bool) {
	pieces := strings.Split(url, "://")
	if len(pieces) < 2 {
		return "", false
	}
	_, path, found := strings.Cut(pieces[1], "/")
	if !found {
		return "", false
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}

// View reads a pull request by number or URL, or, with nil, the one for the current branch.
func View(which *string) (PullRequest, error) {
	args := []string{"pr", "view"}
	if which != nil {
		args = append(args, *which)
	}
	args = append(args, "--json", "number,title,url,baseRefOid,headRefOid,baseRefName")
	out, err := gh(args...)
	if err != nil {
		return PullRequest{}, err
	}
	var view struct {
		Number      uint64 `json:"number"`
		Title       string `json:"title"`
		URL         string `json:"url"`
		BaseRefOid  string `json:"baseRefOid"`
		HeadRefOid  string `json:"headRefOid"`
		BaseRefName string `json:"baseRefName"`
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		return PullRequest{}, fmt.Errorf("gh pr view did not send JSON: %w", err)
	}
	if view.Number == 0 || view.URL == "" || view.BaseRefOid == "" || view.HeadRefOid == "" || view.BaseRefName == "" {
		return PullRequest{}, errors.New("gh pr view sent no number, url or commits")
	}
	repo, ok := repoOf(view.URL)
	if !ok {
		return PullRequest{}, fmt.Errorf("cannot read the repository from %s", view.URL)
	}
	return PullRequest{view.Number, view.Title, view.URL, repo, view.BaseRefOid, view.HeadRefOid, view.BaseRefName}, nil
}

func have(commit string) bool {
	_, err := git("cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// remoteFor is the remote for a repository: the one whose URL names it, or else `origin`.
func remoteFor(repo string) string {
	remotes, _ := git("remote", "-v")
	wanted := strings.ToLower(repo)
	for _, line := range model.SplitLines(remotes) {
		words := strings.Fields(line)
		if len(words) < 2 {
			continue
		}
		url := strings.ToLower(words[1])
		url = strings.TrimSuffix(url, ".git")
		if strings.HasSuffix(url, "/"+wanted) || strings.HasSuffix(url, ":"+wanted) {
			return words[0]
		}
	}
	return "origin"
}

// Fetch fetches both commits of a pull request when this clone does not have them. Only
// FETCH_HEAD changes: no branch is made or moved.
func Fetch(pr *PullRequest) error {
	if have(pr.Base) && have(pr.Head) {
		return nil
	}
	remote := remoteFor(pr.Repo)
	head := fmt.Sprintf("refs/pull/%d/head", pr.Number)
	if _, err := git("fetch", "--quiet", "--no-tags", remote, head, pr.BaseRef); err != nil {
		return fmt.Errorf("cannot fetch pull request #%d from %s: %w", pr.Number, remote, err)
	}
	if !have(pr.Base) || !have(pr.Head) {
		return fmt.Errorf("fetched %s, but it does not have both commits of pull request #%d", remote, pr.Number)
	}
	return nil
}

// DiffArgs are the `git diff` arguments for what the pull request page shows: the head
// against the point where it left the base.
func DiffArgs(pr *PullRequest) []string {
	return []string{pr.Base + "..." + pr.Head}
}

// ChecksLine is the checks in one line, such as `CI ✗ 2 failed (lint, test) · 9 passed`.
// False when the text is not a JSON list.
func ChecksLine(jsonText string) (string, bool) {
	var checks []struct {
		Name   string  `json:"name"`
		Bucket *string `json:"bucket"`
	}
	if json.Unmarshal([]byte(jsonText), &checks) != nil || checks == nil {
		return "", false
	}
	if len(checks) == 0 {
		return "CI: no checks", true
	}
	counts := map[string]int{}
	var failed []string
	for _, check := range checks {
		bucket := "pending"
		if check.Bucket != nil {
			bucket = *check.Bucket
		}
		counts[bucket]++
		if bucket == "fail" || bucket == "cancel" {
			failed = append(failed, cmp.Or(check.Name, "?"))
		}
	}
	fail, pending, pass := counts["fail"]+counts["cancel"], counts["pending"], counts["pass"]
	var parts []string
	if fail > 0 {
		failed = slices.Compact(failed)
		names := strings.Join(failed[:min(3, len(failed))], ", ")
		if len(failed) > 3 {
			names += ", …"
		}
		parts = append(parts, fmt.Sprintf("%d failed (%s)", fail, names))
	}
	if pending > 0 {
		parts = append(parts, fmt.Sprintf("%d running", pending))
	}
	parts = append(parts, fmt.Sprintf("%d passed", pass))
	mark := "✓"
	if fail > 0 {
		mark = "✗"
	} else if pending > 0 {
		mark = "…"
	}
	return fmt.Sprintf("CI %s %s", mark, strings.Join(parts, " · ")), true
}

// Checks are the checks now. `gh pr checks` exits with an error while checks fail or run,
// but its JSON is still good.
func Checks(pr *PullRequest) (string, bool) {
	number := strconv.FormatUint(pr.Number, 10)
	out, _, _, err := run("gh", []string{"pr", "checks", number, "--repo", pr.Repo, "--json", "name,bucket"}, nil)
	if err != nil {
		return "", false
	}
	return ChecksLine(strings.ToValidUTF8(string(out), "\uFFFD"))
}

// LineSet is a sorted set of one-based line numbers.
type LineSet []int

// NewLineSet is the set of the given lines.
func NewLineSet(lines ...int) LineSet {
	set := LineSet(slices.Clone(lines))
	slices.Sort(set)
	return slices.Compact(set)
}

// Contains is true when the line is in the set.
func (s LineSet) Contains(line int) bool {
	_, found := slices.BinarySearch(s, line)
	return found
}

// lastIn is the largest line in first..=last, as `range(first..=last).next_back()`.
func (s LineSet) lastIn(first, last int) (int, bool) {
	i, _ := slices.BinarySearch(s, last+1)
	if i > 0 && s[i-1] >= first {
		return s[i-1], true
	}
	return 0, false
}

// Sides are the commentable lines of the old side and the new side of one file.
type Sides struct {
	Old, New LineSet
}

// Commentable are the lines GitHub accepts comments on: the lines in the diff's hunks,
// one-based, by path, for the old side and the new side.
type Commentable map[string]Sides

// CommentableLines reads the lines of a pull request that can take a review comment.
func CommentableLines(pr *PullRequest) (Commentable, error) {
	text, err := git("-c", "core.quotepath=false", "diff", "-U3", "--no-color", "--no-ext-diff", "-M", pr.Base+"..."+pr.Head)
	if err != nil {
		return nil, err
	}
	lines := func(side []patch.Line) LineSet {
		return NewLineSet(slices.Collect(it.Map(slices.Values(side), func(l patch.Line) int { return l.N + 1 }))...)
	}
	result := Commentable{}
	for _, file := range patch.Parse(text) {
		result[file.NewName] = Sides{Old: lines(file.OldLines), New: lines(file.NewLines)}
	}
	return result, nil
}

func body(note *notes.Note) string {
	if note.Rationale != "" {
		return note.Summary + "\n\n" + note.Rationale
	}
	return note.Summary
}

// ReviewComment is a comment on lines of a pull request, as GitHub's API takes it.
type ReviewComment struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Side      string `json:"side"`
	Body      string `json:"body"`
	StartLine int    `json:"start_line,omitzero"`
	StartSide string `json:"start_side,omitzero"`
	CommitID  string `json:"commit_id,omitzero"`
}

// Review makes review comments for notes, on the lines the diff shows. A note whose lines are
// not in the diff goes into the review's text, with its path and line.
func Review(notesToPost []*notes.Note, lines Commentable) ([]ReviewComment, []string) {
	var comments []ReviewComment
	var elsewhere []string
	for _, note := range notesToPost {
		side := "RIGHT"
		if note.OldSide {
			side = "LEFT"
		}
		first, last := note.Range[0], note.Range[1]
		sides, found := lines[note.Path]
		if !found {
			elsewhere = append(elsewhere, fmt.Sprintf("**%s:%d** %s", note.Path, last, body(note)))
			continue
		}
		shown := sides.New
		if note.OldSide {
			shown = sides.Old
		}
		all := true
		for line := first; line <= last; line++ {
			if !shown.Contains(line) {
				all = false
				break
			}
		}
		if all {
			comment := ReviewComment{Path: note.Path, Line: last, Side: side, Body: body(note)}
			if first < last {
				comment.StartLine, comment.StartSide = first, side
			}
			comments = append(comments, comment)
		} else if line, ok := shown.lastIn(first, last); ok {
			comments = append(comments, ReviewComment{Path: note.Path, Line: line, Side: side, Body: body(note)})
		} else {
			elsewhere = append(elsewhere, fmt.Sprintf("**%s:%d** %s", note.Path, last, body(note)))
		}
	}
	return comments, elsewhere
}

// OpenPullRequest is an open pull request: its number, and a line to pick it by.
type OpenPullRequest struct {
	Number uint64
	Line   string
}

// ListOpen lists the open pull requests, newest first.
func ListOpen() ([]OpenPullRequest, error) {
	text, err := gh("pr", "list", "--state", "open", "--limit", "200", "--json", "number,title,author,headRefName,isDraft")
	if err != nil {
		return nil, err
	}
	var list []struct {
		Number uint64 `json:"number"`
		Title  string `json:"title"`
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
		HeadRefName string `json:"headRefName"`
		IsDraft     bool   `json:"isDraft"`
	}
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return nil, fmt.Errorf("gh pr list did not send JSON: %w", err)
	}
	var open []OpenPullRequest
	for _, pr := range list {
		draft := ""
		if pr.IsDraft {
			draft = " (draft)"
		}
		line := fmt.Sprintf("#%d  %s%s  ·  %s  ·  %s", pr.Number, pr.Title, draft, cmp.Or(pr.Author.Login, "?"), pr.HeadRefName)
		open = append(open, OpenPullRequest{pr.Number, line})
	}
	return open, nil
}

// Verdict is how a review ends: a comment, an approval, or a request for changes.
type Verdict int

const (
	Comment Verdict = iota
	Approve
	RequestChanges
)

func (v Verdict) event() string {
	switch v {
	case Approve:
		return "APPROVE"
	case RequestChanges:
		return "REQUEST_CHANGES"
	}
	return "COMMENT"
}

// Name is the verdict in words.
func (v Verdict) Name() string {
	switch v {
	case Approve:
		return "approve"
	case RequestChanges:
		return "request changes"
	}
	return "comment"
}

// PostReview posts a review with comments on the head commit. The review's text is the
// summary, then the notes that have no line in the diff. It returns the review's URL.
func PostReview(pr *PullRequest, verdict Verdict, summary string, comments []ReviewComment, elsewhere []string) (string, error) {
	var text []string
	if s := strings.TrimSpace(summary); s != "" {
		text = append(text, s)
	}
	text = append(text, elsewhere...)
	request := struct {
		CommitID string          `json:"commit_id"`
		Event    string          `json:"event"`
		Body     string          `json:"body"`
		Comments []ReviewComment `json:"comments"`
	}{pr.Head, verdict.event(), strings.Join(text, "\n\n"), comments}
	return apiPost(pr, fmt.Sprintf("repos/%s/pulls/%d/reviews", pr.Repo, pr.Number), request, "the review")
}

// PostComment posts one comment on its own, not in a review. It returns the comment's URL.
func PostComment(pr *PullRequest, comment ReviewComment) (string, error) {
	comment.CommitID = pr.Head
	return apiPost(pr, fmt.Sprintf("repos/%s/pulls/%d/comments", pr.Repo, pr.Number), comment, "the comment")
}

// apiPost POSTs a JSON request with `gh api`, and returns the URL of what it made, or of the
// pull request when the reply has none.
func apiPost[T any](pr *PullRequest, path string, request T, what string) (string, error) {
	data, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	out, errOut, success, err := run("gh", []string{"api", "--method", "POST", path, "--input", "-"}, data)
	if err != nil {
		return "", fmt.Errorf("cannot run gh: %w", err)
	}
	var reply struct {
		HTMLURL string           `json:"html_url"`
		Message string           `json:"message"`
		Errors  []jsontext.Value `json:"errors"`
	}
	json.Unmarshal(out, &reply)
	if !success {
		message := cmp.Or(reply.Message, strings.TrimSpace(strings.ToValidUTF8(string(errOut), "\uFFFD")))
		var texts []string
		for _, e := range reply.Errors {
			var s string
			if json.Unmarshal(e, &s) == nil {
				texts = append(texts, s)
			}
		}
		return "", fmt.Errorf("GitHub refused %s: %s %s", what, message, strings.Join(texts, "; "))
	}
	return cmp.Or(reply.HTMLURL, pr.URL), nil
}
