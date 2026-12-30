package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/monitor"
	"github.com/crossoverJie/botler-agent/internal/paths"
	"github.com/crossoverJie/botler-agent/internal/reflection"
	"github.com/crossoverJie/botler-agent/internal/runner"
	"github.com/crossoverJie/botler-agent/internal/safety"
	"github.com/crossoverJie/botler-agent/internal/tools"
	"github.com/crossoverJie/botler-agent/internal/version"
)

// dedupWindow is v1's 5-minute duplicate window.
const dedupWindow = 5 * time.Minute

var (
	mu                  sync.Mutex
	seen                = map[string]time.Time{}
	summaryConfigWarned sync.Once
	summaryClientMu     sync.Mutex
	summaryClientCfg    *config.Config
	summaryClient       conversation.Summarizer
	summaryClientErr    error
	// chain is the sequential queue: only one task writes to the data directory at a time.
	chain = make(chan struct{}, 1)
)

func init() { chain <- struct{}{} }

func acquire(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-chain:
		if ctx.Err() != nil {
			release()
			return false
		}
		return true
	case <-ctx.Done():
		return false
	}
}

func release() { chain <- struct{}{} }

func getConversationSummarizer() (conversation.Summarizer, error) {
	cfg := config.C()
	summaryClientMu.Lock()
	defer summaryClientMu.Unlock()
	if summaryClientCfg == cfg {
		return summaryClient, summaryClientErr
	}
	client, err := runner.NewConversationSummarizer()
	summaryClientCfg = cfg
	summaryClient = client
	summaryClientErr = err
	return client, err
}

func isDuplicate(id string) bool {
	if id == "" {
		return false
	}
	mu.Lock()
	defer mu.Unlock()
	now := time.Now()
	// The map is never pruned (v1 behaviour): "5 minutes" only applies at decision time.
	if prev, ok := seen[id]; ok && now.Sub(prev) < dedupWindow {
		return true
	}
	seen[id] = now
	return false
}

var zeroUsage = logs.TokenUsageLog{}

func minimalLog(taskID, source string, startedAt int64, status logs.TaskStatus, userMessage, replyText string) logs.TaskLog {
	c := config.C()
	return logs.TaskLog{
		ID:           version.NewID(),
		TaskID:       taskID,
		Phase:        logs.PhaseExecute,
		Source:       source,
		Provider:     c.Provider,
		Model:        c.Model,
		Project:      nil,
		Projects:     []string{},
		Status:       status,
		StartedAt:    startedAt,
		EndedAt:      time.Now().UnixMilli(),
		DurationMs:   time.Now().UnixMilli() - startedAt,
		UserMessage:  userMessage,
		ReplyText:    replyText,
		Images:       []string{},
		Tools:        []logs.ToolCallLog{},
		Conversation: []logs.ConversationEntry{},
		Usage:        zeroUsage,
		Calls:        []logs.CallUsage{},
		ModelCache:   logs.ModelCacheStats{},
	}
}

