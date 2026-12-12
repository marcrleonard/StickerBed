//go:build wails

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	core "github.com/marcrleonard/stickerbed/app"
	"github.com/marcrleonard/stickerbed/desktop"
)

// appBuilt reports whether this build has the app window (build tag
// "wails").
const appBuilt = true

// runApp runs the desktop app in a window of its own (Wails, with the
// system's web view: WKWebView on a Mac), instead of the browser. The
// window loads the same local site. Two things the web view can't do,
// the site does for it: talk to the cutter over USB (the page sends the
// bytes to the app, cutterusb) and save downloads (the app's Save dialog,
// web.DesktopDeps.SaveFile). Printing goes through a PDF in Preview.
func runApp(args []string) error {
	d, _, err := startDesktop()
	if errors.Is(err, desktop.ErrRunning) {
		// macOS brings the running copy forward by itself; this only
		// happens when the program is started some other way.
		slog.Info("already running")
		return nil
	}
	if err != nil {
		desktop.Alert("Stickerbed couldn't start", err.Error())
		return err
	}
	defer d.close()

	app := application.New(application.Options{
		Name:        "Stickerbed",
		Description: "Print and cut sticker sheets",
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Stickerbed",
		Width:     1320,
		Height:    880,
		MinWidth:  640,
		MinHeight: 480,
		// The site answers once the server below starts; until then the
		// request waits in the port's queue.
		URL: d.baseURL + "/desktop/window",
	})
	app.Menu.Set(appMenu(app, window, d))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := d.opts
	desk := *opts.Desktop
	desk.Quit = app.Quit
	desk.SaveFile = func(name string, data []byte) error { return saveWithDialog(app, window, name, data) }
	opts.Desktop = &desk
	opts.Ready = d.ready

	var serveErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if serveErr = core.Run(ctx, opts); serveErr != nil {
			slog.Error("the site stopped", "err", serveErr)
			app.Dialog.Error().SetTitle("Stickerbed stopped").SetMessage(serveErr.Error()).Show()
			app.Quit()
		}
	}()

	runErr := app.Run()
	cancel() // the window is gone: stop the site, then the database
	wg.Wait()
	if runErr != nil {
		return runErr
	}
	return serveErr
}

