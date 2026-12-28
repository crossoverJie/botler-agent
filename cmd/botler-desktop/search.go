package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// searchResultMarkdownOptions renders each hit as finished Markdown, keeping the
// source line breaks of the archived message.
var searchResultMarkdownOptions = markdown.Options{PreserveLineBreaks: true}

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
			dates := ui.DateRangeInput(a.searchDates)
			dates.Label("Date range")
			ui.Show(func() bool { return !a.searchDates.Get().IsZero() }, func() {
				ui.Button("Clear").OnClick(func() { a.searchDates.Set(ui.DateRange{}) })
			})
			ui.Show(func() bool { return a.searchLoading.Get() && len(a.searchResults.Get()) > 0 }, func() {
				ui.Spinner().Label("Searching history").Style(s.Width(16), s.Height(16), s.TextColor(tokens.TextMuted))
			})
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
				ui.Show(a.searchLoading, func() {
					searchLoadingState()
				}, func() {
					title := func() string {
						t, _ := searchEmptyCopy(a.searchQuery.Get(), a.searchPerformed.Get(), a.searchNotice.Get())
						return t
					}
					description := func() string {
						_, d := searchEmptyCopy(a.searchQuery.Get(), a.searchPerformed.Get(), a.searchNotice.Get())
						return d
					}
					emptyStateView(icons.search, title, description, "", nil)
				})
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
							markdown.View(item.Text, &searchResultMarkdownOptions).Style(s.Width(s.Fill))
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
	from, to := dateRangeBounds(a.searchDates.Peek())
	a.searchPerformed.Set(true)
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
	from, to := dateRangeBounds(a.searchDates.Peek())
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

// searchLoadingState is the empty state while a search is in flight: an animated spinner above
// the label, centered in the page body.
func searchLoadingState() {
	ui.Column().Style(emptyStateStyle).Children(func() {
		ui.Spinner().Label("Searching history").Style(s.Width(28), s.Height(28), s.TextColor(tokens.Accent))
		ui.Text("Searching…").Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	})
}

// searchEmptyCopy returns the title and description for the Search page's empty state. Before a
// search has been submitted (or while the keyword box is blank) it prompts for a keyword instead
// of claiming there are no matches.
func searchEmptyCopy(query string, searched bool, notice string) (title, description string) {
	if !searched || strings.TrimSpace(query) == "" {
		return "Search history", "Enter a keyword to start searching."
	}
	if notice == "" {
		return "No matching messages", "Try a different keyword or adjust the date range."
	}
	return "No matching messages", ""
}

// dateRangeBounds converts a picked calendar range into the backend's inclusive epoch-millisecond
// bounds: the first instant of the start day through the last millisecond of the end day.
func dateRangeBounds(r ui.DateRange) (*int64, *int64) {
	if r.IsZero() {
		return nil, nil
	}
	start, end := r.Start, r.End
	if start.IsZero() {
		start = end
	}
	if end.IsZero() {
		end = start
	}
	lo := localDay(start)
	hi := localDay(end)
	if lo.After(hi) {
		lo, hi = hi, lo
	}
	from := lo.UnixMilli()
	to := localDay(hi.AddDate(0, 0, 1)).Add(-time.Millisecond).UnixMilli()
	return &from, &to
}

func localDay(t time.Time) time.Time {
	y, m, d := t.In(time.Local).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}
