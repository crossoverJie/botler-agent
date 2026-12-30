package main

import (
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// paletteEntry is one command in the palette, with the score that ranked
// it for the current query.
type paletteEntry struct {
	item  command.Item
	score int
	order int
}

// paletteView is the command sheet: a Liquid Glass panel pinned 78 DIPs
// below the title bar, with a 48 DIP search row and a fuzzy-ranked list
// that remembers recently chosen commands.
func (a *desktopApp) paletteView() {
	ui.Watch(a.pal.Open.Get, func(open, _ bool) {
		if !open {
			a.pal.Query.Set("")
			a.paletteSel.Set("")
		}
	})
	ui.DialogBase(a.pal.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Justify(s.Start), s.Align(s.Center), s.Padding(78, 24, 24, 24),
			s.Background(tokens.Backdrop))
		panel.Style(s.Width(560), s.MaxWidth(s.Percent(100)), s.MaxHeight(s.Percent(100)),
			s.Padding(0), s.Gap(0), s.Radius(12), s.BorderWidth(1), s.BorderColor(tokens.PanelBorder),
			s.Shadow(shadowDialog), motionSheet, sheetEnter, sheetExit)
		surface(panel, tokens.Sheet)
		a.paletteContent(panel)
	})
}

func (a *desktopApp) paletteContent(panel ui.Element) {
	var in *ui.TextInputElement
	field := ui.Box().Style(s.Width(s.Fill))
	field.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Padding(0, 14), s.Gap(10), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokens.PanelBorder)).Children(func() {
			ui.Icon(icons.search).Style(s.Width(16), s.Height(16), s.TextColor(tokens.TextFaint), s.NoShrink(true))
			in = ui.TextInput(a.pal.Query).Placeholder("Search commands and projects").
				OnSubmit(func() { a.choosePaletteItem(a.paletteChosenID()) })
			in.Label("Commands").Style(s.Grow(1), s.MinWidth(0), s.BorderWidth(0), s.Background(s.Transparent), s.Padding(0))
			in.Focus()
			iconButtonSized(icons.close, "Close command palette", func() { a.pal.Open.Set(false) }, iconBtnSm, iconGlyphSm)
		})
	})
	field.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyDown:
			a.stepPalette(1)
			return true
		case ui.KeyUp:
			a.stepPalette(-1)
			return true
		case ui.KeyPageDown:
			a.stepPalette(8)
			return true
		case ui.KeyPageUp:
			a.stepPalette(-8)
			return true
		}
		return false
	})
	ui.Show(func() bool { return len(a.paletteEntries(a.pal.Query.Get())) == 0 }, func() {
		ui.Text("No matching commands").Style(rem(12), s.TextColor(tokens.TextFaint), s.Padding(12, 10))
	})
	chosen := a.paletteSel
	list := ui.List(func() []paletteEntry { return a.paletteEntries(a.pal.Query.Get()) },
		func(entry paletteEntry) string { return entry.item.ID },
		func(entry paletteEntry, row ui.ListRow) {
			row.Element().OnClick(func() { a.choosePaletteItem(entry.item.ID) }).Disabled(entry.item.Disabled)
			if entry.item.Detail != "" {
				row.Element().Description(entry.item.Detail)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(entry.item.Title).Style(rem(13), s.FontWeight(s.Medium), s.SingleLine(true))
				if entry.item.Detail != "" {
					ui.Text(entry.item.Detail).Style(s.Dynamic(func() s.Attr {
						st := s.Of(rem(12), s.SingleLine(true))
						if !row.Selected() {
							st = s.Of(st, s.TextColor(tokens.TextMuted))
						}
						return st
					}))
				}
			})
			if entry.item.Shortcut.Key != ui.KeyUnknown {
				ui.Text(ui.ShortcutText(entry.item.Shortcut.Mods, entry.item.Shortcut.Key)).
					Style(rem(12), s.TextColor(tokens.TextFaint), s.NoShrink(true))
			}
		}).
		Select(chosen).
		RowStyle(s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.Padding(6, 10), s.Radius(6),
			s.Hover(s.Background(tokens.Hover)),
			s.Checked(s.Background(tokens.PanelSel)))).
		RowHeight(40).
		Style(s.Height(320), s.MinHeight(0), s.Padding(6), s.Gap(2)).
		Label("Commands")
	in.Controls(list.Element)
	list.KeepFocus()
	a.paletteList = list

	ui.Effect(func() {
		entries := a.paletteEntries(a.pal.Query.Get())
		ui.Untrack(func() struct{} {
			selected := a.paletteSel.Peek()
			found := false
			for _, entry := range entries {
				if entry.item.ID == selected && !entry.item.Disabled {
					found = true
					break
				}
			}
			if !found {
				next := ""
				for _, entry := range entries {
					if !entry.item.Disabled {
						next = entry.item.ID
						break
					}
				}
				if next != selected {
					a.paletteSel.Set(next)
				}
			}
			return struct{}{}
		})
	})
}