// appendVisibleTurn appends the user-visible turn for the session's history and timeline. Every
// final status is recorded, including failures and cancellations, so a refresh still shows the
// exchange; abnormal outcomes carry their status and the UI marks them. fallbackReply and the
// timing/source fields cover outcomes where the runner returned no Result (runtime resolution
// error, panic recovery, cancellation).
func appendVisibleTurn(sessionKey, message string, result *runner.Result, status logs.TaskStatus, id identity.Identity, taskID, source string, startedAt, endedAt int64, fallbackReply string) {
	if !config.C().ConversationContextOn {
		return
	}
	recordable := true
	if result != nil {
		recordable = result.RecordConversationTurn
	}
	if !conversation.ShouldRecordTurn(logs.PhaseExecute, string(status), sessionKey, recordable) {
		return
	}
	abnormal := conversation.AbnormalStatus(string(status))
	turn := conversation.Turn{
		TS:         startedAt,
		User:       message,
		TaskID:     taskID,
		Source:     source,
		Status:     string(status),
		DurationMs: endedAt - startedAt,
	}
	var epoch uint64
	if result != nil {
		assistant := result.Text
		if assistant == "" && result.Log != nil {
			assistant = result.Log.ReplyText
		}
		assistant = trimSpace(assistant)
		if assistant == "" && len(result.Images) == 0 && !abnormal {
			return
		}
		turn.Assistant = assistant
		turn.UserImages = result.SavedInboundImages
		turn.AssistantImages = result.Images
		epoch = result.ConversationEpoch
		if result.Log != nil {
			if result.Log.StartedAt > 0 {
				turn.TS = result.Log.StartedAt
			}
			// The task log owns the execution duration; copying it even when it
			// is 0 keeps the turn in sync instead of adding dispatch-level jitter.
			turn.DurationMs = result.Log.DurationMs
			turn.Project = result.Log.Project
			turn.Projects = result.Log.Projects
			if result.Log.TaskID != "" {
				turn.TaskID = result.Log.TaskID
			}
			if result.Log.Source != "" {
				turn.Source = result.Log.Source
			}
		}
	} else {
		assistant := trimSpace(fallbackReply)
		if assistant == "" && !abnormal {
			return
		}
		turn.Assistant = assistant
		if turn.Source == "" {
			turn.Source = id.Channel
		}
	}
	if turn.DurationMs < 0 {
		turn.DurationMs = 0
	}
	err := conversation.AppendTurnAtEpoch(sessionKey, turn, config.C().ConversationContextTurns, epoch)
	if err != nil {
		if !errors.Is(err, conversation.ErrEpochChanged) {
			fmt.Fprintf(os.Stderr, "[conversation] append failed: %v\n", err)
		}
		return
	}
	if config.C().ConversationSummaryEnabled {
		summarizer, err := getConversationSummarizer()
		if err != nil {
			summaryConfigWarned.Do(func() {
				fmt.Fprintf(os.Stderr, "[conversation-summary] disabled: %v\n", err)
			})
			return
		}
		go func() {
			if err := conversation.TrySummarize(context.Background(), sessionKey, summarizer); err != nil &&
				!errors.Is(err, context.Canceled) && !conversation.IsSummaryNoop(err) {
				fmt.Fprintf(os.Stderr, "[conversation-summary] failed: %v\n", err)
			}
		}()
	}
}

