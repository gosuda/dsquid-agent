// Package theme defines unified visual tokens, spacing scales, accessible
// contrast verification, and color roles shared across Agenda's TUI, Native
// Gio GUI, and Web surfaces (UX-013, UX-014).
package theme

import (
	"image/color"
	"math"
)

// Mode selects the light or dark surface palette. Both modes preserve the
// identical semantic roles and >= 4.5:1 WCAG 2.2 AA body text contrast.
type Mode string

const (
	ModeLight Mode = "light"
	ModeDark  Mode = "dark"
)

// Palette holds concrete hex tokens for one theme mode.
type Palette struct {
	Mode Mode `json:"mode"`

	Canvas       string `json:"canvas"`
	Surface      string `json:"surface"`
	SurfaceWarm  string `json:"surface_warm"`
	Border       string `json:"border"`
	Ink          string `json:"ink"`
	SecondaryInk string `json:"secondary_ink"`
	Accent       string `json:"accent"`
	AccentWarm   string `json:"accent_warm"`
	AccentSoft   string `json:"accent_soft"`
	Caution      string `json:"caution"`
	Danger       string `json:"danger"`
	Protected    string `json:"protected"`
}

// SpacingScale follows the UX-013 rhythm: 4, 8, 12, 16, 24, 32, 48, 64.
var SpacingScale = [8]int{4, 8, 12, 16, 24, 32, 48, 64}

// MinTouchTargetDp enforces >= 44x44dp coarse pointer targets across GUI/Web.
const MinTouchTargetDp = 44

// Light returns the daylight palette grounded in natural surfaces and deep
// organic contrast while meeting WCAG 2.2 AA >= 4.5:1 contrast ratios.
func Light() Palette {
	return Palette{
		Mode:         ModeLight,
		Canvas:       "#F2EBE1",
		Surface:      "#FAF8F2",
		SurfaceWarm:  "#D9C3B0",
		Border:       "#C4AE9A",
		Ink:          "#2B2625",
		SecondaryInk: "#544842",
		Accent:       "#1E420B",
		AccentWarm:   "#755035",
		AccentSoft:   "#E7DFD3",
		Caution:      "#6E431F",
		Danger:       "#84291F",
		Protected:    "#1E420B",
	}
}

// Dark returns the evening low-sensory palette using identical semantic roles
// and verified >= 4.5:1 WCAG 2.2 AA contrast ratios.
func Dark() Palette {
	return Palette{
		Mode:         ModeDark,
		Canvas:       "#1D1918",
		Surface:      "#2B2625",
		SurfaceWarm:  "#3A322F",
		Border:       "#584B45",
		Ink:          "#F2EBE1",
		SecondaryInk: "#D9C3B0",
		Accent:       "#A8CF90",
		AccentWarm:   "#D9C3B0",
		AccentSoft:   "#352E2C",
		Caution:      "#E8BD8F",
		Danger:       "#F09C91",
		Protected:    "#A8CF90",
	}
}

// ForMode resolves the palette for a requested mode, defaulting to Light.
func ForMode(m Mode) Palette {
	if m == ModeDark {
		return Dark()
	}
	return Light()
}

// MustNRGBA parses a 7-character "#RRGGBB" hex token into color.NRGBA for Gio.
func MustNRGBA(hex string) color.NRGBA {
	if len(hex) != 7 || hex[0] != '#' {
		return color.NRGBA{R: 43, G: 38, B: 37, A: 255}
	}
	r := hexByte(hex[1], hex[2])
	g := hexByte(hex[3], hex[4])
	b := hexByte(hex[5], hex[6])
	return color.NRGBA{R: r, G: g, B: b, A: 255}
}

// ContrastRatio computes the WCAG 2.2 relative luminance contrast ratio (1.0..21.0)
// between two "#RRGGBB" colors (UX-013, UX-014).
func ContrastRatio(fgHex, bgHex string) float64 {
	l1 := relativeLuminance(MustNRGBA(fgHex))
	l2 := relativeLuminance(MustNRGBA(bgHex))
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func relativeLuminance(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func hexByte(hi, lo byte) uint8 {
	return (hexNibble(hi) << 4) | hexNibble(lo)
}

func hexNibble(c byte) uint8 {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	default:
		return 0
	}
}
