package desktopclient

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const maxCacheMessages = 200

type cacheFile struct {
	Version  int            `json:"version"`
	Messages []TimelineItem `json:"messages"`
}

// CacheStore keeps the newest 200 loaded text messages for offline browsing and keyword search.
type CacheStore struct {
	path string

	mu       sync.Mutex
	loaded   bool
	messages []TimelineItem
}

// NewCacheStore creates a cache backed by path.
func NewCacheStore(path string) *CacheStore {
	if strings.TrimSpace(path) == "" {
		path = CachePath()
	}
	return &CacheStore{path: path}
}

func (c *CacheStore) loadLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var doc cacheFile
	if json.Unmarshal(raw, &doc) != nil {
		return
	}
	c.messages = normalizeCached(doc.Messages)
}

func normalizeCached(items []TimelineItem) []TimelineItem {
	byID := make(map[string]TimelineItem, len(items))
	for _, item := range items {
		if item.ID == "" || (item.Text == "" && len(item.Images) == 0) {
			continue
		}
		byID[item.ID] = item
	}
	out := make([]TimelineItem, 0, len(byID))
	for _, item := range byID {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt == out[j].CreatedAt {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if len(out) > maxCacheMessages {
		out = out[:maxCacheMessages]
	}
	return out
}

func (c *CacheStore) saveLocked() error {
	doc := cacheFile{Version: 1, Messages: c.messages}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".cache-*")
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
	return os.Rename(name, c.path)
}

// Merge combines messages fetched from the backend with the cache and keeps the newest 200.
func (c *CacheStore) Merge(items []TimelineItem) []TimelineItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	combined := make([]TimelineItem, 0, len(c.messages)+len(items))
	combined = append(combined, c.messages...)
	for _, item := range items {
		if item.Text != "" || len(item.Images) > 0 {
			combined = append(combined, item)
		}
	}
	c.messages = normalizeCached(combined)
	_ = c.saveLocked()
	return chronological(c.messages)
}

// Recent returns cached messages oldest-first.
func (c *CacheStore) Recent() []TimelineItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	return chronological(append([]TimelineItem(nil), c.messages...))
}

func chronological(items []TimelineItem) []TimelineItem {
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt == items[j].CreatedAt {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt < items[j].CreatedAt
	})
	return items
}

// Search does a simple case-insensitive keyword and time-range match over the local cache.
func (c *CacheStore) Search(query string, from, to *int64, limit int) []TimelineItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	query = strings.ToLower(strings.TrimSpace(query))
	if limit <= 0 {
		limit = 50
	}
	out := make([]TimelineItem, 0, min(limit, len(c.messages)))
	for _, item := range c.messages {
		if from != nil && item.CreatedAt < *from {
			continue
		}
		if to != nil && item.CreatedAt > *to {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(item.Text), query) {
			continue
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// Clear removes the cache file and in-memory messages.
func (c *CacheStore) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = nil
	c.loaded = true
	if err := os.Remove(c.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
