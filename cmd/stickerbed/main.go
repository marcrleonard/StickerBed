// Command stickerbed is the Stickerbed desktop app.
//
//	stickerbed app                    run in its own window (app.go, tag wails; the default in the Mac app)
//	stickerbed desktop [--no-browser] run in the browser (desktop.go)
//	stickerbed tools-check            check the image tools the app would use (tools.go)
//	stickerbed tools-env              print the environment the image tools run with (tools.go)
//	stickerbed svg-png <in> <out>     draw an SVG with the built-in renderer (tools.go)
//	stickerbed migrate up|down|status run the database migrations (DATABASE_URL)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/marcrleonard/stickerbed/config"
	"github.com/marcrleonard/stickerbed/database"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	// Opened from the Finder, the Mac app gets no command (older macOS adds
	// a -psn_ argument), so it runs its window; elsewhere it opens in the
	// browser.
	if len(args) == 0 || strings.HasPrefix(args[0], "-psn_") {
		if appBuilt && insideAppBundle() {
			args = []string{"app"}
		} else {
			args = []string{"desktop"}
		}
	}
	switch args[0] {
	case "app":
		return runApp(args[1:])
	case "desktop":
		return runDesktop(args[1:])
	case "tools-check":
		return toolsCheck()
	case "tools-env":
		return toolsEnv()
	case "svg-png":
		return svgPNG(args[1:])
	case "migrate":
		sub := "up"
		if len(args) > 1 {
			sub = args[1]
		}
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return database.Migrate(ctx, cfg.DatabaseURL, sub, os.Stdout)
	default:
		return fmt.Errorf("unknown command %q (want app, desktop, tools-check, tools-env, svg-png or migrate)", args[0])
	}
}
