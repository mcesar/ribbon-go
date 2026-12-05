package config

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestParsesKeyNames(t *testing.T) {
	cases := []struct {
		spec string
		want uv.Key
	}{
		{"x", uv.Key{Code: 'x', Text: "x"}},
		{"ctrl-d", uv.Key{Code: 'd', Mod: uv.ModCtrl}},
		{"pagedown", uv.Key{Code: uv.KeyPgDown}},
		{"-", uv.Key{Code: '-', Text: "-"}},
	}
	for _, c := range cases {
		got, err := ParseKey(c.spec)
		if err != nil || got != c.want {
			t.Errorf("ParseKey(%q) = %v, %v; want %v", c.spec, got, err, c.want)
		}
	}
	if _, err := ParseKey("nope"); err == nil {
		t.Error("nope parsed")
	}
}

func TestExcludesPaths(t *testing.T) {
	patterns := []string{"*.test.ts", "package-lock.json", "generated", "src/vendor"}
	for _, path := range []string{"a/b/c.test.ts", "x.test.ts", "frontend/package-lock.json", "a/generated/x.rs", "src/vendor/y.c", "app/src/vendor/y.c"} {
		if !Excluded(path, patterns) {
			t.Error(path)
		}
	}
	for _, path := range []string{"a/c.test.tsx", "my-package-lock.json", "generated.rs", "src/vendors/y.c", "c.ts"} {
		if Excluded(path, patterns) {
			t.Error(path)
		}
	}
	if !Excluded("a/b.spec.ts", []string{"*.spec.?s"}) {
		t.Error("a/b.spec.ts")
	}
}
