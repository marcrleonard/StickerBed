package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/marcrleonard/stickerbed/app"
	"github.com/marcrleonard/stickerbed/config"
	"github.com/marcrleonard/stickerbed/cutterusb"
	"github.com/marcrleonard/stickerbed/desktop"
	"github.com/marcrleonard/stickerbed/update"
	"github.com/marcrleonard/stickerbed/users"
)

// runDesktop runs Stickerbed as an app for one person on this computer,
// in the default browser: everything lives in the app's data folder (see
// desktop.DataPaths), the site listens on the loopback address only, and
// the browser opens on it. Opening it again while it runs only opens the
// browser. The Mac app runs the same thing in a window of its own
// (`stickerbed app`, app.go).
func runDesktop(args []string) error {
	flags := flag.NewFlagSet("desktop", flag.ContinueOnError)
	noBrowser := flags.Bool("no-browser", false, "don't open the browser")
	if err := flags.Parse(args); err != nil {
		return err
	}
	d, running, err := startDesktop()
	if errors.Is(err, desktop.ErrRunning) {
		slog.Info("already running; opening it", "url", running.URL)
		if *noBrowser {
			fmt.Println(running.URL)
			return nil
		}
		return desktop.OpenBrowser(running.URL)
	}
	if err != nil {
		return err
	}
	defer d.close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	opts := d.opts
	desk := *opts.Desktop
	desk.Quit = stop
	opts.Desktop = &desk
	opts.Ready = func() {
		d.ready()
		if *noBrowser {
			fmt.Println(d.baseURL)
			return
		}
		if err := desktop.OpenBrowser(d.baseURL); err != nil {
			slog.Error("open the browser", "err", err)
		}
	}
	return app.Run(ctx, opts)
}

// desktopRun is a desktop app that has its data folder, its database and
// its port, ready to serve.
type desktopRun struct {
	paths   desktop.Paths
	baseURL string
	opts    app.Options // without Desktop.Quit and Ready, which callers add
	closers []func()
}

// close stops the database and lets go of the data folder.
func (d *desktopRun) close() {
	for i := len(d.closers) - 1; i >= 0; i-- {
		d.closers[i]()
	}
}

// ready records the app's address once it answers, for a second launch.
func (d *desktopRun) ready() {
	if err := desktop.WriteRunning(d.paths.State, desktop.Running{URL: d.baseURL, PID: os.Getpid()}); err != nil {
		slog.Error("record the app's address", "err", err)
	}
}

// startDesktop does everything the desktop app needs before it serves:
// logging to its data folder, taking the folder's lock, starting Postgres
// and opening its port. When another copy has the folder, it returns
// desktop.ErrRunning with that copy's address.
func startDesktop() (*desktopRun, desktop.Running, error) {
	paths, err := desktop.DataPaths()
	if err != nil {
		return nil, desktop.Running{}, err
	}
	if err := os.MkdirAll(paths.Root, 0o700); err != nil {
		return nil, desktop.Running{}, err
	}
	d := &desktopRun{paths: paths}
	ok := false
	defer func() {
		if !ok {
			d.close()
		}
	}()

	// Opened from the Finder, stderr goes nowhere, so log to a file too.
	logFile, err := os.OpenFile(filepath.Join(paths.Root, "stickerbed.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, desktop.Running{}, err
	}
	d.closers = append(d.closers, func() { logFile.Close() })
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, logFile), nil)))

	release, err := desktop.Lock(paths.Lock)
	if errors.Is(err, desktop.ErrRunning) {
		r, rerr := desktop.ReadRunning(paths.State)
		if rerr != nil {
			return nil, r, fmt.Errorf("Stickerbed is already running, but its address couldn't be read: %w", rerr)
		}
		return nil, r, err
	}
	if err != nil {
		return nil, desktop.Running{}, err
	}
	d.closers = append(d.closers, release, func() { os.Remove(paths.State) })

	listener, err := desktop.Listen(desktop.LastPort(paths.State))
	if err != nil {
		return nil, desktop.Running{}, err
	}
	// "localhost" rather than 127.0.0.1: browsers treat both as secure (the
	// Silhouette cutter needs that), but passkey settings refuse an IP.
	d.baseURL = fmt.Sprintf("http://localhost:%d", listener.Addr().(*net.TCPAddr).Port)
	d.closers = append(d.closers, func() { listener.Close() })

	db, err := desktop.StartDatabase(paths.Postgres, bundledDir("postgres"))
	if err != nil {
		return nil, desktop.Running{}, err
	}
	d.closers = append(d.closers, func() {
		if err := db.Stop(); err != nil {
			slog.Error("stop the database", "err", err)
		}
	})

	cfg, err := config.ForDesktop(d.baseURL, db.URL, paths.Files, desktopImageWorkers())
	if err != nil {
		return nil, desktop.Running{}, err
	}
	handle, err := localHandle(filepath.Join(paths.Root, "handle"))
	if err != nil {
		return nil, desktop.Running{}, err
	}
	d.opts = app.Options{
		Config:   cfg,
		Listener: listener,
		Desktop: &app.DesktopOptions{
			LocalHandle: handle,
			Cutter:      desktopCutter(),
			OpenFile:    desktop.OpenFile,
			PrintDir:    filepath.Join(paths.Root, "prints"),
			Updates:     updateChecker(),
		},
	}
	slog.Info("desktop app starting", "version", version, "data", paths.Root, "url", d.baseURL, "handle", handle, "usb", d.opts.Desktop.Cutter != nil)
	ok = true
	return d, desktop.Running{}, nil
}

