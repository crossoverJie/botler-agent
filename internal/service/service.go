// Package service contains the persistent Botler service wiring shared by the standalone
// `botler` binary and the desktop app's bundled helper mode.
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/crossoverJie/botler-agent/internal/channels/telegram"
	"github.com/crossoverJie/botler-agent/internal/channels/wechat"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/desktopapi"
	"github.com/crossoverJie/botler-agent/internal/history"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/monitor"
	"github.com/crossoverJie/botler-agent/internal/reflection"
	"github.com/crossoverJie/botler-agent/internal/runner"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
	"github.com/crossoverJie/botler-agent/internal/webui"
)

// Options controls a persistent service run.
type Options struct {
	// ForceDesktopAPI starts the desktop API even when DESKTOP_API_ENABLED is off (helper mode).
	ForceDesktopAPI bool
	// RequireDesktopAPI makes a desktop API startup failure fatal.
	RequireDesktopAPI bool
	// AllowNoChannel allows the service to stay alive without Telegram/WeChat (desktop helper).
	AllowNoChannel bool
	// PrintModelBanner prints the selected model/configuration at startup.
	PrintModelBanner bool
}

// Prepare performs metadata-only startup cleanup shared by all persistent entry points.
func Prepare(cfg *config.Config) {
	if cfg == nil {
		cfg = config.C()
	}
	if err := conversation.QuarantineLegacy(); err != nil {
		fmt.Fprintf(os.Stderr, "[main] quarantine legacy conversation failed: %v\n", err)
	}
	if removed, err := memory.CleanupStalePending(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "[main] stale memory cleanup failed: %v\n", err)
	} else if removed > 0 {
		fmt.Fprintf(os.Stderr, "[main] discarded %d stale pending memory file(s)\n", removed)
	}
	if _, err := memory.CleanupProposals(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "[main] proposal cleanup failed: %v\n", err)
	}
	if err := conversation.CleanupArchives(time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "[main] conversation archive cleanup failed: %v\n", err)
	}
	runner.ValidateConversationSummaryConfig()
	reflection.ValidateConfig()
}

// RunPersistent starts the persistent service and blocks until ctx is cancelled.
func RunPersistent(ctx context.Context, cfg *config.Config, opts Options) error {
	if cfg == nil {
		cfg = config.C()
	}
	if opts.PrintModelBanner {
		fmt.Printf("[main] model: %s/%s (config: %s)\n", cfg.Provider, cfg.Model, config.UserConfigDir())
	}
	startMaintenance(ctx, cfg)

	if cfg.MonitorEnabled {
		monitor.StartHealthServer()
	}

	started := false
	var desktopRunning *desktopapi.Running
	if opts.ForceDesktopAPI || cfg.DesktopAPIEnabled {
		running, err := desktopapi.Start(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[main] Failed to start desktop API: %v\n", err)
			if opts.RequireDesktopAPI {
				return fmt.Errorf("start desktop API: %w", err)
			}
		} else {
			started = true
			desktopRunning = running
			defer desktopRunning.Close()
		}
	}
	if cfg.TelegramToken != "" {
		if err := telegram.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "[main] Failed to start Telegram: %v\n", err)
		} else {
			started = true
		}
	}
	if cfg.FeishuAppID != "" && cfg.FeishuAppSecret != "" {
		fmt.Println("[feishu] not implemented in this build; skipped")
	}
	if cfg.WeChatEnabled {
		if err := wechat.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "[main] Failed to start WeChat: %v\n", err)
		} else {
			started = true
		}
	}

	if !started && !opts.AllowNoChannel {
		return errors.New("No channel configured (TELEGRAM_BOT_TOKEN / WECHAT_ENABLED).\n" +
			"Run in CLI mode: botler \"your message\"\n" +
			"Or run `botler init` and fill in the channel credentials.")
	}

	if cfg.WebUIEnabled {
		webui.Start(ctx)
	}
	if cfg.SchedulerEnabled {
		if err := scheduler.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "[main] Failed to start scheduler: %v\n", err)
		}
	}

	<-ctx.Done()
	fmt.Println("[main] shutting down")
	return nil
}

func startMaintenance(ctx context.Context, cfg *config.Config) {
	var summaryModel conversation.Summarizer
	if cfg.ConversationSummaryEnabled {
		summaryModel, _ = runner.NewConversationSummarizer()
	}
	conversation.StartMaintenance(ctx, summaryModel)
	historyManaged := cfg.HistorySearchEnabled || history.Exists(cfg)
	if cfg.TaskLogRetention > 0 && !historyManaged {
		go logs.StartRetentionMaintenance(ctx, cfg)
	}
	if historyManaged {
		go history.StartMaintenance(ctx, cfg, func(format string, values ...any) {
			fmt.Fprintf(os.Stderr, format+"\n", values...)
		})
	}
}
