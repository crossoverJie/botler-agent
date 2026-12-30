package desktopapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/monitor"
	"github.com/crossoverJie/botler-agent/internal/prompt"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
	"github.com/crossoverJie/botler-agent/internal/version"
)

const maxSystemPromptRunes = 100_000

func (s *Server) settingsRoutes() {
	s.mux.HandleFunc("GET /v1/settings", func(w http.ResponseWriter, _ *http.Request) {
		cfg := s.configFn()
		providers := make([]map[string]any, 0, len(cfg.CustomProviders))
		for _, provider := range cfg.CustomProviders {
			models := make([]map[string]any, 0, len(provider.Models))
			for _, model := range provider.Models {
				models = append(models, map[string]any{
					"id":             model.ID,
					"name":           model.Name,
					"reasoning":      model.Reasoning,
					"context_window": model.ContextWindow,
					"max_tokens":     model.MaxTokens,
					"vision":         model.VisionEnabled(),
				})
			}
			providers = append(providers, map[string]any{
				"id":          provider.ID,
				"api":         provider.API,
				"base_url":    provider.BaseURL,
				"has_api_key": strings.TrimSpace(provider.APIKey) != "",
				"models":      models,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"version": version.String(),
			"paths": map[string]string{
				"data_root":       cfg.DataRoot,
				"config_dir":      config.UserConfigDir(),
				"botler_home_dir": cfg.BotlerHomeDir,
				"runtime_file":    cfg.DesktopRuntimeFile,
				"tsnet_state_dir": cfg.DesktopTSNetStateDir,
			},
			"model": map[string]string{
				"provider": cfg.Provider,
				"model":    cfg.Model,
			},
			"providers": providers,
			"features": map[string]bool{
				"archive_enabled":        cfg.ConversationArchiveEnabled,
				"history_search_enabled": cfg.HistorySearchEnabled,
				"history_auto_recall":    cfg.HistoryAutoRecall,
				"scheduler_enabled":      cfg.SchedulerEnabled,
				"webui_enabled":          cfg.WebUIEnabled,
				"desktop_api_enabled":    cfg.DesktopAPIEnabled,
				"tsnet_enabled":          cfg.DesktopTSNetEnabled,
			},
			"channels": map[string]any{
				"telegram": map[string]any{
					"configured": cfg.TelegramToken != "",
					"allow_from": cfg.TelegramAllowFrom != "",
				},
				"wechat": map[string]any{
					"enabled":    cfg.WeChatEnabled,
					"allow_from": cfg.WeChatAllowFrom != "",
				},
			},
			"desktop": map[string]any{
				"api_host":    cfg.DesktopAPIHost,
				"api_port":    cfg.DesktopAPIPort,
				"tsnet_port":  cfg.DesktopTSNetPort,
				"tsnet_owner": cfg.DesktopTSNetOwner,
				"tsnet_node":  cfg.DesktopTSNetHostname,
			},
			"monitor": monitor.BuildSnapshot(),
		})
	})

	s.mux.HandleFunc("GET /v1/config/system-prompt", func(w http.ResponseWriter, _ *http.Request) {
		content, ok := control.ReadConfigFileState("system-prompt.md")
		if !ok {
			content = prompt.DefaultSystemPrompt
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"content":    content,
			"is_default": !ok,
		})
	})
	s.mux.HandleFunc("PUT /v1/config/system-prompt", func(w http.ResponseWriter, r *http.Request) {
		raw, err := readJSON(r, maxJSONBody)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var body struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		if strings.TrimSpace(body.Content) == "" {
			writeError(w, http.StatusBadRequest, "system prompt must not be empty")
			return
		}
		if utf8.RuneCountInString(body.Content) > maxSystemPromptRunes {
			writeError(w, http.StatusBadRequest, "system prompt too long (limit 100K characters)")
			return
		}
		if err := control.WriteConfigFile("system-prompt.md", body.Content); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "live": true})
	})

	s.mux.HandleFunc("GET /v1/config/backups", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, control.ListBackups())
	})
	s.mux.HandleFunc("POST /v1/config/backups/restore", func(w http.ResponseWriter, r *http.Request) {
		raw, err := readJSON(r, maxJSONBody)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var body struct {
			Name string `json:"name"`
			File string `json:"file"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		if !control.IsConfigFileName(body.Name) {
			writeError(w, http.StatusBadRequest, "invalid file name")
			return
		}
		if err := control.RestoreBackup(body.Name, body.File); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Name == "schedules.json" {
			scheduler.Reload()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"live": body.Name != ".env",
		})
	})
}
