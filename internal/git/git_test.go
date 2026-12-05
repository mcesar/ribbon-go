package git

import "testing"

func TestParsesModifiedAndRenamedEntries(t *testing.T) {
	raw := []byte(":100644 100644 aaaa bbbb M\x00src/a.ts\x00:100644 100644 cccc dddd R087\x00old/b.ts\x00new/b.ts\x00")
	entries := parseRaw(raw)
	if len(entries) != 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	if entries[0].oldPath != "src/a.ts" || entries[0].newPath != "src/a.ts" {
		t.Errorf("entry 0 = %+v", entries[0])
	}
	if entries[1].oldPath != "old/b.ts" || entries[1].newPath != "new/b.ts" {
		t.Errorf("entry 1 = %+v", entries[1])
	}
	if entries[1].newID != "dddd" {
		t.Errorf("new id = %q", entries[1].newID)
	}
}
