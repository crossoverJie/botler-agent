package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// rem returns a font size that follows the system text scale, relative to
// the default 13 DIP UI font, as MyGo's own widgets do.
func rem(size float32) s.Attr {
	return s.Dynamic(func() s.Attr { return s.FontSize(ui.Current().Theme().Rem(size / 13)) })
}

// Icon button sizes: extra small through large, with their glyph sizes.
// The set mirrors Mojian's so icon-only affordances line up everywhere.
const (
	iconBtnXs, iconGlyphXs = 18, 12
	iconBtnSm, iconGlyphSm = 22, 13
	iconBtnMd, iconGlyphMd = 26, 16
	iconBtnLg, iconGlyphLg = 30, 16
)

// The window's layout follows Mojian's shell: a full-width title bar above
// a padded row holding a sidebar card, a content card and the gaps between
// them, plus the optional status bar along the bottom.
const (
	layoutGap = 8
	// cardRadius is the base corner radius of the cards: the page cards
	// (settings groups) keep it, and the shell cards fall back to it when
	// the window's own corners are not large enough to round them
	// concentrically.
	cardRadius              = 10
	mainSidebarWidth        = 238
	settingsRailWidth       = 216
	settingsContentMaxWidth = 660
	// settingsStackedWidth is the window width below which a setting's
	// title and its control stack instead of sitting side by side, so long
	// names such as BOTLER_CONFIG_DIR never wrap in a narrow window.
	settingsStackedWidth = 780
)

