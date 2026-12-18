package reflection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/push"
	"github.com/crossoverJie/botler-agent/internal/runner"
)

const (
	defaultResultTTL       = 10 * time.Minute
	defaultResultCacheSize = 128
	maxCachedBodyChars     = 4000
	maxSnapshotChars       = 8000
	truncationMarker       = "…[truncated]"
)

type reviewerFactory func(*config.Config) (Reviewer, error)

type notificationFunc func(context.Context, push.Recipient, int) error

type reviewJob struct {
	id    string
	entry completion
}

// Service owns the in-memory completion cache, persistent metadata budget and one review worker.
type Service struct {
	cache       *completionCache
	budget      *budgetStore
	newReviewer reviewerFactory
	notify      notificationFunc
	logf        func(string)

	workerMu      sync.Mutex
	workerJobs    chan reviewJob
	workerStarted bool
}

var defaultService = newService(time.Now)

func newService(now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		cache:       newCompletionCache(now),
		budget:      newBudgetStore(now),
		newReviewer: productionReviewerFactory,
		notify:      productionNotification,
		logf: func(msg string) {
			fmt.Fprintln(os.Stderr, msg)
		},
	}
}

func productionReviewerFactory(cfg *config.Config) (Reviewer, error) {
	rt, err := runner.BuildModelRuntime(cfg.MemoryReflectionProvider, cfg.MemoryReflectionModel, cfg)
	if err != nil {
		return nil, err
	}
	return &runtimeReviewer{rt: rt}, nil
}

func productionNotification(ctx context.Context, recipient push.Recipient, count int) error {
	res := push.Deliver(ctx, push.Payload{
		Text: fmt.Sprintf("Memory reflection created %d pending proposal(s). Run /memory pending to review.", count),
	}, recipient)
	if !res.OK {
		return errors.New("notification delivery failed")
	}
	return nil
}

func reflectionTTL(cfg *config.Config) time.Duration {
	if cfg != nil && cfg.MemoryReflectionResultTTL > 0 {
		return cfg.MemoryReflectionResultTTL
	}
	return defaultResultTTL
}

func reflectionCacheSize(cfg *config.Config) int {
	if cfg != nil && cfg.MemoryReflectionResultCacheSize > 0 {
		return cfg.MemoryReflectionResultCacheSize
	}
	return defaultResultCacheSize
}

func reflectionTimeout(cfg *config.Config) time.Duration {
	if cfg != nil && cfg.MemoryReflectionTimeout > 0 {
		return cfg.MemoryReflectionTimeout
	}
	return 20 * time.Second
}

func reflectionMaxCandidates(cfg *config.Config) int {
	if cfg != nil && cfg.MemoryReflectionMaxCandidates > 0 {
		return cfg.MemoryReflectionMaxCandidates
	}
	return 3
}

func validateReflectionModel(cfg *config.Config) error {
	if cfg == nil || !cfg.MemoryReflectionEnabled {
		return errors.New("reflection disabled")
	}
	provider := strings.TrimSpace(cfg.MemoryReflectionProvider)
	model := strings.TrimSpace(cfg.MemoryReflectionModel)
	if provider == "" || model == "" {
		return errors.New("reflection provider and model are both required")
	}
	if prov, ok := cfg.FindProvider(provider); ok {
		if prov.API != config.APIOpenAICompletions && prov.API != config.APIAnthropicMessages {
			return errors.New("reflection provider API is unsupported")
		}
		for _, candidate := range prov.Models {
			if candidate.ID == model {
				return nil
			}
		}
		return errors.New("reflection model is not declared by the provider")
	}
	if provider == "anthropic" {
		return nil
	}
	return errors.New("reflection provider is unknown")
}

var reflectionWarnings sync.Map

func reflectionUsable(cfg *config.Config, warn bool) bool {
	if cfg == nil || !cfg.MemoryReflectionEnabled {
		return false
	}
	err := validateReflectionModel(cfg)
	if err == nil {
		return true
	}
	if warn {
		key := strings.TrimSpace(cfg.MemoryReflectionProvider) + "\x00" +
			strings.TrimSpace(cfg.MemoryReflectionModel) + "\x00" + err.Error()
		if _, loaded := reflectionWarnings.LoadOrStore(key, struct{}{}); !loaded {
			fmt.Fprintf(os.Stderr, "[reflection] disabled: %s\n", err.Error())
		}
	}
	return false
}

