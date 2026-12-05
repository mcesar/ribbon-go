package patch

import (
	"reflect"
	"testing"
)

const show = "commit 1234\nAuthor: someone\n\n    Fix the total\n\ndiff --git a/src/a.ts b/src/a.ts\nindex 1111111..2222222 100644\n--- a/src/a.ts\n+++ b/src/a.ts\n@@ -2,3 +2,3 @@ function f() {\n one\n-two\n+TWO\n three\ndiff --git a/new.txt b/new.txt\nnew file mode 100644\nindex 0000000..3333333\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1,2 @@\n+x\n+y\n"

func TestReadsFilesHunksAndIds(t *testing.T) {
	files := Parse(show)
	if len(files) != 2 {
		t.Fatalf("files = %d", len(files))
	}
	a := files[0]
	if a.OldName != "src/a.ts" || a.NewName != "src/a.ts" {
		t.Errorf("names = %q %q", a.OldName, a.NewName)
	}
	if a.OldID != "1111111" || a.NewID != "2222222" {
		t.Errorf("ids = %q %q", a.OldID, a.NewID)
	}
	if want := []Line{{1, "one"}, {2, "two"}, {3, "three"}}; !reflect.DeepEqual(a.OldLines, want) {
		t.Errorf("old lines = %v", a.OldLines)
	}
	if want := []Line{{1, "one"}, {2, "TWO"}, {3, "three"}}; !reflect.DeepEqual(a.NewLines, want) {
		t.Errorf("new lines = %v", a.NewLines)
	}
	if old, new := a.Sides(); old != "\none\ntwo\nthree\n" || new != "\none\nTWO\nthree\n" {
		t.Errorf("sides = %q %q", old, new)
	}
	n := files[1]
	if !n.OldMissing || n.NewMissing {
		t.Errorf("missing = %v %v", n.OldMissing, n.NewMissing)
	}
	if n.OldID != "" || n.NewID != "3333333" {
		t.Errorf("ids = %q %q", n.OldID, n.NewID)
	}
	if old, new := n.Sides(); old != "" || new != "x\ny\n" {
		t.Errorf("sides = %q %q", old, new)
	}
}

func TestReadsAPlainUnifiedDiffAndStripsColors(t *testing.T) {
	colored := "\x1b[1m--- a.txt\x1b[m\n\x1b[1m+++ b.txt\x1b[m\n\x1b[36m@@ -1 +1 @@\x1b[m\n\x1b[31m-old\x1b[m\n\x1b[32m+new\x1b[m\n"
	files := Parse(StripEscapes(colored))
	if len(files) != 1 {
		t.Fatalf("files = %d", len(files))
	}
	if files[0].OldName != "a.txt" || files[0].NewName != "b.txt" {
		t.Errorf("names = %q %q", files[0].OldName, files[0].NewName)
	}
	if old, new := files[0].Sides(); old != "old\n" || new != "new\n" {
		t.Errorf("sides = %q %q", old, new)
	}
}
