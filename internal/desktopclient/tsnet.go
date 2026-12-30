package desktopclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

var loginURLRe = regexp.MustCompile(`https://[^\s]+`)

// ConnectStage is one phase of bringing up the embedded Tailscale client.
type ConnectStage string

const (
	// StageStartingNode starts the embedded tsnet node and joins the tailnet.
	StageStartingNode ConnectStage = "starting-node"
	// StageWaitingForLogin waits for the user to finish interactive Tailscale login.
	StageWaitingForLogin ConnectStage = "waiting-login"
	// StageResolvingEndpoint waits until the server node is visible through MagicDNS.
	StageResolvingEndpoint ConnectStage = "resolving-endpoint"
)

// ConnectCallbacks reports progress while ConnectRemote starts the node.
type ConnectCallbacks struct {
	OnLoginURL func(string)
	OnStage    func(ConnectStage)
}

// PeerNotInTailnetError reports that the embedded node is up but MagicDNS cannot
// see the configured server node yet.
type PeerNotInTailnetError struct {
	Host string
}

func (e *PeerNotInTailnetError) Error() string {
	return fmt.Sprintf("Tailscale is connected, but node %q is not visible in this tailnet (check the server endpoint, that the server node is online, and that MagicDNS is enabled)", e.Host)
}

// RemoteConnector owns an embedded Tailscale client node and the HTTP clients that dial the
// configured backend through it.
type RemoteConnector struct {
	server *tsnet.Server
	client *Client
	once   sync.Once
}

// ConnectRemote authenticates an embedded tsnet node and returns a connector whose client dials
// the configured endpoint through that node. The endpoint must be a MagicDNS hostname and port;
// raw URLs and IPs are rejected.
func ConnectRemote(ctx context.Context, profile Profile, callbacks ConnectCallbacks) (*RemoteConnector, error) {
	host, _, err := parseRemoteEndpoint(profile.RemoteEndpoint)
	if err != nil {
		return nil, err
	}
	notifyStage(callbacks, StageStartingNode)
	server := &tsnet.Server{
		Dir:      ClientNodeStateDir(),
		Hostname: profile.TailscaleClient,
		UserLogf: func(format string, args ...any) {
			message := fmt.Sprintf(format, args...)
			if raw := loginURLRe.FindString(message); raw != "" {
				notifyStage(callbacks, StageWaitingForLogin)
				if callbacks.OnLoginURL != nil {
					callbacks.OnLoginURL(strings.TrimRight(raw, ".,)"))
				}
			}
		},
	}
	if _, err := server.Up(ctx); err != nil {
		_ = server.Close()
		return nil, err
	}
	connector := &RemoteConnector{server: server}
	notifyStage(callbacks, StageResolvingEndpoint)
	if err := waitForPeer(ctx, server, host, 5*time.Second); err != nil {
		connector.Close()
		return nil, err
	}
	client, err := connector.ClientForEndpoint(profile.RemoteEndpoint)
	if err != nil {
		connector.Close()
		return nil, err
	}
	connector.client = client
	return connector, nil
}

// ClientForEndpoint builds an HTTP client that dials endpoint through the
// already-running embedded node. It lets the desktop switch the server
// endpoint without starting a second tsnet node on the same state directory.
func (r *RemoteConnector) ClientForEndpoint(endpoint string) (*Client, error) {
	if r == nil || r.server == nil {
		return nil, errors.New("remote connector is not connected")
	}
	host, port, err := parseRemoteEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	dialEndpoint := net.JoinHostPort(host, strconv.Itoa(port))
	server := r.server
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return server.Dial(dialCtx, "tcp", dialEndpoint)
		},
		// A tailnet connection that silently went away can take a while to
		// notice; bound the wait for response headers (this starts after the
		// request body is fully written) and drop idle connections the relay
		// path may have forgotten.
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
	return NewClient("http://"+dialEndpoint, "", &http.Client{Transport: transport}), nil
}

// Client returns the connected backend client.
func (r *RemoteConnector) Client() *Client {
	if r == nil {
		return nil
	}
	return r.client
}

// Close stops the embedded node and its transport.
func (r *RemoteConnector) Close() {
	if r == nil {
		return
	}
	r.once.Do(func() {
		_ = r.server.Close()
	})
}

func parseRemoteEndpoint(endpoint string) (string, int, error) {
	if err := ValidateRemoteEndpoint(endpoint); err != nil {
		return "", 0, fmt.Errorf("invalid server endpoint %q: use a MagicDNS host:port or botler:// link", endpoint)
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(endpoint), "botler://"))
	host, port, err := splitHostPort(trimmed)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

func notifyStage(callbacks ConnectCallbacks, stage ConnectStage) {
	if callbacks.OnStage != nil {
		callbacks.OnStage(stage)
	}
}

// waitForPeer waits until MagicDNS in the node's current netmap can see host.
// Dialing before the peer appears makes tsnet fall back to the system resolver,
// which reports a misleading "no such host" error.
func waitForPeer(ctx context.Context, server *tsnet.Server, host string, timeout time.Duration) error {
	lc, err := server.LocalClient()
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		status, statusErr := lc.Status(ctx)
		if statusErr == nil {
			if statusHasPeer(status, host) {
				return nil
			}
		} else {
			lastErr = statusErr
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				return fmt.Errorf("could not read tailnet status: %w", lastErr)
			}
			return &PeerNotInTailnetError{Host: host}
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func statusHasPeer(status *ipnstate.Status, host string) bool {
	if status == nil {
		return false
	}
	want := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if want == "" {
		return false
	}
	for _, peer := range status.Peer {
		if peer == nil {
			continue
		}
		if strings.EqualFold(peer.HostName, want) {
			return true
		}
		dnsName := strings.ToLower(strings.TrimSuffix(peer.DNSName, "."))
		if dnsName == want || strings.HasPrefix(dnsName, want+".") {
			return true
		}
	}
	return false
}
