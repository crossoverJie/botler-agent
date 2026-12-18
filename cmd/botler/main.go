// Command botler is the single entry point: subcommands (init / wechat-login / wechat-logout /
// --version), CLI one-shot mode, or the persistent channel service.
//
// Startup-order contract (design doc §2.1.1): `init` and `--version` return before
// paths.Validate(), every other entry validates DATA_ROOT explicitly in main(), and the service
// order is health server → "no channel => exit 1" → WebUI → scheduler.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/crossoverJie/botler-agent/internal/channels/telegram"
	"github.com/crossoverJie/botler-agent/internal/channels/wechat"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/history"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/initcmd"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/monitor"
	"github.com/crossoverJie/botler-agent/internal/paths"
	"github.com/crossoverJie/botler-agent/internal/reflection"
	"github.com/crossoverJie/botler-agent/internal/runner"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
	"github.com/crossoverJie/botler-agent/internal/version"
	"github.com/crossoverJie/botler-agent/internal/webui"
)

func main() {
	args := os.Args[1:]
	// v1's rule: the first argument that is not a long flag is the positional. A short flag such as
	// "-v" is a message, not a mode switch.
	positional := ""
	for _, a := range args {
		if !strings.HasPrefix(a, "--") {
			positional = a
			break
		}
	}

	// --version: a new entry point that must work without a data directory. It is only recognised as
	// the first argument so a message that happens to contain the word "version" is still a message.
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println(version.String())
		return
	}

	// init: never touches DATA_ROOT (v1 parity).
	if positional == "init" {
		if err := initcmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "[init] failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// Every other entry validates the allowlist up front, preserving v1's "die at startup".
	if err := paths.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "❌ %v\n", err)
		os.Exit(1)
	}

	// Quarantine the legacy shared conversations/im.json (never auto-assigned to any identity).
	if err := conversation.QuarantineLegacy(); err != nil {
		fmt.Fprintf(os.Stderr, "[main] quarantine legacy conversation failed: %v\n", err)
	}
	// Discard stale staged-memory files left by crashed processes (metadata only).
	if removed, err := memory.CleanupStalePending(config.C()); err != nil {
		fmt.Fprintf(os.Stderr, "[main] stale memory cleanup failed: %v\n", err)
	} else if removed > 0 {
		fmt.Fprintf(os.Stderr, "[main] discarded %d stale pending memory file(s)\n", removed)
	}
	// Sweep expired proposals and old ended records (metadata only).
	if _, err := memory.CleanupProposals(config.C()); err != nil {
		fmt.Fprintf(os.Stderr, "[main] proposal cleanup failed: %v\n", err)
	}
	if err := conversation.CleanupArchives(time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "[main] conversation archive cleanup failed: %v\n", err)
	}
	runner.ValidateConversationSummaryConfig()
	reflection.ValidateConfig()

	// CLI management: `botler memory ...` uses the same command layer as /memory in chat.
	if len(args) > 0 && args[0] == "memory" {
		if len(args) > 1 && args[1] == "propose-lesson" {
			p, err := memory.ProposeLessonCLI(args[2:], os.Stdin)
			if err != nil {
				fmt.Fprintln(os.Stderr, "❌ "+err.Error())
				os.Exit(1)
			}
			fmt.Println("已创建提案 " + p.ID + "（project: " + p.Target.Project + "）")
			return
		}
		cmd := memory.CommandPrefix
		if len(args) > 1 {
			cmd += " " + strings.Join(args[1:], " ")
		}
		res := memory.ExecuteCommand(memory.Access{
			Identity: identity.Identity{Channel: "cli", PrincipalID: "local"},
		}, cmd)
		fmt.Println(res.Reply)
		if !res.Success {
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := config.C()
	if len(args) > 0 && args[0] == "history" {
		if err := runHistoryCLI(ctx, cfg, args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "❌ "+err.Error())
			os.Exit(1)
		}
		return
	}

	switch positional {
	case "wechat-login":
		if err := wechat.Login(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "[wechat] login failed: %v\n", err)
			os.Exit(1)
		}
		return
	case "wechat-logout":
		wechat.Logout()
		fmt.Println("✅ WeChat session logged out")
		return
	}

	if positional != "" {
		if cfg.TaskLogRetention > 0 {
			logs.CleanupExpired(time.Now(), cfg.TaskLogRetention)
		}
		if history.Exists(cfg) || cfg.HistorySearchEnabled {
			if status := history.Maintain(ctx, cfg); status.LastError != "" {
				fmt.Fprintln(os.Stderr, "[history] maintenance failed: "+status.LastError)
			}
		}
	}
	if positional == "" {
		fmt.Printf("[main] model: %s/%s (config: %s)\n", cfg.Provider, cfg.Model, config.UserConfigDir())
		var summaryModel conversation.Summarizer
		if cfg.ConversationSummaryEnabled {
			summaryModel, _ = runner.NewConversationSummarizer()
		}
		conversation.StartMaintenance(ctx, summaryModel)
		if cfg.TaskLogRetention > 0 {
			go logs.StartRetentionMaintenance(ctx, cfg)
		}
		if history.Exists(cfg) || cfg.HistorySearchEnabled {
			go history.StartMaintenance(ctx, cfg, func(format string, values ...any) {
				fmt.Fprintf(os.Stderr, format+"\n", values...)
			})
		}
	}

	// CLI one-shot mode: run a single message and exit (local debugging / end-to-end testing).
	if positional != "" {
		reply := dispatch.Dispatch(ctx, positional, dispatch.Options{
			Source:   "cli",
			Identity: identity.Identity{Channel: "cli", PrincipalID: "local"},
		})
		fmt.Println(reply.Text)
		if len(reply.Images) > 0 {
			fmt.Printf("[images] %s\n", strings.Join(reply.Images, ", "))
		}
		return
	}

	// Persistent channels, started per .env config. The health server comes first (independent of
	// the WebUI; an ops requirement).
	if cfg.MonitorEnabled {
		monitor.StartHealthServer()
	}

	started := false
	if cfg.TelegramToken != "" {
		if err := telegram.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "[main] Failed to start Telegram: %v\n", err)
		} else {
			started = true
		}
	}
	if cfg.FeishuAppID != "" && cfg.FeishuAppSecret != "" {
		// v3.0 does not implement Feishu; the config keys stay parseable so existing .env files
		// never error out.
		fmt.Println("[feishu] not implemented in this build; skipped")
	}
	if cfg.WeChatEnabled {
		if err := wechat.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "[main] Failed to start WeChat: %v\n", err)
		} else {
			started = true
		}
	}

	if !started {
		fmt.Fprintln(os.Stderr,
			"No channel configured (TELEGRAM_BOT_TOKEN / WECHAT_ENABLED).\n"+
				"Run in CLI mode: botler \"your message\"\n"+
				"Or run `botler init` and fill in the channel credentials.")
		os.Exit(1)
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
}

