package desktopapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/monitor"
)

func (s *Server) activityRoutes() {
	s.mux.HandleFunc("GET /v1/activity/logs", func(w http.ResponseWriter, r *http.Request) {
		page := logs.QueryLogs(parseLogQuery(r))
		if r.URL.Query().Get("summary") == "1" {
			for i := range page.Logs {
				page.Logs[i] = logs.ListEntry(page.Logs[i])
			}
		}
		writeJSON(w, http.StatusOK, page)
	})
	s.mux.HandleFunc("GET /v1/activity/logs/{id}", func(w http.ResponseWriter, r *http.Request) {
		entry, ok := logs.GetLog(r.PathValue("id"))
		if !ok {
			writeError(w, http.StatusNotFound, "log not found")
			return
		}
		writeJSON(w, http.StatusOK, entry)
	})
	s.mux.HandleFunc("GET /v1/activity/summary", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, logs.Summary())
	})
	s.mux.HandleFunc("GET /v1/activity/usage", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, logs.DiskUsage())
	})
	s.mux.HandleFunc("GET /v1/activity/token-stats", func(w http.ResponseWriter, r *http.Request) {
		q := parseLogQuery(r)
		series := logs.TokenTimeSeries(logs.TokenTimeQuery{
			From:        q.From,
			To:          q.To,
			Granularity: r.URL.Query().Get("granularity"),
			GroupBy:     r.URL.Query().Get("groupBy"),
		})
		writeJSON(w, http.StatusOK, series)
	})
	s.mux.HandleFunc("POST /v1/activity/cleanup", func(w http.ResponseWriter, r *http.Request) {
		raw, err := readJSON(r, maxJSONBody)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var body struct {
			Before *string  `json:"before"`
			Days   []string `json:"days"`
			DryRun bool     `json:"dryRun"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		writeJSON(w, http.StatusOK, logs.CleanupLogs(logs.CleanupOptions{
			Before: body.Before,
			Days:   body.Days,
			DryRun: body.DryRun,
		}))
	})
	s.mux.HandleFunc("GET /v1/activity/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"health": monitor.BuildSnapshot(),
			"stats":  monitor.StatsSnapshot(),
		})
	})
}

func parseLogQuery(r *http.Request) logs.LogQuery {
	sp := r.URL.Query()
	q := logs.LogQuery{
		Project:    sp.Get("project"),
		Source:     sp.Get("source"),
		ScheduleID: sp.Get("scheduleId"),
		Phase:      sp.Get("phase"),
		Q:          sp.Get("q"),
	}
	number := func(key string) (int64, bool) {
		raw := strings.TrimSpace(sp.Get(key))
		if raw == "" {
			return 0, false
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		return value, err == nil
	}
	if from, ok := number("from"); ok {
		q.From = &from
	}
	if to, ok := number("to"); ok {
		q.To = &to
	}
	q.Limit = queryInt(r, "limit", 0)
	q.Offset = queryInt(r, "offset", 0)
	return q
}
