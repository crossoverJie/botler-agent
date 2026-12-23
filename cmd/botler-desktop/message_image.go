package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
)

// messageImageHTTPClient fetches remote https image references of replies.
var messageImageHTTPClient = &http.Client{Timeout: 15 * time.Second}

// fetchMessageImage reads one image a message refers to: an https URL as the
// reply gave it, or a DATA_ROOT path served by the backend.
func (a *desktopApp) fetchMessageImage(client *desktopclient.Client, path string) ([]byte, error) {
	if strings.HasPrefix(strings.ToLower(path), "https://") {
		return fetchRemoteImage(a.rootCtx, path)
	}
	return client.Image(a.rootCtx, path)
}

func fetchRemoteImage(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := messageImageHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("image request failed: " + resp.Status)
	}
	if contentType := strings.ToLower(resp.Header.Get("Content-Type")); contentType != "" && !strings.HasPrefix(contentType, "image/") {
		return nil, errors.New("remote file is not an image")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > maxAttachmentBytes {
		return nil, errors.New("remote image size is not supported")
	}
	return raw, nil
}
