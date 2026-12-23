package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	searchToolbarStyle = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(12, 18),
		s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	searchInfoStyle   = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(8, 18), s.NoShrink(true))
	searchResultStyle = s.Of(s.Width(s.Fill), s.Padding(12, 14), s.Gap(6), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	searchContentStyle = s.Of(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.MaxWidth(900), s.AlignSelf(s.Center),
		s.Padding(14, 18), s.Gap(8))
)

func (a *desktopApp) searchView() {
	ui.Column().Key("page:search").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		pageHeader("Search", "Keyword and date range only", nil)
		ui.Row().Style(searchToolbarStyle).Children(func() {
			query := ui.TextInput(a.searchQuery).Placeholder("Search history").OnSubmit(a.runSearch)
			query.Style(s.Grow(1), s.MinWidth(180))
			query.Label("Search history")
			from := ui.TextInput(a.searchFrom).Placeholder("From YYYY-MM-DD").OnSubmit(a.runSearch)
			from.Style(s.Width(130))
			from.Label("From date")
			to := ui.TextInput(a.searchTo).Placeholder("To YYYY-MM-DD").OnSubmit(a.runSearch)
			to.Style(s.Width(130))
			to.Label("To date")
			ui.PrimaryButton("Search").OnClick(a.runSearch).Disabled(func() bool {
				return strings.TrimSpace(a.searchQuery.Get()) == "" || a.searchLoading.Get()
			})
		})
		ui.Row().Style(searchInfoStyle).Children(func() {
			ui.Text(a.searchMode).Style(smallMutedStyle)
			ui.Text(a.searchNotice).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
		})
		ui.Box().Style(pageBody).Children(func() {
			ui.Show(func() bool { return len(a.searchResults.Get()) == 0 }, func() {
				title := func() string {
					if a.searchLoading.Get() {
						return "Searching…"
					}
					return "No matching messages"
				}
				description := func() string {
					if a.searchLoading.Get() {
						return ""
					}
					if a.searchQuery.Get() != "" && !a.searchLoading.Get() && a.searchNotice.Get() == "" {
						return "Online search uses the backend history index when HISTORY_SEARCH_ENABLED=1; offline search matches the local 200-message cache."
					}
					return ""
				}
				emptyStateView(icons.search, title, description, "", nil)
			}, func() {
				ui.ScrollView().Style(searchContentStyle).Children(func() {
					ui.For(a.searchResults, func(item desktopclient.SearchItem) string { return item.ID }, func(item desktopclient.SearchItem) {
						ui.Column().Style(searchResultStyle).Children(func() {
							if item.SourceType != "" || item.Project != "" || item.Time > 0 {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
									if item.SourceType != "" {
										ui.Text(item.SourceType).Style(smallFaintStyle)
									}
									if item.Project != "" {
										laneChip(projectLane(item.Project), item.Project)
									}
									if item.Time > 0 {
										ui.Text(time.UnixMilli(item.Time).Local().Format("Jan 2, 15:04")).Style(smallFaintStyle)
									}
								})
							}
							ui.Text(item.Text).Selectable()
						})
					})
					ui.Show(func() bool { return a.searchCursor.Get() != "" }, func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8)).Children(func() {
							ui.Button("Load more").OnClick(a.loadMoreSearch).Disabled(func() bool { return a.searchLoading.Get() })
						})
					})
				})
			})
		})
	})
}

func (a *desktopApp) runSearch() {
	query := strings.TrimSpace(a.searchQuery.Peek())
	if query == "" {
		return
	}
	from, err := parseDateBound(a.searchFrom.Peek(), false)
	if err != nil {
		a.searchNotice.Set("Invalid From date; use YYYY-MM-DD.")
		return
	}
	to, err := parseDateBound(a.searchTo.Peek(), true)
	if err != nil {
		a.searchNotice.Set("Invalid To date; use YYYY-MM-DD.")
		return
	}
	if from != nil && to != nil && *from > *to {
		a.searchNotice.Set("From date must not be after To date.")
		return
	}
	a.searchLoading.Set(true)
	a.searchNotice.Set("")
	client := a.client
	cache := a.cache
	go func() {
		if client != nil {
			result, err := client.Search(a.rootCtx, query, from, to, "", 10)
			a.win.Update(func() {
				a.searchLoading.Set(false)
				if err == nil {
					a.searchMode.Set("Backend index")
					if !result.Enabled {
						a.searchResults.Set([]desktopclient.SearchItem{})
						a.searchCursor.Set("")
						a.searchNotice.Set("History search is disabled on the backend. Set HISTORY_SEARCH_ENABLED=1 to use it.")
						return
					}
					a.searchResults.Set(result.Results)
					a.searchCursor.Set(result.NextCursor)
					notice := ""
					if result.Degraded {
						notice = "The history index is degraded; results may be incomplete."
					} else if result.IndexLag > 0 {
						notice = fmt.Sprintf("Index lag: %s", time.Duration(result.IndexLag*int64(time.Millisecond)))
					}
					if result.Error != "" {
						notice = result.Error
					}
					a.searchNotice.Set(notice)
					return
				}
				a.showLocalSearch(cache, query, from, to, "Backend search unavailable; showing local cached matches.")
			})
			return
		}
		a.win.Update(func() {
			a.searchLoading.Set(false)
			a.showLocalSearch(cache, query, from, to, "")
		})
	}()
}

func (a *desktopApp) loadMoreSearch() {
	client := a.client
	cursor := a.searchCursor.Peek()
	query := strings.TrimSpace(a.searchQuery.Peek())
	if client == nil || cursor == "" || query == "" {
		return
	}
	from, _ := parseDateBound(a.searchFrom.Peek(), false)
	to, _ := parseDateBound(a.searchTo.Peek(), true)
	a.searchLoading.Set(true)
	go func() {
		result, err := client.Search(a.rootCtx, query, from, to, cursor, 10)
		a.win.Update(func() {
			a.searchLoading.Set(false)
			if err != nil {
				a.searchNotice.Set("Could not load more results: " + err.Error())
				return
			}
			a.searchResults.Update(func(items []desktopclient.SearchItem) []desktopclient.SearchItem {
				return append(items, result.Results...)
			})
			a.searchCursor.Set(result.NextCursor)
			if result.Degraded {
				a.searchNotice.Set("The history index is degraded; results may be incomplete.")
			}
		})
	}()
}

func (a *desktopApp) showLocalSearch(cache *desktopclient.CacheStore, query string, from, to *int64, notice string) {
	items := cache.Search(query, from, to, 50)
	results := make([]desktopclient.SearchItem, 0, len(items))
	for _, item := range items {
		results = append(results, desktopclient.SearchItem{
			ID:         item.ID,
			Time:       item.CreatedAt,
			Project:    item.Project,
			SourceType: item.Source,
			Text:       item.Text,
		})
	}
	a.searchMode.Set("Local cache")
	a.searchNotice.Set(notice)
	a.searchResults.Set(results)
	a.searchCursor.Set("")
}

func parseDateBound(raw string, endOfDay bool) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	value, err := time.ParseInLocation("2006-01-02", raw, time.Local)
	if err != nil {
		return nil, err
	}
	if endOfDay {
		value = value.Add(24*time.Hour - time.Millisecond)
	}
	ms := value.UnixMilli()
	return &ms, nil
}
