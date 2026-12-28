package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
)

// heatmapDayTotals is one day's aggregate stored in the local heatmap
// cache. Completed days never change, so they are kept locally and only
// the newest day is fetched again on each refresh.
type heatmapDayTotals struct {
	Tasks  int `json:"tasks"`
	Tokens int `json:"tokens"`
}

// heatmapCache is the on-disk cache of daily task and token totals, keyed
// by the backend's local date (YYYY-MM-DD). CoveredFrom/CoveredTo are the
// inclusive date range the cache has fetched at least once, used to decide
// whether the next request only needs the recent days or a full backfill.
type heatmapCache struct {
	Version     int                         `json:"version"`
	TZ          string                      `json:"tz"`
	CoveredFrom string                      `json:"covered_from"`
	CoveredTo   string                      `json:"covered_to"`
	Days        map[string]heatmapDayTotals `json:"days"`
}

// heatmapCachePath is where the desktop client keeps its heatmap history,
// beside the timeline cache in the desktop config directory.
func heatmapCachePath() string {
	return filepath.Join(desktopclient.DesktopConfigDir(), "heatmap-cache.json")
}

// readHeatmapCache loads the cache, returning an empty value when the file
// is missing or unreadable.
func readHeatmapCache(path string) heatmapCache {
	raw, err := os.ReadFile(path)
	if err != nil {
		return heatmapCache{}
	}
	var cache heatmapCache
	if json.Unmarshal(raw, &cache) != nil || cache.Version != 1 || len(cache.Days) == 0 {
		return heatmapCache{}
	}
	if cache.Days == nil {
		cache.Days = map[string]heatmapDayTotals{}
	}
	return cache
}

// writeHeatmapCache stores the cache atomically (temp file + rename), so a
// crash never leaves a half-written file behind.
func writeHeatmapCache(path string, cache heatmapCache) error {
	cache.Version = 1
	if cache.Days == nil {
		cache.Days = map[string]heatmapDayTotals{}
	}
	raw, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".heatmap-cache-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// clearHeatmapCache drops the local heatmap history (for example after the
// backend's logs were deleted).
func (a *desktopApp) clearHeatmapCache() {
	if err := os.Remove(heatmapCachePath()); err != nil && !os.IsNotExist(err) {
		return
	}
}
