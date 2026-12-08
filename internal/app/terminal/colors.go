// Package terminal provides a pure-Go, zero-cgo lightweight PTY + VT100/xterm-256/truecolor
// terminal engine designed for low memory overhead (<8 MB) and dirty-row UI rendering.
package terminal

import "image/color"

// Color is a compact 32-bit packed terminal color requiring zero heap allocations.
// Layout:
//   - 0x00_000000: Default terminal theme foreground/background
//   - 0x01_0000II: Indexed 0..255 xterm palette color
//   - 0x02_RRGGBB: 24-bit Truecolor RGB
type Color uint32

const (
	colorKindMask    uint32 = 0xFF000000
	colorKindDefault uint32 = 0x00000000
	colorKindIndexed uint32 = 0x01000000
	colorKindRGB     uint32 = 0x02000000
)

// DefaultColor represents the terminal's default foreground or background color.
const DefaultColor Color = 0

// IndexedColor constructs a packed 256-color xterm palette entry (0..255).
func IndexedColor(idx uint8) Color {
	return Color(colorKindIndexed | uint32(idx))
}

// RGBColor constructs a packed 24-bit Truecolor value.
func RGBColor(r, g, b uint8) Color {
	return Color(colorKindRGB | uint32(r)<<16 | uint32(g)<<8 | uint32(b))
}

// IsDefault reports whether c uses the theme's default foreground/background.
func (c Color) IsDefault() bool {
	return uint32(c)&colorKindMask == colorKindDefault
}

// IsIndexed reports whether c is a 256-color palette index.
func (c Color) IsIndexed() bool {
	return uint32(c)&colorKindMask == colorKindIndexed
}

// Index returns the 0..255 palette index for an indexed color.
func (c Color) Index() uint8 {
	return uint8(c & 0xFF)
}

// IsRGB reports whether c is a 24-bit Truecolor RGB value.
func (c Color) IsRGB() bool {
	return uint32(c)&colorKindMask == colorKindRGB
}

// RGB extracts the red, green, blue components of a Truecolor value.
func (c Color) RGB() (r, g, b uint8) {
	return uint8((c >> 16) & 0xFF), uint8((c >> 8) & 0xFF), uint8(c & 0xFF)
}

// DefaultPalette16 is a calm, legible default 16-color ANSI palette.
var DefaultPalette16 = [16]color.RGBA{
	{R: 0x1E, G: 0x1E, B: 0x24, A: 0xFF}, // 0 black
	{R: 0xD1, G: 0x4D, B: 0x41, A: 0xFF}, // 1 red
	{R: 0x5B, G: 0x9A, B: 0x5E, A: 0xFF}, // 2 green
	{R: 0xC8, G: 0x91, B: 0x35, A: 0xFF}, // 3 yellow
	{R: 0x43, G: 0x79, B: 0xBD, A: 0xFF}, // 4 blue
	{R: 0x9B, G: 0x5D, B: 0xA8, A: 0xFF}, // 5 magenta
	{R: 0x3B, G: 0x96, B: 0x9B, A: 0xFF}, // 6 cyan
	{R: 0xD4, G: 0xD4, B: 0xD8, A: 0xFF}, // 7 white
	{R: 0x6E, G: 0x6E, B: 0x78, A: 0xFF}, // 8 bright black
	{R: 0xE6, G: 0x6D, B: 0x63, A: 0xFF}, // 9 bright red
	{R: 0x76, G: 0xB8, B: 0x7A, A: 0xFF}, // 10 bright green
	{R: 0xE2, G: 0xB0, B: 0x56, A: 0xFF}, // 11 bright yellow
	{R: 0x68, G: 0x9E, B: 0xDE, A: 0xFF}, // 12 bright blue
	{R: 0xBC, G: 0x7F, B: 0xC9, A: 0xFF}, // 13 bright magenta
	{R: 0x5A, G: 0xB7, B: 0xBC, A: 0xFF}, // 14 bright cyan
	{R: 0xF4, G: 0xF4, B: 0xF7, A: 0xFF}, // 15 bright white
}

// ResolveRGBA resolves c into a concrete color.RGBA using fallback for DefaultColor
// and optional palette (nil uses DefaultPalette16) for ANSI 0..15.
func (c Color) ResolveRGBA(fallback color.RGBA, palette *[16]color.RGBA) color.RGBA {
	switch uint32(c) & colorKindMask {
	case colorKindRGB:
		r, g, b := c.RGB()
		return color.RGBA{R: r, G: g, B: b, A: 0xFF}
	case colorKindIndexed:
		idx := c.Index()
		if idx < 16 {
			if palette != nil {
				return palette[idx]
			}
			return DefaultPalette16[idx]
		}
		if idx < 232 {
			// 6x6x6 xterm color cube
			v := idx - 16
			ri := v / 36
			gi := (v / 6) % 6
			bi := v % 6
			cube := [6]uint8{0x00, 0x5F, 0x87, 0xAF, 0xD7, 0xFF}
			return color.RGBA{R: cube[ri], G: cube[gi], B: cube[bi], A: 0xFF}
		}
		// 24-step grayscale ramp (232..255)
		gray := uint8(8 + int(idx-232)*10)
		return color.RGBA{R: gray, G: gray, B: gray, A: 0xFF}
	default:
		return fallback
	}
}
