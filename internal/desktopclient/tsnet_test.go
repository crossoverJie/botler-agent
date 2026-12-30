package desktopclient

import (
	"testing"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/key"
)

func TestStatusHasPeerMatchesHostnameAndMagicDNSName(t *testing.T) {
	status := &ipnstate.Status{
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{
			{}: {HostName: "botler-cj", DNSName: "botler-cj.tailnet.ts.net."},
		},
	}
	if !statusHasPeer(status, "botler-cj") {
		t.Fatal("short hostname did not match")
	}
	if !statusHasPeer(status, "BOTLER-CJ.") {
		t.Fatal("hostname match should ignore case and trailing dot")
	}
	if !statusHasPeer(status, "botler-cj.tailnet.ts.net") {
		t.Fatal("MagicDNS name did not match")
	}
	if statusHasPeer(status, "other-node") {
		t.Fatal("unrelated host matched")
	}
	if statusHasPeer(nil, "botler-cj") {
		t.Fatal("nil status must not match")
	}
}

func TestClientForEndpointRequiresConnectedNode(t *testing.T) {
	var nilConnector *RemoteConnector
	if _, err := nilConnector.ClientForEndpoint("botler-cj:8901"); err == nil {
		t.Fatal("nil connector must not build a client")
	}
	if _, err := (&RemoteConnector{}).ClientForEndpoint("botler-cj:8901"); err == nil {
		t.Fatal("connector without a node must not build a client")
	}
}
