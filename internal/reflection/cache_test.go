package reflection

import (
	"testing"
	"time"
)

func TestCompletionCacheTakeOnceAndTTL(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	cache := newCompletionCache(func() time.Time { return now })
	token := cache.put(completion{TaskID: "task-1", Revision: "rev-1", SessionKey: "s", Signal: SignalUserCorrection}, time.Minute, 4)
	if _, ok := cache.take(token); !ok {
		t.Fatal("first take must return the cached completion")
	}
	if _, ok := cache.take(token); ok {
		t.Fatal("second take must be a no-op")
	}

	token = cache.put(completion{TaskID: "task-2", Revision: "rev-2", SessionKey: "s", Signal: SignalUserCorrection}, time.Minute, 4)
	now = now.Add(2 * time.Minute)
	if _, ok := cache.take(token); ok {
		t.Fatal("expired completion must not be returned")
	}
}

func TestCompletionCacheEvictsOldest(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	cache := newCompletionCache(func() time.Time { return now })
	first := cache.put(completion{TaskID: "one", Revision: "1"}, time.Minute, 2)
	now = now.Add(time.Second)
	_ = cache.put(completion{TaskID: "two", Revision: "2"}, time.Minute, 2)
	now = now.Add(time.Second)
	_ = cache.put(completion{TaskID: "three", Revision: "3"}, time.Minute, 2)
	if _, ok := cache.take(first); ok {
		t.Fatal("oldest completion must be evicted at capacity")
	}
}
