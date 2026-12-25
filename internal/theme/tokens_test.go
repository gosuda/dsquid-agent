package theme

import "testing"

func TestWCAG22AAContrastAcrossLightAndDarkPalettes(t *testing.T) {
	for _, pal := range []Palette{Light(), Dark()} {
		pairs := []struct {
			name string
			fg   string
			bg   string
		}{
			{"Ink on Canvas", pal.Ink, pal.Canvas},
			{"Ink on Surface", pal.Ink, pal.Surface},
			{"SecondaryInk on Surface", pal.SecondaryInk, pal.Surface},
			{"SecondaryInk on Canvas", pal.SecondaryInk, pal.Canvas},
			{"Accent vs Surface", pal.Accent, pal.Surface},
			{"Caution vs Surface", pal.Caution, pal.Surface},
			{"Danger vs Surface", pal.Danger, pal.Surface},
		}
		for _, tc := range pairs {
			ratio := ContrastRatio(tc.fg, tc.bg)
			if ratio < 4.5 {
				t.Fatalf("mode %s pair %s (%s on %s) failed WCAG 2.2 AA 4.5:1 contrast: got %.2f",
					pal.Mode, tc.name, tc.fg, tc.bg, ratio)
			}
		}
	}
}
