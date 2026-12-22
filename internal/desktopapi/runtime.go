package desktopapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
)

// RuntimeInfo is the owner-only local runtime file consumed by the desktop client and helper
// status commands. It never contains model-provider credentials.
type RuntimeInfo struct {
	Version        int    `json:"version"`
	URL            string `json:"url"`
	Port           int    `json:"port"`
	Token          string `json:"token"`
	PID            int    `json:"pid"`
	StartedAt      int64  `json:"started_at"`
	TSNetEnabled   bool   `json:"tsnet_enabled,omitempty"`
	TSNetHostname  string `json:"tsnet_hostname,omitempty"`
	TSNetOwner     string `json:"tsnet_owner,omitempty"`
	TSNetIP        string `json:"tsnet_ip,omitempty"`
	TSNetAuthURL   string `json:"tsnet_auth_url,omitempty"`
	TSNetLastError string `json:"tsnet_last_error,omitempty"`
}

// Running is one live desktop API runtime.
type Running struct {
	Info RuntimeInfo

	server      *http.Server
	cancel      context.CancelFunc
	done        chan struct{}
	runtimeFile string

	infoMu sync.Mutex
	closed bool
}

func randomToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// ReadRuntimeInfo reads and validates a desktop runtime file.
func ReadRuntimeInfo(path string) (RuntimeInfo, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return RuntimeInfo{}, err
	}
	var info RuntimeInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return RuntimeInfo{}, err
	}
	if info.Port <= 0 || info.Port > 65535 || info.URL == "" || info.Token == "" {
		return RuntimeInfo{}, errors.New("invalid desktop runtime file")
	}
	return info, nil
}

func writeRuntimeInfo(path string, info RuntimeInfo) error {
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, raw, 0o600)
}

func (r *Running) updateInfo(fn func(*RuntimeInfo)) {
	r.infoMu.Lock()
	defer r.infoMu.Unlock()
	if r.closed {
		return
	}
	fn(&r.Info)
	if err := writeRuntimeInfo(r.runtimeFile, r.Info); err != nil {
		fmt.Fprintf(os.Stderr, "[desktop] update runtime file failed: %v\n", err)
	}
}

func (r *Running) removeRuntimeFile() {
	r.infoMu.Lock()
	defer r.infoMu.Unlock()
	r.closed = true
	info, err := ReadRuntimeInfo(r.runtimeFile)
	if err != nil || info.Token != r.Info.Token {
		return
	}
	_ = os.Remove(r.runtimeFile)
}

// Start binds the loopback listener, publishes its owner-only runtime file and optionally starts
// the tsnet listener. The server keeps running until ctx is cancelled or Close is called.
func Start(ctx context.Context, cfg *config.Config) (*Running, error) {
	if cfg == nil {
		cfg = config.C()
	}
	token, err := randomToken()
	if err != nil {
		return nil, err
	}
	host := cfg.DesktopAPIHost
	if host == "" {
		host = "127.0.0.1"
	}
	listenAddr := net.JoinHostPort(host, strconv.Itoa(cfg.DesktopAPIPort))
	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, err
	}
	actualPort := listener.Addr().(*net.TCPAddr).Port
	advertisedPort := cfg.DesktopAPIAdvertisePort
	if advertisedPort <= 0 {
		advertisedPort = actualPort
	}
	if advertisedPort > 65535 {
		_ = listener.Close()
		return nil, fmt.Errorf("invalid desktop API advertise port %d", advertisedPort)
	}
	runtimeFile := cfg.DesktopRuntimeFile
	if runtimeFile == "" {
		runtimeFile = filepath.Join(config.UserConfigDir(), "desktop-runtime.json")
	}

	runCtx, cancel := context.WithCancel(ctx)
	api := New(runCtx, Options{Config: func() *config.Config { return cfg }})
	httpServer := &http.Server{
		Handler:           api.LocalHandler(token),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	running := &Running{
		Info: RuntimeInfo{
			Version:       1,
			URL:           "http://127.0.0.1:" + strconv.Itoa(advertisedPort),
			Port:          advertisedPort,
			Token:         token,
			PID:           os.Getpid(),
			StartedAt:     time.Now().UnixMilli(),
			TSNetEnabled:  cfg.DesktopTSNetEnabled,
			TSNetHostname: cfg.DesktopTSNetHostname,
			TSNetOwner:    cfg.DesktopTSNetOwner,
		},
		server:      httpServer,
		cancel:      cancel,
		done:        make(chan struct{}),
		runtimeFile: runtimeFile,
	}
	if err := writeRuntimeInfo(runtimeFile, running.Info); err != nil {
		cancel()
		_ = listener.Close()
		return nil, err
	}

	go func() {
		err := httpServer.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "[desktop] loopback server error: %v\n", err)
		}
	}()
	go func() {
		<-runCtx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = httpServer.Shutdown(shutdownCtx)
		shutdownCancel()
		running.removeRuntimeFile()
		close(running.done)
	}()
	if cfg.DesktopTSNetEnabled {
		go running.startTSNet(runCtx, cfg, api.Handler())
	}
	return running, nil
}

// Close stops the listeners and removes the runtime file this process owns.
func (r *Running) Close() {
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
}
