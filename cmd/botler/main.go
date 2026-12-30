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

	"github.com/crossoverJie/botler-agent/internal/channels/wechat"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktophelper"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/history"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/initcmd"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/paths"
	"github.com/crossoverJie/botler-agent/internal/service"
	"github.com/crossoverJie/botler-agent/internal/version"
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// init: never touches DATA_ROOT (v1 parity).
	if positional == "init" {
		if err := initcmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "[init] failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	helperRun := false
	if positional == "desktop-helper" {
		action := "run"
		if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
			action = args[1]
		}
		switch action {
		case "run":
			helperRun = true
		case "start":
			status, err := desktophelper.Start(ctx, desktophelper.StartOptions{})
			printHelperStatus(status, err)
			if err != nil {
				os.Exit(1)
			}
			return
		case "stop":
			status, err := desktophelper.Stop(ctx)
			printHelperStatus(status, err)
			if err != nil {
				os.Exit(1)
			}
			return
		case "status":
			status := desktophelper.StatusNow(ctx)
			printHelperStatus(status, nil)
			return
		default:
			fmt.Fprintf(os.Stderr, "usage: botler desktop-helper {start|stop|status|run}\n")
			os.Exit(2)
		}
	}
	oneShot := isOneShotMode(positional, helperRun)

	// Every other entry validates the allowlist up front, preserving v1's "die at startup".
	if err := paths.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "❌ %v\n", err)
		os.Exit(1)
	}
	if helperRun {
		release, err := desktophelper.Acquire()
		if err != nil {
			fmt.Fprintln(os.Stderr, "❌ "+err.Error())
			os.Exit(1)
		}
		defer release()
	}

	service.Prepare(config.C())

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

	if oneShot {
		historyManaged := cfg.HistorySearchEnabled || history.Exists(cfg)
		if cfg.TaskLogRetention > 0 && !historyManaged {
			logs.CleanupExpired(time.Now(), cfg.TaskLogRetention)
		}
		if historyManaged {
			if status := history.Maintain(ctx, cfg); status.LastError != "" {
				fmt.Fprintln(os.Stderr, "[history] maintenance failed: "+status.LastError)
			}
		}
	}
	// CLI one-shot mode: run a single message and exit (local debugging / end-to-end testing).
	if oneShot {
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

	opts := service.Options{PrintModelBanner: true}
	if helperRun {
		opts.ForceDesktopAPI = true
		opts.RequireDesktopAPI = true
		opts.AllowNoChannel = true
	}
	if err := service.RunPersistent(ctx, cfg, opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func printHelperStatus(status desktophelper.Status, err error) {
	body, _ := json.MarshalIndent(helperStatusValue(status, err), "", "  ")
	fmt.Println(string(body))
}

func helperStatusValue(status desktophelper.Status, err error) map[string]any {
	if status.Info != nil {
		safe := *status.Info
		safe.Token = ""
		status.Info = &safe
	}
	value := map[string]any{"status": status}
	if err != nil {
		value["error"] = err.Error()
	}
	return value
}

func isOneShotMode(positional string, helperRun bool) bool {
	return positional != "" && !helperRun
}

func runHistoryCLI(ctx context.Context, cfg *config.Config, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: botler history {import|search|status|rebuild|delete|reanchor-source}")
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
		project := fs.String("project", "", "optional project filter")
		limit := fs.Int("limit", 10, "result count (max 10)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		query := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if query == "" {
			return fmt.Errorf("usage: botler history search [--project NAME] <query>")
		}
		result, err := history.Query(ctx, cfg, history.Args{
			Action: history.ActionSearch, Query: query, Project: *project, Limit: *limit,
		})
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
	case "reanchor-source":
		confirmed := false
		target := ""
		for _, arg := range args[1:] {
			switch {
			case arg == "--yes":
				confirmed = true
			case target == "" && !strings.HasPrefix(arg, "-"):
				target = arg
			default:
				return fmt.Errorf("usage: botler history reanchor-source <import-root> --yes")
			}
		}
		if !confirmed || target == "" {
			return fmt.Errorf("usage: botler history reanchor-source <import-root> --yes")
		}
		count, err := history.ReanchorSource(cfg, target)
		if err != nil {
			return err
		}
		fmt.Printf("Reanchored %d imported source(s) under %s.\n", count, target)
		return nil
	case "delete":
		fs := flag.NewFlagSet("history delete", flag.ContinueOnError)
		sessionKey := fs.String("session", "", "delete one local session's archived and indexed history")
		project := fs.String("project", "", "delete one project's archived and imported history")
		yes := fs.Bool("yes", false, "confirm the irreversible history deletion")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		selected := 0
		if strings.TrimSpace(*sessionKey) != "" {
			selected++
		}
		if strings.TrimSpace(*project) != "" {
			selected++
		}
		if !*yes || selected != 1 {
			return fmt.Errorf("usage: botler history delete (--session KEY|--project NAME) --yes")
		}
		var count int
		var err error
		if strings.TrimSpace(*project) != "" {
			count, err = history.DeleteProjectHistory(ctx, cfg, strings.TrimSpace(*project))
		} else {
			count, err = history.DeleteSessionHistory(ctx, cfg, strings.TrimSpace(*sessionKey))
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(*project) != "" {
			fmt.Printf("Deleted %d history record(s) for project %s from conversation archives and the derived index; original task logs remain independent. OS snapshots, WAL remnants, backups, and data already sent to model providers may still retain bytes.\n", count, strings.TrimSpace(*project))
		} else {
			fmt.Printf("Deleted %d history record(s) from the session archive and derived index. OS snapshots, WAL remnants, backups, and data already sent to model providers may still retain bytes.\n", count)
		}
		return nil
	default:
		return fmt.Errorf("unknown history command %q", args[0])
	}
}
