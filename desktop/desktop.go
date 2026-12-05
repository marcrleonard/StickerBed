// Package desktop runs Stickerbed as an app on one person's computer: it
// finds the app's data folder, keeps a second copy from starting, starts
// the built-in Postgres and opens the site in the browser. The website and
// the desktop app share everything else.
package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// DefaultPort is where the app listens when it can, so a bookmarked or
// still-open tab keeps working after a restart.
const DefaultPort = 47827

// Paths are the folders and files the app keeps under its data folder.
type Paths struct {
	Root     string // everything the app stores
	Files    string // uploads, thumbnails and exports
	Postgres string // the database, its programs and its log
	Lock     string // held while the app runs
	State    string // the running app's address, for a second launch
}

// DataPaths returns the app's folders under the data folder: the one in
// STICKERBED_DATA when that is set, otherwise the usual place for the
// operating system (~/Library/Application Support/Stickerbed on a Mac).
func DataPaths() (Paths, error) {
	root := os.Getenv("STICKERBED_DATA")
	if root == "" {
		base, err := dataHome()
		if err != nil {
			return Paths{}, err
		}
		root = filepath.Join(base, "Stickerbed")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Paths{}, err
	}
	return Paths{
		Root:     root,
		Files:    filepath.Join(root, "files"),
		Postgres: filepath.Join(root, "postgres"),
		Lock:     filepath.Join(root, "stickerbed.lock"),
		State:    filepath.Join(root, "running.json"),
	}, nil
}

// dataHome is where apps keep their data: Application Support on a Mac,
// %AppData% on Windows, $XDG_DATA_HOME or ~/.local/share elsewhere.
func dataHome() (string, error) {
	switch runtime.GOOS {
	case "darwin", "windows":
		return os.UserConfigDir()
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share"), nil
}

// Running is what a running app writes to its state file, so a second
// launch can send the person to it instead of starting another copy.
type Running struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

// WriteRunning records the running app's address.
func WriteRunning(path string, r Running) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// ReadRunning reads the address a running app recorded.
func ReadRunning(path string) (Running, error) {
	var r Running
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}

// LastPort is the port the app used last time, or DefaultPort.
func LastPort(statePath string) int {
	r, err := ReadRunning(statePath)
	if err != nil {
		return DefaultPort
	}
	i := strings.LastIndexByte(r.URL, ':')
	if i < 0 {
		return DefaultPort
	}
	p, err := strconv.Atoi(r.URL[i+1:])
	if err != nil || p < 1024 || p > 65535 {
		return DefaultPort
	}
	return p
}

// Listen opens the app's port on the loopback address only, so nothing
// else on the network can reach it. It tries the preferred port first and
// takes any free one if that is busy.
func Listen(preferred int) (net.Listener, error) {
	if l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(preferred)); err == nil {
		return l, nil
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

// FreePort returns a loopback port nothing is listening on.
func FreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// OpenBrowser opens url in the default browser.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open the browser: %w", err)
	}
	go cmd.Wait() //nolint:errcheck // nothing to do if the opener fails later
	return nil
}

// OpenFile opens a file with its default app, such as a PDF in Preview.
func OpenFile(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	go cmd.Wait() //nolint:errcheck // nothing to do if the opener fails later
	return nil
}

// Alert shows a message in a dialog, for errors before the app has a
// window. It does nothing where there's no simple way to show one.
func Alert(title, message string) {
	if runtime.GOOS != "darwin" {
		return
	}
	script := `on run argv
display alert (item 1 of argv) message (item 2 of argv) as critical
end run`
	_ = exec.Command("osascript", "-e", script, title, message).Run()
}

// AddToolPaths makes ImageMagick findable (SVGs are drawn in process, by
// svgrender). The Mac app
// carries its own (Contents/Helpers, with their libraries and plugins
// beside them; see deploy/macos), set up by BundledToolEnv. Otherwise
// Homebrew's folders go on PATH, since an app opened from the Finder gets
// a bare PATH without them.
func AddToolPaths() {
	var dirs []string
	if contents := bundleContents(); contents != "" {
		env := BundledToolEnv(contents)
		for k, v := range env {
			os.Setenv(k, v)
		}
		if _, ok := env["STICKERBED_TOOLS"]; ok {
			dirs = append(dirs, filepath.Join(contents, "Helpers"))
		}
	}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	path := os.Getenv("PATH")
	have := map[string]bool{}
	for _, d := range filepath.SplitList(path) {
		have[d] = true
	}
	var add []string
	for _, d := range dirs {
		if !have[d] {
			add = append(add, d)
			have[d] = true
		}
	}
	if len(add) > 0 {
		os.Setenv("PATH", strings.Join(append(add, path), string(filepath.ListSeparator)))
	}
}

// bundleContents is the Mac app's Contents folder, or "" when the program
// isn't running from Contents/MacOS.
func bundleContents() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) != "MacOS" {
		return ""
	}
	return filepath.Dir(dir)
}

// BundledToolEnv is the environment that points the ImageMagick bundled in
// a Mac app (contents is its Contents folder) at its own files: its
// settings, its format plugins and libheif's decoder plugins. Only what
// the bundle has is set, and STICKERBED_TOOLS only when it has magick.
func BundledToolEnv(contents string) map[string]string {
	env := map[string]string{}
	exists := func(parts ...string) (string, bool) {
		p := filepath.Join(append([]string{contents}, parts...)...)
		_, err := os.Stat(p)
		return p, err == nil
	}
	if p, ok := exists("Helpers", "magick"); ok {
		env["STICKERBED_TOOLS"] = filepath.Dir(p)
	}
	if p, ok := exists("Resources", "ImageMagick", "config"); ok {
		env["MAGICK_CONFIGURE_PATH"] = p
	}
	// ImageMagick's modules sit in Resources, beside their .la files
	// (see deploy/macos/build-app.sh).
	if p, ok := exists("Resources", "ImageMagick", "coders"); ok {
		env["MAGICK_CODER_MODULE_PATH"] = p
	}
	if p, ok := exists("Resources", "ImageMagick", "filters"); ok {
		env["MAGICK_CODER_FILTER_PATH"] = p
	}
	if p, ok := exists("PlugIns", "libheif"); ok {
		env["LIBHEIF_PLUGIN_PATH"] = p
	}
	return env
}

// ErrRunning means another copy of the app holds the data folder.
var ErrRunning = errors.New("Stickerbed is already running")

// ensureDir makes a private folder.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
