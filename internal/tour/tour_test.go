package tour

import (
	"testing"

	"github.com/dsnet/try"
)

func TestReadsStops(t *testing.T) {
	defer try.F(t.Fatal)
	tour := try.E1(Parse(`{"title":"T","stops":[{"path":"a.rs","newRange":[3,5],"text":"Start."},{"path":"b.rs","oldRange":[1,1],"text":"Gone."}]}`))
	if tour.Title == nil || *tour.Title != "T" {
		t.Errorf("title %v", tour.Title)
	}
	if want := (Stop{Path: "a.rs", OldSide: false, Range: [2]int{3, 5}, Text: "Start."}); tour.Stops[0] != want {
		t.Errorf("stop 0 %+v", tour.Stops[0])
	}
	if !tour.Stops[1].OldSide {
		t.Error("stop 1 not old side")
	}
	if _, err := Parse(`{"stops":[{"path":"a.rs"}]}`); err == nil {
		t.Error("no range parsed")
	}
	if _, err := Parse(`{"stops":[{"path":"a.rs","newRange":[5,3]}]}`); err == nil {
		t.Error("reversed range parsed")
	}
}
