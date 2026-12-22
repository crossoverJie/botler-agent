package desktopapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tsnet"
)

var tsnetURLRe = regexp.MustCompile(`https://[^\s]+`)

func (r *Running) startTSNet(ctx context.Context, cfg *config.Config, handler http.Handler) {
	owner := strings.TrimSpace(cfg.DesktopTSNetOwner)
	if owner == "" {
		r.updateInfo(func(info *RuntimeInfo) {
			info.TSNetLastError = "DESKTOP_TSNET_OWNER is required when tsnet is enabled"
		})
		fmt.Fprintln(os.Stderr, "[desktop-tsnet] disabled: DESKTOP_TSNET_OWNER is required")
		return
	}
	server := &tsnet.Server{
		Dir:      cfg.DesktopTSNetStateDir,
		Hostname: cfg.DesktopTSNetHostname,
		AuthKey:  cfg.DesktopTSNetAuthKey,
		UserLogf: func(format string, args ...any) {
			message := fmt.Sprintf(format, args...)
			fmt.Fprintln(os.Stderr, "[desktop-tsnet] "+message)
			if url := tsnetURLRe.FindString(message); url != "" {
				r.updateInfo(func(info *RuntimeInfo) {
					info.TSNetAuthURL = strings.TrimRight(url, ".,)")
				})
			}
		},
	}
	r.runTSNet(ctx, cfg, handler, tsnetAdapter{server: server})
}

type tsnetBackend interface {
	Up(context.Context) ([]netip.Addr, error)
	LocalClient() (tailnetWhoIser, error)
	Listen(network, addr string) (net.Listener, error)
	Close() error
}

type tsnetAdapter struct {
	server *tsnet.Server
}

func (a tsnetAdapter) Up(ctx context.Context) ([]netip.Addr, error) {
	status, err := a.server.Up(ctx)
	if err != nil {
		return nil, err
	}
	return status.TailscaleIPs, nil
}

func (a tsnetAdapter) LocalClient() (tailnetWhoIser, error) {
	client, err := a.server.LocalClient()
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (a tsnetAdapter) Listen(network, addr string) (net.Listener, error) {
	return a.server.Listen(network, addr)
}

func (a tsnetAdapter) Close() error {
	return a.server.Close()
}

func (r *Running) runTSNet(ctx context.Context, cfg *config.Config, handler http.Handler, server tsnetBackend) {
	owner := strings.TrimSpace(cfg.DesktopTSNetOwner)
	ips, err := server.Up(ctx)
	if err != nil {
		if ctx.Err() == nil {
			r.updateInfo(func(info *RuntimeInfo) { info.TSNetLastError = err.Error() })
			fmt.Fprintf(os.Stderr, "[desktop-tsnet] connect failed: %v\n", err)
		}
		_ = server.Close()
		return
	}
	client, err := server.LocalClient()
	if err != nil {
		r.updateInfo(func(info *RuntimeInfo) { info.TSNetLastError = err.Error() })
		_ = server.Close()
		return
	}
	listener, err := server.Listen("tcp", fmt.Sprintf(":%d", cfg.DesktopTSNetPort))
	if err != nil {
		r.updateInfo(func(info *RuntimeInfo) { info.TSNetLastError = err.Error() })
		_ = server.Close()
		return
	}
	r.updateInfo(func(info *RuntimeInfo) {
		info.TSNetLastError = ""
		info.TSNetAuthURL = ""
		if len(ips) > 0 {
			info.TSNetIP = ips[0].String()
		}
	})
	remoteServer := &http.Server{
		Handler:           ownerOnlyHandler(handler, client, owner),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		err := remoteServer.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
			r.updateInfo(func(info *RuntimeInfo) { info.TSNetLastError = err.Error() })
			fmt.Fprintf(os.Stderr, "[desktop-tsnet] serve error: %v\n", err)
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = remoteServer.Shutdown(shutdownCtx)
	cancel()
	_ = server.Close()
}

// ownerOnlyHandler admits only tailnet peers whose Tailscale profile login matches the configured
// owner. Tagged devices without a user profile are rejected.
type tailnetWhoIser interface {
	WhoIs(context.Context, string) (*apitype.WhoIsResponse, error)
}

func ownerOnlyHandler(next http.Handler, client tailnetWhoIser, owner string) http.Handler {
	owner = strings.TrimSpace(owner)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, err := client.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who == nil || who.UserProfile == nil ||
			!strings.EqualFold(strings.TrimSpace(who.UserProfile.LoginName), owner) {
			writeError(w, http.StatusForbidden, "tailnet owner identity required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
