package runner

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/config"
)

func TestConversationSummarizerRuntimeIsCachedPerConfig(t *testing.T) {
	makeConfig := func() *config.Config {
		return &config.Config{
			Provider:                    "custom",
			Model:                       "test-model",
			ConversationSummaryEnabled:  true,
			ConversationSummaryProvider: "custom",
			ConversationSummaryModel:    "test-model",
			ConversationSummaryTimeout:  1,
			CustomProviders: []config.CustomProvider{{
				ID: "custom", API: config.APIOpenAICompletions,
				BaseURL: "http://127.0.0.1:1/v1", APIKey: "k",
				Models: []config.ModelMeta{{ID: "test-model", Name: "test"}},
			}},
		}
	}
	firstConfig := makeConfig()
	config.Set(firstConfig)
	first, err := NewConversationSummarizer()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewConversationSummarizer()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("summary runtime was rebuilt for the same config")
	}

	config.Set(makeConfig())
	third, err := NewConversationSummarizer()
	if err != nil {
		t.Fatal(err)
	}
	if first == third {
		t.Fatal("summary runtime cache was not keyed by the active config")
	}
}