// ValidateConfig emits one metadata-only warning when reflection is enabled but its dedicated
// provider/model pair cannot be resolved.
func ValidateConfig() {
	reflectionUsable(config.C(), true)
}

func eligibleInput(in RecordInput) bool {
	channel := strings.ToLower(strings.TrimSpace(in.Identity.Channel))
	source := strings.ToLower(strings.TrimSpace(in.Source))
	if (channel != "telegram" && channel != "wechat") || source != channel {
		return false
	}
	if in.Identity.IsGroup || !in.Identity.IsComplete() {
		return false
	}
	if in.TaskID == "" || in.SessionKey == "" || in.SessionKey != in.Identity.SessionKey() {
		return false
	}
	switch in.Outcome {
	case OutcomeSuccess, OutcomeAutoFixed, OutcomeScriptRecover:
	default:
		return false
	}
	return true
}

// RecordCompletion stores a clipped completion only after all deterministic eligibility and
// trigger checks pass. When reflection is off or unconfigured it performs no text copies.
func RecordCompletion(in RecordInput, cfg *config.Config) *Delivery {
	return recordCompletion(defaultService, in, cfg)
}

func recordCompletion(s *Service, in RecordInput, cfg *config.Config) *Delivery {
	if !eligibleInput(in) || !reflectionUsable(cfg, true) {
		return nil
	}

	signals := append([]Signal(nil), in.BaseSignals...)
	if cfg.MemoryReflectionPeriodicEvery > 0 {
		available, err := s.budget.peek(cfg, in.SessionKey)
		if err != nil {
			s.logf("[reflection] state=trigger_budget unavailable")
			return nil
		}
		if !available {
			return nil
		}
		due, err := s.budget.noteQualified(cfg)
		if err != nil {
			s.logf("[reflection] state=periodic unavailable")
		} else if due {
			signals = append(signals, SignalPeriodicSample)
		}
	}
	signal := chooseSignal(signals)
	if signal == "" {
		return nil
	}
	if cfg.MemoryReflectionPeriodicEvery == 0 {
		available, err := s.budget.peek(cfg, in.SessionKey)
		if err != nil {
			s.logf("[reflection] state=trigger_budget unavailable")
			return nil
		}
		if !available {
			return nil
		}
	}
	return s.record(in, signal, cfg)
}

func (s *Service) record(in RecordInput, signal Signal, cfg *config.Config) *Delivery {
	entry := completion{
		TaskID:       strings.Clone(in.TaskID),
		Revision:     newRevision(),
		SessionKey:   strings.Clone(in.SessionKey),
		Signal:       signal,
		Outcome:      in.Outcome,
		Project:      strings.Clone(in.Project),
		Identity:     in.Identity,
		UserText:     clipAndClone(in.UserText, maxCachedBodyChars),
		ReplyText:    clipAndClone(in.ReplyText, maxCachedBodyChars),
		Observations: convertObservations(in.RunObservations),
		Attachments:  normalizeAttachmentTypes(in.AttachmentTypes),
	}
	if cfg.MemoryReflectionNotify && in.Recipient != nil {
		r := *in.Recipient
		entry.Recipient = &r
	}
	return s.cache.put(entry, reflectionTTL(cfg), reflectionCacheSize(cfg))
}

// ConfirmDelivered is called by a channel only after the complete reply was sent successfully.
// The cache entry is removed first, so duplicate callbacks never call the reviewer twice.
func ConfirmDelivered(token *Delivery) {
	defer func() {
		_ = recover()
	}()
	s := defaultService
	entry, ok := s.cache.take(token)
	if !ok {
		return
	}
	cfg := config.C()
	if !reflectionUsable(cfg, true) {
		return
	}
	s.enqueue(reviewJob{id: newJobID(entry.TaskID, entry.Revision), entry: entry})
}

