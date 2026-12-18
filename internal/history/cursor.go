package history

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

type cursorPayload struct {
	Version   int    `json:"v"`
	Action    string `json:"a"`
	QueryHash string `json:"q"`
	ScopeHash string `json:"s"`
	Project   string `json:"p,omitempty"`
	From      *int64 `json:"f,omitempty"`
	To        *int64 `json:"t,omitempty"`
	LastTime  int64  `json:"lt"`
	LastID    string `json:"li"`
}

func hashStrings(values ...string) string {
	h := sha256.New()
	for _, value := range values {
		_, _ = h.Write([]byte(value))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cursorBinding(action, query string, filter scopeFilter, args Args) (string, string) {
	scopes := append([]string(nil), filter.unrestricted...)
	scopeHash := hashStrings(scopes...)
	if filter.anonymous {
		scopeHash = hashStrings(scopeHash, scopeAnonymous)
	}
	queryHash := hashStrings(action, strings.TrimSpace(query))
	return queryHash, scopeHash
}

func encodeCursor(key []byte, payload cursorPayload) (string, error) {
	payload.Version = 1
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	if len(body) > maxCursorPayload {
		return "", errors.New("history cursor is too large")
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("botler-history-cursor-v1\x00"))
	_, _ = mac.Write(body)
	token := body
	token = append(token, '.')
	token = append(token, []byte(hex.EncodeToString(mac.Sum(nil)))...)
	return base64.RawURLEncoding.EncodeToString(token), nil
}

func decodeCursor(key []byte, raw string, expected cursorPayload) (cursorPayload, error) {
	token, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return cursorPayload{}, errors.New("invalid history cursor")
	}
	parts := strings.Split(string(token), ".")
	if len(parts) != 2 {
		return cursorPayload{}, errors.New("invalid history cursor")
	}
	signature, err := hex.DecodeString(parts[1])
	if err != nil {
		return cursorPayload{}, errors.New("invalid history cursor")
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("botler-history-cursor-v1\x00"))
	_, _ = mac.Write([]byte(parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return cursorPayload{}, errors.New("history cursor signature is invalid")
	}
	var payload cursorPayload
	if err := json.Unmarshal([]byte(parts[0]), &payload); err != nil {
		return cursorPayload{}, errors.New("invalid history cursor")
	}
	if payload.Version != 1 || payload.Action != expected.Action ||
		payload.QueryHash != expected.QueryHash || payload.ScopeHash != expected.ScopeHash ||
		payload.Project != expected.Project || !sameTime(payload.From, expected.From) ||
		!sameTime(payload.To, expected.To) || payload.LastID == "" {
		return cursorPayload{}, errors.New("history cursor does not match this query or permission scope")
	}
	return payload, nil
}

func sameTime(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
