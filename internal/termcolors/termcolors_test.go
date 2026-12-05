package termcolors

import (
	"testing"

	"ribbon/internal/highlight"
)

func TestParsesRepliesInAnyOrder(t *testing.T) {
	reply := "\x1b]10;rgb:cafe/d3d3/f5f5\x1b\\\x1b]4;2;rgb:a6a6/dada/9595\x1b\\\x1b]11;rgb:2424/2727/3a3a\x1b\\\x1b]4;1;rgb:ed/87/96\x07\x1b[?62;22c"
	colors := parse(reply)
	check := func(name string, got, want *highlight.Rgb) {
		t.Helper()
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("foreground", colors.Foreground, &highlight.Rgb{0xca, 0xd3, 0xf5})
	check("background", colors.Background, &highlight.Rgb{0x24, 0x27, 0x3a})
	check("green", colors.Green, &highlight.Rgb{0xa6, 0xda, 0x95})
	check("red", colors.Red, &highlight.Rgb{0xed, 0x87, 0x96})
	check("blue", colors.Blue, nil)
	if colors.KittyGraphics {
		t.Error("kitty graphics")
	}
	if !parse("\x1b_Gi=31;OK\x1b\\\x1b[?62c").KittyGraphics {
		t.Error("kitty OK not found")
	}
	if !hasDeviceAttributes([]byte(reply)) {
		t.Error("device attributes not found")
	}
}