func (s *Service) enqueue(job reviewJob) {
	s.workerMu.Lock()
	if !s.workerStarted {
		s.workerJobs = make(chan reviewJob, 1)
		s.workerStarted = true
		go s.worker(s.workerJobs)
	}
	jobs := s.workerJobs
	s.workerMu.Unlock()
	select {
	case jobs <- job:
	default:
		s.logf("[reflection] job=" + shortHash(job.id) + " stage=queue_full")
	}
}

func (s *Service) worker(jobs <-chan reviewJob) {
	for job := range jobs {
		func() {
			defer func() {
				if recover() != nil {
					s.logf("[reflection] job=" + shortHash(job.id) + " stage=panic")
				}
			}()
			s.process(job)
		}()
	}
}

func convertObservations(in []runner.RunObservation) []RunObservation {
	if len(in) > 32 {
		in = in[:32]
	}
	out := make([]RunObservation, 0, len(in))
	for _, obs := range in {
		out = append(out, RunObservation{
			ToolCallID: strings.Clone(obs.ToolCallID),
			Outcome:    strings.Clone(obs.Outcome),
			ExitCode:   obs.ExitCode,
		})
	}
	return out
}

func normalizeAttachmentTypes(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		kind := strings.ToLower(strings.TrimSpace(raw))
		switch kind {
		case "image", "audio", "video", "file":
		default:
			continue
		}
		if !seen[kind] {
			seen[kind] = true
			out = append(out, kind)
		}
	}
	return out
}

func clipAndClone(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > max {
		marker := []rune(truncationMarker)
		if max <= len(marker) {
			return strings.Clone(string(marker[:max]))
		}
		return strings.Clone(string(r[:max-len(marker)]) + truncationMarker)
	}
	return strings.Clone(s)
}

func (s *Service) process(job reviewJob) {
	cfg := config.C()
	logStage := func(stage string) {
		s.logf(fmt.Sprintf("[reflection] job=%s task=%s stage=%s",
			shortHash(job.id), shortHash(job.entry.TaskID), stage))
	}
	if !reflectionUsable(cfg, true) || !eligibleCompletion(job.entry) {
		return
	}
	snapshot, err := buildSnapshot(job.id, job.entry, cfg)
	if err != nil {
		logStage("snapshot")
		return
	}
	reviewer, err := s.newReviewer(cfg)
	if err != nil {
		logStage("config")
		return
	}
	allowed, err := s.budget.reserve(cfg, job.id, job.entry.SessionKey)
	if err != nil {
		logStage("budget")
		return
	}
	if !allowed {
		logStage("budget_skip")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), reflectionTimeout(cfg))
	candidates, err := reviewer.Review(ctx, snapshot, reflectionMaxCandidates(cfg))
	cancel()
	if err != nil {
		stage := "model"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			stage = "timeout"
		} else if errors.Is(err, errReviewInvalid) {
			stage = "output"
		}
		logStage(stage)
		return
	}

	seen := map[string]bool{}
	created := 0
	valid := 0
	for _, raw := range candidates {
		candidate, err := validateCandidate(snapshot, raw)
		if err != nil {
			continue
		}
		key := candidateKey(candidate)
		if seen[key] {
			continue
		}
		seen[key] = true
		valid++
		isCreated, err := submitCandidate(job.entry.Identity, job.entry.TaskID, candidate)
		if err != nil {
			logStage("submit")
			continue
		}
		if isCreated {
			created++
		}
	}
	if err := s.budget.markChecked(cfg, job.id, created); err != nil {
		logStage("state")
	}
	s.logf(fmt.Sprintf("[reflection] job=%s task=%s project=%q valid=%d created=%d",
		shortHash(job.id), shortHash(job.entry.TaskID), job.entry.Project, valid, created))
	if created > 0 && cfg.MemoryReflectionNotify && job.entry.Recipient != nil && s.notify != nil {
		nctx, ncancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := s.notify(nctx, *job.entry.Recipient, created); err != nil {
			logStage("notify")
		}
		ncancel()
	}
}

