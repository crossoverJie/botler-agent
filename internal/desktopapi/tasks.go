package desktopapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/version"
)

// DispatchFunc is the dispatch seam used by the desktop service. Production uses dispatch.Dispatch;
// tests inject a deterministic implementation.
type DispatchFunc func(context.Context, string, dispatch.Options) dispatch.Result

// Task status values exposed by the desktop service.
const (
	TaskQueued    = "queued"
	TaskRunning   = "running"
	TaskCompleted = "completed"
	TaskFailed    = "failed"
)

// TaskSnapshot is the current or final state of one desktop task.
type TaskSnapshot struct {
	TaskID     string   `json:"task_id"`
	Status     string   `json:"status"`
	Text       string   `json:"text,omitempty"`
	Partial    string   `json:"partial,omitempty"`
	Images     []string `json:"images,omitempty"`
	Result     string   `json:"result_status,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	Error      string   `json:"error,omitempty"`
	CreatedAt  int64    `json:"created_at"`
	FinishedAt int64    `json:"finished_at,omitempty"`
}

// SubmitInput is one desktop chat submission.
type SubmitInput struct {
	// RequestID is the client-generated UUID v4 used as the task id. A repeat
	// submission with the same id is deduplicated against the existing task.
	RequestID string
	// Fingerprint identifies the submitted payload so that an id reused with
	// different content is rejected instead of silently dropped.
	Fingerprint   string
	Message       string
	ProjectHint   string
	InboundImages []agentrt.InboundImage
}

var (
	// errRequestConflict reports a request id reused with a different payload.
	errRequestConflict = errors.New("request_id was already used for a different message")
	// errRequestExpired reports a retry whose task was already evicted.
	errRequestExpired = errors.New("request has already completed and expired")
)

type streamEvent struct {
	Type string
	Data []byte
}

type desktopTask struct {
	id          string
	fingerprint string
	createdAt   int64

	mu            sync.Mutex
	cond          *sync.Cond
	status        string
	partial       strings.Builder
	events        []streamEvent
	closed        bool
	snapshot      TaskSnapshot
	cancel        context.CancelFunc
	cancelRequest bool
}

func newDesktopTask(id string, cancel context.CancelFunc) *desktopTask {
	t := &desktopTask{
		id:        id,
		createdAt: time.Now().UnixMilli(),
		status:    TaskQueued,
		cancel:    cancel,
		snapshot: TaskSnapshot{
			TaskID:    id,
			Status:    TaskQueued,
			CreatedAt: time.Now().UnixMilli(),
			Images:    []string{},
		},
	}
	t.cond = sync.NewCond(&t.mu)
	return t
}

func (t *desktopTask) appendDelta(delta string) {
	if delta == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.cancelRequest {
		return
	}
	t.partial.WriteString(delta)
	partial := t.partial.String()
	payload, _ := json.Marshal(map[string]string{
		"task_id": t.id,
		"delta":   delta,
		"text":    partial,
	})
	t.events = append(t.events, streamEvent{Type: "text.delta", Data: payload})
	t.cond.Broadcast()
}

func (t *desktopTask) markRunning() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.status = TaskRunning
	t.snapshot.Status = TaskRunning
}

func (t *desktopTask) complete(result dispatch.Result) {
	status := TaskFailed
	reason := "error"
	errText := result.Text
	text := result.Text
	switch result.Status {
	case logs.StatusCancelled:
		reason = "cancelled"
		text = ""
		errText = ""
	case logs.StatusError, logs.StatusValidationFailed:
		reason = "error"
	default:
		status = TaskCompleted
		reason = ""
		errText = ""
	}
	t.finish(status, text, result.Images, string(result.Status), reason, errText)
}

func (t *desktopTask) failDuringShutdown() {
	t.finish(TaskFailed, "", nil, string(logs.StatusCancelled), "cancelled", "")
}

func (t *desktopTask) finish(status, text string, images []string, resultStatus, reason, errText string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if images == nil {
		images = []string{}
	}
	partial := t.partial.String()
	t.status = status
	t.closed = true
	t.snapshot = TaskSnapshot{
		TaskID:     t.id,
		Status:     status,
		Text:       text,
		Partial:    partial,
		Images:     images,
		Result:     resultStatus,
		Reason:     reason,
		Error:      errText,
		CreatedAt:  t.createdAt,
		FinishedAt: time.Now().UnixMilli(),
	}
	eventType := "turn.completed"
	if status != TaskCompleted {
		eventType = "turn.failed"
	}
	payload, _ := json.Marshal(t.snapshot)
	t.events = append(t.events, streamEvent{Type: eventType, Data: payload})
	t.cond.Broadcast()
}

func (t *desktopTask) subscribe() (TaskSnapshot, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := t.snapshot
	snap.Partial = t.partial.String()
	return snap, len(t.events)
}

func (t *desktopTask) waitEvents(ctx context.Context, cursor int) ([]streamEvent, bool) {
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			t.mu.Lock()
			t.cond.Broadcast()
			t.mu.Unlock()
		case <-stop:
		}
	}()
	defer close(stop)

	t.mu.Lock()
	defer t.mu.Unlock()
	for cursor >= len(t.events) && !t.closed && ctx.Err() == nil {
		t.cond.Wait()
	}
	if ctx.Err() != nil {
		return nil, false
	}
	if cursor >= len(t.events) {
		return nil, true
	}
	out := append([]streamEvent(nil), t.events[cursor:]...)
	return out, t.closed
}

func (t *desktopTask) snapshotValue() TaskSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := t.snapshot
	if snap.Status == TaskQueued || snap.Status == TaskRunning {
		snap.Status = t.status
		snap.Partial = t.partial.String()
	}
	return snap
}

type taskManager struct {
	root     context.Context
	dispatch DispatchFunc

	mu         sync.Mutex
	tasks      map[string]*desktopTask
	order      []string
	tombstones map[string]string
	tombOrder  []string
}

// maxTombstones bounds the remembered evicted request ids.
const maxTombstones = 512

func newTaskManager(ctx context.Context, fn DispatchFunc) *taskManager {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		fn = dispatch.Dispatch
	}
	return &taskManager{
		root:       ctx,
		dispatch:   fn,
		tasks:      map[string]*desktopTask{},
		tombstones: map[string]string{},
	}
}

// submit creates and starts a task. When the caller supplies a request id that already has a
// task with the same fingerprint, the existing task id is returned without dispatching again.
func (m *taskManager) submit(in SubmitInput) (string, error) {
	id := strings.TrimSpace(in.RequestID)
	if id == "" {
		id = version.NewID()
	}
	m.mu.Lock()
	if existing, ok := m.tasks[id]; ok {
		if existing.fingerprint == in.Fingerprint {
			m.mu.Unlock()
			return id, nil
		}
		m.mu.Unlock()
		return "", errRequestConflict
	}
	if fingerprint, ok := m.tombstones[id]; ok {
		m.mu.Unlock()
		if fingerprint == in.Fingerprint {
			return "", errRequestExpired
		}
		return "", errRequestConflict
	}
	ctx, cancel := context.WithCancel(m.root)
	task := newDesktopTask(id, cancel)
	task.fingerprint = in.Fingerprint
	m.tasks[id] = task
	m.order = append(m.order, id)
	m.evictLocked()
	m.mu.Unlock()

	go func() {
		defer cancel()
		task.markRunning()
		res := m.dispatch(ctx, in.Message, dispatch.Options{
			ID:            id,
			Source:        "desktop",
			ProjectHint:   in.ProjectHint,
			InboundImages: in.InboundImages,
			Identity: identity.Identity{
				Channel:        "desktop",
				ConversationID: "main",
				PrincipalID:    "owner",
			},
			OnDelta: task.appendDelta,
		})
		if ctx.Err() != nil {
			task.failDuringShutdown()
			return
		}
		task.complete(res)
	}()
	return id, nil
}

func (m *taskManager) evictLocked() {
	const keep = 128
	for len(m.order) > keep {
		id := m.order[0]
		task := m.tasks[id]
		task.mu.Lock()
		done := task.closed
		task.mu.Unlock()
		if !done {
			break
		}
		delete(m.tasks, id)
		m.order = m.order[1:]
		m.recordTombstoneLocked(id, task.fingerprint)
	}
}

// recordTombstoneLocked remembers an evicted request id so a late retry is not run twice.
func (m *taskManager) recordTombstoneLocked(id, fingerprint string) {
	if id == "" {
		return
	}
	m.tombstones[id] = fingerprint
	m.tombOrder = append(m.tombOrder, id)
	for len(m.tombOrder) > maxTombstones {
		oldest := m.tombOrder[0]
		m.tombOrder = m.tombOrder[1:]
		delete(m.tombstones, oldest)
	}
}

func (m *taskManager) get(id string) (*desktopTask, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	return task, ok
}

func (m *taskManager) cancel(id string) bool {
	task, ok := m.get(id)
	if !ok {
		return false
	}
	task.mu.Lock()
	if task.closed || task.cancelRequest {
		closed := task.closed
		task.mu.Unlock()
		return !closed
	}
	task.cancelRequest = true
	task.mu.Unlock()
	task.cancel()
	return true
}
