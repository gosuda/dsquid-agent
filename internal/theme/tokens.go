// Package theme defines unified visual tokens, spacing scales, and accessible
// color roles shared across Agenda's TUI, Native Gio GUI, and Web surfaces
// (UX-013, UX-014).
package theme

import "image/color"

// Mode selects the light or dark surface palette. Both modes preserve the
// identical semantic roles and >= 4.5:1 WCAG AA body text contrast.
type Mode string

const (
	ModeLight Mode = "light"
	ModeDark  Mode = "dark"
)

// Palette holds concrete hex tokens and RGBA values for one theme mode.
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

// Light returns the warm daylight palette grounded in natural surfaces and
// deep botanical contrast while meeting WCAG 2.2 AA contrast ratios.
func Light() Palette {
	return Palette{
		Mode:         ModeLight,
		Canvas:       "#F2EBE1",
		Surface:      "#FAF8F2",
		SurfaceWarm:  "#D9C3B0",
		Border:       "#C8B5A2",
		Ink:          "#2B2625",
		SecondaryInk: "#5C514A",
		Accent:       "#1E420B",
		AccentWarm:   "#8C6547",
		AccentSoft:   "#E6E0D6",
		Caution:      "#7A4F2B",
		Danger:       "#8B2E24",
		Protected:    "#405E45",
	}
}

// Dark returns the evening low-sensory palette using the same semantic roles.
func Dark() Palette {
	return Palette{
		Mode:         ModeDark,
		Canvas:       "#1D1918",
		Surface:      "#2B2625",
		SurfaceWarm:  "#3A322F",
		Border:       "#524640",
		Ink:          "#F2EBE1",
		SecondaryInk: "#D9C3B0",
		Accent:       "#9BC482",
		AccentWarm:   "#C99E7C",
		AccentSoft:   "#332D2B",
		Caution:      "#E0B07E",
		Danger:       "#E58F84",
		Protected:    "#87B38D",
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
