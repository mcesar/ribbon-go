package ribbons

import (
	"testing"

	"ribbon/internal/model"
)

// BenchmarkKittyFrame is one Kitty frame of a typical view: rasterize, then encode.
func BenchmarkKittyFrame(b *testing.B) {
	var blocks []model.Block
	for i := range 20 {
		blocks = append(blocks, model.Block{A0: i * 5, A1: i*5 + 2, B0: i*5 + 1, B1: i*5 + 4})
	}
	v := View{Columns: 10, Rows: 50, CellWidth: 18, CellHeight: 36}
	for b.Loop() {
		pixmap, _ := Rasterize(blocks, nil, v, &testColors)
		KittyPlace(pixmap, 0, 0, v)
	}
}