var (
	pageColumn = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	pageBody   = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))

	// cardSurfaceStyle is the face of every shell window container: the
	// main sidebar, the main content and the settings rail share one card
	// look (hairline rim, two soft shadows and clipped corners). Each
	// window applies the radius itself from its own corners, so the cards
	// stay concentric with them (see shellCardRadius).
	cardSurfaceStyle = s.Of(s.Background(tokens.Card), s.BorderWidth(1), s.BorderColor(tokens.CardBorder),
		s.Overflow(s.Clip), s.Shadow(cardShadowSoft), s.Shadow(cardShadowLifted))
	contentRowStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Direction(s.Horizontal),
		s.Align(s.Stretch), s.Padding(layoutGap), s.Gap(layoutGap))
	sidebarListStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.Background(s.Transparent), s.Padding(6, 8))

	pageHeaderStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.MinHeight(44), s.Padding(0, 16),
		s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokens.Divider))
	pageTitleStyle    = s.Of(rem(16), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	sectionTitleStyle = s.Of(rem(13), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	mutedTextStyle    = s.Of(s.TextColor(tokens.TextMuted))
	smallMutedStyle   = s.Of(rem(11), s.TextColor(tokens.TextMuted))
	smallFaintStyle   = s.Of(rem(11), s.TextColor(textFaint))
	sectionLabelStyle = s.Of(rem(10), s.FontWeight(s.Semibold), s.TextColor(textFaint))

	cardBoxStyle = s.Of(s.Width(s.Fill), s.Padding(14), s.Gap(10), s.Radius(10),
		s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border))
	listRowStyle = s.Of(s.Width(s.Fill), s.Padding(10, 12), s.Gap(4), s.Radius(10),
		s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border),
		s.Hover(s.Background(tokens.SurfaceHover)), motionColors)

	fieldInputStyle = s.Of(s.Width(s.Fill))

	bannerStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(8, 16),
		s.Background(tokens.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokens.Divider), s.NoShrink(true),
		motionBanner, bannerEnter, bannerExit)

	chipStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.Padding(2, 8), s.Radius(999),
		s.Background(tokens.SurfaceHover), s.BorderWidth(1), s.BorderColor(tokens.Border))

	iconButtonStyle = s.Of(s.Width(iconBtnLg), s.Height(iconBtnLg), s.Padding(0), s.Radius(6), s.Background(s.Transparent), s.BorderWidth(0),
		s.Hover(s.Background(tokens.SurfaceHover)), s.Pressed(s.Background(tokens.SurfacePressed)), motionColors)
	// titleBarPillHeight is the shared outer height of the two pills in the
	// title bar: the backend chip on the left and the page actions on the
	// right. They share one radius, rim and glass surface, so the bar reads
	// as two matching groups instead of a chip and a few loose buttons.
	titleBarPillHeight = 30
	toolbarButtonStyle = s.Of(s.Height(titleBarPillHeight-4), s.Padding(0, 8), s.Gap(6), s.Radius(999), s.MinWidth(0),
		s.NoShrink(true), s.NoWrap(true), s.Background(s.Transparent),
		s.Hover(s.Background(tokens.SurfaceHover)), s.Pressed(s.Background(tokens.SurfacePressed)), motionColors)
	toolbarIconOnlyStyle = s.Of(s.Width(titleBarPillHeight-4), s.Padding(0))

	// actionTrackStyle groups the title bar's page actions into one pill
	// mirroring the backend chip: the track's 2 DIP padding leaves the
	// buttons 26 DIP tall inside its 30 DIP rim.
	actionTrackStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(2), s.Height(titleBarPillHeight), s.Padding(2),
		s.Radius(999), s.MinWidth(0), s.NoShrink(true))

	// trackChipStyle is a quiet chip in the title bar's track: the backend
	// status and model sit here without competing with the page title.
	trackChipStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Height(titleBarPillHeight), s.Padding(0, 12), s.Radius(999),
		s.MinWidth(0))

	// Setting rows follow Mojian's settings page: a card holding the rows
	// of one section, each row with its title and help on the left and its
	// control on the right.
	settingCardStyle = s.Of(s.Width(s.Fill), s.Background(tokens.Card), s.BorderWidth(1), s.BorderColor(tokens.CardBorder),
		s.Radius(cardRadius), s.Overflow(s.Clip), s.Shadow(cardShadowSoft))
	settingRowStyle            = s.Of(s.Width(s.Fill), s.MinHeight(52), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(16), s.Padding(8, 16), s.NoShrink(true))
	settingRowStackedStyle     = s.Of(s.Width(s.Fill), s.Direction(s.Vertical), s.Gap(10), s.Padding(12, 16), s.NoShrink(true))
	settingRowTextStyle        = s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))
	settingRowTitleStyle       = s.Of(rem(13), s.FontWeight(s.Medium), s.TextColor(tokens.Text))
	settingRowDetailStyle      = s.Of(rem(11.5), s.TextColor(tokens.TextMuted), s.LineHeight(1.35))
	settingRowControlStyle     = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.NoShrink(true))
	settingInfoValueStyle      = s.Of(rem(12), s.TextColor(tokens.TextMuted), s.SingleLine(true), s.MaxWidth(360), s.MinWidth(0))
	settingFieldStyle          = s.Of(s.Width(260), s.NoShrink(true))
	settingCustomBodyStyle     = s.Of(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10))
	settingRowDividerStyle     = s.Of(s.Width(s.Fill), s.Padding(0, 16), s.NoShrink(true))
	settingRowDividerLineStyle = s.Of(s.Width(s.Fill), s.Height(1), s.Background(tokens.Divider))
	// formHelpStyle names the muted detail line used by setting rows and
	// the custom bodies inside a settings card.
	formHelpStyle = settingRowDetailStyle

	settingsGroupStyle         = s.Of(s.Width(s.Fill), s.Gap(8))
	settingsGroupTitleStyle    = s.Of(rem(11), s.FontWeight(s.Semibold), s.TextColor(tokens.TextMuted), s.LetterSpacing(0.5))
	settingsSectionDetailStyle = s.Of(rem(11.5), s.TextColor(tokens.TextMuted), s.LineHeight(1.35), s.Padding(0, 2))

	loadOlderBar = s.Of(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8))

	emptyStateStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(8), s.Padding(30), s.TextColor(tokens.TextMuted))
	emptyIconWrap = s.Of(s.Width(40), s.Height(40), s.Radius(10), s.Align(s.Center), s.Justify(s.Center),
		s.Background(tokens.AccentSoft))
)

var pageTitles = map[string]string{
	"chat":     "Chat",
	"search":   "Search",
	"data":     "Data",
	"activity": "Activity",
}

