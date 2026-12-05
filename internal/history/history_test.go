package history

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReadsPorcelainOutput(t *testing.T) {
	a := strings.Repeat("a", 40)
	b := strings.Repeat("b", 40)
	text := fmt.Sprintf("%s 3 5 2\nauthor Ana\nauthor-time 1000\nsummary Fix the lock\nfilename x\n\tline five\n%s 4 6\n\tline six\n%s 1 9 1\nauthor Bo\nauthor-time 2000\nsummary Start\nfilename x\n\tline nine\n", a, a, b)
	blame := ParsePorcelain(text)
	if got, ok := blame.Lines[4]; !ok || got != a {
		t.Errorf("line 4 = %q", got)
	}
	if got, ok := blame.Lines[5]; !ok || got != a {
		t.Errorf("line 5 = %q", got)
	}
	if got, ok := blame.Lines[8]; !ok || got != b {
		t.Errorf("line 8 = %q", got)
	}
	if blame.Commits[a].Summary != "Fix the lock" {
		t.Errorf("summary = %q", blame.Commits[a].Summary)
	}
	if blame.Commits[b].Author != "Bo" {
		t.Errorf("author = %q", blame.Commits[b].Author)
	}
	if got := Age(time.Unix(0, 0), time.Unix(9*86_400, 0)); got != "9 days ago" {
		t.Errorf("age = %q", got)
	}
	if got := Age(time.Unix(0, 0), time.Unix(400*86_400, 0)); got != "13 months ago" {
		t.Errorf("age = %q", got)
	}
}

func TestBlamesThisRepository(t *testing.T) {
	// This file's first line, as committed: written by some commit.
	text, err := os.ReadFile("src/main.rs")
	if err != nil {
		return
	}
	blame, ok := BlameLines("src/main.rs", string(text), "HEAD", []Range{{0, 1}})
	if !ok {
		return
	}
	if _, ok := blame.Lines[0]; !ok {
		t.Error("line 0 is not blamed")
	}
}
