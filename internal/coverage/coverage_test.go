package coverage

import "testing"

func TestReadsLcovAndMatchesPaths(t *testing.T) {
	text := "TN:\nSF:/repo/src/a.rs\nDA:1,3\nDA:2,0\nend_of_record\nSF:src/b.ts\nDA:5,0\nend_of_record\n"
	coverage := Parse(text)
	top := "/repo"
	a, ok := coverage.ForPath("src/a.rs", top)
	hits1, has1 := a[1]
	hits2, has2 := a[2]
	if !ok || !has1 || !has2 || hits1 != 3 || hits2 != 0 {
		t.Errorf("a: %v %v", a, ok)
	}
	// A package's own lcov, with paths from the package folder.
	b, ok := coverage.ForPath("frontend/client/src/b.ts", top)
	if hits, has := b[5]; !ok || !has || hits != 0 {
		t.Errorf("b: %v %v", b, ok)
	}
	if _, ok := coverage.ForPath("src/c.rs", top); ok {
		t.Error("c matched")
	}
}