// shellCardRadius is the corner radius of the window's shell cards (the
// main sidebar, the content card and the settings rail): concentric with
// the window's own corners, layoutGap inside them, so the backdrop shows an
// even band around their arcs. A window that does not round its corners
// more than the base radius (full screen, older macOS, Linux) keeps
// cardRadius.
func shellCardRadius(windowCorner float64) float32 {
	if inner := float32(windowCorner) - layoutGap; inner > cardRadius {
		return inner
	}
	return cardRadius
}

func pageTitle(id string) string {
	if title, ok := pageTitles[id]; ok {
		return title
	}
	return "Botler"
}

func pageHeader[T ui.StringValue, S ui.StringValue](title T, subtitle S, actions func()) {
	ui.Row().Style(pageHeaderStyle, s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(pageTitleStyle).Role(ui.RoleHeading).Level(1)
			ui.Text(subtitle).Style(smallMutedStyle).Style(s.SingleLine(true))
		})
		if actions != nil {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(actions)
		}
	})
}

func card(body func()) ui.Element {
	el := ui.Column().Style(cardBoxStyle)
	el.Children(body)
	return el
}

func banner[V ui.StringValue](text V, actionLabel string, onAction func()) {
	ui.Row().Style(bannerStyle).Children(func() {
		ui.Icon(icons.alert).Style(s.Width(15), s.Height(15), s.TextColor(tokens.Warning), s.NoShrink(true))
		ui.Text(text).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
		if actionLabel != "" {
			ui.Button(actionLabel).OnClick(onAction)
		}
	})
}

// sectionLabel is the quiet caption above a group of rows.
func sectionLabel(title string) ui.Element {
	return ui.Text(strings.ToUpper(title)).Style(sectionLabelStyle)
}

func emptyStateView[T ui.StringValue, V ui.StringValue](ico *ui.SVG, title T, description V, actionLabel string, onAction func()) {
	var mark func()
	if ico != nil {
		mark = func() {
			ui.Box().Style(emptyIconWrap).Children(func() {
				ui.Icon(ico).Style(s.Width(20), s.Height(20), s.TextColor(tokens.Accent))
			})
		}
	}
	emptyStateBody(mark, title, description, actionLabel, onAction)
}

// emptyStateMark is the empty state whose mark is a bitmap: the Botler
// logo on the empty chat, in place of an icon glyph.
func emptyStateMark[T ui.StringValue, V ui.StringValue](bitmap *ui.Bitmap, title T, description V, actionLabel string, onAction func()) {
	var mark func()
	if bitmap != nil {
		mark = func() {
			brandMark(bitmap, 64, 15).Label("Botler").Style(s.Shadow(cardShadow))
		}
	}
	emptyStateBody(mark, title, description, actionLabel, onAction)
}

// emptyStateBody lays out the shared empty-state column: an optional mark
// above the title, the description and an optional action.
func emptyStateBody[T ui.StringValue, V ui.StringValue](mark func(), title T, description V, actionLabel string, onAction func()) {
	ui.Column().Style(emptyStateStyle).Children(func() {
		if mark != nil {
			mark()
		}
		ui.Text(title).Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
		ui.Text(description).Style(rem(12), s.TextColor(tokens.TextMuted), s.TextAlign(s.Center), s.MaxWidth(440))
		if actionLabel != "" {
			ui.PrimaryButton(actionLabel).OnClick(onAction)
		}
	})
}

func chip[V ui.StringValue](label V) ui.Element {
	el := ui.Box().Style(chipStyle)
	el.Children(func() {
		ui.Text(label).Style(rem(11), s.TextColor(tokens.TextMuted), s.SingleLine(true))
	})
	return el
}

// laneChip draws a chip in a lane's colors, for a label that names an
// identity or a kind of thing rather than an action.
func laneChip(lane lanePalette, label string) ui.Element {
	el := ui.Box().Style(chipStyle, s.Background(lane.face), s.BorderColor(lane.border))
	el.Children(func() {
		ui.Text(label).Style(rem(11), s.TextColor(lane.text), s.SingleLine(true))
	})
	return el
}

