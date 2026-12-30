package main

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	botlerAccentLight = s.Hex("#2568BE")
	botlerAccentDark  = s.Hex("#6AAAF5")

	// The package-level names below alias windowTokens so that older call
	// sites keep reading one source of truth.
	sidebarBG  = tokens.Sidebar
	textFaint  = tokens.TextFaint
	accentSoft = tokens.AccentSoft
	cardShadow = s.BoxShadow{Y: 1, Blur: 4, Color: s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(0, 0, 0, 0.35))}
	// cardShadowSoft and cardShadowLifted are the two layers of a window
	// card's shadow: a tight contact shadow and a lifted one, as Mojian's
	// cards and panes draw them.
	cardShadowSoft   = s.BoxShadow{Y: 1, Blur: 2, Color: tokens.CardShadow}
	cardShadowLifted = s.BoxShadow{Y: 6, Blur: 22, Spread: -2, Color: tokens.CardShadow}
	// shadowDialog is the deeper shadow of modal sheets floating over a
	// dimmed backdrop.
	shadowDialog = s.BoxShadow{Y: 14, Blur: 40, Color: s.LightDark(s.RGBA(17, 20, 23, 0.20), s.RGBA(0, 0, 0, 0.62))}
	// shadowFocused lifts popovers and floating overlays above content.
	shadowFocused = s.BoxShadow{Y: 6, Blur: 20, Color: s.LightDark(s.RGBA(17, 20, 23, 0.14), s.RGBA(0, 0, 0, 0.45))}
	gradLight     = &ui.LinearGradient{Angle: 135, Stops: []ui.GradientStop{{Color: s.Hex("#FAFBF8"), At: 0}, {Color: s.Hex("#ECEEE8"), At: 1}}}
	gradDark      = &ui.LinearGradient{Angle: 135, Stops: []ui.GradientStop{{Color: s.Hex("#171A1B"), At: 0}, {Color: s.Hex("#0B0D0E"), At: 1}}}
	glowLight     = &ui.RadialGradient{Center: ui.Point{X: 0.82, Y: 0.02}, Stops: []ui.GradientStop{{Color: s.RGBA(255, 255, 255, 0.55), At: 0}, {Color: s.Transparent, At: 1}}}
	glowDark      = &ui.RadialGradient{Center: ui.Point{X: 0.82, Y: 0.02}, Stops: []ui.GradientStop{{Color: s.RGBA(106, 170, 245, 0.08), At: 0}, {Color: s.Transparent, At: 1}}}
	botlerLight   = newBotlerTheme(false)
	botlerDark    = newBotlerTheme(true)

	// The lane colors mark what is what on the timeline: the user's node
	// and the agent's node stand apart, and each project keeps a chip in
	// one lane color, as branches do on a graph.
	laneSky    = s.LightDark(s.Hex("#2E78D2"), s.Hex("#6AAAF5"))
	laneJade   = s.LightDark(s.Hex("#1F9D73"), s.Hex("#3FCF98"))
	laneRose   = s.LightDark(s.Hex("#D94A72"), s.Hex("#F2769A"))
	laneOchre  = s.LightDark(s.Hex("#C08A14"), s.Hex("#E7B445"))
	laneViolet = s.LightDark(s.Hex("#7C5CD0"), s.Hex("#A891F0"))

	// lanePalettes holds the colors of each lane: the solid dot, the chip
	// text, its tinted face and its outline. The light text is a step
	// deeper and the dark one a step lighter than the lane color itself,
	// so 11px chip text keeps a readable contrast on its tint.
	lanePalettes = []lanePalette{
		{
			dot:    laneSky,
			text:   s.LightDark(s.Hex("#2167BC"), s.Hex("#8FC4FA")),
			face:   s.LightDark(s.Hex("#EAF2FA"), s.Hex("#24313E")),
			border: s.LightDark(s.Hex("#CDDFF4"), s.Hex("#37516F")),
		},
		{
			dot:    laneJade,
			text:   s.LightDark(s.Hex("#167A59"), s.Hex("#78DCBB")),
			face:   s.LightDark(s.Hex("#E9F5F1"), s.Hex("#1D372F")),
			border: s.LightDark(s.Hex("#C9E7DD"), s.Hex("#26604B")),
		},
		{
			dot:    laneRose,
			text:   s.LightDark(s.Hex("#B0375A"), s.Hex("#F59BB5")),
			face:   s.LightDark(s.Hex("#FBEDF1"), s.Hex("#3A292F")),
			border: s.LightDark(s.Hex("#F6D4DD"), s.Hex("#6B3D4C")),
		},
		{
			dot:    laneOchre,
			text:   s.LightDark(s.Hex("#94670A"), s.Hex("#F0C868")),
			face:   s.LightDark(s.Hex("#F9F3E8"), s.Hex("#383322")),
			border: s.LightDark(s.Hex("#F0E3C7"), s.Hex("#67552B")),
		},
		{
			dot:    laneViolet,
			text:   s.LightDark(s.Hex("#6242B8"), s.Hex("#C3B2F5")),
			face:   s.LightDark(s.Hex("#F2EFFA"), s.Hex("#2E2D3D")),
			border: s.LightDark(s.Hex("#E0D8F4"), s.Hex("#4F486D")),
		},
	}
)

