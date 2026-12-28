package desktopclient

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"tailscale.com/tsnet"
)

var loginURLRe = regexp.MustCompile(`https://[^\s]+`)

// RemoteConnector owns an embedded Tailscale client node and the HTTP client that dials the
// configured backend through it.
type RemoteConnector struct {
	server *tsnet.Server
	client *Client
	once   sync.Once
}

// ConnectRemote authenticates an embedded tsnet node and returns a client whose transport uses
// that node. The endpoint must be a MagicDNS hostname and port; raw URLs and IPs are rejected.
func ConnectRemote(ctx context.Context, profile Profile, onLoginURL func(string)) (*RemoteConnector, error) {
	if err := ValidateRemoteEndpoint(profile.RemoteEndpoint); err != nil {
		return nil, fmt.Errorf("invalid server endpoint %q: use a MagicDNS host:port or botler:// link", profile.RemoteEndpoint)
	}
	endpoint := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(profile.RemoteEndpoint), "botler://"))
	host, port, err := splitHostPort(endpoint)
	if err != nil {
		return nil, err
	}
	server := &tsnet.Server{
		Dir:      ClientNodeStateDir(),
		Hostname: profile.TailscaleClient,
		UserLogf: func(format string, args ...any) {
			message := fmt.Sprintf(format, args...)
			if onLoginURL != nil {
				if raw := loginURLRe.FindString(message); raw != "" {
					onLoginURL(strings.TrimRight(raw, ".,)"))
				}
			}
		},
	}
	if _, err := server.Up(ctx); err != nil {
		_ = server.Close()
		return nil, err
	}
	dialEndpoint := net.JoinHostPort(host, fmt.Sprintf("%d", port))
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
	return &RemoteConnector{
		server: server,
		client: NewClient("http://"+dialEndpoint, "", &http.Client{Transport: transport}),
	}, nil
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
