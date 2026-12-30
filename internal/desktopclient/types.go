package desktopclient

import (
	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
)

// Health is the desktop API readiness response.
type Health struct {
	OK                   bool   `json:"ok"`
	Version              string `json:"version"`
	Provider             string `json:"provider"`
	Model                string `json:"model"`
	ArchiveEnabled       bool   `json:"archive_enabled"`
	HistorySearchEnabled bool   `json:"history_search_enabled"`
	StartedAt            int64  `json:"started_at"`
}

// TimelineItem is one user-visible message in the unified timeline.
type TimelineItem struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"created_at"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	// Images are DATA_ROOT-relative paths of images sent with a user message.
	Images  []string `json:"images,omitempty"`
	Source  string   `json:"source,omitempty"`
	Project string   `json:"project,omitempty"`
	TaskID  string   `json:"task_id,omitempty"`
	Status  string   `json:"status,omitempty"`
	// DurationMs is the backend task execution time of an assistant reply, 0 when unknown.
	DurationMs int64 `json:"duration_ms,omitempty"`
}

// TimelineResponse is one server page. Items are oldest-first.
type TimelineResponse struct {
	Items                []TimelineItem `json:"items"`
	NextCursor           string         `json:"next_cursor"`
	HasMore              bool           `json:"has_more"`
	Degraded             bool           `json:"degraded"`
	ArchiveEnabled       bool           `json:"archive_enabled"`
	HistorySearchEnabled bool           `json:"history_search_enabled"`
}

// ImageInput is one image attached to a desktop message.
type ImageInput struct {
	Data     []byte
	MimeType string
}

// TaskSnapshot is the current or final state of a desktop task.
type TaskSnapshot struct {
	TaskID     string   `json:"task_id"`
	Status     string   `json:"status"`
	Text       string   `json:"text"`
	Partial    string   `json:"partial"`
	Images     []string `json:"images"`
	Result     string   `json:"result_status"`
	Reason     string   `json:"reason"`
	Error      string   `json:"error"`
	CreatedAt  int64    `json:"created_at"`
	FinishedAt int64    `json:"finished_at"`
}

// StreamEvent is one decoded SSE event.
type StreamEvent struct {
	Type     string
	Delta    string
	Text     string
	Snapshot TaskSnapshot
}

// SearchItem is one hit from the derived global history index.
type SearchItem struct {
	ID          string `json:"id"`
	Time        int64  `json:"time"`
	Project     string `json:"project,omitempty"`
	SourceType  string `json:"source_type"`
	Text        string `json:"text"`
	OriginalLen int    `json:"original_chars"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// SearchResult is one page of backend search hits.
type SearchResult struct {
	Enabled    bool         `json:"enabled"`
	Results    []SearchItem `json:"results"`
	NextCursor string       `json:"next_cursor"`
	IndexLag   int64        `json:"index_lag_ms"`
	Degraded   bool         `json:"index_degraded"`
	Error      string       `json:"error,omitempty"`
}

// Paths are the local paths shown in Settings.
type Paths struct {
	DataRoot      string `json:"data_root"`
	ConfigDir     string `json:"config_dir"`
	BotlerHomeDir string `json:"botler_home_dir"`
	RuntimeFile   string `json:"runtime_file"`
	TSNetStateDir string `json:"tsnet_state_dir"`
}

// ModelInfo identifies the primary provider/model pair.
type ModelInfo struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ProviderModel is one model a provider exposes, as the backend reports it.
type ProviderModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Reasoning     bool   `json:"reasoning"`
	ContextWindow int    `json:"context_window"`
	MaxTokens     int    `json:"max_tokens"`
	Vision        bool   `json:"vision"`
}

// ProviderInfo is the secret-free provider summary returned by the backend.
type ProviderInfo struct {
	ID        string          `json:"id"`
	API       string          `json:"api"`
	BaseURL   string          `json:"base_url"`
	HasAPIKey bool            `json:"has_api_key"`
	Models    []ProviderModel `json:"models"`
}

// SystemPrompt is the system prompt the backend runs with: the externalized
// system-prompt.md when present, otherwise the built-in default.
type SystemPrompt struct {
	Content string `json:"content"`
	Default bool   `json:"is_default"`
}

// Settings is the desktop backend settings snapshot.
type Settings struct {
	Version   string          `json:"version"`
	Paths     Paths           `json:"paths"`
	Model     ModelInfo       `json:"model"`
	Providers []ProviderInfo  `json:"providers"`
	Features  map[string]bool `json:"features"`
	Channels  map[string]any  `json:"channels"`
	Desktop   map[string]any  `json:"desktop"`
	Monitor   map[string]any  `json:"monitor"`
}

// Schedules is the response of loading/updating schedules.
type SchedulesResponse struct {
	Schedules []scheduler.Schedule `json:"schedules"`
}

// PreviewResponse is the next-fire preview result.
type PreviewResponse struct {
	OK   bool   `json:"ok"`
	Next *int64 `json:"next"`
}

// LogsResponse mirrors the task-log page.
type LogsResponse = logs.LogPage

// Backups is the list of config backups.
type Backups = []control.BackupEntry

// WeChatStatus is a compact WeChat backend state for native pages.
type WeChatStatus struct {
	Configured     bool           `json:"configured"`
	Owner          string         `json:"owner"`
	Threshold      int            `json:"threshold"`
	Reminder       map[string]any `json:"reminder"`
	LastMessageAt  *int64         `json:"last_message_at"`
	LastRemindedAt *int64         `json:"last_reminded_at"`
	LoginAt        *int64         `json:"login_at"`
}

// PairStart is the WeChat QR pairing response.
type PairStart struct {
	OK      bool   `json:"ok"`
	State   string `json:"state"`
	QRImage string `json:"qrImage"`
	Error   string `json:"error"`
}

// DataProject is one entry of the backend's botler-home projects.json.
type DataProject struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon,omitempty"`
	Desc  string `json:"desc,omitempty"`
	Color string `json:"color,omitempty"`
	BG    string `json:"bg,omitempty"`
	Path  string `json:"path,omitempty"`
	URL   string `json:"url,omitempty"`
}

// DataProjects is the backend Data project library.
type DataProjects struct {
	HomeDir         string        `json:"home_dir"`
	Projects        []DataProject `json:"projects"`
	HasProjectsFile bool          `json:"has_projects_file"`
}
