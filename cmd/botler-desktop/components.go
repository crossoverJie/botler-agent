package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	pageColumn = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	pageBody   = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))

	pageHeaderStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.Padding(12, 18),
		s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	pageTitleStyle    = s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	sectionTitleStyle = s.Of(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	mutedTextStyle    = s.Of(s.TextColor(s.Palette.TextMuted))
	smallMutedStyle   = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	smallFaintStyle   = s.Of(s.FontSize(11), s.TextColor(textFaint))

	cardBoxStyle = s.Of(s.Width(s.Fill), s.Padding(14), s.Gap(10), s.Radius(12),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(cardShadow))
	listRowStyle = s.Of(s.Width(s.Fill), s.Padding(10, 12), s.Gap(4), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)))

	fieldColumnStyle = s.Of(s.Width(s.Fill), s.Gap(4))
	fieldLabelStyle  = s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
	fieldInputStyle  = s.Of(s.Width(s.Fill))

	bannerStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(8, 16),
		s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border), s.NoShrink(true))

	chipStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.Padding(2, 8), s.Radius(999),
		s.Background(s.Palette.SurfaceHover), s.BorderWidth(1), s.BorderColor(s.Palette.Border))

	iconButtonStyle = s.Of(s.Width(30), s.Height(30), s.Padding(0), s.Radius(8), s.Background(s.Transparent), s.BorderWidth(0),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)))

	loadOlderBar = s.Of(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8))

	emptyStateStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(8), s.Padding(30), s.TextColor(s.Palette.TextMuted))
	emptyIconWrap = s.Of(s.Width(44), s.Height(44), s.Radius(12), s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
)

var pageTitles = map[string]string{
	"chat":      "Chat",
	"schedules": "Schedules",
	"search":    "Search",
	"data":      "Data",
	"activity":  "Activity",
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

func formField(label string, body func()) {
	ui.Column().Style(fieldColumnStyle).Children(func() {
		ui.Text(label).Style(fieldLabelStyle)
		body()
	})
}

func banner[V ui.StringValue](text V, actionLabel string, onAction func()) {
	ui.Row().Style(bannerStyle).Children(func() {
		ui.Icon(icons.alert).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Warning), s.NoShrink(true))
		ui.Text(text).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
		if actionLabel != "" {
			ui.Button(actionLabel).OnClick(onAction)
		}
	})
}

func emptyStateView[T ui.StringValue, V ui.StringValue](ico *ui.SVG, title T, description V, actionLabel string, onAction func()) {
	ui.Column().Style(emptyStateStyle).Children(func() {
		if ico != nil {
			ui.Box().Style(emptyIconWrap).Children(func() {
				ui.Icon(ico).Style(s.Width(22), s.Height(22), s.TextColor(s.Palette.TextMuted))
			})
		}
		ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
		ui.Text(description).Style(mutedTextStyle, s.TextAlign(s.Center), s.MaxWidth(440))
		if actionLabel != "" {
			ui.PrimaryButton(actionLabel).OnClick(onAction)
		}
	})
}

func chip[V ui.StringValue](label V) ui.Element {
	el := ui.Box().Style(chipStyle)
	el.Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	})
	return el
}

func iconGlyph(ico *ui.SVG, size float32) ui.Element {
	return ui.Icon(ico).Style(s.Width(size), s.Height(size))
}

func iconButton(ico *ui.SVG, label string, onClick func()) ui.Element {
	el := ui.Button("").Label(label).Tooltip(label).OnClick(onClick).Style(iconButtonStyle)
	el.Children(func() {
		iconGlyph(ico, 16)
	})
	return el
}

func iconMenuButton(ico *ui.SVG, label string, build func(m *ui.Menu)) ui.Element {
	el := ui.Button("").Label(label).Tooltip(label).Style(iconButtonStyle)
	el.Children(func() {
		iconGlyph(ico, 16)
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
