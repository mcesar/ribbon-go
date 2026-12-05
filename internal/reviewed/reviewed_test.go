package reviewed

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"ribbon/internal/model"
	"testing"

	"github.com/dsnet/try"
)

func TestMarksSurviveByContent(t *testing.T) {
	defer try.F(t.Fatal)
	lines := func(text string) []string { return model.SplitLines(text) }
	a := HunkHash("a.rs", lines("x"), lines("y"))
	if a != HunkHash("a.rs", lines("x"), lines("y")) {
		t.Error("same change, other hash")
	}
	if a == HunkHash("a.rs", lines("x"), lines("y2")) {
		t.Error("other lines, same hash")
	}
	if a == HunkHash("b.rs", lines("x"), lines("y")) {
		t.Error("other path, same hash")
	}
	if HunkHash("a.rs", lines("x\ny"), nil) == HunkHash("a.rs", lines("x"), lines("y")) {
		t.Error("lines moved between sides, same hash")
	}

	dir := fmt.Sprintf("/tmp/ribbon-reviewed-%d", os.Getpid())
	os.RemoveAll(dir)
	file := ReviewedFile(filepath.Join(dir, ".ribbon/notes.json"))
	try.E(Set(file, []Change{{a, "a.rs"}, {"b", "b.rs"}}, true))
	if got := Load(file); !reflect.DeepEqual(got, map[string]bool{a: true, "b": true}) {
		t.Errorf("load = %v", got)
	}
	try.E(Set(file, []Change{{a, "a.rs"}}, false))
	if got := Load(file); !reflect.DeepEqual(got, map[string]bool{"b": true}) {
		t.Errorf("load = %v", got)
	}
	os.RemoveAll(dir)
}