// Dispatch processes a single user message: dedup, serial execution, validation with one
// self-heal retry, then commit. It never rejects.
func Dispatch(ctx context.Context, message string, opts Options) (dispatchResult Result) {
	dispatchStartedAt := time.Now().UnixMilli()
	taskID := opts.ID
	if taskID == "" {
		taskID = version.NewID()
	}
	source := opts.Source
	if source == "" {
		source = "cli"
	}
	sessionKey := opts.SessionKey
	if derived := opts.Identity.SessionKey(); derived != "" {
		sessionKey = derived
	}

	if isDuplicate(opts.ID) {
		fmt.Fprintf(os.Stderr, "[dispatch] Ignoring duplicate message %s\n", opts.ID)
		monitor.MarkDuplicate()
		logs.AppendTaskLog(minimalLog(taskID, source, dispatchStartedAt, logs.StatusDuplicate, message, DuplicateSentinel))
		return Result{Text: DuplicateSentinel, Images: []string{}, Status: logs.StatusDuplicate}
	}

	monitor.MarkEnqueued()
	monitor.MarkDispatched()
	if !acquire(ctx) {
		log := minimalLog(taskID, source, dispatchStartedAt, logs.StatusCancelled, message, "Cancelled")
		maybeStrictRedact(&log, message, len(opts.InboundImages) > 0)
		logs.AppendTaskLog(log)
		monitor.MarkStarted()
		monitor.MarkFinished()
		monitor.RecordStatus(string(logs.StatusCancelled))
		appendVisibleTurn(sessionKey, message, nil, logs.StatusCancelled, opts.Identity,
			taskID, source, dispatchStartedAt, time.Now().UnixMilli(), "")
		return Result{Text: "", Images: []string{}, Status: logs.StatusCancelled}
	}

	monitor.MarkStarted()
	var result *runner.Result
	var healResult *runner.Result
	finalStatus := logs.StatusSuccess
	out := func(text string, images []string, status logs.TaskStatus) Result {
		if images == nil {
			images = []string{}
		}
		return Result{Text: text, Images: images, Status: status}
	}
	// Runs after the accounting defer (and after panic recovery has finalized the result), so
	// reflection prepares a completion only for a successful, real IM task.
	defer func() {
		defer func() {
			if recover() != nil {
				dispatchResult.Delivery = nil
			}
		}()
		if dispatchResult.Delivery != nil {
			return
		}
		dispatchResult.Delivery = prepareReflectionCompletion(
			taskID, finalStatus, message, opts, result, healResult, dispatchResult.Text,
		)
	}()
	defer func() {
		appendVisibleTurn(sessionKey, message, result, finalStatus, opts.Identity,
			taskID, source, dispatchStartedAt, time.Now().UnixMilli(), dispatchResult.Text)
		monitor.MarkFinished()
		monitor.RecordStatus(string(finalStatus))
		monitor.SetLastDispatchDuration(time.Now().UnixMilli() - dispatchStartedAt)
		if finalStatus == logs.StatusError || finalStatus == logs.StatusValidationFailed {
			monitor.MarkFailed()
		}
		release()
	}()
	memoryFinalized := false
	// Safety net: a staged memory file must never survive an unexpected early return.
	defer func() {
		if !memoryFinalized {
			memory.DiscardPending(taskID)
		}
	}()
	// v1's whole queued section sits inside try/catch: a panic in a tool, the log store or the
	// conversation store must become a task error, never a dead process (CLI mode has no channel
	// level guard). Registered AFTER the accounting defer so LIFO runs this one first: the status
	// and result it sets are what the accounting and the reply see.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[dispatch] panic recovered: %v\n%s\n", r, debug.Stack())
			errText := "⚠️ Task execution error: " + fmt.Sprint(r)
			errText = finalizeMemory(taskID, false, errText)
			memoryFinalized = true
			finalStatus = logs.StatusError
			dispatchResult = out(errText, []string{}, logs.StatusError)
			log := minimalLog(taskID, source, dispatchStartedAt, logs.StatusError, message, errText)
			maybeStrictRedact(&log, message, len(opts.InboundImages) > 0)
			logs.AppendTaskLog(log)
		}
	}()

	// /memory ... is intercepted deterministically before routing/LLM (no model call).
	if memory.IsCommand(message) {
		cmdRes := memory.ExecuteCommand(memory.Access{Identity: opts.Identity}, message)
		status := logs.StatusSuccess
		if !cmdRes.Success {
			status = logs.StatusError
		}
		log := minimalLog(taskID, source, dispatchStartedAt, status, "/memory", "")
		log.Tools = []logs.ToolCallLog{{
			Name:      "memory",
			Arguments: commandLogMetadata(cmdRes),
		}}
		logs.AppendTaskLog(log)
		memoryFinalized = true
		finalStatus = status
		return out(cmdRes.Reply, []string{}, status)
	}

	var n *notifier
	if r := opts.Recipient; r != nil && isInteractiveSource(source) {
		n = newNotifier(ctx, *r, config.C().RetryNotify)
	}
	if n != nil {
		ctx = agentrt.WithRetryObserver(ctx, n.observe)
		defer n.close()
	}

	res, err := runner.RunTask(ctx, message, &runner.LogContext{
		TaskID:        taskID,
		Source:        source,
		Phase:         logs.PhaseExecute,
		ProjectHint:   opts.ProjectHint,
		Recipient:     opts.Recipient,
		InboundImages: opts.InboundImages,
		SessionKey:    sessionKey,
		Identity:      opts.Identity,
		OnDelta:       opts.OnDelta,
	})
	if err != nil {
		if ctx.Err() != nil {
			log := minimalLog(taskID, source, dispatchStartedAt, logs.StatusCancelled, message, "Cancelled")
			maybeStrictRedact(&log, message, len(opts.InboundImages) > 0)
			logs.AppendTaskLog(log)
			finalStatus = logs.StatusCancelled
			return out("", []string{}, logs.StatusCancelled)
		}
		fmt.Fprintf(os.Stderr, "[dispatch] Task error: %v\n", err)
		errText := "⚠️ Task execution error: " + err.Error()
		errText = finalizeMemory(taskID, false, errText)
		memoryFinalized = true
		log := minimalLog(taskID, source, dispatchStartedAt, logs.StatusError, message, errText)
		maybeStrictRedact(&log, message, len(opts.InboundImages) > 0)
		logs.AppendTaskLog(log)
		finalStatus = logs.StatusError
		return out(errText, []string{}, logs.StatusError)
	}
	result = res
	log := res.Log
	if log == nil {
		finalText := finalizeMemory(taskID, res.ExecutionOK, res.Text)
		memoryFinalized = true
		res.Text = finalText
		finalStatus = logs.StatusSuccess
		return out(finalText, res.Images, logs.StatusSuccess)
	}

	if !res.Mutated {
		// Read-only task, or unrouted / no-project (empty selected set). A provider error or
		// abort is an error even though the runner rendered it as a warning reply.
		switch {
		case providerFailure(res):
			log.Status = logs.StatusError
		case len(log.Projects) == 0:
			log.Status = logs.StatusUnknownProject
		default:
			log.Status = logs.StatusSuccess
		}
		finalText := finalizeMemory(taskID, res.ExecutionOK, res.Text)
		memoryFinalized = true
		res.Text = finalText
		log.ReplyText = finalText
		maybeStrictRedact(log, message, len(opts.InboundImages) > 0)
		logs.AppendTaskLog(*log)
		finalStatus = log.Status
		return out(finalText, res.Images, log.Status)
	}

	validation := safety.ValidateState(log.Projects)
	if !validation.OK {
		fmt.Fprintf(os.Stderr, "[dispatch] Validation failed; self-heal retry: %s\n", validation.Fix)
		healCtx := agentrt.WithRetryObserver(ctx, nil)
		heal, healErr := runner.RunTask(healCtx, validation.Fix, &runner.LogContext{
			TaskID:       taskID,
			Source:       source,
			Phase:        logs.PhaseSelfHeal,
			ProjectsHint: log.Projects,
			Identity:     opts.Identity,
		})
		healResult = heal
		if healErr != nil {
			if ctx.Err() != nil {
				log.Status = logs.StatusCancelled
				log.ReplyText = "Cancelled"
				maybeStrictRedact(log, message, len(opts.InboundImages) > 0)
				logs.AppendTaskLog(*log)
				finalStatus = logs.StatusCancelled
				return out("", []string{}, logs.StatusCancelled)
			}
			// v1 runs the retry inside the same try/catch, so a thrown retry surfaces as a task
			// error rather than a validation failure.
			fmt.Fprintf(os.Stderr, "[dispatch] self-heal error: %v\n", healErr)
			errText := "⚠️ Task execution error: " + healErr.Error()
			errText = finalizeMemory(taskID, false, errText)
			memoryFinalized = true
			log.Status = logs.StatusError
			log.ReplyText = errText
			maybeStrictRedact(log, message, len(opts.InboundImages) > 0)
			logs.AppendTaskLog(*log)
			finalStatus = logs.StatusError
			return out(errText, []string{}, logs.StatusError)
		}
		validation = safety.ValidateState(log.Projects)
		if !validation.OK {
			errText := "⚠️ Could not save safely; please check the data: " + validation.Fix
			errText = finalizeMemory(taskID, false, errText)
			memoryFinalized = true
			log.Status = logs.StatusValidationFailed
			log.ReplyText = errText
			maybeStrictRedact(log, message, len(opts.InboundImages) > 0)
			logs.AppendTaskLog(*log)
			if heal != nil && heal.Log != nil {
				heal.Log.Status = logs.StatusValidationFailed
				heal.Log.ReplyText = errText
				maybeStrictRedact(heal.Log, message, len(opts.InboundImages) > 0)
				logs.AppendTaskLog(*heal.Log)
			}
			finalStatus = logs.StatusValidationFailed
			return out(errText, []string{}, logs.StatusValidationFailed)
		}
		gitRes := safety.CommitIfChangedResults("agent: "+truncateCommit(message), log.Projects)
		finalText := joinReply(res.Text+"\n\n(auto-fixed and saved)", gitWarning(gitRes))
		finalText = finalizeMemory(taskID, res.ExecutionOK, finalText)
		memoryFinalized = true
		res.Text = finalText
		log.Status = logs.StatusAutoFixed
		log.ReplyText = finalText
		maybeStrictRedact(log, message, len(opts.InboundImages) > 0)
		logs.AppendTaskLog(*log)
		if heal != nil && heal.Log != nil {
			heal.Log.Status = logs.StatusSuccess
			maybeStrictRedact(heal.Log, message, len(opts.InboundImages) > 0)
			logs.AppendTaskLog(*heal.Log)
		}
		finalStatus = logs.StatusAutoFixed
		return out(finalText, res.Images, logs.StatusAutoFixed)
	}

	gitRes := safety.CommitIfChangedResults("agent: "+truncateCommit(message), log.Projects)
	finalText := joinReply(res.Text, gitWarning(gitRes))
	finalText = finalizeMemory(taskID, res.ExecutionOK, finalText)
	memoryFinalized = true
	res.Text = finalText
	finalStatus = logs.StatusSuccess
	if providerFailure(res) {
		finalStatus = logs.StatusError
	}
	log.Status = finalStatus
	log.ReplyText = finalText
	maybeStrictRedact(log, message, len(opts.InboundImages) > 0)
	logs.AppendTaskLog(*log)
	return out(finalText, res.Images, finalStatus)
}