// lanePalette is the set of colors a lane wears: a solid dot, and the
// text, tinted face and outline of a chip.
type lanePalette struct {
	dot    s.Color
	text   s.Color
	face   s.Color
	border s.Color
}

func newBotlerTheme(dark bool) *ui.Theme {
	var t *ui.Theme
	if dark {
		t = ui.DarkTheme()
	} else {
		t = ui.LightTheme()
	}
	t.Radius = 6
	t.FontSize = 13
	t.Spacing = 4
	t.Background = tokenColor(tokens.Background, dark)
	t.Surface = tokenColor(tokens.Surface, dark)
	t.SurfaceHover = tokenColor(tokens.SurfaceHover, dark)
	t.SurfacePressed = tokenColor(tokens.SurfacePressed, dark)
	t.Border = tokenColor(tokens.Border, dark)
	t.BorderStrong = tokenColor(tokens.BorderStrong, dark)
	t.Text = tokenColor(tokens.Text, dark)
	t.TextMuted = tokenColor(tokens.TextMuted, dark)
	t.Accent = tokenColor(tokens.Accent, dark)
	t.AccentHover = tokenColor(tokens.AccentHover, dark)
	t.AccentPressed = tokenColor(tokens.AccentPressed, dark)
	t.AccentText = tokenColor(tokens.AccentText, dark)
	t.Danger = tokenColor(tokens.Danger, dark)
	t.Warning = tokenColor(tokens.Warning, dark)
	t.Success = tokenColor(tokens.Success, dark)
	t.Selection = tokenColor(tokens.Selection, dark)
	t.Focus = tokenColor(tokens.Focus, dark)
	// Tooltips are used to read values off dense controls such as the
	// activity heatmap cells, so they open quickly and stay warm while
	// the pointer moves from one cell to the next.
	t.TooltipDelay = 120 * time.Millisecond
	t.TooltipWarm = 1500 * time.Millisecond
	return t
}

// applyTheme installs Botler's themes on the window, following the
// appearance preference (system, light or dark) and accessibility
// preferences while keeping Botler's fixed accent color.
func applyTheme(c *ui.Context) {
	c.Root().Style(s.Background(s.Transparent))
	ui.Effect(func() {
		prefs := c.Preferences()
		c.SetThemes(
			botlerLight.WithPreferences(prefs).WithAccent(botlerAccentLight),
			botlerDark.WithPreferences(prefs).WithAccent(botlerAccentDark),
		)
	})
}

// normalizeAppearance returns the canonical appearance preference:
// "system" for anything unrecognized, so a hand-edited profile cannot
// leave the UI in an unknown state.
func normalizeAppearance(preference string) string {
	switch preference {
	case "light", "dark":
		return preference
	default:
		return "system"
	}
}

// appearanceSource maps the profile's appearance preference to the native
// theme source, so title bars, menus and the window background follow the
// same light or dark world as the page.
func appearanceSource(preference string) mygo.ThemeSource {
	switch normalizeAppearance(preference) {
	case "light":
		return mygo.ThemeLight
	case "dark":
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

// applyAppearance tells the native side which appearance to follow. It is
// called before the windows are created and whenever the preference
// changes.
func applyAppearance(preference string) {
	mygo.Theme.SetSource(appearanceSource(preference))
}

// windowBackground is the light-dark pair the window paints before its
// page does, matching the page background so no other color flashes on
// startup.
const windowBackground = "light-dark(#F6F7F4, #0F1112)"

func backdropStyle() s.Attr {
	return s.Dynamic(func() s.Attr {
		g := ui.Gradient(gradLight)
		if ui.Current().Theme().Dark {
			g = gradDark
		}
		return s.Of(s.Background(s.Transparent), ui.GradientFill(g))
	})
}

func backdropGlow() ui.Element {
	return ui.Box().PassThrough(true).Style(s.Dynamic(func() s.Attr {
		var g ui.Gradient = glowLight
		if ui.Current().Theme().Dark {
			g = glowDark
		}
		return s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(520), s.Height(360), ui.GradientFill(g))
	}))
}
