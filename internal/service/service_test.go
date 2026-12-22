package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopapi"
)

func serviceTestConfig(t *testing.T) *config.Config {
	t.Helper()
	root := t.TempDir()
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(filepath.Join(dataRoot, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DataRoot:                         dataRoot,
		Provider:                         "p",
		Model:                            "m",
		LogDir:                           filepath.Join(root, "logs"),
		ConversationDir:                  filepath.Join(root, "conversations"),
		ConversationV2Dir:                filepath.Join(root, "conversations-v2"),
		MemoryDir:                        filepath.Join(root, "memory"),
		SchedulesFile:                    filepath.Join(root, "schedules.json"),
		HolidaysFile:                     filepath.Join(root, "holidays.json"),
		ConversationContextOn:            true,
		ConversationContextTurns:         5,
		ConversationTurnMaxChars:         4000,
		ConversationContextMax:           12000,
		ConversationArchiveEnabled:       true,
		ConversationArchiveRetention:     720 * time.Hour,
		ConversationArchiveSessionMax:    20 << 20,
		ConversationArchiveTotalMax:      200 << 20,
		ConversationArchiveSegmentMax:    2 << 20,
		ConversationArchiveSegmentMaxAge: 24 * time.Hour,
		ConversationArchiveCleanupEvery:  time.Hour,
		ConversationSummaryTriggerTurns:  12,
		ConversationSummaryKeepTurns:     5,
		ConversationSummaryMaxChars:      1200,
		ConversationSummaryInputMaxChars: 8000,
		ConversationSummaryTimeout:       30 * time.Second,
		MemoryReflectionEnabled:          false,
		DesktopAPIHost:                   "127.0.0.1",
		DesktopAPIPort:                   0,
		DesktopRuntimeFile:               filepath.Join(root, "desktop-runtime.json"),
	}
	old := config.C()
	config.Set(cfg)
	t.Cleanup(func() { config.Set(old) })
	return cfg
}

func TestPrepareAndPersistentNoChannelPolicies(t *testing.T) {
	cfg := serviceTestConfig(t)
	Prepare(cfg)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunPersistent(ctx, cfg, Options{AllowNoChannel: true}); err != nil {
		t.Fatalf("helper-style run with canceled ctx: %v", err)
	}
	err := RunPersistent(ctx, cfg, Options{})
	if err == nil || !strings.Contains(err.Error(), "No channel configured") {
		t.Fatalf("no-channel error = %v", err)
	}
}

func TestRunPersistentStartsDesktopAPI(t *testing.T) {
	cfg := serviceTestConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunPersistent(ctx, cfg, Options{
			ForceDesktopAPI:   true,
			RequireDesktopAPI: true,
			AllowNoChannel:    true,
		})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if info, err := desktopapi.ReadRuntimeInfo(cfg.DesktopRuntimeFile); err == nil && info.Port > 0 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("desktop API did not publish its runtime file")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("persistent service did not stop")
	}
}

func TestRunPersistentRequiresDesktopAPIWhenConfigured(t *testing.T) {
	cfg := serviceTestConfig(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.DesktopRuntimeFile = filepath.Join(blocker, "runtime.json")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := RunPersistent(ctx, cfg, Options{
		ForceDesktopAPI:   true,
		RequireDesktopAPI: true,
		AllowNoChannel:    true,
	})
	if err == nil || !strings.Contains(err.Error(), "start desktop API") {
		t.Fatalf("desktop API error = %v", err)
	}
}