// providerFailure reports whether the model loop ended in a provider error or abort. The runner
// renders these as an assistant warning reply, but the task is a failure: callers, logs, retries
// (scheduler) and the timeline must see it as error.
func providerFailure(res *runner.Result) bool {
	if res == nil {
		return false
	}
	return res.StopReason == agentrt.StopError || res.StopReason == agentrt.StopAborted
}

// runScriptFn runs a scheduled script; indirected so tests can inject a panic.
var runScriptFn = tools.RunScript

// scriptLogInput describes one direct script run for its history log.
type scriptLogInput struct {
	taskID    string
	source    string
	startedAt int64
	status    logs.TaskStatus
	script    string
	replyText string
	project   *string
	ran       bool
}

// scriptTaskLog builds a history-compatible TaskLog for a direct script run.
func scriptTaskLog(o scriptLogInput) logs.TaskLog {
	c := config.C()
	projects := []string{}
	if o.project != nil {
		projects = []string{*o.project}
	}
	// v1 calls Date.now() twice here, so durationMs can be 1ms larger than endedAt-startedAt (design
	// §6 records that jitter); keep the same shape.
	endedAt := time.Now().UnixMilli()
	return logs.TaskLog{
		ID:           version.NewID(),
		TaskID:       o.taskID,
		Phase:        logs.PhaseExecute,
		Source:       o.source,
		Provider:     c.Provider,
		Model:        c.Model,
		Project:      o.project,
		Projects:     projects,
		Status:       o.status,
		StartedAt:    o.startedAt,
		EndedAt:      endedAt,
		DurationMs:   time.Now().UnixMilli() - o.startedAt,
		UserMessage:  "run " + o.script,
		ReplyText:    o.replyText,
		Images:       []string{},
		Mutated:      o.ran,
		Tools:        []logs.ToolCallLog{},
		Conversation: []logs.ConversationEntry{},
		Usage:        zeroUsage,
		Calls:        []logs.CallUsage{},
		ModelCache:   logs.ModelCacheStats{},
	}
}