func runHistoryCLI(ctx context.Context, cfg *config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: botler history {import|search|status|rebuild|delete}")
	}
	switch args[0] {
	case "import":
		fs := flag.NewFlagSet("history import", flag.ContinueOnError)
		dryRun := fs.Bool("dry-run", false, "report only; do not write the derived database")
		untilRaw := fs.String("until", "", "optional RFC3339 cutoff no later than the source retention deadline")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: botler history import [--dry-run] [--until RFC3339] <file|directory>")
		}
		opts := history.ImportOptions{DryRun: *dryRun}
		if strings.TrimSpace(*untilRaw) != "" {
			until, err := time.Parse(time.RFC3339, strings.TrimSpace(*untilRaw))
			if err != nil {
				return fmt.Errorf("invalid --until: %w", err)
			}
			opts.Until = &until
		}
		report, err := history.ImportTaskLogs(ctx, cfg, fs.Arg(0), opts)
		if err != nil {
			return err
		}
		body, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(body))
		return nil
	case "search":
		if !cfg.HistorySearchEnabled {
			return fmt.Errorf("history search is disabled; set HISTORY_SEARCH_ENABLED=1 first")
		}
		_ = history.Maintain(ctx, cfg)
		fs := flag.NewFlagSet("history search", flag.ContinueOnError)
		project := fs.String("project", "", "optional allowed project")
		anonymous := fs.Bool("anonymous", false, "explicitly include imported_anonymous records")
		limit := fs.Int("limit", 10, "result count (max 10)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if !*anonymous {
			return fmt.Errorf("local history search currently requires --anonymous; use the channel history tool for conversation history")
		}
		query := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if query == "" {
			return fmt.Errorf("usage: botler history search --anonymous [--project NAME] <query>")
		}
		var projects []string
		if strings.TrimSpace(*project) != "" {
			projects = []string{strings.TrimSpace(*project)}
		}
		result, err := history.Query(ctx, history.Access{
			Identity:         identity.Identity{Channel: "cli", PrincipalID: "local"},
			SelectedProjects: projects,
			AnonymousImport:  *anonymous,
		}, cfg, history.Args{Action: history.ActionSearch, Query: query, Project: *project, Limit: *limit})
		if err != nil {
			return err
		}
		fmt.Println(history.FormatResult(result))
		return nil
	case "status":
		status := history.Status(ctx, cfg)
		body, _ := json.MarshalIndent(status, "", "  ")
		fmt.Println(string(body))
		return nil
	case "rebuild":
		if len(args) != 1 {
			return fmt.Errorf("usage: botler history rebuild")
		}
		if err := history.Rebuild(ctx, cfg); err != nil {
			return err
		}
		fmt.Println("History index rebuilt from current sources.")
		return nil
	case "delete":
		fs := flag.NewFlagSet("history delete", flag.ContinueOnError)
		anonymous := fs.Bool("anonymous", false, "delete the complete imported_anonymous scope")
		sessionKey := fs.String("session", "", "delete one local session's archived and indexed history")
		project := fs.String("project", "", "delete one project's archived and imported history")
		yes := fs.Bool("yes", false, "confirm the irreversible history deletion")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		selected := 0
		if *anonymous {
			selected++
		}
		if strings.TrimSpace(*sessionKey) != "" {
			selected++
		}
		if strings.TrimSpace(*project) != "" {
			selected++
		}
		if !*yes || selected != 1 {
			return fmt.Errorf("usage: botler history delete (--anonymous|--session KEY|--project NAME) --yes")
		}
		var count int
		var err error
		if *anonymous {
			count, err = history.DeleteAnonymous(ctx, cfg)
		} else if strings.TrimSpace(*project) != "" {
			count, err = history.DeleteProjectHistory(ctx, cfg, strings.TrimSpace(*project))
		} else {
			count, err = history.DeleteSessionHistory(ctx, cfg, strings.TrimSpace(*sessionKey))
		}
		if err != nil {
			return err
		}
		if *anonymous {
			fmt.Printf("Deleted %d imported history record(s) and cleared their import tracking. Original task logs remain an independent source. OS snapshots, WAL remnants, backups, and data already sent to model providers may still retain bytes.\n", count)
		} else if strings.TrimSpace(*project) != "" {
			fmt.Printf("Deleted %d history record(s) for project %s from conversation archives and the derived index; original task logs remain independent. OS snapshots, WAL remnants, backups, and data already sent to model providers may still retain bytes.\n", count, strings.TrimSpace(*project))
		} else {
			fmt.Printf("Deleted %d history record(s) from the session archive and derived index. OS snapshots, WAL remnants, backups, and data already sent to model providers may still retain bytes.\n", count)
		}
		return nil
	default:
		return fmt.Errorf("unknown history command %q", args[0])
	}
}
