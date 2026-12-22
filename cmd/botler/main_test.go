package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopapi"
	"github.com/crossoverJie/botler-agent/internal/desktophelper"
)

func TestHelperRunIsNeverOneShotMode(t *testing.T) {
	if isOneShotMode("desktop-helper", true) {
		t.Fatal("desktop-helper run must stay in persistent service mode")
	}
	if !isOneShotMode("hello", false) {
		t.Fatal("a positional non-helper message must stay one-shot")
	}
	if isOneShotMode("", false) {
		t.Fatal("no positional message must start persistent channels")
	}
}

func TestHelperStatusRedactsToken(t *testing.T) {
	value := helperStatusValue(desktophelper.Status{
		State: "running",
		Info:  &desktopapi.RuntimeInfo{URL: "http://127.0.0.1:1234", Token: "secret"},
	}, nil)
	status, _ := value["status"].(desktophelper.Status)
	if status.Info == nil || status.Info.Token != "" {
		t.Fatalf("helper status leaked token: %+v", value)
	}
}
