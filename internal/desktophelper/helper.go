// Package desktophelper manages the minimal local Botler helper process used by the desktop app.
package desktophelper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopapi"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// Status describes the helper selected by the configured runtime file.
type Status struct {
	State string                  `json:"state"`
	Info  *desktopapi.RuntimeInfo `json:"info,omitempty"`
	Error string                  `json:"error,omitempty"`
}

var statusHTTPClient = &http.Client{Transport: &http.Transport{Proxy: nil}}

// LockPath is the per-profile helper single-instance lock.
func LockPath() string {
	return filepath.Join(config.UserConfigDir(), "desktop-helper.lock")
}

// Acquire acquires the helper single-instance lock without blocking.
func Acquire() (func(), error) {
	release, err := filelock.Lock(LockPath(), 0)
	if errors.Is(err, filelock.ErrTimeout) {
		return nil, errors.New("desktop helper is already running for this profile")
	}
	return release, err
}

// StartOptions controls detached helper startup.
type StartOptions struct {
	// Binary is the botler executable. Empty uses the current executable.
	Binary string
	// Env is the child environment. Nil inherits the current environment.
	Env []string
	// RuntimeFile overrides the runtime file used for startup probes.
	RuntimeFile string
	// LogPath is the helper log file. Empty uses <config-dir>/desktop-helper.log.
	LogPath string
	// Wait bounds how long Start waits for the runtime file and health check.
	Wait time.Duration
}

// Start launches `botler desktop-helper run` in a detached session. It is idempotent when the
// configured runtime file already points at a healthy helper.
func Start(ctx context.Context, opts StartOptions) (Status, error) {
	runtimeFile := runtimeFileFor(opts.RuntimeFile)
	if current := StatusNowAt(ctx, runtimeFile); current.State == "running" {
		return current, nil
	}
	binary := strings.TrimSpace(opts.Binary)
	if binary == "" {
		executable, err := os.Executable()
		if err != nil {
			return Status{}, err
		}
		binary = executable
	}
	cmd := exec.Command(binary, "desktop-helper", "run")
	if opts.Env != nil {
		cmd.Env = opts.Env
	} else {
		cmd.Env = os.Environ()
	}
	logPath := strings.TrimSpace(opts.LogPath)
	if logPath == "" {
		logPath = filepath.Join(config.UserConfigDir(), "desktop-helper.log")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return Status{}, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Status{}, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	detach(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return Status{}, err
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		close(waitDone)
	}()

	stopChild := func() {
		_ = terminateProcess(cmd.Process.Pid)
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			<-waitDone
		}
	}

	wait := opts.Wait
	if wait <= 0 {
		wait = 15 * time.Second
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		status := StatusNowAt(ctx, runtimeFile)
		if status.State == "running" {
			return status, nil
		}
		select {
		case <-waitDone:
			return Status{}, fmt.Errorf("desktop helper exited before becoming healthy; see %s", logPath)
		case <-ctx.Done():
			stopChild()
			return Status{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	stopChild()
	return Status{}, fmt.Errorf("desktop helper did not become healthy within %s", wait)
}

// StatusNow probes the configured runtime file and its authenticated health endpoint.
func StatusNow(ctx context.Context) Status {
	return StatusNowAt(ctx, "")
}

// StatusNowAt probes one explicit runtime file. Empty selects the configured backend file.
func StatusNowAt(ctx context.Context, runtimeFile string) Status {
	info, err := desktopapi.ReadRuntimeInfo(runtimeFileFor(runtimeFile))
	if err != nil {
		if os.IsNotExist(err) {
			return Status{State: "stopped"}
		}
		return Status{State: "stopped", Error: err.Error()}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(info.URL, "/")+"/v1/health", nil)
	if err != nil {
		return Status{State: "stopped", Info: &info, Error: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	resp, err := statusHTTPClient.Do(req)
	if err != nil {
		return Status{State: "stopped", Info: &info, Error: err.Error()}
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{State: "stopped", Info: &info, Error: resp.Status}
	}
	return Status{State: "running", Info: &info}
}

// Stop terminates the helper only after its runtime file token health check succeeds, preventing
// a stale runtime file from signalling an unrelated PID.
func Stop(ctx context.Context) (Status, error) {
	return StopAt(ctx, "")
}

// StopAt stops the helper described by one explicit runtime file.
func StopAt(ctx context.Context, runtimeFile string) (Status, error) {
	runtimeFile = runtimeFileFor(runtimeFile)
	current := StatusNowAt(ctx, runtimeFile)
	if current.State != "running" || current.Info == nil {
		return current, nil
	}
	if err := terminateProcess(current.Info.PID); err != nil {
		return current, err
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if StatusNowAt(ctx, runtimeFile).State != "running" {
			// The helper removes its runtime file immediately after the HTTP server stops. Wait
			// briefly so callers never observe a healthy stop with an owner-only token file left
			// behind.
			fileDeadline := time.Now().Add(time.Second)
			for time.Now().Before(fileDeadline) {
				if _, err := os.Stat(runtimeFile); os.IsNotExist(err) {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			return Status{State: "stopped"}, nil
		}
		select {
		case <-ctx.Done():
			return Status{State: "running", Info: current.Info}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return Status{State: "running", Info: current.Info}, errors.New("desktop helper did not stop within 10s")
}

func runtimeFileFor(runtimeFile string) string {
	if value := strings.TrimSpace(runtimeFile); value != "" {
		return value
	}
	return config.C().DesktopRuntimeFile
}
