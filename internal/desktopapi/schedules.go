package desktopapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/scheduler"
)

func (s *Server) scheduleRoutes() {
	s.mux.HandleFunc("GET /v1/schedules", func(w http.ResponseWriter, _ *http.Request) {
		items, err := scheduler.LoadSchedules()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if items == nil {
			items = []scheduler.Schedule{}
		}
		writeJSON(w, http.StatusOK, items)
	})
	s.mux.HandleFunc("PUT /v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		raw, err := readJSON(r, maxJSONBody)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var payload json.RawMessage
		if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
			payload = raw
		} else {
			var body struct {
				Schedules json.RawMessage `json:"schedules"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON body")
				return
			}
			payload = body.Schedules
		}
		var items []map[string]any
		if len(payload) == 0 || json.Unmarshal(payload, &items) != nil || items == nil {
			writeError(w, http.StatusBadRequest, "schedules must be an array")
			return
		}
		entries := make([]scheduler.Schedule, 0, len(items))
		for i, item := range items {
			entry, err := decodeScheduleItem(item)
			if err != nil {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("schedule[%d]: %v", i, err))
				return
			}
			entries = append(entries, entry)
		}
		saved, err := scheduler.SaveSchedules(entries)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		scheduler.Reload()
		if saved == nil {
			saved = []scheduler.Schedule{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedules": saved})
	})
	s.mux.HandleFunc("POST /v1/schedules/preview", func(w http.ResponseWriter, r *http.Request) {
		raw, err := readJSON(r, maxJSONBody)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var spec map[string]any
		if err := json.Unmarshal(raw, &spec); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		spec["id"] = "preview"
		if _, ok := spec["enabled"]; !ok {
			spec["enabled"] = true
		}
		entry, err := decodeScheduleItem(spec)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		next, err := scheduler.NextFireEpoch(entry, time.Now().UnixMilli())
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if next == scheduler.NoFire {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "next": nil})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "next": next})
	})
	s.mux.HandleFunc("GET /v1/schedules/overview", func(w http.ResponseWriter, _ *http.Request) {
		items, err := scheduler.Overview()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, items)
	})
	s.mux.HandleFunc("GET /v1/schedules/history-index", func(w http.ResponseWriter, _ *http.Request) {
		items, err := scheduler.HistoryIndex()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	s.mux.HandleFunc("GET /v1/schedules/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		from, err := queryInt64(r, "from")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		to, err := queryInt64(r, "to")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		page, err := scheduler.ScheduleRunsQuery(r.PathValue("id"), scheduler.RunQuery{
			From:   from,
			To:     to,
			Q:      r.URL.Query().Get("q"),
			Limit:  queryInt(r, "limit", 0),
			Offset: queryInt(r, "offset", 0),
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
	s.mux.HandleFunc("GET /v1/schedules/{id}/stats", func(w http.ResponseWriter, r *http.Request) {
		stats, err := scheduler.ScheduleStats(r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, stats)
	})
}

func decodeScheduleItem(item map[string]any) (scheduler.Schedule, error) {
	raw, err := json.Marshal(item)
	if err != nil {
		return scheduler.Schedule{}, err
	}
	var entry scheduler.Schedule
	if err := json.Unmarshal(raw, &entry); err != nil {
		return scheduler.Schedule{}, err
	}
	if entry.Timezone == "" {
		entry.Timezone = "Asia/Shanghai"
	}
	var probe struct {
		Enabled *bool `json:"enabled"`
	}
	_ = json.Unmarshal(raw, &probe)
	if probe.Enabled == nil {
		entry.Enabled = true
	}
	return entry, nil
}
