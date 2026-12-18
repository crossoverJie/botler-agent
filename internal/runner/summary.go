package runner

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
)

type conversationSummaryClient struct {
	rt agentrt.Runtime
}

var (
	summaryRuntimeMu     sync.Mutex
	summaryRuntimeConfig *config.Config
	summaryRuntimeClient conversation.Summarizer
	summaryRuntimeErr    error
)

func (c *conversationSummaryClient) Complete(ctx context.Context, system, user string) (string, error) {
	reply, err := c.rt.Complete(ctx, agentrt.Request{
		System: system,
		Messages: []agentrt.Message{{
			Role:  agentrt.RoleUser,
			Parts: []agentrt.Part{{Type: agentrt.PartText, Text: user}},
		}},
	})
	if err != nil {
		return "", err
	}
	if reply == nil || reply.StopReason == agentrt.StopError || reply.StopReason == agentrt.StopAborted {
		if reply != nil && reply.ErrorMessage != "" {
			return "", errors.New(reply.ErrorMessage)
		}
		return "", errors.New("summary model did not complete")
	}
	return reply.Text(), nil
}

// NewConversationSummarizer resolves the dedicated summary provider/model without fallback to an
// unrelated fallback provider. Empty summary-specific fields fall back only to their own PI_* key.
func NewConversationSummarizer() (conversation.Summarizer, error) {
	cfg := config.C()
	summaryRuntimeMu.Lock()
	defer summaryRuntimeMu.Unlock()
	if summaryRuntimeConfig == cfg {
		return summaryRuntimeClient, summaryRuntimeErr
	}
	if !cfg.ConversationSummaryEnabled {
		summaryRuntimeConfig = cfg
		summaryRuntimeClient = nil
		summaryRuntimeErr = errors.New("conversation summary is disabled")
		return summaryRuntimeClient, summaryRuntimeErr
	}
	provider := strings.TrimSpace(cfg.ConversationSummaryProvider)
	if provider == "" {
		provider = cfg.Provider
	}
	model := strings.TrimSpace(cfg.ConversationSummaryModel)
	if model == "" {
		model = cfg.Model
	}
	rt, err := buildOne(provider, model, cfg)
	if err != nil {
		summaryRuntimeConfig = cfg
		summaryRuntimeClient = nil
		summaryRuntimeErr = err
		return nil, err
	}
	summaryRuntimeConfig = cfg
	summaryRuntimeClient = &conversationSummaryClient{rt: rt}
	summaryRuntimeErr = nil
	return summaryRuntimeClient, nil
}

// ValidateConversationSummaryConfig emits one metadata-only startup warning when the configured
// summary provider/model cannot be resolved.
func ValidateConversationSummaryConfig() {
	cfg := config.C()
	if !cfg.ConversationSummaryEnabled {
		return
	}
	if cfg.ConversationSummaryKeepTurns >= cfg.ConversationSummaryTriggerTurns {
		_, _ = os.Stderr.WriteString("[conversation-summary] CONVERSATION_SUMMARY_KEEP_TURNS must be less than CONVERSATION_SUMMARY_TRIGGER_TURNS; using a clamped runtime value\n")
	}
	if _, err := NewConversationSummarizer(); err != nil {
		_, _ = os.Stderr.WriteString("[conversation-summary] disabled: " + err.Error() + "\n")
	}
}
