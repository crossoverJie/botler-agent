package desktopapi

import (
	"context"
	"encoding/json"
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
	Message       string
	ProjectHint   string
	InboundImages []agentrt.InboundImage
}

type streamEvent struct {
	Type string
	Data []byte
}

type desktopTask struct {
	id        string
	createdAt int64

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

	mu    sync.Mutex
	tasks map[string]*desktopTask
	order []string
}

func newTaskManager(ctx context.Context, fn DispatchFunc) *taskManager {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		fn = dispatch.Dispatch
	}
	return &taskManager{root: ctx, dispatch: fn, tasks: map[string]*desktopTask{}}
}

func (m *taskManager) submit(in SubmitInput) string {
	id := version.NewID()
	ctx, cancel := context.WithCancel(m.root)
	task := newDesktopTask(id, cancel)
	m.mu.Lock()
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
	return id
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
