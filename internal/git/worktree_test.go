package git

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ribbon/internal/fixture"
)

var stampTime = regexp.MustCompile(`=[0-9]+:`)

func maskSignature(signature []byte, top string) string {
	text := strings.ReplaceAll(strings.ToValidUTF8(string(signature), "\uFFFD"), top, "<top>")
	return stampTime.ReplaceAllString(text, "=N:")
}

// TestMatchesWorktreeFixtures runs the working-tree cases in a repository that
// testdata/make_repo.sh builds, from its sub-folder, as the Rust generator did.
func TestMatchesWorktreeFixtures(t *testing.T) {
	script, _ := filepath.Abs("testdata/make_repo.sh")
	cases := fixture.Read(t, "testdata/git_cases.jsonl")
	repo := t.TempDir()
	if out, err := exec.Command("sh", script, repo).CombinedOutput(); err != nil {
		t.Fatalf("make_repo.sh: %v\n%s", err, out)
	}
	t.Chdir(filepath.Join(repo, "sub"))
	top, err := TopLevel()
	if err != nil {
		t.Fatal(err)
	}
	worktree := 0
	for _, c := range cases {
		if fixture.Field[string](t, c, "kind") != "worktree" {
			continue
		}
		worktree++
		args := fixture.Field[[]string](t, c, "args")
		check := func(what string, got []byte) {
			t.Helper()
			if want := c[what]; !fixture.Equal(got, want) {
				t.Errorf("%s %q:\n got %.1500s\nwant %.1500s", what, args, got, want)
			}
		}
		changes, err := Changes(args)
		check("changes", result("ok", toJSON(changes, top), err))
		untracked, err := Untracked(args)
		check("untracked", result("ok", toJSON(untracked, top), err))
		signature, err := Signature(args, true)
		check("signature", result("ok", maskSignature(signature, top), err))
		signature, err = Signature(args, false)
		check("signature_tracked", result("ok", maskSignature(signature, top), err))
	}
	if worktree == 0 {
		t.Error("no worktree cases")
	}
}
