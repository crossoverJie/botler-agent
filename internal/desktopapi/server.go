package desktopapi

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	historysearch "github.com/crossoverJie/botler-agent/internal/history"
	"github.com/crossoverJie/botler-agent/internal/monitor"
	"github.com/crossoverJie/botler-agent/internal/version"
)

const (
	maxJSONBody   = 1 << 20
	maxImageBody  = 12 << 20
	maxImageBytes = 8 << 20
)

// Options configures the desktop HTTP service.
type Options struct {
	Token    string
	Dispatch DispatchFunc
	Config   func() *config.Config
}

// Server exposes the Botler desktop API. It is transport-agnostic: the loopback listener and the
// tsnet listener use the same handler with different authentication wrappers.
type Server struct {
	tasks    *taskManager
	configFn func() *config.Config
	mux      *http.ServeMux
}

// New constructs a desktop API server tied to root. Cancelling root cancels active tasks.
func New(root context.Context, opts Options) *Server {
	cfgFn := opts.Config
	if cfgFn == nil {
		cfgFn = config.C
	}
	s := &Server{
		tasks:    newTaskManager(root, opts.Dispatch),
		configFn: cfgFn,
		mux:      http.NewServeMux(),
	}
	s.routes()
	return s
}

// Handler returns the raw API handler. Callers must attach the listener-specific authentication:
// bearer token for loopback, tailnet WhoIs ownership for remote access.
func (s *Server) Handler() http.Handler { return gzipHandler(s.mux) }

// gzipHandler compresses JSON API responses when the client accepts gzip. Over a
// remote Tailscale link this cuts large activity log pages by several times; the
// event stream, images and Data project files are passed through untouched
// because they may be served with ranges and byte-exact Content-Length headers.
func gzipHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || gzipPassthroughPath(r.URL.Path) ||
			!strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err != nil {
			w.Header().Del("Content-Encoding")
			next.ServeHTTP(w, r)
			return
		}
		defer gz.Close()
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, writer: gz}, r)
	})
}

// gzipPassthroughPath reports whether path is served without gzip: the event
// stream and images are not JSON, and Data project files use http.ServeContent
// so compressing them would desync Content-Length and Range responses.
func gzipPassthroughPath(path string) bool {
	return path == "/v1/events" || path == "/v1/images" ||
		path == "/v1/data/projects" || strings.HasPrefix(path, "/v1/data/projects/")
}

type gzipResponseWriter struct {
	http.ResponseWriter
	writer *gzip.Writer
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) { return g.writer.Write(p) }

// Flush forwards flushes to the gzip stream and then the underlying writer so
// streamed responses are not buffered until the handler returns.
func (g *gzipResponseWriter) Flush() {
	_ = g.writer.Flush()
	if flusher, ok := g.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap exposes the underlying writer to http.ResponseController callers.
func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// LocalHandler authenticates the loopback API with a per-process bearer token.
func (s *Server) LocalHandler(token string) http.Handler {
	h := s.Handler()
	token = strings.TrimSpace(token)
	if token == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusServiceUnavailable, "desktop API token is not configured")
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /v1/health", s.handleHealth)
	s.mux.HandleFunc("POST /v1/chat", s.handleChat)
	s.mux.HandleFunc("GET /v1/events", s.handleEvents)
	s.mux.HandleFunc("GET /v1/tasks/{id}", s.handleTask)
	s.mux.HandleFunc("POST /v1/tasks/{id}/cancel", s.handleCancel)
	s.mux.HandleFunc("GET /v1/timeline", s.handleTimeline)
	s.mux.HandleFunc("GET /v1/images", s.handleImage)
	s.mux.HandleFunc("GET /v1/search", s.handleSearch)

	s.activityRoutes()
	s.scheduleRoutes()
	s.settingsRoutes()
	s.wechatRoutes()
	s.dataRoutes()
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encode response failed")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func readJSON(r *http.Request, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("request body too large")
	}
	if len(raw) == 0 {
		return []byte("{}"), nil
	}
	if !json.Valid(raw) {
		return nil, errors.New("invalid JSON body")
	}
	return raw, nil
}

