// SPDX-License-Identifier: AGPL-3.0-only

package mailtext

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// css is how a browser reads a color.
type css struct {
	r, g, b float64 // 0 to 255
	// clear: fully transparent. unknown: a color, but this code can't work out which.
	// picture: there is no one color, as behind text on a picture.
	clear, unknown, picture bool
}

// nearly is the most two colors may differ, in each part, to look the same.
const nearly = 12

func (c css) looksLike(o css) bool {
	switch {
	case c.picture || o.picture:
		return false
	case c.unknown || o.unknown:
		// Mail hardly ever has such colors, so text that nobody can judge is left out.
		return true
	}
	return math.Abs(c.r-o.r) <= nearly && math.Abs(c.g-o.g) <= nearly && math.Abs(c.b-o.b) <= nearly
}

// parseColor reads a color. ok is false for something that is none, which a browser
// ignores.
func parseColor(v string) (c css, ok bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if rgb, found := named[v]; found {
		return css{r: float64(rgb >> 16), g: float64(rgb >> 8 & 0xff), b: float64(rgb & 0xff)}, true
	}
	if v == "transparent" {
		return css{clear: true}, true
	}
	if h, found := strings.CutPrefix(v, "#"); found {
		return parseHex(h)
	}
	name, args, found := strings.Cut(v, "(")
	if !found || !strings.HasSuffix(args, ")") {
		return c, false
	}
	args = strings.TrimSpace(strings.TrimSuffix(args, ")"))
	parts := strings.FieldsFunc(args, func(r rune) bool { return r == ',' || r == '/' || r == ' ' })
	switch strings.TrimSpace(name) {
	case "rgb", "rgba", "hsl", "hsla":
		if strings.Contains(args, "calc(") || strings.Contains(args, "var(") {
			return css{unknown: true}, true
		}
		if len(parts) != 3 && len(parts) != 4 {
			return c, false
		}
	case "var":
		return css{unknown: true}, strings.HasPrefix(args, "--")
	case "hwb":
		if len(parts) != 3 && len(parts) != 4 || !allNumbers(parts) {
			return c, false
		}
		var n [4]float64
		for i, p := range parts {
			n[i], _ = strconv.ParseFloat(strings.TrimRight(p, "%deg"), 64)
		}
		w, b := n[1]/100, n[2]/100
		if w+b > 1 {
			w, b = w/(w+b), b/(w+b)
		}
		c.r, c.g, c.b = fromHSL(n[0], 1, 0.5)
		c.r, c.g, c.b = c.r*(1-w-b)+255*w, c.g*(1-w-b)+255*w, c.b*(1-w-b)+255*w
		c.clear = len(parts) == 4 && n[3] <= 0
		return c, true
	case "lab", "lch", "oklab", "oklch":
		return css{unknown: true}, len(parts) >= 3 && allNumbers(parts)
	case "color":
		return css{unknown: true}, len(parts) >= 4 && allNumbers(parts[1:])
	case "color-mix":
		return css{unknown: true}, strings.HasPrefix(args, "in ")
	case "light-dark":
		return css{unknown: true}, len(parts) >= 2
	default:
		return c, false
	}
	var n [4]float64
	for i, p := range parts {
		num, pct := strings.CutSuffix(p, "%")
		num = strings.TrimSuffix(num, "deg")
		if num == "none" {
			continue
		}
		f, err := strconv.ParseFloat(num, 64)
		if err != nil || !cssNumber.MatchString(num) {
			return css{}, false
		}
		if pct && i < 3 && name[0] == 'r' {
			f *= 2.55
		}
		n[i] = f
	}
	c.clear = len(parts) == 4 && n[3] <= 0
	if name[0] == 'r' {
		c.r, c.g, c.b = clamp(n[0]), clamp(n[1]), clamp(n[2])
		return c, true
	}
	c.r, c.g, c.b = fromHSL(n[0], min(max(n[1], 0), 100)/100, min(max(n[2], 0), 100)/100)
	return c, true
}

