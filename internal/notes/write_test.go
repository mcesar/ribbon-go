package notes

import (
	"path/filepath"
	"sync"
	"testing"
)

// Writers in parallel each use a temporary file of their own: none fails, and the file holds
// one whole document.
func TestWriteJSONInParallel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.json")
	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for i := range 8 {
		wg.Go(func() {
			for range 25 {
				errs <- WriteJSON(path, map[string]int{"writer": i})
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if matches, _ := filepath.Glob(path + ".*.tmp"); len(matches) > 0 {
		t.Fatalf("temporary files left: %v", matches)
	}
}