func queryInt64(r *http.Request, key string) (*int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid %s", key)
	}
	return &value, nil
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	cfg := s.configFn()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                     true,
		"version":                version.String(),
		"provider":               cfg.Provider,
		"model":                  cfg.Model,
		"archive_enabled":        cfg.ConversationArchiveEnabled,
		"history_search_enabled": cfg.HistorySearchEnabled,
		"started_at":             monitor.StartedAtMs(),
	})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	raw, err := readJSON(r, maxImageBody)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var body struct {
		RequestID   string `json:"request_id"`
		Message     string `json:"message"`
		ProjectHint string `json:"project_hint"`
		Images      []struct {
			Data     string `json:"data"`
			MimeType string `json:"mime_type"`
		} `json:"images"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	requestID := strings.TrimSpace(body.RequestID)
	if requestID != "" && !uuidV4Re.MatchString(requestID) {
		writeError(w, http.StatusBadRequest, "request_id: must be a UUID v4")
		return
	}
	message := strings.TrimSpace(body.Message)
	if message == "" && len(body.Images) == 0 {
		writeError(w, http.StatusBadRequest, "message or image is required")
		return
	}
	images := make([]agentrt.InboundImage, 0, len(body.Images))
	for i, image := range body.Images {
		decoded, err := base64.StdEncoding.DecodeString(image.Data)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("image[%d]: invalid base64", i))
			return
		}
		if len(decoded) == 0 || len(decoded) > maxImageBytes {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("image[%d]: invalid size", i))
			return
		}
		mimeType := strings.TrimSpace(image.MimeType)
		if mimeType == "" {
			mimeType = http.DetectContentType(decoded)
		}
		if !strings.HasPrefix(mimeType, "image/") {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("image[%d]: unsupported content type", i))
			return
		}
		images = append(images, agentrt.InboundImage{Data: decoded, MimeType: mimeType})
	}
	projectHint := strings.TrimSpace(body.ProjectHint)
	taskID, err := s.tasks.submit(SubmitInput{
		RequestID:     requestID,
		Fingerprint:   submitFingerprint(message, projectHint, images),
		Message:       message,
		ProjectHint:   projectHint,
		InboundImages: images,
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"task_id": taskID})
}

// uuidV4Re matches the UUID v4 format generated by version.NewID and the desktop client.
var uuidV4Re = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)

// submitFingerprint hashes everything that changes the task's output, so a request id is only
// treated as a retry when the payload is identical.
func submitFingerprint(message, projectHint string, images []agentrt.InboundImage) string {
	h := sha256.New()
	write := func(data []byte) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(data)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(data)
	}
	write([]byte(message))
	write([]byte(projectHint))
	var count [4]byte
	binary.BigEndian.PutUint32(count[:], uint32(len(images)))
	_, _ = h.Write(count[:])
	for _, image := range images {
		write([]byte(image.MimeType))
		write(image.Data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Server) handleTask(w http.ResponseWriter, r *http.Request) {
	task, ok := s.tasks.get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	writeJSON(w, http.StatusOK, task.snapshotValue())
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	task, ok := s.tasks.get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	if task.snapshotValue().Status == TaskCompleted || task.snapshotValue().Status == TaskFailed {
		writeJSON(w, http.StatusConflict, map[string]any{"cancelled": false, "status": task.snapshotValue().Status})
		return
	}
	s.tasks.cancel(task.id)
	writeJSON(w, http.StatusAccepted, map[string]any{"cancelled": true})
}

func writeSSE(w http.ResponseWriter, event streamEvent) error {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, event.Data); err != nil {
		return err
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	task, ok := s.tasks.get(taskID)
	if !ok {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	snapshot, cursor := task.subscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	if snapshot.Status == TaskCompleted || snapshot.Status == TaskFailed {
		eventType := "turn.completed"
		if snapshot.Status == TaskFailed {
			eventType = "turn.failed"
		}
		body, _ := json.Marshal(snapshot)
		_ = writeSSE(w, streamEvent{Type: eventType, Data: body})
		return
	}
	if snapshot.Partial != "" {
		body, _ := json.Marshal(map[string]string{
			"task_id": taskID,
			"delta":   snapshot.Partial,
			"text":    snapshot.Partial,
		})
		if err := writeSSE(w, streamEvent{Type: "text.delta", Data: body}); err != nil {
			return
		}
	}
	for {
		events, closed := task.waitEvents(r.Context(), cursor)
		if r.Context().Err() != nil {
			return
		}
		for _, event := range events {
			cursor++
			if err := writeSSE(w, event); err != nil {
				return
			}
		}
		if closed {
			return
		}
	}
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50)
	page, err := conversation.TimelineBefore(strings.TrimSpace(r.URL.Query().Get("before")), limit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.configFn()
	writeJSON(w, http.StatusOK, map[string]any{
		"items":                  page.Items,
		"next_cursor":            page.NextCursor,
		"has_more":               page.HasMore,
		"degraded":               page.Degraded,
		"archive_enabled":        cfg.ConversationArchiveEnabled,
		"history_search_enabled": cfg.HistorySearchEnabled,
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	cfg := s.configFn()
	if !cfg.HistorySearchEnabled {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"results": []any{},
		})
		return
	}
	from, err := queryInt64(r, "from")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	to, err := queryInt64(r, "to")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	result, err := historysearch.Query(r.Context(), cfg, historysearch.Args{
		Action: historysearch.ActionSearch,
		Query:  query,
		From:   from,
		To:     to,
		Cursor: r.URL.Query().Get("cursor"),
		Limit:  queryInt(r, "limit", 10),
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"enabled": true, "error": err.Error(), "results": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "result": result})
}
