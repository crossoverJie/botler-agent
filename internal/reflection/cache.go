package reflection

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

type cachedCompletion struct {
	completion completion
	createdAt  time.Time
	expiresAt  time.Time
}

type completionCache struct {
	mu      sync.Mutex
	entries map[string]cachedCompletion
	now     func() time.Time
}

func newCompletionCache(now func() time.Time) *completionCache {
	if now == nil {
		now = time.Now
	}
	return &completionCache{entries: map[string]cachedCompletion{}, now: now}
}

func cacheKey(taskID, revision string) string {
	return taskID + "\x00" + revision
}

func (c *completionCache) put(entry completion, ttl time.Duration, maxEntries int) *Delivery {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if maxEntries <= 0 {
		maxEntries = 128
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, item := range c.entries {
		if !item.expiresAt.After(now) {
			delete(c.entries, key)
		}
	}
	for len(c.entries) >= maxEntries {
		oldestKey := ""
		var oldest time.Time
		for key, item := range c.entries {
			if oldestKey == "" || item.createdAt.Before(oldest) {
				oldestKey = key
				oldest = item.createdAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(c.entries, oldestKey)
	}
	c.entries[cacheKey(entry.TaskID, entry.Revision)] = cachedCompletion{
		completion: entry,
		createdAt:  now,
		expiresAt:  now.Add(ttl),
	}
	return &Delivery{
		TaskID:     entry.TaskID,
		Revision:   entry.Revision,
		SessionKey: entry.SessionKey,
		Signal:     entry.Signal,
	}
}

func (c *completionCache) take(token *Delivery) (completion, bool) {
	if token == nil || token.TaskID == "" || token.Revision == "" {
		return completion{}, false
	}
	key := cacheKey(token.TaskID, token.Revision)
	c.mu.Lock()
	item, ok := c.entries[key]
	delete(c.entries, key)
	c.mu.Unlock()
	if !ok || !item.expiresAt.After(c.now()) {
		return completion{}, false
	}
	if token.SessionKey != item.completion.SessionKey {
		return completion{}, false
	}
	if token.Signal != item.completion.Signal {
		return completion{}, false
	}
	return item.completion, true
}

func newRevision() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func newJobID(taskID, revision string) string {
	return "refl_" + shortHash(taskID+"\x00"+revision)
}
