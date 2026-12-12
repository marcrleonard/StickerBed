// Package app puts the core together and runs it: the database, the stored
// files, the services, the web server and the background jobs. The desktop
// app runs it with DesktopOptions; a site for many people runs it with web
// extensions, built once the core's services exist.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/auth"
	"github.com/marcrleonard/stickerbed/config"
	"github.com/marcrleonard/stickerbed/cutsettings"
	"github.com/marcrleonard/stickerbed/cutterusb"
	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/export"
	"github.com/marcrleonard/stickerbed/jobs"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/shares"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/storage"
	"github.com/marcrleonard/stickerbed/svgrender"
	"github.com/marcrleonard/stickerbed/update"
	"github.com/marcrleonard/stickerbed/users"
	"github.com/marcrleonard/stickerbed/web"
)

// jobWorkers is how many background jobs run at once.
const jobWorkers = 2

// Options say how to run the core.
type Options struct {
	Config config.Config
	// Files is where stored files go; nil opens the one Config names.
	Files storage.Files
	// Listener is the port to serve on; nil listens on Config.Addr.
	Listener net.Listener
	// Desktop runs the desktop app (web.DesktopDeps); nil for a site.
	Desktop *DesktopOptions
	// Extensions builds the web extensions once the core's services
	// exist. It may also register background jobs on App.Jobs.
	Extensions func(a *App) ([]web.Extension, error)
	// Ready runs once the site is answering.
	Ready func()
}

// DesktopOptions are what the desktop app adds.
type DesktopOptions struct {
	// LocalHandle is the handle of the app's one account.
	LocalHandle string
	// Quit stops the app.
	Quit func()
	// Cutter talks to a Silhouette over USB for pages without WebUSB.
	Cutter *cutterusb.Bridge
	// SaveFile and OpenFile are the app window's Save dialog and "open
	// with the default app"; PrintDir is where print PDFs go.
	SaveFile func(name string, data []byte) error
	OpenFile func(path string) error
	PrintDir string
	// Updates says when a newer release is out; nil turns the check off.
	Updates *update.Checker
	// InstallUpdate installs the newer release and restarts the app.
	InstallUpdate func(ctx context.Context) error
}

// App is the running core's parts, for extensions.
type App struct {
	Config      config.Config
	DB          *pgxpool.Pool
	Files       storage.Files
	Users       *users.Store
	Sessions    *auth.Sessions
	Designs     *designs.Service
	DesignStore *designs.Store
	Sheets      *sheets.Store
	Exports     *export.Service
	CutSettings *cutsettings.Store
	Shares      *shares.Store
	Jobs        *jobs.Runner
}

// Run runs the core until ctx ends.
func Run(ctx context.Context, opts Options) error {
	cfg := opts.Config
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if cfg.AutoMigrate {
		m, err := database.NewMigrator(pool)
		if err != nil {
			return err
		}
		if err := m.Up(ctx); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}

	files := opts.Files
	if files == nil {
		if files, err = storage.Open(cfg); err != nil {
			return err
		}
	}
	processing.SetWorkers(cfg.ImageWorkers)
	// Compile the SVG renderer now rather than on the first sheet.
	go func() {
		if err := svgrender.Warm(); err != nil {
			slog.Error("svg renderer", "err", err)
		}
	}()

	a := &App{
		Config:      cfg,
		DB:          pool,
		Files:       files,
		Users:       users.NewStore(pool),
		Sessions:    auth.NewSessions(pool, cfg.SecureCookies()),
		DesignStore: designs.NewStore(pool),
		Sheets:      sheets.NewStore(pool),
		CutSettings: cutsettings.NewStore(pool),
		Shares:      shares.NewStore(pool, files),
		Jobs:        jobs.NewRunner(pool, jobWorkers),
	}
	a.Designs = designs.NewService(pool, a.DesignStore, files)
	a.Exports = export.NewService(pool, a.Sheets, a.Designs, a.DesignStore, files)
	a.Designs.RegisterJobs(a.Jobs)
	a.Exports.RegisterJobs(a.Jobs)
	a.Jobs.Every("shares.expire", time.Hour, a.Shares.DeleteExpired)

	deps := web.Deps{
		Config:      cfg,
		DB:          pool,
		Users:       a.Users,
		Sessions:    a.Sessions,
		Designs:     a.Designs,
		DesignStore: a.DesignStore,
		Sheets:      a.Sheets,
		Exports:     a.Exports,
		CutSettings: a.CutSettings,
		Shares:      a.Shares,
	}
	if d := opts.Desktop; d != nil {
		u, err := a.Users.DevSignIn(ctx, d.LocalHandle)
		if err != nil {
			return fmt.Errorf("the desktop app's account: %w", err)
		}
		deps.Desktop = web.DesktopDeps{
			LocalUserID: u.ID, Quit: d.Quit,
			Cutter: d.Cutter, SaveFile: d.SaveFile, OpenFile: d.OpenFile, PrintDir: d.PrintDir,
			Updates: d.Updates, InstallUpdate: d.InstallUpdate,
		}
	}
	if opts.Extensions != nil {
		if deps.Extensions, err = opts.Extensions(a); err != nil {
			return err
		}
	}
	srv, err := web.New(deps)
	if err != nil {
		return err
	}

	jobsDone := make(chan struct{})
	go func() {
		a.Jobs.Run(ctx)
		close(jobsDone)
	}()
	startProfiler()

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	names := make([]string, 0, len(deps.Extensions))
	for _, e := range deps.Extensions {
		names = append(names, e.Name)
	}
	slog.Info("listening", "addr", cfg.Addr, "base_url", cfg.BaseURL, "env", cfg.Env, "extensions", names)

	errc := make(chan error, 1)
	if opts.Listener != nil {
		go func() { errc <- httpServer.Serve(opts.Listener) }()
	} else {
		go func() { errc <- httpServer.ListenAndServe() }()
	}
	if opts.Ready != nil {
		opts.Ready()
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// ctx is already canceled, so workers stop after their current job.
	select {
	case <-jobsDone:
	case <-shutdownCtx.Done():
		slog.Warn("background jobs still running at shutdown")
	}
	return nil
}

// startProfiler serves Go's CPU and memory profiles on PPROF_ADDR (for
// example "127.0.0.1:6060") when that is set. It is off by default and has
// no sign-in, so only ever bind it to an address the public can't reach.
func startProfiler() {
	addr := os.Getenv("PPROF_ADDR")
	if addr == "" {
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	go func() {
		slog.Info("profiler listening", "addr", addr)
		if err := http.ListenAndServe(addr, mux); err != nil {
			slog.Error("profiler", "err", err)
		}
	}()
}
