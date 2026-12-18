package history

import "github.com/crossoverJie/botler-agent/internal/identity"

const (
	SchemaVersion = 1

	SourceConversationArchive = "conversation_archive"
	SourceImportedTaskLog     = "imported_task_log"

	ActionSearch  = "search"
	ActionContext = "context"
	ActionRange   = "range"

	defaultSearchLimit = 10
	maxSearchLimit     = 10
	maxRangeLimit      = 20
	maxSnippetChars    = 300
	maxContextChars    = 1000
	maxContextWindow   = 2
	maxContextResult   = 5
	maxCursorPayload   = 2048
)

// Access is the already-authenticated caller scope supplied by the framework.
type Access struct {
	Identity         identity.Identity
	SelectedProjects []string
	AnonymousImport  bool
}

// Args are the model-visible history tool parameters. Scope identifiers are deliberately absent.
type Args struct {
	Action   string `json:"action"`
	Query    string `json:"query,omitempty"`
	Project  string `json:"project,omitempty"`
	From     *int64 `json:"from,omitempty"`
	To       *int64 `json:"to,omitempty"`
	Cursor   string `json:"cursor,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	RecordID string `json:"record_id,omitempty"`
	Before   int    `json:"before,omitempty"`
	After    int    `json:"after,omitempty"`
}

// Result is one raw history record.
type Result struct {
	ID          string `json:"id"`
	Time        int64  `json:"time"`
	Project     string `json:"project,omitempty"`
	SourceType  string `json:"source_type"`
	Text        string `json:"text"`
	OriginalLen int    `json:"original_chars"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// SearchResult is a bounded page of raw history hits.
type SearchResult struct {
	Action        string   `json:"action"`
	Results       []Result `json:"results"`
	NextCursor    string   `json:"next_cursor,omitempty"`
	Bounded       bool     `json:"bounded,omitempty"`
	Truncated     bool     `json:"truncated,omitempty"`
	IndexLag      int64    `json:"index_lag_ms,omitempty"`
	IndexDegraded bool     `json:"index_degraded,omitempty"`
	Unavailable   bool     `json:"-"`
}

// Record is the internal logical history row.
type Record struct {
	ID                string
	SourceType        string
	SourceRecordID    string
	SourceRef         string
	OriginSource      string
	BatchID           string
	TaskID            string
	Phase             string
	Status            string
	ScopeID           string
	Project           string
	ContentHash       string
	CreatedAt         int64
	Epoch             uint64
	Seq               uint64
	Text              string
	OriginalChars     int
	ImportedAnonymous bool
}
