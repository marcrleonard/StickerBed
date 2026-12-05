package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

// PostgresVersion is the Postgres the app runs, the same major version as
// the website's. Its data folder only opens with this major version: a new
// major version needs a dump and restore (pg_upgrade), never a fresh
// folder.
const PostgresVersion = "17.12.0"

const (
	pgMajor = "17"
	pgUser  = "stickerbed"
	pgDB    = "stickerbed"
)

// Database is the app's own Postgres, running from its data folder.
type Database struct {
	URL string
	pg  *embeddedpostgres.EmbeddedPostgres
}

// StartDatabase starts Postgres on a free loopback port, setting up a new
// database the first time. The programs come from the archive in
// archiveDir when it has one (the Mac app bundles it), otherwise they are
// downloaded once into the data folder.
//
// The library this uses deletes a data folder it doesn't recognize, so
// the checks here refuse to start instead whenever a data folder is
// already there and isn't for this Postgres.
func StartDatabase(dir, archiveDir string) (*Database, error) {
	if os.Geteuid() == 0 {
		return nil, errors.New("Postgres won't run as root; run the desktop app as an ordinary user")
	}
	data := filepath.Join(dir, "data")
	bin := filepath.Join(dir, "bin-"+PostgresVersion)
	if err := ensureDir(dir); err != nil {
		return nil, err
	}
	if err := checkDataFolder(data); err != nil {
		return nil, err
	}
	password, err := secret(filepath.Join(dir, "password"))
	if err != nil {
		return nil, err
	}
	// A crash can leave the last Postgres running. The caller holds the
	// app's lock, so it can only be this app's, and stopping it is safe.
	if _, err := os.Stat(filepath.Join(data, "postmaster.pid")); err == nil {
		stopLeftover(bin, data)
	}
	port, err := FreePort()
	if err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(dir, "postgres.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(dir, "downloads")
	if archiveDir != "" && hasArchive(archiveDir) {
		cache = archiveDir
	}
	cfg := embeddedpostgres.DefaultConfig().
		Version(embeddedpostgres.PostgresVersion(PostgresVersion)).
		Port(uint32(port)).
		Username(pgUser).Password(password).Database(pgDB).
		CachePath(cache).
		BinariesPath(bin).
		RuntimePath(filepath.Join(dir, "run")). // emptied on every start
		DataPath(data).
		Locale("C").Encoding("UTF8").
		StartParameters(map[string]string{
			"listen_addresses":        "127.0.0.1",
			"unix_socket_directories": "",
			"max_connections":         "30",
		}).
		Logger(logFile)
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start the database (log: %s): %w", logFile.Name(), err)
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(pgUser, password),
		Host:     "127.0.0.1:" + strconv.Itoa(port),
		Path:     pgDB,
		RawQuery: "sslmode=disable",
	}
	return &Database{URL: u.String(), pg: pg}, nil
}

// Stop shuts Postgres down cleanly.
func (d *Database) Stop() error { return d.pg.Stop() }

// checkDataFolder refuses a data folder for another major version of
// Postgres, and a folder with files but no Postgres version in it, so the
// library never gets the chance to delete it.
func checkDataFolder(data string) error {
	entries, err := os.ReadDir(data)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(entries) == 0) {
		return nil // first start
	}
	if err != nil {
		return err
	}
	v, err := os.ReadFile(filepath.Join(data, "PG_VERSION"))
	if err != nil {
		return fmt.Errorf("the database folder %s has files but no PG_VERSION; move it aside to start a new database: %w", data, err)
	}
	if got := strings.TrimSpace(string(v)); got != pgMajor {
		return fmt.Errorf("the database folder %s is for Postgres %s, but this version of the app runs Postgres %s; it was left untouched", data, got, pgMajor)
	}
	return nil
}

// stopLeftover stops a Postgres a crashed run left behind. Failing is fine:
// the pid file may be stale, and starting reports any real problem.
func stopLeftover(bin, data string) {
	pgCtl := filepath.Join(bin, "bin", "pg_ctl")
	if _, err := os.Stat(pgCtl); err != nil {
		return
	}
	out, err := exec.Command(pgCtl, "stop", "-D", data, "-m", "fast", "-w").CombinedOutput()
	slog.Info("stopped a database left running", "err", err, "output", strings.TrimSpace(string(out)))
}

// hasArchive reports whether dir holds the Postgres archive for this
// system.
func hasArchive(dir string) bool {
	matches, _ := filepath.Glob(filepath.Join(dir, "embedded-postgres-binaries-*-"+PostgresVersion+".txz"))
	return len(matches) > 0
}

// secret reads the database password, making one the first time.
func secret(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		return strings.TrimSpace(string(b)), nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	s := hex.EncodeToString(b)
	if err := os.WriteFile(path, []byte(s+"\n"), 0o600); err != nil {
		return "", err
	}
	return s, nil
}