func eligibleCompletion(entry completion) bool {
	channel := strings.ToLower(strings.TrimSpace(entry.Identity.Channel))
	if channel != "telegram" && channel != "wechat" {
		return false
	}
	return !entry.Identity.IsGroup && entry.Identity.IsComplete() &&
		entry.TaskID != "" && entry.SessionKey != "" &&
		entry.SessionKey == entry.Identity.SessionKey()
}

func candidateKey(c ReviewCandidate) string {
	return string(c.Kind) + "\x00" + strings.ToLower(strings.TrimSpace(c.Project)) + "\x00" +
		strings.ToLower(strings.Join(strings.Fields(c.Content), " "))
}

func submitCandidate(id identity.Identity, sourceTaskID string, c ReviewCandidate) (bool, error) {
	acc := memory.Access{Identity: id}
	if c.Kind == CandidateProjectLesson {
		acc.SelectedProjects = []string{c.Project}
		_, created, err := memory.SubmitReflectionProjectLessonProposal(acc, c.Project, c.Content, reflectionReason(c.Rationale), sourceTaskID)
		return created, err
	}
	scope := memory.ScopePersonal
	project := ""
	if c.Project != "" {
		scope = memory.ScopeProject
		project = c.Project
		acc.SelectedProjects = []string{c.Project}
	}
	_, created, err := memory.SubmitReflectionMemoryProposal(acc, scope, &project, c.Content, reflectionReason(c.Rationale), sourceTaskID)
	return created, err
}

func buildSnapshot(jobID string, entry completion, cfg *config.Config) (Snapshot, error) {
	identityRef := memory.IdentityReference(entry.Identity, cfg)
	if identityRef == "" {
		return Snapshot{}, errors.New("identity reference unavailable")
	}
	obs := make([]RunObservation, len(entry.Observations))
	copy(obs, entry.Observations)
	attachments := append([]string(nil), entry.Attachments...)
	snapshot := Snapshot{
		JobID:             jobID,
		SourceTaskID:      entry.TaskID,
		DeliveredRevision: entry.Revision,
		Signal:            entry.Signal,
		Project:           entry.Project,
		IdentityRef:       identityRef,
		UserText:          entry.UserText,
		ReplyText:         entry.ReplyText,
		Outcome:           entry.Outcome,
		RunObservations:   obs,
		AttachmentTypes:   attachments,
	}
	if err := fitSnapshot(&snapshot); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func snapshotJSONRunes(s Snapshot) int {
	body, err := json.Marshal(s)
	if err != nil {
		return maxSnapshotChars + 1
	}
	return len([]rune(string(body)))
}

func truncateRunesWithMarker(s string, keep int) string {
	r := []rune(s)
	if len(r) <= keep {
		return s
	}
	marker := []rune(truncationMarker)
	if keep <= len(marker) {
		return truncationMarker
	}
	return string(r[:keep-len(marker)]) + truncationMarker
}

func fitSnapshot(snapshot *Snapshot) error {
	for snapshotJSONRunes(*snapshot) > maxSnapshotChars {
		excess := snapshotJSONRunes(*snapshot) - maxSnapshotChars
		switch {
		case len([]rune(snapshot.UserText)) >= len([]rune(snapshot.ReplyText)) &&
			len([]rune(snapshot.UserText)) > len([]rune(truncationMarker)):
			keep := len([]rune(snapshot.UserText)) - excess - len([]rune(truncationMarker))
			if keep < 0 {
				keep = 0
			}
			snapshot.UserText = truncateRunesWithMarker(snapshot.UserText, keep)
		case len([]rune(snapshot.ReplyText)) > len([]rune(truncationMarker)):
			keep := len([]rune(snapshot.ReplyText)) - excess - len([]rune(truncationMarker))
			if keep < 0 {
				keep = 0
			}
			snapshot.ReplyText = truncateRunesWithMarker(snapshot.ReplyText, keep)
		case len(snapshot.RunObservations) > 0:
			snapshot.RunObservations = snapshot.RunObservations[:len(snapshot.RunObservations)-1]
		case len(snapshot.AttachmentTypes) > 0:
			snapshot.AttachmentTypes = snapshot.AttachmentTypes[:len(snapshot.AttachmentTypes)-1]
		default:
			return errors.New("snapshot cannot fit the configured input bound")
		}
	}
	return nil
}