func iconGlyph(ico *ui.SVG, size float32) ui.Element {
	return ui.Icon(ico).Style(s.Width(size), s.Height(size))
}

// iconButton is a borderless icon button with a hover face. ButtonBase
// carries keyboard focus, Enter/Space and the button role; only the look is
// ours.
func iconButton(ico *ui.SVG, label string, onClick func()) ui.Element {
	return iconButtonSized(ico, label, onClick, iconBtnLg, iconGlyphLg)
}

func iconButtonSized(ico *ui.SVG, label string, onClick func(), size, glyph float32) ui.Element {
	el := ui.ButtonBase().Label(label).Tooltip(label).OnClick(onClick).
		Style(s.Of(s.Width(size), s.Height(size), s.Padding(0), s.Radius(6), s.Background(s.Transparent),
			s.BorderWidth(0), s.NoShrink(true),
			s.Hover(s.Background(tokens.SurfaceHover)), s.Pressed(s.Background(tokens.SurfacePressed)), motionColors))
	el.Children(func() {
		iconGlyph(ico, glyph)
	})
	return el
}

func iconMenuButton(ico *ui.SVG, label string, build func(m *ui.Menu)) ui.Element {
	el := ui.Button("").Label(label).Tooltip(label).Style(iconButtonStyle)
	el.Children(func() {
		iconGlyph(ico, iconGlyphLg)
	})
	return el.PopoverMenuButton(build, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: s.End}})
}

func iconTextButton(ico *ui.SVG, label string, onClick func()) ui.Element {
	el := ui.Button("").Label(label).OnClick(onClick)
	el.Children(func() {
		iconGlyph(ico, 15)
		ui.Text(label).Style(s.NoWrap(true))
	})
	return el
}

func primaryIconButton(ico *ui.SVG, label string, onClick func()) ui.Element {
	el := ui.PrimaryButton("").Label(label).OnClick(onClick)
	el.Children(func() {
		iconGlyph(ico, 15)
		ui.Text(label).Style(s.NoWrap(true))
	})
	return el
}

// toolbarIconButton is an icon button for the title bar's action pill; it
// is flat at rest and takes a hover face inside the track.
func toolbarIconButton(ico *ui.SVG, label string, onClick func()) ui.Element {
	el := ui.ButtonBase().Label(label).Tooltip(label).OnClick(onClick).Style(toolbarButtonStyle, toolbarIconOnlyStyle)
	el.Children(func() { iconGlyph(ico, 15) })
	return el
}

// toolbarTextButton is an icon-and-label button for the title bar's action
// pill. Its label matches the backend chip's text so the two pills share
// one type scale.
func toolbarTextButton(ico *ui.SVG, label string, onClick func()) ui.Element {
	el := ui.ButtonBase().Label(label).Tooltip(label).OnClick(onClick).Style(toolbarButtonStyle)
	el.Children(func() {
		iconGlyph(ico, 15)
		ui.Text(label).Style(rem(12), s.FontWeight(s.Medium), s.TextColor(tokens.Text), s.SingleLine(true), s.NoShrink(true))
	})
	return el
}

func formHelp[V ui.StringValue](text V) {
	ui.Text(text).Style(formHelpStyle)
}

// settingsGroup is one section of a settings page: an uppercase caption,
// an optional description and the section's rows inside one card.
func settingsGroup(title, description string, body func()) {
	ui.Column().Style(settingsGroupStyle).Children(func() {
		if title != "" || description != "" {
			ui.Column().Style(s.Gap(3)).Children(func() {
				if title != "" {
					ui.Text(strings.ToUpper(title)).Style(settingsGroupTitleStyle).Role(ui.RoleHeading).Level(2)
				}
				if description != "" {
					ui.Text(description).Style(settingsSectionDetailStyle)
				}
			})
		}
		card := ui.Column().Style(settingCardStyle)
		card.Children(body)
	})
}

// settingsStackedOff reports whether the window is too narrow for a
// title and its control to sit side by side.
func settingsStackedOff() bool {
	size := ui.Current().Size().Get()
	return size.Width > 0 && size.Width < settingsStackedWidth
}
