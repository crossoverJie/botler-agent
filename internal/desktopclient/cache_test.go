package desktopclient

import (
	"fmt"
	"os"
	"testing"
)

func TestCacheKeepsNewestTwoHundredAndSearchesLocally(t *testing.T) {
	cache := NewCacheStore(t.TempDir() + "/cache.json")
	items := make([]TimelineItem, 0, 250)
	for i := 1; i <= 250; i++ {
		items = append(items, TimelineItem{
			ID:        fmt.Sprintf("m-%03d", i),
			CreatedAt: int64(i),
			Role:      "assistant",
			Text:      fmt.Sprintf("Message %d Apple", i),
			Source:    "telegram",
		})
	}
	merged := cache.Merge(items)
	if len(merged) != maxCacheMessages {
		t.Fatalf("merged length = %d, want %d", len(merged), maxCacheMessages)
	}
	if merged[0].ID != "m-051" || merged[len(merged)-1].ID != "m-250" {
		t.Fatalf("unexpected cache window: first=%s last=%s", merged[0].ID, merged[len(merged)-1].ID)
	}

	from := int64(100)
	to := int64(120)
	hits := cache.Search("apple", &from, &to, 5)
	if len(hits) != 5 {
		t.Fatalf("search hits = %d, want 5", len(hits))
	}
	for _, hit := range hits {
		if hit.CreatedAt < from || hit.CreatedAt > to {
			t.Fatalf("date filter leaked %+v", hit)
		}
	}
	if got := cache.Search("nothing", nil, nil, 10); len(got) != 0 {
		t.Fatalf("unexpected hits: %+v", got)
	}

	reloaded := NewCacheStore(cache.path)
	if got := len(reloaded.Recent()); got != maxCacheMessages {
		t.Fatalf("reloaded cache length = %d", got)
	}
	if err := cache.Clear(); err != nil {
		t.Fatal(err)
	}
	if got := len(NewCacheStore(cache.path).Recent()); got != 0 {
		t.Fatalf("cleared cache has %d messages", got)
	}
	if err := os.WriteFile(cache.path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := len(NewCacheStore(cache.path).Recent()); got != 0 {
		t.Fatalf("corrupt cache should load empty, got %d", got)
	}
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	if store := NewCacheStore(""); store.path != CachePath() {
		t.Fatalf("default cache path = %q, want %q", store.path, CachePath())
	}
}

func TestCacheKeepsImageOnlyMessages(t *testing.T) {
	cache := NewCacheStore(t.TempDir() + "/cache.json")
	cache.Merge([]TimelineItem{
		{ID: "img-user", CreatedAt: 1, Role: "user", Text: "", Images: []string{"cook/photos/a.png"}},
		{ID: "reply", CreatedAt: 2, Role: "assistant", Text: "Saved"},
	})
	reloaded := NewCacheStore(cache.path).Recent()
	if len(reloaded) != 2 || reloaded[0].ID != "img-user" || len(reloaded[0].Images) != 1 {
		t.Fatalf("image-only message was dropped from cache: %+v", reloaded)
	}
}