// appMenu is the Mac menu bar: Stickerbed (About, Settings, Hide, Quit),
// File (new sheet, add a sticker, the data folder), Edit (so copy and paste work
// in the page), View (the sidebar's sections and reloading) and Window.
func appMenu(app *application.App, window *application.WebviewWindow, d *desktopRun) *application.Menu {
	open := func(path string) func(*application.Context) {
		return func(*application.Context) { window.SetURL(d.baseURL + path) }
	}
	menu := app.Menu.New()

	appSub := menu.AddSubmenu("Stickerbed")
	appSub.AddRole(application.About)
	if d.opts.Desktop.Updates.Enabled() {
		appSub.Add("Check for Updates…").OnClick(func(*application.Context) { checkForUpdates(app, d) })
	}
	appSub.AddSeparator()
	appSub.Add("Settings…").SetAccelerator("CmdOrCtrl+,").OnClick(open("/settings"))
	appSub.AddSeparator()
	appSub.AddRole(application.Hide)
	appSub.AddRole(application.HideOthers)
	appSub.AddRole(application.ShowAll)
	appSub.AddSeparator()
	appSub.AddRole(application.Quit)

	file := menu.AddSubmenu("File")
	file.Add("New Sheet").SetAccelerator("CmdOrCtrl+N").OnClick(func(*application.Context) {
		// A sheet is made by a POST, so the page sends its own form.
		window.ExecJS(`(document.getElementById("new-sheet-form") || {submit() { location.href = "/sheets" }}).submit()`)
	})
	file.Add("Add Sticker…").SetAccelerator("CmdOrCtrl+U").OnClick(open("/upload"))
	file.AddSeparator()
	file.Add("Print a Test Sheet").OnClick(open("/cut/test"))
	file.AddSeparator()
	file.Add("Open in Browser").OnClick(func(*application.Context) {
		if err := desktop.OpenBrowser(d.baseURL); err != nil {
			slog.Error("open the browser", "err", err)
		}
	})
	file.Add("Show Data Folder").OnClick(func(*application.Context) {
		if err := desktop.OpenFile(d.paths.Root); err != nil {
			slog.Error("show the data folder", "err", err)
		}
	})
	file.Add("Show Print PDFs").OnClick(func(*application.Context) {
		dir := filepath.Join(d.paths.Root, "prints")
		_ = os.MkdirAll(dir, 0o700)
		if err := desktop.OpenFile(dir); err != nil {
			slog.Error("show the print PDFs", "err", err)
		}
	})
	file.AddSeparator()
	file.AddRole(application.CloseWindow)

	menu.AddRole(application.EditMenu)

	view := menu.AddSubmenu("View")
	view.Add("Stickers").SetAccelerator("CmdOrCtrl+1").OnClick(open("/designs"))
	view.Add("Sheets").SetAccelerator("CmdOrCtrl+2").OnClick(open("/sheets"))
	view.Add("Test Sheets").SetAccelerator("CmdOrCtrl+3").OnClick(open("/test-sheet"))
	view.AddSeparator()
	view.Add("Find").SetAccelerator("CmdOrCtrl+F").OnClick(func(*application.Context) {
		window.ExecJS(`(() => { const s = document.getElementById("app-search"); if (s) { s.focus(); s.select(); } })()`)
	})
	view.Add("Reload").SetAccelerator("CmdOrCtrl+R").OnClick(func(*application.Context) { window.Reload() })
	view.AddSeparator()
	view.AddRole(application.ZoomIn)
	view.AddRole(application.ZoomOut)
	view.AddRole(application.ResetZoom)
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)

	menu.AddRole(application.WindowMenu)
	return menu
}

// checkForUpdates asks GitHub now and says what it found. A newer release
// opens its page in the browser, where the app is downloaded as before.
func checkForUpdates(app *application.App, d *desktopRun) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		rel, err := d.opts.Desktop.Updates.Newer(ctx, true)
		switch {
		case err != nil:
			app.Dialog.Warning().SetTitle("Couldn't check for updates").SetMessage(err.Error()).Show()
		case rel == nil:
			app.Dialog.Info().SetTitle("Stickerbed is up to date").SetMessage("You have the latest version, " + strings.TrimPrefix(version, "v") + ".").Show()
		default:
			q := app.Dialog.Question().SetTitle("Stickerbed " + rel.Version + " is out").
				SetMessage("You have " + strings.TrimPrefix(version, "v") + ". Download the new version from GitHub, then replace the app in your Applications folder. Your stickers and sheets stay as they are.")
			dl := q.AddButton("Download")
			dl.OnClick(func() {
				if err := desktop.OpenBrowser(rel.URL); err != nil {
					slog.Error("open the release page", "err", err)
				}
			})
			q.AddButton("Not now")
			q.SetDefaultButton(dl)
			q.Show()
		}
	}()
}

// saveWithDialog asks where to save a download and writes it there.
// Canceling the dialog saves nothing and isn't an error.
func saveWithDialog(app *application.App, window *application.WebviewWindow, name string, data []byte) error {
	home, _ := os.UserHomeDir()
	path, err := app.Dialog.SaveFile().
		SetFilename(name).
		SetDirectory(filepath.Join(home, "Downloads")).
		CanCreateDirectories(true).
		AttachToWindow(window).
		PromptForSingleSelection()
	if err != nil {
		return fmt.Errorf("the Save dialog: %w", err)
	}
	if path == "" {
		return nil // canceled
	}
	return os.WriteFile(path, data, 0o644)
}