// DispatchScriptedTask runs a scheduled script directly (bypassing the LLM) on the same
// sequential chain as Dispatch, so it never races a chat task's writes.
func DispatchScriptedTask(ctx context.Context, opts ScriptTaskOptions) (dispatchResult Result) {
	startedAt := time.Now().UnixMilli()
	source := opts.Source
	if source == "" {
		source = "scheduler"
	}
	monitor.MarkEnqueued()
	monitor.MarkDispatched()
	finalStatus := logs.StatusSuccess
	text := ""
	var project *string
	ran := false
	out := func(t string, status logs.TaskStatus) Result {
		return Result{Text: t, Images: []string{}, Status: status}
	}
	if !acquire(ctx) {
		text = "Cancelled"
		finalStatus = logs.StatusCancelled
		monitor.MarkStarted()
		monitor.MarkFinished()
		monitor.RecordStatus(string(finalStatus))
		logs.AppendTaskLog(scriptTaskLog(scriptLogInput{
			taskID:    opts.ID,
			source:    source,
			startedAt: startedAt,
			status:    finalStatus,
			script:    opts.Script,
			replyText: text,
		}))
		dispatchResult = out(text, logs.StatusCancelled)
		return dispatchResult
	}
	monitor.MarkStarted()
	defer func() {
		logs.AppendTaskLog(scriptTaskLog(scriptLogInput{
			taskID:    opts.ID,
			source:    source,
			startedAt: startedAt,
			status:    finalStatus,
			script:    opts.Script,
			replyText: text,
			project:   project,
			ran:       ran,
		}))
		monitor.MarkFinished()
		monitor.RecordStatus(string(finalStatus))
		monitor.SetLastDispatchDuration(time.Now().UnixMilli() - startedAt)
		if finalStatus == logs.StatusError || finalStatus == logs.StatusValidationFailed {
			monitor.MarkFailed()
		}
		release()
	}()
	// Registered after the log/accounting defer so it runs first: the log line must record the
	// error status, not the success the panicking run never reached.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[dispatch] panic recovered (script): %v\n%s\n", r, debug.Stack())
			text = "⚠️ Script task error: " + fmt.Sprint(r)
			finalStatus = logs.StatusError
			dispatchResult = out(text, logs.StatusError)
		}
	}()

	res := runScriptFn(opts.Script, opts.ScriptArgs)
	text = res.Text
	if res.Cwd != "" {
		if name, ok := paths.ProjectOf(res.Cwd); ok {
			project = &name
		}
	}
	ran = res.OK || res.ErrorKind == tools.ErrRuntime
	if !res.OK && res.ErrorKind == tools.ErrPrecondition {
		// The script never ran, so no data was touched: no validation needed.
		finalStatus = logs.StatusError
		return out(text, logs.StatusError)
	}
	// Any script that actually started may have written data, so always validate its project.
	// An unknown project means "validate nothing" (v1 passes []), never "validate everything".
	scope := []string{}
	if project != nil {
		scope = []string{*project}
	}
	v := safety.ValidateState(scope)
	if !v.OK {
		finalStatus = logs.StatusValidationFailed
		scriptErr := ""
		if !res.OK {
			scriptErr = "Script failed: " + text + "\n"
		}
		text = "⚠️ " + scriptErr + "Script produced invalid data (left as-is, not committed): " + v.Fix
		return out(text, logs.StatusValidationFailed)
	}
	if !res.OK {
		finalStatus = logs.StatusError
		return out(text, logs.StatusError)
	}
	commit := true
	if opts.Commit != nil {
		commit = *opts.Commit
	}
	if commit {
		safety.CommitIfChanged("agent: scheduled script "+opts.ID, scope)
	}
	dispatchResult = out(text, logs.StatusSuccess)
	return dispatchResult
}

