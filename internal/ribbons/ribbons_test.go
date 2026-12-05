package ribbons

import (
	"os"
	"strings"
	"testing"

	"ribbon/internal/highlight"
	"ribbon/internal/model"

	"github.com/dsnet/try"
)

var testColors = RibbonColors{
	Background: &highlight.Rgb{0, 0, 0},
	Insert:     highlight.Rgb{0, 255, 0},
	Delete:     highlight.Rgb{255, 0, 0},
}

func view(rows uint16) View {
	return View{LeftTop: 0, RightTop: 0, Columns: 6, Rows: rows, CellWidth: 10, CellHeight: 20}
}

func TestDrawsAnInsertRibbonAndLeavesOtherRowsEmpty(t *testing.T) {
	blocks := []model.Block{{A0: 2, A1: 2, B0: 2, B1: 5}}
	pixmap, ok := Rasterize(blocks, nil, view(8), &testColors)
	if !ok {
		t.Fatal("no pixmap")
	}
	at := func(x, y uint32) uint8 {
		p, ok := pixmap.Pixel(x, y)
		if !ok {
			t.Fatalf("no pixel %d,%d", x, y)
		}
		return p.G
	}
	if at(30, 10) != 0 {
		t.Error("row 0 has no ribbon")
	}
	if at(55, 3*20+10) <= 60 {
		t.Error("right side of row 3 is inside the band")
	}
}

// TestDumpFrame writes one frame to look at: `RIBBON_DUMP=/path/frame.png go test -run DumpFrame`.
func TestDumpFrame(t *testing.T) {
	defer try.F(t.Fatal)
	path := os.Getenv("RIBBON_DUMP")
	if path == "" {
		t.Skip("set RIBBON_DUMP to write a frame")
	}
	blocks := []model.Block{{A0: 2, A1: 3, B0: 2, B1: 9}, {A0: 12, A1: 16, B0: 18, B1: 19}, {A0: 20, A1: 22, B0: 22, B1: 22}}
	colors := RibbonColors{Background: &highlight.Rgb{43, 48, 59}, Insert: highlight.Rgb{98, 186, 108}, Delete: highlight.Rgb{224, 98, 88}}
	pixmap, _ := Rasterize(blocks, nil, view(26), &colors)
	png := try.E1(pixmap.EncodePNG())
	try.E(os.WriteFile(path, png, 0o644))
}

func TestQuietRibbonsAreFainterAndRiskyOnesHaveOrangeEdges(t *testing.T) {
	blocks := []model.Block{{A0: 0, A1: 2, B0: 0, B1: 2}}
	fill := func(e Emphasis) (uint16, uint16) {
		pixmap, _ := Rasterize(blocks, []Emphasis{e}, view(4), &testColors)
		p, _ := pixmap.Pixel(30, 20)
		c := p.Demultiply()
		return uint16(c.R), uint16(c.G)
	}
	nr, ng := fill(Normal)
	qr, qg := fill(Quiet)
	if qr+qg <= 0 || qr+qg >= nr+ng {
		t.Errorf("quiet %d+%d, normal %d+%d", qr, qg, nr, ng)
	}
	pixmap, _ := Rasterize(blocks, []Emphasis{Risky}, view(4), &testColors)
	p, _ := pixmap.Pixel(30, 1)
	edge := p.Demultiply()
	if edge.R != 255 || edge.G <= 100 || edge.B >= 60 {
		t.Errorf("edge %+v", edge)
	}
}

func TestKittyCommandNamesCellsAndChunksPayload(t *testing.T) {
	// A Retina-sized frame: 6 columns x 60 rows at 18x38 px per cell.
	big := View{LeftTop: 0, RightTop: 0, Columns: 6, Rows: 60, CellWidth: 18, CellHeight: 38}
	blocks := []model.Block{{A0: 2, A1: 3, B0: 2, B1: 40}, {A0: 45, A1: 50, B0: 41, B1: 42}}
	colors := RibbonColors{Background: &highlight.Rgb{43, 48, 59}, Insert: highlight.Rgb{0, 200, 0}, Delete: highlight.Rgb{200, 0, 0}}
	pixmap, _ := Rasterize(blocks, nil, big, &colors)
	sequence := KittyPlace(pixmap, 40, 1, big)
	if !strings.HasPrefix(sequence, "\x1b[2;41H\x1b_Ga=T,f=100,i=") {
		t.Error("prefix")
	}
	if !strings.Contains(sequence, "c=6,r=60,C=1,q=2,m=1;") {
		t.Error("first chunk")
	}
	if !strings.HasSuffix(sequence, "\x1b\\") {
		t.Error("suffix")
	}
	if !strings.Contains(sequence, "\x1b_Gm=0,q=2;") {
		t.Error("last chunk")
	}
	raw := len(pixmap.Data()) * 4 / 3
	if len(sequence)*10 >= raw {
		t.Errorf("PNG frame %d bytes vs raw %d", len(sequence), raw)
	}
}

// TestRasterizesRandomViewsWithoutPanic draws many random frames, far scrolled and tiny ones
// included.
func TestRasterizesRandomViewsWithoutPanic(t *testing.T) {
	seed := uint64(88172645463325252)
	next := func(n int) int {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return int(seed % uint64(n))
	}
	for range 1000 {
		v := View{LeftTop: next(5000), RightTop: next(5000), Columns: uint16(1 + next(12)), Rows: uint16(1 + next(60)), CellWidth: uint16(1 + next(20)), CellHeight: uint16(1 + next(40))}
		var blocks []model.Block
		var emphasis []Emphasis
		for range 1 + next(6) {
			a0 := v.LeftTop + next(int(v.Rows)+40) - 20
			b0 := v.RightTop + next(int(v.Rows)+40) - 20
			blocks = append(blocks, model.Block{A0: max(a0, 0), A1: max(a0, 0) + next(10), B0: max(b0, 0), B1: max(b0, 0) + next(10)})
			emphasis = append(emphasis, Emphasis(next(3)))
		}
		colors := testColors
		if next(3) == 0 {
			colors.Background = nil
		}
		Rasterize(blocks, emphasis, v, &colors)
		HalfBlocks(blocks, emphasis, v, &colors)
	}
}
