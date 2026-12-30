package desktopclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// DataProxy is a loopback HTTP server that lets the desktop WebView load
// project pages from the connected backend. The WebView uses the system
// network stack and cannot dial the embedded tsnet node, so it requests the
// local proxy, which forwards to the backend through the client's own
// transport and authentication.
type DataProxy struct {
	server   *http.Server
	listener net.Listener
	// Base is the loopback URL prefix, including the random path token.
	Base string
}

// StartDataProxy starts a loopback proxy for client on a random port.
func StartDataProxy(client *Client) (*DataProxy, error) {
	if client == nil {
		return nil, fmt.Errorf("desktop client is not connected")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		_ = listener.Close()
		return nil, err
	}
	prefix := "/" + hex.EncodeToString(token[:])
	mux := http.NewServeMux()
	mux.HandleFunc(prefix+"/", func(w http.ResponseWriter, r *http.Request) {
		suffix := strings.TrimPrefix(r.URL.EscapedPath(), prefix)
		if !strings.HasPrefix(suffix, "/") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		proxyDataRequest(w, r, client, suffix)
	})
	server := &http.Server{Handler: mux}
	instance := &DataProxy{
		server:   server,
		listener: listener,
		Base:     "http://" + listener.Addr().String() + prefix,
	}
	go func() { _ = server.Serve(listener) }()
	return instance, nil
}

// Close stops the loopback listener.
func (p *DataProxy) Close() {
	if p == nil {
		return
	}
	if p.server != nil {
		_ = p.server.Close()
	}
	if p.listener != nil {
		_ = p.listener.Close()
	}
}

// proxyDataRequest forwards one local request to the backend data endpoint.
// suffix is the escaped path after the loopback token, such as
// "/notes/assets/app.js".
func proxyDataRequest(w http.ResponseWriter, r *http.Request, client *Client, suffix string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	target := client.BaseURL + "/v1/data/projects" + suffix
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.Method, target, nil)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadGateway)
		return
	}
	if client.Token != "" {
		req.Header.Set("Authorization", "Bearer "+client.Token)
	}
	for _, header := range []string{"Range", "If-Modified-Since", "If-None-Match", "Accept"} {
		if value := r.Header.Get(header); value != "" {
			req.Header.Set(header, value)
		}
	}
	resp, err := client.HTTP.Do(req)
	if err != nil {
		http.Error(w, "backend request failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for key, values := range resp.Header {
		if hopByHopHeader(key) {
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

func hopByHopHeader(key string) bool {
	switch strings.ToLower(key) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade":
		return true
	}
	return false
}
