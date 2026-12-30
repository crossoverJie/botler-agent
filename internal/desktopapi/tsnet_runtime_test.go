package desktopapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

type fakeTSNetBackend struct {
	ips       []netip.Addr
	upErr     error
	localErr  error
	listenErr error
	who       tailnetWhoIser
	listener  net.Listener
	closed    chan struct{}
}

func (f *fakeTSNetBackend) Up(context.Context) ([]netip.Addr, error) {
	return f.ips, f.upErr
}

func (f *fakeTSNetBackend) LocalClient() (tailnetWhoIser, error) {
	return f.who, f.localErr
}

func (f *fakeTSNetBackend) Listen(string, string) (net.Listener, error) {
	if f.listenErr != nil {
		return nil, f.listenErr
	}
	return f.listener, nil
}

func (f *fakeTSNetBackend) Close() error {
	if f.closed != nil {
		close(f.closed)
	}
	return nil
}

func newRuntimeForTSNet(t *testing.T) *Running {
	t.Helper()
	return &Running{
		runtimeFile: filepath.Join(t.TempDir(), "runtime.json"),
		Info: RuntimeInfo{
			Version: 1,
			URL:     "http://127.0.0.1:1",
			Port:    1,
			Token:   "token",
		},
	}
}

func TestRunTSNetServesOwnerOnlyHTTPAndCloses(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeTSNetBackend{
		ips:      []netip.Addr{netip.MustParseAddr("100.64.0.10")},
		listener: listener,
		closed:   make(chan struct{}),
		who: whoisFunc(func(context.Context, string) (*apitype.WhoIsResponse, error) {
			return &apitype.WhoIsResponse{UserProfile: &tailcfg.UserProfile{LoginName: "owner@example.com"}}, nil
		}),
	}
	running := newRuntimeForTSNet(t)
	cfg := &config.Config{DesktopTSNetOwner: "owner@example.com", DesktopTSNetPort: 8901}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		running.runTSNet(ctx, cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}), backend)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		info, err := ReadRuntimeInfo(running.runtimeFile)
		if err == nil && info.TSNetIP == "100.64.0.10" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tsnet listener did not publish its runtime state")
		}
		time.Sleep(10 * time.Millisecond)
	}
	httpClient := &http.Client{Transport: &http.Transport{Proxy: nil}}
	response, err := httpClient.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("tsnet handler status = %d", response.StatusCode)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tsnet server did not stop")
	}
	select {
	case <-backend.closed:
	default:
		t.Fatal("tsnet backend was not closed")
	}
}

func TestRunTSNetFailuresRecordError(t *testing.T) {
	cases := []struct {
		name    string
		backend *fakeTSNetBackend
	}{
		{"up", &fakeTSNetBackend{upErr: errors.New("up failed"), closed: make(chan struct{})}},
		{"client", &fakeTSNetBackend{localErr: errors.New("client failed"), closed: make(chan struct{})}},
		{"listen", &fakeTSNetBackend{listenErr: errors.New("listen failed"), closed: make(chan struct{})}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			running := newRuntimeForTSNet(t)
			running.runTSNet(context.Background(), &config.Config{DesktopTSNetOwner: "owner@example.com"}, http.NotFoundHandler(), tc.backend)
			info, err := ReadRuntimeInfo(running.runtimeFile)
			if err != nil {
				t.Fatal(err)
			}
			if info.TSNetLastError == "" {
				t.Fatalf("no error recorded in runtime info: %+v", info)
			}
			select {
			case <-tc.backend.closed:
			default:
				t.Fatal("failed backend was not closed")
			}
		})
	}
}

func TestStartTSNetRequiresOwner(t *testing.T) {
	running := newRuntimeForTSNet(t)
	running.startTSNet(context.Background(), &config.Config{}, http.NotFoundHandler())
	info, err := ReadRuntimeInfo(running.runtimeFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.TSNetLastError == "" {
		t.Fatal("missing owner must be recorded")
	}
}
