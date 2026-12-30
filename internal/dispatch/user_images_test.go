package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/agentrt/fake"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/runner"
)

func TestDispatchRecordsPersistedInboundImagesOnTheUserTurn(t *testing.T) {
	root := setup(t, 20)
	runner.SetRuntimeForTest(&fake.Runtime{Steps: []fake.Step{{Text: "已看到图片"}}})
	id := identity.Identity{Channel: "desktop", ConversationID: "main", PrincipalID: "owner"}
	res := Dispatch(context.Background(), "看看这张图", Options{
		ID:            "desktop:image-1",
		Source:        "desktop",
		InboundImages: []agentrt.InboundImage{{Data: []byte("\x89PNG\r\n\x1a\nfake"), MimeType: "image/png"}},
		Identity:      id,
	})
	if res.Status != logs.StatusSuccess {
		t.Fatalf("status = %q (%s)", res.Status, res.Text)
	}
	turns := conversation.LoadRecentTurns(id.SessionKey(), 5)
	if len(turns) != 1 || turns[0].User != "看看这张图" {
		t.Fatalf("turns = %+v", turns)
	}
	if len(turns[0].UserImages) != 1 {
		t.Fatalf("user images = %v, want the persisted photo path", turns[0].UserImages)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(turns[0].UserImages[0]))); err != nil {
		t.Fatalf("recorded image path does not exist under DATA_ROOT: %v", err)
	}
}

func TestDispatchRecordsReplyImagesOnTheAssistantTurn(t *testing.T) {
	root := setup(t, 20)
	chart := filepath.Join(root, "cook", "chart.png")
	if err := os.WriteFile(chart, []byte("\x89PNG\r\n\x1a\nfake"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner.SetRuntimeForTest(&fake.Runtime{Steps: []fake.Step{{Text: "![chart](" + chart + ")"}}})
	id := identity.Identity{Channel: "desktop", ConversationID: "main", PrincipalID: "owner"}
	res := Dispatch(context.Background(), "画个图", Options{
		ID:          "desktop:chart-1",
		Source:      "desktop",
		ProjectHint: "cook",
		Identity:    id,
	})
	if res.Status != logs.StatusSuccess || len(res.Images) != 1 || res.Images[0] != chart {
		t.Fatalf("result = %+v", res)
	}
	turns := conversation.LoadRecentTurns(id.SessionKey(), 5)
	if len(turns) != 1 {
		t.Fatalf("turns = %+v, want image-only reply recorded", turns)
	}
	if len(turns[0].AssistantImages) != 1 || turns[0].AssistantImages[0] != chart {
		t.Fatalf("assistant images = %v, want %q", turns[0].AssistantImages, chart)
	}
}
