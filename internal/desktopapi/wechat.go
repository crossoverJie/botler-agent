package desktopapi

import (
	"context"
	"net/http"
	"time"

	"github.com/crossoverJie/botler-agent/internal/channels/wechat"
	"github.com/crossoverJie/botler-agent/internal/config"
)

type wechatPairingOutcome struct {
	OK      bool   `json:"ok"`
	State   string `json:"state"`
	QRImage string `json:"qrImage,omitempty"`
	Error   string `json:"error,omitempty"`
}

var startWeChatPairing = defaultStartWeChatPairing

func defaultStartWeChatPairing(ctx context.Context) (wechatPairingOutcome, error) {
	start, err := wechat.StartPairing(ctx)
	if err != nil {
		return wechatPairingOutcome{}, err
	}
	if start.State == wechat.PairError {
		message := "pairing failed"
		if session := wechat.GetPairSession(); session != nil && session.Error != "" {
			message = session.Error
		}
		return wechatPairingOutcome{OK: false, State: "error", Error: message}, nil
	}
	image, err := wechat.RenderPairQR(start.Content)
	if err != nil {
		return wechatPairingOutcome{}, err
	}
	return wechatPairingOutcome{OK: true, State: string(start.State), QRImage: image}, nil
}

func (s *Server) wechatRoutes() {
	s.mux.HandleFunc("GET /v1/wechat/status", func(w http.ResponseWriter, _ *http.Request) {
		resolved := wechat.ResolveAccount()
		account := wechat.LoadAccount()
		state := wechat.ReminderStatus()
		payload := map[string]any{
			"configured": resolved.Configured,
			"owner":      resolved.UserID,
			"reminder":   state,
			"threshold":  config.C().WeChatReminderHours,
		}
		if account != nil && account.SavedAt != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, account.SavedAt); err == nil {
				payload["login_at"] = parsed.UnixMilli()
			}
		}
		if resolved.UserID != "" {
			if entry, ok := wechat.GetContext(resolved.UserID); ok {
				payload["last_message_at"] = entry.LastMsgAt
				payload["last_reminded_at"] = entry.LastRemindedAt
			}
		}
		writeJSON(w, http.StatusOK, payload)
	})
	s.mux.HandleFunc("POST /v1/wechat/pair", func(w http.ResponseWriter, r *http.Request) {
		outcome, err := startWeChatPairing(context.WithoutCancel(r.Context()))
		if err != nil {
			outcome.OK = false
			outcome.State = "error"
			outcome.Error = err.Error()
			writeJSON(w, http.StatusOK, outcome)
			return
		}
		writeJSON(w, http.StatusOK, outcome)
	})
	s.mux.HandleFunc("GET /v1/wechat/pair/status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, wechat.PairStatus())
	})
	s.mux.HandleFunc("POST /v1/wechat/pair/cancel", func(w http.ResponseWriter, _ *http.Request) {
		wechat.CancelPairing()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": "idle"})
	})
}
