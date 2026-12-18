// Package reflection implements post-delivery, approval-only memory proposals. It operates on a
// bounded in-memory snapshot of one successfully delivered private IM task and never mutates
// memory directly.
package reflection

import (
	"context"

	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/push"
	"github.com/crossoverJie/botler-agent/internal/runner"
)

// Signal is a deterministic reason to review one delivered task.
type Signal string

// Deterministic trigger signals.
const (
	SignalUserCorrection       Signal = "user_correction"
	SignalAutoFixed            Signal = "auto_fixed"
	SignalRunFailedThenSucceed Signal = "run_failed_then_succeeded"
	SignalPeriodicSample       Signal = "periodic_sample"
)

// Outcome describes the delivered task's execution outcome.
type Outcome string

// Recognized task outcomes.
const (
	OutcomeSuccess       Outcome = "success"
	OutcomeAutoFixed     Outcome = "auto-fixed"
	OutcomeScriptRecover Outcome = "script-recovered"
)

// CandidateKind is the only kind a reviewer may propose.
type CandidateKind string

// Supported proposal kinds.
const (
	CandidateMemory        CandidateKind = "memory"
	CandidateProjectLesson CandidateKind = "project_lesson"
)

// RunObservation is the content-free structured outcome copied from one run-tool call.
type RunObservation struct {
	ToolCallID string `json:"tool_call_id"`
	Outcome    string `json:"outcome"`
	ExitCode   int    `json:"exit_code"`
}

// Snapshot is the complete, framework-built input for one reviewer call. It deliberately omits
// system prompts, injected memory, full tool arguments/results, stderr, hidden thinking and
// conversation archives.
type Snapshot struct {
	JobID             string           `json:"job_id"`
	SourceTaskID      string           `json:"source_task_id"`
	DeliveredRevision string           `json:"delivered_revision"`
	Signal            Signal           `json:"signal"`
	Project           string           `json:"project,omitempty"`
	IdentityRef       string           `json:"identity_ref"`
	UserText          string           `json:"user_text"`
	ReplyText         string           `json:"reply_text"`
	Outcome           Outcome          `json:"outcome"`
	RunObservations   []RunObservation `json:"run_observations,omitempty"`
	AttachmentTypes   []string         `json:"attachment_types,omitempty"`
}

// ReviewCandidate is the only model-controlled shape accepted by the framework. It contains no
// IDs, paths, target scopes, versions or approval decisions.
type ReviewCandidate struct {
	Kind      CandidateKind `json:"kind"`
	Project   string        `json:"project,omitempty"`
	Content   string        `json:"content"`
	Evidence  string        `json:"evidence"`
	Rationale string        `json:"rationale"`
}

// Reviewer makes one independent, tool-free model call and returns strict candidates.
type Reviewer interface {
	Review(ctx context.Context, snapshot Snapshot, maxCandidates int) ([]ReviewCandidate, error)
}

// Delivery is the content-free callback token returned by dispatch. A channel calls it only
// after every part of the reply has been sent successfully.
type Delivery struct {
	TaskID     string
	Revision   string
	SessionKey string
	Signal     Signal
}

// RecordInput is the bounded completion data supplied by dispatch after a successful task.
type RecordInput struct {
	TaskID          string
	SessionKey      string
	Source          string
	Identity        identity.Identity
	Project         string
	UserText        string
	ReplyText       string
	Outcome         Outcome
	BaseSignals     []Signal
	RunObservations []runner.RunObservation
	AttachmentTypes []string
	Recipient       *push.Recipient
}

type completion struct {
	TaskID       string
	Revision     string
	SessionKey   string
	Signal       Signal
	Outcome      Outcome
	Project      string
	Identity     identity.Identity
	UserText     string
	ReplyText    string
	Observations []RunObservation
	Attachments  []string
	Recipient    *push.Recipient
}
