package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopapi"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
)

func TestConnectionTargetLabels(t *testing.T) {
	clientProfile := desktopclient.DefaultProfile()
	clientProfile.Role = desktopclient.RoleClient
	clientProfile.RemoteEndpoint = "botler://botler-cj:8901"
	if got := connectionTargetLabel(clientProfile); got != "botler-cj:8901" {
		t.Fatalf("client target = %q, want botler-cj:8901", got)
	}
	clientProfile.RemoteEndpoint = ""
	if got := connectionTargetLabel(clientProfile); got != "remote backend" {
		t.Fatalf("empty client target = %q, want remote backend", got)
	}
	localProfile := desktopclient.DefaultProfile()
	if got := connectionTargetLabel(localProfile); got != "local backend" {
		t.Fatalf("local target = %q, want local backend", got)
	}
}

func TestLocalTailscaleStatusText(t *testing.T) {
	cases := []struct {
		name string
		info desktopapi.RuntimeInfo
		want string
	}{
		{"disabled", desktopapi.RuntimeInfo{}, "Docker Tailscale is not enabled."},
		{"starting", desktopapi.RuntimeInfo{TSNetEnabled: true}, "Docker Tailscale starting…"},
		{"login", desktopapi.RuntimeInfo{TSNetEnabled: true, TSNetAuthURL: "https://login"}, "Docker Tailscale login required"},
		{"connected", desktopapi.RuntimeInfo{TSNetEnabled: true, TSNetIP: "100.64.0.2"}, "Docker Tailscale connected · 100.64.0.2"},
		{"error", desktopapi.RuntimeInfo{TSNetEnabled: true, TSNetLastError: "boom"}, "Docker Tailscale: boom"},
	}
	for _, c := range cases {
		if got := localTailscaleStatus(c.info); got != c.want {
			t.Errorf("%s: localTailscaleStatus = %q, want %q", c.name, got, c.want)
		}
	}
}
