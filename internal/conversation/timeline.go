package conversation

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	defaultTimelineLimit = 50
	maxTimelineLimit     = 200
)

// TimelineItem is one user-visible message projected from committed conversation archives.
type TimelineItem struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"created_at"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	// Images are the DATA_ROOT-relative paths of images sent with the user's message.
	Images  []string `json:"images,omitempty"`
	Source  string   `json:"source,omitempty"`
	Project string   `json:"project,omitempty"`
	TaskID  string   `json:"task_id,omitempty"`
	Status  string   `json:"status,omitempty"`
	// DurationMs is the backend task execution time, set on assistant replies when known.
	DurationMs int64 `json:"duration_ms,omitempty"`
}

// TimelinePage is a chronological page (oldest first) plus an opaque cursor for older records.
type TimelinePage struct {
	Items      []TimelineItem `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
	Degraded   bool           `json:"degraded,omitempty"`
}

type timelineCursor struct {
	CreatedAt int64  `json:"created_at"`
	ID        string `json:"id"`
}

func encodeTimelineCursor(item TimelineItem) string {
	raw, _ := json.Marshal(timelineCursor{CreatedAt: item.CreatedAt, ID: item.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeTimelineCursor(value string) (*timelineCursor, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, errors.New("invalid timeline cursor")
	}
	var cursor timelineCursor
	if err := json.Unmarshal(raw, &cursor); err != nil || cursor.CreatedAt <= 0 || cursor.ID == "" {
		return nil, errors.New("invalid timeline cursor")
	}
	return &cursor, nil
}

func timelineSource(turn Turn, state *archiveState) string {
	if value := strings.TrimSpace(turn.Source); value != "" {
		return value
	}
	if state == nil {
		return ""
	}
	return strings.TrimSpace(state.Source)
}

func timelineItemsFromTurn(turn Turn, state *archiveState) []TimelineItem {
	if turn.ID == "" || turn.TS <= 0 {
		return nil
	}
	source := timelineSource(turn, state)
	project := historyProject(turn)
	items := make([]TimelineItem, 0, 2)
	if turn.User != "" || len(turn.UserImages) > 0 {
		items = append(items, TimelineItem{
			ID:        turn.ID + "#user",
			CreatedAt: turn.TS,
			Role:      "user",
			Text:      turn.User,
			Images:    append([]string(nil), turn.UserImages...),
			Source:    source,
			Project:   project,
			TaskID:    turn.TaskID,
			Status:    turn.Status,
		})
	}
	if turn.Assistant != "" || len(turn.AssistantImages) > 0 || AbnormalStatus(turn.Status) {
		items = append(items, TimelineItem{
			ID:         turn.ID + "#assistant",
			CreatedAt:  turn.TS + 1,
			Role:       "assistant",
			Text:       turn.Assistant,
			Images:     append([]string(nil), turn.AssistantImages...),
			Source:     source,
			Project:    project,
			TaskID:     turn.TaskID,
			Status:     turn.Status,
			DurationMs: turn.DurationMs,
		})
	}
	return items
}

// TimelineBefore returns up to limit committed messages immediately before cursor. An empty
// cursor starts at the newest message. The returned Items are oldest-first for direct display.
func TimelineBefore(before string, limit int) (TimelinePage, error) {
	if limit <= 0 {
		limit = defaultTimelineLimit
	}
	if limit > maxTimelineLimit {
		limit = maxTimelineLimit
	}
	cursor, err := decodeTimelineCursor(before)
	if err != nil {
		return TimelinePage{}, err
	}

	root := archiveRoot(nil)
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return TimelinePage{}, err
	}
	all := make([]TimelineItem, 0, 64)
	degraded := false
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		sessionDir := filepath.Join(root, entry.Name())
		release, lockErr := filelockSession(sessionDir)
		if lockErr != nil {
			degraded = true
			continue
		}
		state, ok, stateErr := readArchiveState(sessionDir)
		if stateErr != nil || !ok {
			degraded = degraded || stateErr != nil
			release()
			continue
		}
		turns, scanErr := scanArchiveLocked(sessionDir, state, false)
		release()
		if scanErr != nil {
			degraded = true
			continue
		}
		for _, turn := range turns {
			all = append(all, timelineItemsFromTurn(turn, state)...)
		}
	}

	sort.Slice(all, func(i, j int) bool {
		if all[i].CreatedAt == all[j].CreatedAt {
			return all[i].ID > all[j].ID
		}
		return all[i].CreatedAt > all[j].CreatedAt
	})
	if cursor != nil {
		filtered := all[:0]
		for _, item := range all {
			if item.CreatedAt < cursor.CreatedAt ||
				(item.CreatedAt == cursor.CreatedAt && item.ID < cursor.ID) {
				filtered = append(filtered, item)
			}
		}
		all = filtered
	}

	hasMore := len(all) > limit
	if hasMore {
		all = all[:limit]
	}
	next := ""
	if hasMore && len(all) > 0 {
		next = encodeTimelineCursor(all[len(all)-1])
	}
	for left, right := 0, len(all)-1; left < right; left, right = left+1, right-1 {
		all[left], all[right] = all[right], all[left]
	}
	if all == nil {
		all = []TimelineItem{}
	}
	return TimelinePage{Items: all, NextCursor: next, HasMore: hasMore, Degraded: degraded}, nil
}
