package desktophelper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopapi"
)

func TestMain(m *testing.M) {
	if len(os.Args) >= 3 && os.Args[1] == "desktop-helper" && os.Args[2] == "run" {
		runtimeFile := os.Getenv("HELPER_RUNTIME_FILE")
		running, err := desktopapi.Start(context.Background(), &config.Config{
			DesktopAPIHost:     "127.0.0.1",
			DesktopAPIPort:     0,
			DesktopRuntimeFile: runtimeFile,
			Provider:           "helper",
			Model:              "test",
		})
		if err != nil {
			os.Exit(1)
		}
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		<-signals
		running.Close()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestAcquireIsSingleInstance(t *testing.T) {
	t.Setenv("BOTLER_CONFIG_DIR", t.TempDir())
	release, err := Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Acquire(); err == nil {
		second()
		release()
		t.Fatal("second helper lock must be rejected")
	}
	release()
	again, err := Acquire()
	if err != nil {
		t.Fatalf("lock was not released: %v", err)
	}
	again()
}

func TestStatusAndStopWhenStopped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BOTLER_CONFIG_DIR", dir)
	config.Set(&config.Config{DesktopRuntimeFile: filepath.Join(dir, "desktop-runtime.json")})
	if status := StatusNow(context.Background()); status.State != "stopped" {
		t.Fatalf("status = %+v, want stopped", status)
	}
	status, err := Stop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "stopped" {
		t.Fatalf("stop status = %+v", status)
	}
	// A malformed runtime file is reported as stopped, never as a PID to signal.
	if err := os.WriteFile(config.C().DesktopRuntimeFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status := StatusNow(context.Background()); status.State != "stopped" || status.Error == "" {
		t.Fatalf("malformed runtime status = %+v", status)
	}
	if err := terminateProcess(0); err != nil {
		t.Fatalf("terminateProcess(0) = %v", err)
	}
}

func TestDetachedHelperLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BOTLER_CONFIG_DIR", dir)
	runtimeFile := filepath.Join(dir, "desktop-runtime.json")
	old := config.C()
	config.Set(&config.Config{DesktopRuntimeFile: filepath.Join(dir, "wrong-runtime.json")})
	t.Cleanup(func() { config.Set(old) })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	env := append(os.Environ(), "HELPER_RUNTIME_FILE="+runtimeFile)
	status, err := Start(ctx, StartOptions{
		Env:         env,
		RuntimeFile: runtimeFile,
		Wait:        5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "running" || status.Info == nil || status.Info.PID <= 0 {
		t.Fatalf("start status = %+v", status)
	}
	if again, err := Start(ctx, StartOptions{Binary: os.Args[0], Env: env, RuntimeFile: runtimeFile}); err != nil ||
		again.State != "running" || again.Info.PID != status.Info.PID {
		t.Fatalf("idempotent start = %+v, err = %v", again, err)
	}
	stopped, err := StopAt(ctx, runtimeFile)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != "stopped" {
		t.Fatalf("stop status = %+v", stopped)
	}
	if _, err := os.Stat(runtimeFile); !os.IsNotExist(err) {
		t.Fatalf("runtime file still exists after stop: %v", err)
	}
}

func TestStartFailureAndStaleStop(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BOTLER_CONFIG_DIR", dir)
	runtimeFile := filepath.Join(dir, "desktop-runtime.json")
	old := config.C()
	config.Set(&config.Config{DesktopRuntimeFile: runtimeFile})
	t.Cleanup(func() { config.Set(old) })

	if _, err := Start(context.Background(), StartOptions{
		Binary: filepath.Join(dir, "missing-botler"),
		Wait:   100 * time.Millisecond,
	}); err == nil {
		t.Fatal("missing helper binary must fail")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	raw, _ := json.Marshal(desktopapi.RuntimeInfo{
		Version: 1,
		URL:     server.URL,
		Port:    1,
		Token:   "token",
		PID:     1 << 30,
	})
	if err := os.WriteFile(runtimeFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Stop(context.Background()); err == nil {
		t.Fatal("stopping an impossible PID must report the signal error")
	}
}

func TestStartCleansUpUnhealthyChild(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BOTLER_CONFIG_DIR", dir)
	old := config.C()
	config.Set(&config.Config{DesktopRuntimeFile: filepath.Join(dir, "desktop-runtime.json")})
	t.Cleanup(func() { config.Set(old) })
	script := filepath.Join(dir, "fake-helper")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(context.Background(), StartOptions{
		Binary: script,
		Wait:   80 * time.Millisecond,
	}); err == nil {
		t.Fatal("unhealthy helper must time out")
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if _, err := Start(ctx, StartOptions{Binary: script, Wait: 5 * time.Second}); err == nil {
		t.Fatal("cancelled startup must fail")
	}
}

func TestStartReportsFastChildExit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BOTLER_CONFIG_DIR", dir)
	old := config.C()
	config.Set(&config.Config{DesktopRuntimeFile: filepath.Join(dir, "desktop-runtime.json")})
	t.Cleanup(func() { config.Set(old) })
	script := filepath.Join(dir, "exit-helper")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Start(context.Background(), StartOptions{Binary: script, Wait: 10 * time.Second})
	if err == nil {
		t.Fatal("quickly exiting helper must fail")
	}
	if !strings.Contains(err.Error(), "exited before becoming healthy") {
		t.Fatalf("error = %v", err)
	}
}
