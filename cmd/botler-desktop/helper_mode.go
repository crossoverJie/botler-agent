package main

import (
	"context"
	"fmt"
	"os"
	ossignal "os/signal"
	"syscall"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktophelper"
	"github.com/crossoverJie/botler-agent/internal/paths"
	"github.com/crossoverJie/botler-agent/internal/service"
)

// runEmbeddedHelper turns this desktop executable into the bundled Botler backend helper. The
// standalone botler binary is not required for "Run backend in this app".
func runEmbeddedHelper() error {
	ctx, stop := ossignal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := paths.Validate(); err != nil {
		return err
	}
	release, err := desktophelper.Acquire()
	if err != nil {
		return err
	}
	defer release()

	cfg := config.C()
	service.Prepare(cfg)
	fmt.Printf("[desktop-helper] bundled backend starting (config: %s)\n", config.UserConfigDir())
	return service.RunPersistent(ctx, cfg, service.Options{
		ForceDesktopAPI:   true,
		RequireDesktopAPI: true,
		AllowNoChannel:    true,
		PrintModelBanner:  true,
	})
}
