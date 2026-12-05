package ui

import "testing"

func TestReadsWhatFollowsTheColon(t *testing.T) {
	type result struct {
		path    string
		hasPath bool
		oldSide bool
		rng     [2]int
	}
	parse := func(text string) (result, bool) {
		path, oldSide, rng, err := parseGoto(text)
		if err != nil {
			return result{}, false
		}
		r := result{oldSide: oldSide, rng: rng}
		if path != nil {
			r.path, r.hasPath = *path, true
		}
		return r, true
	}
	cases := []struct {
		text string
		want result
	}{
		{"42", result{"", false, false, [2]int{42, 42}}},
		{" 40-52 ", result{"", false, false, [2]int{40, 52}}},
		{"o7", result{"", false, true, [2]int{7, 7}}},
		{"src/main.rs:3,5", result{"src/main.rs", true, false, [2]int{3, 5}}},
		{"main:o9", result{"main", true, true, [2]int{9, 9}}},
	}
	for _, c := range cases {
		got, ok := parse(c.text)
		if !ok || got != c.want {
			t.Errorf("parseGoto(%q) = %+v, %v; want %+v", c.text, got, ok, c.want)
		}
	}
	for _, text := range []string{"9-3", "0", "main.rs"} {
		if _, ok := parse(text); ok {
			t.Errorf("parseGoto(%q) should fail", text)
		}
	}
}
