package repeats

import (
	"reflect"
	"testing"

	"ribbon/internal/model"
)

func TestGroupsTheSameEditInDifferentLinesAndFiles(t *testing.T) {
	a := model.New("let a = fetch(url);\nkeep\nreturn fetch(url);\n", "let a = fetch(url, ctx);\nkeep\nreturn fetch(url, ctx);\n")
	// Two lines in one change, each with the edit: one more place, not a new edit.
	b := model.New("x\nfoo(fetch(url))\nbar(fetch(url))\ny\n", "x\nfoo(fetch(url, ctx))\nbar(fetch(url, ctx))\ny\n")
	c := model.New("count = 1\n", "count = 2\n")
	groups := Find([]*model.Model{a, b, c}, func(int, int) bool { return false })
	if len(groups) != 1 {
		t.Fatalf("%v", groups)
	}
	if want := []Place{{0, 0}, {0, 1}, {1, 0}}; !reflect.DeepEqual(groups[0].Places, want) {
		t.Fatalf("places %v", groups[0].Places)
	}
	if groups[0].What != "adds `, ctx`" {
		t.Fatalf("what %q", groups[0].What)
	}
	// Left out (moved code, for example), the rest is still a group of two.
	got := Find([]*model.Model{a, b}, func(file, _ int) bool { return file == 1 })
	if want := []Place{{0, 0}, {0, 1}}; len(got) == 0 || !reflect.DeepEqual(got[0].Places, want) {
		t.Fatalf("got %v", got)
	}
	if got := Find([]*model.Model{a, b}, func(file, block int) bool { return file == 1 || block == 1 }); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestWholeLinesAddedInManyFiles(t *testing.T) {
	a := model.New("use std::io;\nfn a() {}\n", "use std::io;\nuse tracing::info;\nfn a() {}\n")
	b := model.New("fn b() {}\n", "use tracing::info;\nfn b() {}\n")
	groups := Find([]*model.Model{a, b}, func(int, int) bool { return false })
	if len(groups) != 1 {
		t.Fatalf("%v", groups)
	}
	if groups[0].What != "adds `use tracing::info;`" {
		t.Fatalf("what %q", groups[0].What)
	}
}