// InboundImages is re-exported so channels can build dispatch options without importing agentrt.
type InboundImages = []agentrt.InboundImage

func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func soleRealProject(res *runner.Result) string {
	if res == nil || res.Log == nil {
		return ""
	}
	project := ""
	for _, name := range res.Log.Projects {
		if strings.HasPrefix(name, "__") {
			continue
		}
		if project != "" {
			return ""
		}
		project = name
	}
	return project
}

func prepareReflectionCompletion(
	taskID string,
	status logs.TaskStatus,
	message string,
	opts Options,
	run, heal *runner.Result,
	reply string,
) *reflection.Delivery {
	if status != logs.StatusSuccess && status != logs.StatusAutoFixed {
		return nil
	}
	if run == nil || !run.ExecutionOK {
		return nil
	}
	if memory.ClassifyIntent(message, len(opts.InboundImages) > 0) != memory.IntentNone {
		return nil
	}
	if onlyToolCalled(run, "clear_conversation_context") {
		return nil
	}
	observations := append([]runner.RunObservation(nil), run.RunObservations...)
	if heal != nil {
		observations = append(observations, heal.RunObservations...)
	}
	recovered := reflection.RunFailedThenSucceeded(observations)
	autoFixed := status == logs.StatusAutoFixed
	outcome := reflection.OutcomeSuccess
	switch {
	case autoFixed:
		outcome = reflection.OutcomeAutoFixed
	case recovered:
		outcome = reflection.OutcomeScriptRecover
	}
	var signals []reflection.Signal
	if reflection.IsUserCorrection(message) {
		signals = append(signals, reflection.SignalUserCorrection)
	}
	if autoFixed {
		signals = append(signals, reflection.SignalAutoFixed)
	}
	if recovered {
		signals = append(signals, reflection.SignalRunFailedThenSucceed)
	}
	var attachments []string
	if len(opts.InboundImages) > 0 || len(run.Images) > 0 || (heal != nil && len(heal.Images) > 0) {
		attachments = []string{"image"}
	}
	return reflection.RecordCompletion(reflection.RecordInput{
		TaskID:          taskID,
		SessionKey:      opts.Identity.SessionKey(),
		Source:          opts.Source,
		Identity:        opts.Identity,
		Project:         soleRealProject(run),
		UserText:        message,
		ReplyText:       reply,
		Outcome:         outcome,
		BaseSignals:     signals,
		RunObservations: observations,
		AttachmentTypes: attachments,
		Recipient:       opts.Recipient,
	}, config.C())
}

func onlyToolCalled(res *runner.Result, name string) bool {
	if res == nil || res.Log == nil || len(res.Log.Tools) == 0 {
		return false
	}
	for _, tool := range res.Log.Tools {
		if tool.Name != name {
			return false
		}
	}
	return true
}
