package ui

import (
	"strconv"
	"strings"
	"testing"
)

type styleJSON struct {
	Fg  *string `json:"fg"`
	Bg  *string `json:"bg"`
	Ul  *string `json:"ul"`
	Add uint16  `json:"add"`
	Sub uint16  `json:"sub"`
}

func parseColorName(t *testing.T, name string) Color {
	named := map[string]ColorKind{
		"Reset": ColorReset, "Black": ColorBlack, "Red": ColorRed, "Green": ColorGreen, "Yellow": ColorYellow,
		"Blue": ColorBlue, "Magenta": ColorMagenta, "Cyan": ColorCyan, "Gray": ColorGray, "DarkGray": ColorDarkGray,
		"LightRed": ColorLightRed, "LightGreen": ColorLightGreen, "LightYellow": ColorLightYellow,
		"LightBlue": ColorLightBlue, "LightMagenta": ColorLightMagenta, "LightCyan": ColorLightCyan, "White": ColorWhite,
	}
	if k, ok := named[name]; ok {
		return Color{Kind: k}
	}
	if rest, ok := strings.CutPrefix(name, "I:"); ok {
		n, _ := strconv.Atoi(rest)
		return Indexed(uint8(n))
	}
	if rest, ok := strings.CutPrefix(name, "R:"); ok {
		p := strings.Split(rest, ",")
		r, _ := strconv.Atoi(p[0])
		g, _ := strconv.Atoi(p[1])
		b, _ := strconv.Atoi(p[2])
		return RgbColor(uint8(r), uint8(g), uint8(b))
	}
	t.Fatalf("unknown color %q", name)
	return Color{}
}

func (s styleJSON) style(t *testing.T) Style {
	var st Style
	if s.Fg != nil {
		st.Fg = new(parseColorName(t, *s.Fg))
	}
	if s.Bg != nil {
		st.Bg = new(parseColorName(t, *s.Bg))
	}
	if s.Ul != nil {
		st.Underline = new(parseColorName(t, *s.Ul))
	}
	st.AddModifier = Modifier(s.Add)
	st.SubModifier = Modifier(s.Sub)
	return st
}