// version is the release this program was built from, set at build time
// with -ldflags "-X main.version=v0.3.0" (deploy/macos/build-app.sh and
// the release commands in the README do). Builds without it never check
// for updates.
var version = "dev"

// updateChecker asks GitHub once a day whether a newer release is out,
// unless STICKERBED_NO_UPDATE_CHECK=1.
func updateChecker() *update.Checker {
	if os.Getenv("STICKERBED_NO_UPDATE_CHECK") == "1" {
		return nil
	}
	c := update.New(version)
	if url := os.Getenv("STICKERBED_UPDATE_URL"); url != "" { // for trying it against a test server
		c.URL = url
	}
	return c
}

// desktopCutter is how the app reaches a Silhouette for pages without
// WebUSB: over libusb when this build has it, or a pretend cutter when
// STICKERBED_FAKE_CUTTER=1 (for trying the cutting pages without one).
func desktopCutter() *cutterusb.Bridge {
	if os.Getenv("STICKERBED_FAKE_CUTTER") == "1" {
		slog.Warn("using a pretend cutter: nothing will be cut")
		return cutterusb.NewBridge(cutterusb.NewFake().Opener())
	}
	if cutterusb.Available {
		return cutterusb.NewBridge(cutterusb.Open)
	}
	return nil
}

// bundledDir is a folder of the Mac app's Resources (Contents/Resources/
// name beside Contents/MacOS), or "" when not running from an app bundle.
func bundledDir(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	dir := filepath.Join(filepath.Dir(exe), "..", "Resources", name)
	if _, err := os.Stat(dir); err != nil {
		return ""
	}
	return filepath.Clean(dir)
}

// insideAppBundle reports whether the program runs from a Mac app's
// Contents/MacOS folder.
func insideAppBundle() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return false
	}
	return strings.HasSuffix(filepath.Dir(exe), ".app/Contents/MacOS")
}

// localHandle is the handle of the desktop app's account. It is chosen
// once, from the computer's user name, and kept in the data folder, so
// the account stays the same if that name changes.
func localHandle(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if h := strings.TrimSpace(string(b)); users.ValidHandle(h) {
			return h, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	h := "maker"
	if u, err := user.Current(); err == nil {
		if c := users.NormalizeHandle(u.Username); users.ValidHandle(c) {
			h = c
		}
	}
	return h, os.WriteFile(path, []byte(h+"\n"), 0o600)
}

// desktopImageWorkers runs more image work at once than the website's one
// shared CPU can: half the cores, up to four.
func desktopImageWorkers() int {
	n := runtime.NumCPU() / 2
	if v, err := strconv.Atoi(os.Getenv("IMAGE_WORKERS")); err == nil {
		n = v
	}
	return max(1, min(n, 4))
}