// cssNumber leaves out what only Go reads as a number, such as "inf" and "0x1p4".
var cssNumber = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?$`)

func allNumbers(parts []string) bool {
	for _, p := range parts {
		p = strings.TrimSuffix(strings.TrimSuffix(p, "%"), "deg")
		if p != "none" && !cssNumber.MatchString(p) {
			return false
		}
	}
	return true
}

func clamp(f float64) float64 { return min(max(f, 0), 255) }

func parseHex(h string) (css, bool) {
	if len(h) == 3 || len(h) == 4 {
		long := ""
		for _, d := range h {
			long += string(d) + string(d)
		}
		h = long
	}
	if len(h) != 6 && len(h) != 8 {
		return css{}, false
	}
	n, err := strconv.ParseUint(h, 16, 64)
	if err != nil {
		return css{}, false
	}
	var c css
	if len(h) == 8 {
		c.clear = n&0xff == 0
		n >>= 8
	}
	c.r, c.g, c.b = float64(n>>16), float64(n>>8&0xff), float64(n&0xff)
	return c, true
}

func fromHSL(h, s, l float64) (r, g, b float64) {
	a := s * min(l, 1-l)
	part := func(n float64) float64 {
		k := math.Mod(math.Mod(n+h/30, 12)+12, 12)
		return 255 * (l - a*max(-1, min(k-3, 9-k, 1)))
	}
	return part(0), part(8), part(4)
}

// named are the color names of CSS.
var named = map[string]uint32{
	"aliceblue":            0xf0f8ff,
	"antiquewhite":         0xfaebd7,
	"aqua":                 0x00ffff,
	"aquamarine":           0x7fffd4,
	"azure":                0xf0ffff,
	"beige":                0xf5f5dc,
	"bisque":               0xffe4c4,
	"black":                0x000000,
	"blanchedalmond":       0xffebcd,
	"blue":                 0x0000ff,
	"blueviolet":           0x8a2be2,
	"brown":                0xa52a2a,
	"burlywood":            0xdeb887,
	"cadetblue":            0x5f9ea0,
	"chartreuse":           0x7fff00,
	"chocolate":            0xd2691e,
	"coral":                0xff7f50,
	"cornflowerblue":       0x6495ed,
	"cornsilk":             0xfff8dc,
	"crimson":              0xdc143c,
	"cyan":                 0x00ffff,
	"darkblue":             0x00008b,
	"darkcyan":             0x008b8b,
	"darkgoldenrod":        0xb8860b,
	"darkgray":             0xa9a9a9,
	"darkgreen":            0x006400,
	"darkgrey":             0xa9a9a9,
	"darkkhaki":            0xbdb76b,
	"darkmagenta":          0x8b008b,
	"darkolivegreen":       0x556b2f,
	"darkorange":           0xff8c00,
	"darkorchid":           0x9932cc,
	"darkred":              0x8b0000,
	"darksalmon":           0xe9967a,
	"darkseagreen":         0x8fbc8f,
	"darkslateblue":        0x483d8b,
	"darkslategray":        0x2f4f4f,
	"darkslategrey":        0x2f4f4f,
	"darkturquoise":        0x00ced1,
	"darkviolet":           0x9400d3,
	"deeppink":             0xff1493,
	"deepskyblue":          0x00bfff,
	"dimgray":              0x696969,
	"dimgrey":              0x696969,
	"dodgerblue":           0x1e90ff,
	"firebrick":            0xb22222,
	"floralwhite":          0xfffaf0,
	"forestgreen":          0x228b22,
	"fuchsia":              0xff00ff,
	"gainsboro":            0xdcdcdc,
	"ghostwhite":           0xf8f8ff,
	"gold":                 0xffd700,
	"goldenrod":            0xdaa520,
	"gray":                 0x808080,
	"green":                0x008000,
	"greenyellow":          0xadff2f,
	"grey":                 0x808080,
	"honeydew":             0xf0fff0,
	"hotpink":              0xff69b4,
	"indianred":            0xcd5c5c,
	"indigo":               0x4b0082,
	"ivory":                0xfffff0,
	"khaki":                0xf0e68c,
	"lavender":             0xe6e6fa,
	"lavenderblush":        0xfff0f5,
	"lawngreen":            0x7cfc00,
	"lemonchiffon":         0xfffacd,
	"lightblue":            0xadd8e6,
	"lightcoral":           0xf08080,
	"lightcyan":            0xe0ffff,
	"lightgoldenrodyellow": 0xfafad2,
	"lightgray":            0xd3d3d3,
	"lightgreen":           0x90ee90,
	"lightgrey":            0xd3d3d3,
	"lightpink":            0xffb6c1,
	"lightsalmon":          0xffa07a,
	"lightseagreen":        0x20b2aa,
	"lightskyblue":         0x87cefa,
	"lightslategray":       0x778899,
	"lightslategrey":       0x778899,
	"lightsteelblue":       0xb0c4de,
	"lightyellow":          0xffffe0,
	"lime":                 0x00ff00,
	"limegreen":            0x32cd32,
	"linen":                0xfaf0e6,
	"magenta":              0xff00ff,
	"maroon":               0x800000,
	"mediumaquamarine":     0x66cdaa,
	"mediumblue":           0x0000cd,
	"mediumorchid":         0xba55d3,
	"mediumpurple":         0x9370db,
	"mediumseagreen":       0x3cb371,
	"mediumslateblue":      0x7b68ee,
	"mediumspringgreen":    0x00fa9a,
	"mediumturquoise":      0x48d1cc,
	"mediumvioletred":      0xc71585,
	"midnightblue":         0x191970,
	"mintcream":            0xf5fffa,
	"mistyrose":            0xffe4e1,
	"moccasin":             0xffe4b5,
	"navajowhite":          0xffdead,
	"navy":                 0x000080,
	"oldlace":              0xfdf5e6,
	"olive":                0x808000,
	"olivedrab":            0x6b8e23,
	"orange":               0xffa500,
	"orangered":            0xff4500,
	"orchid":               0xda70d6,
	"palegoldenrod":        0xeee8aa,
	"palegreen":            0x98fb98,
	"paleturquoise":        0xafeeee,
	"palevioletred":        0xdb7093,
	"papayawhip":           0xffefd5,
	"peachpuff":            0xffdab9,
	"peru":                 0xcd853f,
	"pink":                 0xffc0cb,
	"plum":                 0xdda0dd,
	"powderblue":           0xb0e0e6,
	"purple":               0x800080,
	"rebeccapurple":        0x663399,
	"red":                  0xff0000,
	"rosybrown":            0xbc8f8f,
	"royalblue":            0x4169e1,
	"saddlebrown":          0x8b4513,
	"salmon":               0xfa8072,
	"sandybrown":           0xf4a460,
	"seagreen":             0x2e8b57,
	"seashell":             0xfff5ee,
	"sienna":               0xa0522d,
	"silver":               0xc0c0c0,
	"skyblue":              0x87ceeb,
	"slateblue":            0x6a5acd,
	"slategray":            0x708090,
	"slategrey":            0x708090,
	"snow":                 0xfffafa,
	"springgreen":          0x00ff7f,
	"steelblue":            0x4682b4,
	"tan":                  0xd2b48c,
	"teal":                 0x008080,
	"thistle":              0xd8bfd8,
	"tomato":               0xff6347,
	"turquoise":            0x40e0d0,
	"violet":               0xee82ee,
	"wheat":                0xf5deb3,
	"white":                0xffffff,
	"whitesmoke":           0xf5f5f5,
	"yellow":               0xffff00,
	"yellowgreen":          0x9acd32,
}
