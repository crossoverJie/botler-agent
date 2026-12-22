package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	botlerAccentLight = s.Hex("#3D63E8")
	botlerAccentDark  = s.Hex("#7B93FF")

	sidebarBG   = s.LightDark(s.Hex("#ECEEF4"), s.Hex("#141418"))
	textFaint   = s.LightDark(s.Hex("#9A9AA5"), s.Hex("#7C7C88"))
	cardShadow  = s.BoxShadow{Y: 1, Blur: 4, Color: s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(0, 0, 0, 0.35))}
	gradLight   = &ui.LinearGradient{Angle: 135, Stops: []ui.GradientStop{{Color: s.Hex("#F8F9FC"), At: 0}, {Color: s.Hex("#EBEEF4"), At: 1}}}
	gradDark    = &ui.LinearGradient{Angle: 135, Stops: []ui.GradientStop{{Color: s.Hex("#16171D"), At: 0}, {Color: s.Hex("#0C0D11"), At: 1}}}
	glowLight   = &ui.RadialGradient{Center: ui.Point{X: 0.82, Y: 0.02}, Stops: []ui.GradientStop{{Color: s.RGBA(255, 255, 255, 0.55), At: 0}, {Color: s.Transparent, At: 1}}}
	glowDark    = &ui.RadialGradient{Center: ui.Point{X: 0.82, Y: 0.02}, Stops: []ui.GradientStop{{Color: s.RGBA(123, 147, 255, 0.08), At: 0}, {Color: s.Transparent, At: 1}}}
	botlerLight = newBotlerTheme(false)
	botlerDark  = newBotlerTheme(true)
)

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
	if dark {
		t.Background = s.Hex("#101014")
		t.Surface = s.Hex("#1B1B21")
		t.SurfaceHover = s.RGBA(255, 255, 255, 0.06)
		t.SurfacePressed = s.RGBA(255, 255, 255, 0.10)
		t.Border = s.RGBA(255, 255, 255, 0.08)
		t.BorderStrong = s.RGBA(255, 255, 255, 0.14)
		t.Text = s.Hex("#ECECF0")
		t.TextMuted = s.Hex("#A0A0AC")
		t.Accent = botlerAccentDark
		t.AccentHover = s.Hex("#93A6FF")
		t.AccentPressed = s.Hex("#697FF2")
		t.AccentText = s.Hex("#0D1020")
		t.Danger = s.Hex("#FF6961")
		t.Warning = s.Hex("#F0A33A")
		t.Success = s.Hex("#4FD17A")
		t.Selection = s.RGBA(123, 147, 255, 0.25)
		t.Focus = botlerAccentDark
	} else {
		t.Background = s.Hex("#F4F5F8")
		t.Surface = s.Hex("#FFFFFF")
		t.SurfaceHover = s.RGBA(0, 0, 0, 0.04)
		t.SurfacePressed = s.RGBA(0, 0, 0, 0.07)
		t.Border = s.RGBA(0, 0, 0, 0.08)
		t.BorderStrong = s.RGBA(0, 0, 0, 0.14)
		t.Text = s.Hex("#1D1D1F")
		t.TextMuted = s.Hex("#6E6E78")
		t.Accent = botlerAccentLight
		t.AccentHover = s.Hex("#3457CC")
		t.AccentPressed = s.Hex("#2C4AB0")
		t.AccentText = s.Hex("#FFFFFF")
		t.Danger = s.Hex("#D93A35")
		t.Warning = s.Hex("#B7791F")
		t.Success = s.Hex("#1F8F55")
		t.Selection = s.RGBA(61, 99, 232, 0.18)
		t.Focus = botlerAccentLight
	}
	return t
}

// applyTheme installs Botler's themes on the window, following the system's
// light/dark appearance and accessibility preferences while keeping Botler's
// fixed accent color.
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
