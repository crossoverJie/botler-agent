package main

import s "github.com/egoist/mygo/style"

// windowTokens is Botler's semantic color palette. Components read these
// tokens instead of spelling raw colors, so a theme change touches one
// file and every surface follows. Each token carries its light and dark
// value through s.LightDark, resolved by the frame's appearance.
type windowTokens struct {
	Background, BgTop, BgMid, BgBottom, Sidebar   s.Color
	Card, CardBorder, CardShadow, CardShadowFocus s.Color
	Surface, SurfaceHover, SurfacePressed         s.Color
	Text, TextMuted, TextFaint, IconMuted         s.Color
	Accent, AccentSoft, AccentHover               s.Color
	AccentPressed, AccentText                     s.Color
	Border, BorderStrong, Divider                 s.Color
	Panel, PanelBorder, PanelSel, Sheet           s.Color
	Hover, Pressed                                s.Color
	Track, TrackBorder, TabActive, TabInactive    s.Color
	Selection, Focus                              s.Color
	Backdrop                                      s.Color
	Danger, Warning, Success                      s.Color
	Heat0, Heat1, Heat2, Heat3, Heat4             s.Color
}

var tokens = windowTokens{
	Background: s.LightDark(s.Hex("#F6F7F4"), s.Hex("#0F1112")),
	BgTop:      s.LightDark(s.Hex("#FAFBF8"), s.Hex("#171A1B")),
	BgMid:      s.LightDark(s.Hex("#F1F2EE"), s.Hex("#121516")),
	BgBottom:   s.LightDark(s.Hex("#ECEEE8"), s.Hex("#0B0D0E")),
	Sidebar:    s.LightDark(s.Hex("#ECEEE8"), s.Hex("#141718")),

	// The window's cards float over the gradient background, as Mojian's
	// sidebars and panes do: a quiet card face, a hairline rim and two soft
	// shadows (one tight, one lifted).
	Card:            s.LightDark(s.Hex("#FCFCFA"), s.Hex("#191C1D")),
	CardBorder:      s.LightDark(s.RGBA(17, 20, 23, 0.08), s.RGBA(255, 255, 255, 0.08)),
	CardShadow:      s.LightDark(s.RGBA(48, 36, 48, 0.07), s.RGBA(0, 0, 0, 0.28)),
	CardShadowFocus: s.LightDark(s.RGBA(48, 36, 48, 0.12), s.RGBA(0, 0, 0, 0.45)),

	Surface:        s.LightDark(s.Hex("#FFFFFF"), s.Hex("#171A1B")),
	SurfaceHover:   s.LightDark(s.RGBA(17, 20, 23, 0.04), s.RGBA(255, 255, 255, 0.06)),
	SurfacePressed: s.LightDark(s.RGBA(37, 104, 190, 0.12), s.RGBA(106, 170, 245, 0.18)),

	Text:      s.LightDark(s.Hex("#111417"), s.Hex("#E6E9E6")),
	TextMuted: s.LightDark(s.Hex("#5D646C"), s.Hex("#949B98")),
	TextFaint: s.LightDark(s.Hex("#6E7672"), s.Hex("#8A928E")),
	IconMuted: s.LightDark(s.Hex("#7C837F"), s.Hex("#8E9692")),

	Accent:        s.LightDark(botlerAccentLight, botlerAccentDark),
	AccentSoft:    s.LightDark(s.RGBA(37, 104, 190, 0.10), s.RGBA(106, 170, 245, 0.16)),
	AccentHover:   s.LightDark(s.Hex("#1E59A6"), s.Hex("#85BCF8")),
	AccentPressed: s.LightDark(s.Hex("#184A8A"), s.Hex("#5A9AE8")),
	AccentText:    s.LightDark(s.Hex("#FFFFFF"), s.Hex("#0B1520")),

	Border:       s.LightDark(s.RGBA(17, 20, 23, 0.10), s.RGBA(255, 255, 255, 0.08)),
	BorderStrong: s.LightDark(s.RGBA(17, 20, 23, 0.16), s.RGBA(255, 255, 255, 0.14)),
	Divider:      s.LightDark(s.RGBA(17, 20, 23, 0.08), s.RGBA(255, 255, 255, 0.07)),

	Panel:       s.LightDark(s.Hex("#FCFCFA"), s.Hex("#191C1D")),
	PanelBorder: s.LightDark(s.RGBA(17, 20, 23, 0.09), s.RGBA(255, 255, 255, 0.10)),
	PanelSel:    s.LightDark(s.RGBA(37, 104, 190, 0.12), s.RGBA(106, 170, 245, 0.18)),
	Sheet:       s.LightDark(s.Hex("#FDFDFB"), s.Hex("#1B1E1F")),
	Hover:       s.LightDark(s.RGBA(17, 20, 23, 0.045), s.RGBA(255, 255, 255, 0.07)),
	Pressed:     s.LightDark(s.RGBA(17, 20, 23, 0.075), s.RGBA(255, 255, 255, 0.13)),

	Track:       s.LightDark(s.RGBA(17, 20, 23, 0.05), s.RGBA(255, 255, 255, 0.05)),
	TrackBorder: s.LightDark(s.RGBA(17, 20, 23, 0.08), s.RGBA(255, 255, 255, 0.08)),
	TabActive:   s.LightDark(s.RGBA(255, 255, 255, 0.96), s.RGBA(255, 255, 255, 0.13)),
	TabInactive: s.LightDark(s.RGBA(255, 255, 255, 0.40), s.RGBA(255, 255, 255, 0.04)),

	Selection: s.LightDark(s.RGBA(46, 120, 210, 0.16), s.RGBA(106, 170, 245, 0.22)),
	Focus:     s.LightDark(botlerAccentLight, botlerAccentDark),
	Backdrop:  s.LightDark(s.RGBA(28, 16, 26, 0.18), s.RGBA(0, 0, 0, 0.45)),

	Danger:  s.LightDark(s.Hex("#D04545"), s.Hex("#F06A6A")),
	Warning: s.LightDark(s.Hex("#C08A14"), s.Hex("#E7B445")),
	Success: s.LightDark(s.Hex("#1F9D73"), s.Hex("#3FCF98")),

	// Heatmap cells: Heat0 is a quiet day, Heat1..Heat4 step the brand
	// accent from a faint tint to full strength in both appearances.
	Heat0: s.LightDark(s.RGBA(17, 20, 23, 0.07), s.RGBA(255, 255, 255, 0.07)),
	Heat1: s.LightDark(s.RGBA(37, 104, 190, 0.18), s.RGBA(106, 170, 245, 0.18)),
	Heat2: s.LightDark(s.RGBA(37, 104, 190, 0.38), s.RGBA(106, 170, 245, 0.38)),
	Heat3: s.LightDark(s.RGBA(37, 104, 190, 0.62), s.RGBA(106, 170, 245, 0.62)),
	Heat4: s.LightDark(s.RGBA(37, 104, 190, 0.88), s.RGBA(106, 170, 245, 0.88)),
}

// tokenColor resolves a token to the given appearance, for the places that
// need a plain color rather than a style binding (theme construction and
// tests).
func tokenColor(c s.Color, dark bool) s.Color {
	if light, darkColor, ok := c.Pair(); ok {
		if dark {
			return darkColor
		}
		return light
	}
	return c
}