// paletteEntries ranks the commands for a query: every term must match
// the title (higher score) or the detail and keywords; recently chosen
// commands move up.
func (a *desktopApp) paletteEntries(query string) []paletteEntry {
	items := a.commandItems()
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]paletteEntry, 0, len(items))
	for i, item := range items {
		score, ok := scorePaletteItem(item, terms)
		if !ok {
			continue
		}
		if idx := paletteRecency(a.paletteMRU, item.ID); idx >= 0 {
			score += max(0, 30-idx*3)
		}
		out = append(out, paletteEntry{item: item, score: score, order: i})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].order < out[j].order
	})
	return out
}

func paletteRecency(mru []string, id string) int {
	for i, entry := range mru {
		if entry == id {
			return i
		}
	}
	return -1
}

func scorePaletteItem(item command.Item, terms []string) (int, bool) {
	if len(terms) == 0 {
		return 0, true
	}
	total := 0
	for _, term := range terms {
		if score, ok := fuzzyScore(item.Title, term); ok {
			total += 500 + score
			continue
		}
		combined := item.Detail + " " + item.Keywords
		if score, ok := fuzzyScore(combined, term); ok {
			total += score
			continue
		}
		return 0, false
	}
	return total, true
}

// fuzzyScore reports a case-insensitive subsequence match of query in
// text, favoring contiguous matches, word boundaries and early starts.
func fuzzyScore(text, query string) (int, bool) {
	q := []rune(strings.ToLower(strings.TrimSpace(query)))
	if len(q) == 0 {
		return 0, true
	}
	low := []rune(strings.ToLower(text))
	if len(q) > len(low) {
		return 0, false
	}
	// Try the match from every occurrence of the first rune and keep the
	// best-scoring alignment, so a later word start can beat an earlier
	// scattered match.
	best := -1
	for start := range low {
		if low[start] != q[0] {
			continue
		}
		pos := make([]int, 0, len(q))
		pos = append(pos, start)
		qi := 1
		for i := start + 1; i < len(low) && qi < len(q); i++ {
			if low[i] == q[qi] {
				pos = append(pos, i)
				qi++
			}
		}
		if qi != len(q) {
			continue
		}
		score := len(q) * 10
		for i, p := range pos {
			if i > 0 && p == pos[i-1]+1 {
				score += 12
			}
			if p == 0 || !paletteWordRune(low[p-1]) {
				score += 15
			}
		}
		score -= pos[0]
		// Prefer an exact contiguous occurrence.
		contiguous := true
		for i := range pos {
			if pos[i] != start+i {
				contiguous = false
				break
			}
		}
		if contiguous {
			if start == 0 {
				score += 20
			} else {
				score += 10
			}
		}
		if score > best {
			best = score
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

func paletteWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r > 127
}

// paletteChosenID returns the ID of the highlighted row, or the first
// enabled row when nothing is highlighted.
func (a *desktopApp) paletteChosenID() string {
	entries := a.paletteEntries(a.pal.Query.Peek())
	selected := a.paletteSel.Peek()
	for _, entry := range entries {
		if entry.item.ID == selected && !entry.item.Disabled {
			return selected
		}
	}
	for _, entry := range entries {
		if !entry.item.Disabled {
			return entry.item.ID
		}
	}
	return ""
}

// stepPalette moves the highlight by delta enabled rows, clamped at the
// ends so a held arrow never wraps unexpectedly.
func (a *desktopApp) stepPalette(delta int) {
	entries := a.paletteEntries(a.pal.Query.Peek())
	selected := a.paletteSel.Peek()
	var enabled []int
	current := -1
	for i, entry := range entries {
		if entry.item.Disabled {
			continue
		}
		if entry.item.ID == selected {
			current = len(enabled)
		}
		enabled = append(enabled, i)
	}
	if len(enabled) == 0 {
		return
	}
	pos := current
	if pos < 0 {
		if delta > 0 {
			pos = 0
		} else {
			pos = len(enabled) - 1
		}
	} else {
		pos = max(0, min(len(enabled)-1, pos+delta))
	}
	index := enabled[pos]
	a.paletteSel.Set(entries[index].item.ID)
	if a.paletteList != nil && a.paletteList.Valid() {
		a.paletteList.ScrollTo(index, 0)
	}
}

// choosePaletteItem closes the palette, remembers the choice for recency
// and runs the command.
func (a *desktopApp) choosePaletteItem(id string) {
	if id == "" {
		return
	}
	a.pal.Open.Set(false)
	a.rememberPaletteItem(id)
	a.runCommand(id)
}

func (a *desktopApp) rememberPaletteItem(id string) {
	out := []string{id}
	for _, existing := range a.paletteMRU {
		if existing != id && len(out) < 10 {
			out = append(out, existing)
		}
	}
	a.paletteMRU = out
}
