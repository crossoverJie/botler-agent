package desktopclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
)

const (
	maxResponseBody = 32 << 20
	requestTimeout  = 30 * time.Second
	// submitBaseTimeout leaves room for a slow tailnet link to deliver a chat
	// submission; extra time is added per uploaded byte below.
	submitBaseTimeout   = 60 * time.Second
	submitMinThroughput = 64 << 10 // bytes per second used to size the upload budget
	// activityLogsTimeout gives the activity page's log list more room over a
	// relayed Tailscale link; the server scans the log files to answer it.
	activityLogsTimeout = 2 * time.Minute
)

// APIError is a non-2xx desktop API response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("desktop API returned HTTP %d", e.Status)
	}
	return e.Message
}

// Client talks to one local or remote Botler desktop API.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient creates an HTTP API client. A nil HTTP client gets a no-global-timeout client so SSE
// streams are governed by their request context.
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Transport: &http.Transport{Proxy: nil}}
	}
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    httpClient,
	}
}

func (c *Client) endpoint(path string, query url.Values) string {
	target := c.BaseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return target
}

func (c *Client) newRequest(ctx context.Context, method, target string, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	return req, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body, out any) error {
	return c.doJSONTimeout(ctx, requestTimeout, method, path, query, body, out)
}

func (c *Client) doJSONTimeout(ctx context.Context, timeout time.Duration, method, path string, query url.Values, body, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := c.newRequest(ctx, method, c.endpoint(path, query), body)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxResponseBody {
		return errors.New("desktop API response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &payload)
		return &APIError{Status: resp.StatusCode, Message: payload.Error}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Health probes the backend.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	err := c.doJSON(ctx, http.MethodGet, "/v1/health", nil, nil, &out)
	return out, err
}

// Timeline loads one page of unified messages.
func (c *Client) Timeline(ctx context.Context, before string, limit int) (TimelineResponse, error) {
	q := url.Values{}
	if before != "" {
		q.Set("before", before)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out TimelineResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/timeline", q, nil, &out)
	return out, err
}

// Submit starts one chat task and returns its task id. requestID is the client-generated UUID that
// becomes the task id, so retrying the same submission is idempotent on the backend.
func (c *Client) Submit(ctx context.Context, requestID, message, projectHint string, images []ImageInput) (string, error) {
	type imagePayload struct {
		Data     string `json:"data"`
		MimeType string `json:"mime_type"`
	}
	payloadImages := make([]imagePayload, 0, len(images))
	bodySize := len(message) + len(projectHint) + len(requestID) + 128
	for _, image := range images {
		encoded := base64.StdEncoding.EncodeToString(image.Data)
		bodySize += len(encoded) + len(image.MimeType) + 32
		payloadImages = append(payloadImages, imagePayload{
			Data:     encoded,
			MimeType: image.MimeType,
		})
	}
	body := map[string]any{
		"request_id":   requestID,
		"message":      message,
		"project_hint": projectHint,
		"images":       payloadImages,
	}
	var out struct {
		TaskID string `json:"task_id"`
	}
	err := c.doJSONTimeout(ctx, submitTimeout(bodySize), http.MethodPost, "/v1/chat", nil, body, &out)
	return out.TaskID, err
}

// submitTimeout scales the upload budget with the request body, so a large image over a slow
// relayed tailnet path is not cut off at the generic request timeout.
func submitTimeout(bodySize int) time.Duration {
	if bodySize <= 0 {
		return submitBaseTimeout
	}
	extra := time.Duration(bodySize/submitMinThroughput+1) * time.Second
	return submitBaseTimeout + extra
}

// Image fetches an image stored under the backend's DATA_ROOT by its path.
func (c *Client) Image(ctx context.Context, path string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	q := url.Values{"path": []string{path}}
	req, err := c.newRequest(ctx, http.MethodGet, c.endpoint("/v1/images", q), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxResponseBody {
		return nil, errors.New("desktop API response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &payload)
		return nil, &APIError{Status: resp.StatusCode, Message: payload.Error}
	}
	if len(raw) == 0 {
		return nil, errors.New("empty image response")
	}
	return raw, nil
}

// Task fetches the current or final task snapshot.
func (c *Client) Task(ctx context.Context, taskID string) (TaskSnapshot, error) {
	var out TaskSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(taskID), nil, nil, &out)
	return out, err
}

// Cancel asks the backend to cancel one task.
func (c *Client) Cancel(ctx context.Context, taskID string) error {
	return c.doJSON(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(taskID)+"/cancel", nil, nil, nil)
}

// Stream follows one task until its terminal event.
func (c *Client) Stream(ctx context.Context, taskID string, onEvent func(StreamEvent)) error {
	q := url.Values{"task_id": []string{taskID}}
	req, err := c.newRequest(ctx, http.MethodGet, c.endpoint("/v1/events", q), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
		var payload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &payload)
		return &APIError{Status: resp.StatusCode, Message: payload.Error}
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	eventType := ""
	data := ""
	dispatch := func() error {
		if eventType == "" || data == "" {
			eventType, data = "", ""
			return nil
		}
		var event StreamEvent
		event.Type = eventType
		switch eventType {
		case "text.delta":
			var payload struct {
				Delta string `json:"delta"`
				Text  string `json:"text"`
			}
			if err := json.Unmarshal([]byte(data), &payload); err != nil {
				return err
			}
			event.Delta = payload.Delta
			event.Text = payload.Text
		case "turn.completed", "turn.failed":
			if err := json.Unmarshal([]byte(data), &event.Snapshot); err != nil {
				return err
			}
		}
		if onEvent != nil {
			onEvent(event)
		}
		eventType, data = "", ""
		if event.Type == "turn.completed" || event.Type == "turn.failed" {
			return io.EOF
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if err := dispatch(); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
		case strings.HasPrefix(line, "event:"):
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data += strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("desktop event stream ended before a terminal event")
}

// Search queries the backend global history index.
func (c *Client) Search(ctx context.Context, query string, from, to *int64, cursor string, limit int) (SearchResult, error) {
	q := url.Values{"q": []string{query}}
	if from != nil {
		q.Set("from", strconv.FormatInt(*from, 10))
	}
	if to != nil {
		q.Set("to", strconv.FormatInt(*to, 10))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var envelope struct {
		Enabled bool            `json:"enabled"`
		Result  json.RawMessage `json:"result"`
		Error   string          `json:"error"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/search", q, nil, &envelope); err != nil {
		return SearchResult{}, err
	}
	result := SearchResult{Enabled: envelope.Enabled, Error: envelope.Error, Results: []SearchItem{}}
	if len(envelope.Result) > 0 {
		var inner struct {
			Results       []SearchItem `json:"results"`
			NextCursor    string       `json:"next_cursor"`
			IndexLag      int64        `json:"index_lag_ms"`
			IndexDegraded bool         `json:"index_degraded"`
		}
		if err := json.Unmarshal(envelope.Result, &inner); err != nil {
			return SearchResult{}, err
		}
		result.Results = inner.Results
		result.NextCursor = inner.NextCursor
		result.IndexLag = inner.IndexLag
		result.Degraded = inner.IndexDegraded
	}
	return result, nil
}

// Settings loads the backend settings snapshot.
func (c *Client) Settings(ctx context.Context) (Settings, error) {
	var out Settings
	err := c.doJSON(ctx, http.MethodGet, "/v1/settings", nil, nil, &out)
	return out, err
}

// SystemPrompt loads the system prompt the backend runs with and whether it
// is the built-in default because no system-prompt.md is present.
func (c *Client) SystemPrompt(ctx context.Context) (SystemPrompt, error) {
	var out SystemPrompt
	err := c.doJSON(ctx, http.MethodGet, "/v1/config/system-prompt", nil, nil, &out)
	return out, err
}

// SaveSystemPrompt stores a new system prompt and lets the backend re-read it live.
func (c *Client) SaveSystemPrompt(ctx context.Context, content string) error {
	return c.doJSON(ctx, http.MethodPut, "/v1/config/system-prompt", nil, map[string]string{"content": content}, nil)
}

// Backups lists restorable backend config backups.
func (c *Client) Backups(ctx context.Context) ([]control.BackupEntry, error) {
	var out []control.BackupEntry
	err := c.doJSON(ctx, http.MethodGet, "/v1/config/backups", nil, nil, &out)
	return out, err
}

// RestoreBackup restores one backend config backup.
func (c *Client) RestoreBackup(ctx context.Context, name, file string) error {
	return c.doJSON(ctx, http.MethodPost, "/v1/config/backups/restore", nil, map[string]string{
		"name": name,
		"file": file,
	}, nil)
}

// Schedules loads all schedule entries.
func (c *Client) Schedules(ctx context.Context) ([]scheduler.Schedule, error) {
	var out []scheduler.Schedule
	err := c.doJSON(ctx, http.MethodGet, "/v1/schedules", nil, nil, &out)
	return out, err
}

// SaveSchedules replaces the schedule store after backend validation.
func (c *Client) SaveSchedules(ctx context.Context, items []scheduler.Schedule) ([]scheduler.Schedule, error) {
	var out SchedulesResponse
	err := c.doJSON(ctx, http.MethodPut, "/v1/schedules", nil, map[string]any{"schedules": items}, &out)
	return out.Schedules, err
}

// PreviewSchedule computes an unsaved schedule's next fire time.
func (c *Client) PreviewSchedule(ctx context.Context, item scheduler.Schedule) (PreviewResponse, error) {
	var out PreviewResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/schedules/preview", nil, item, &out)
	return out, err
}

// ScheduleRuns loads one schedule's run history.
func (c *Client) ScheduleRuns(ctx context.Context, id string, limit, offset int) (scheduler.RunsPage, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var out scheduler.RunsPage
	err := c.doJSON(ctx, http.MethodGet, "/v1/schedules/"+url.PathEscape(id)+"/runs", q, nil, &out)
	return out, err
}

// Logs queries task activity.
func (c *Client) Logs(ctx context.Context, query logs.LogQuery) (logs.LogPage, error) {
	q := url.Values{}
	if query.From != nil {
		q.Set("from", strconv.FormatInt(*query.From, 10))
	}
	if query.To != nil {
		q.Set("to", strconv.FormatInt(*query.To, 10))
	}
	if query.Project != "" {
		q.Set("project", query.Project)
	}
	if query.Source != "" {
		q.Set("source", query.Source)
	}
	if query.ScheduleID != "" {
		q.Set("scheduleId", query.ScheduleID)
	}
	if query.Phase != "" {
		q.Set("phase", query.Phase)
	}
	if query.Q != "" {
		q.Set("q", query.Q)
	}
	if query.Limit > 0 {
		q.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Offset > 0 {
		q.Set("offset", strconv.Itoa(query.Offset))
	}
	if query.Summary {
		q.Set("summary", "1")
	}
	var out logs.LogPage
	err := c.doJSONTimeout(ctx, activityLogsTimeout, http.MethodGet, "/v1/activity/logs", q, nil, &out)
	return out, err
}

// Log loads one task log.
func (c *Client) Log(ctx context.Context, id string) (logs.TaskLog, error) {
	var out logs.TaskLog
	err := c.doJSON(ctx, http.MethodGet, "/v1/activity/logs/"+url.PathEscape(id), nil, nil, &out)
	return out, err
}

// Summary loads task-log aggregate counts.
func (c *Client) Summary(ctx context.Context) (logs.TaskSummary, error) {
	var out logs.TaskSummary
	err := c.doJSON(ctx, http.MethodGet, "/v1/activity/summary", nil, nil, &out)
	return out, err
}

// TokenStats loads token and task counts aggregated into time buckets, used
// by the activity heatmaps. granularity is hour | day | week (empty = day).
func (c *Client) TokenStats(ctx context.Context, from, to int64, granularity string) (logs.TokenSeries, error) {
	q := url.Values{}
	if from > 0 {
		q.Set("from", strconv.FormatInt(from, 10))
	}
	if to > 0 {
		q.Set("to", strconv.FormatInt(to, 10))
	}
	if granularity != "" {
		q.Set("granularity", granularity)
	}
	var out logs.TokenSeries
	err := c.doJSON(ctx, http.MethodGet, "/v1/activity/token-stats", q, nil, &out)
	return out, err
}

// DiskUsage loads task-log disk usage.
func (c *Client) DiskUsage(ctx context.Context) (logs.DiskUsageReport, error) {
	var out logs.DiskUsageReport
	err := c.doJSON(ctx, http.MethodGet, "/v1/activity/usage", nil, nil, &out)
	return out, err
}

// CleanupLogs requests task-log cleanup.
func (c *Client) CleanupLogs(ctx context.Context, opts logs.CleanupOptions) (logs.CleanupResult, error) {
	body := map[string]any{
		"before": opts.Before,
		"days":   opts.Days,
		"dryRun": opts.DryRun,
	}
	var out logs.CleanupResult
	err := c.doJSON(ctx, http.MethodPost, "/v1/activity/cleanup", nil, body, &out)
	return out, err
}

// ActivityHealth loads monitor health and stats snapshots.
func (c *Client) ActivityHealth(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/v1/activity/health", nil, nil, &out)
	return out, err
}

// WeChatStatus loads the WeChat backend status.
func (c *Client) WeChatStatus(ctx context.Context) (WeChatStatus, error) {
	var out WeChatStatus
	err := c.doJSON(ctx, http.MethodGet, "/v1/wechat/status", nil, nil, &out)
	return out, err
}

// StartWeChatPairing starts QR pairing and returns the rendered QR image.
func (c *Client) StartWeChatPairing(ctx context.Context) (PairStart, error) {
	var out PairStart
	err := c.doJSON(ctx, http.MethodPost, "/v1/wechat/pair", nil, nil, &out)
	return out, err
}

// WeChatPairStatus polls the active pairing state.
func (c *Client) WeChatPairStatus(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/v1/wechat/pair/status", nil, nil, &out)
	return out, err
}

// CancelWeChatPairing aborts the active QR pairing.
func (c *Client) CancelWeChatPairing(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/v1/wechat/pair/cancel", nil, nil, nil)
}

// DataProjects lists the projects under the backend's BOTLER_HOME_DIR.
func (c *Client) DataProjects(ctx context.Context) (DataProjects, error) {
	var out DataProjects
	err := c.doJSON(ctx, http.MethodGet, "/v1/data/projects", nil, nil, &out)
	return out, err
}
