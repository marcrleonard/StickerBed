// Package config reads application settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// Config holds the core's settings.
type Config struct {
	Env         string
	Addr        string
	BaseURL     string
	SiteName    string
	DatabaseURL string
	AutoMigrate bool
	// ImageWorkers is how many pieces of heavy image work (decoding and
	// resizing pictures, SVG drawing, background removal) run at once. Each can need a few
	// hundred megabytes, so raise it only with memory to match.
	ImageWorkers int

	// Desktop runs the app for one person on their own computer, signed in
	// as its one account, with the desktop app's routes (web.DesktopDeps).
	Desktop bool
	// StorageDir is the folder stored files are kept in, unless whoever
	// runs the core supplies another store (app.Options.Files).
	StorageDir string
}

// Load reads the configuration from the environment and validates it.
func Load() (Config, error) {
	return Parse(os.Getenv)
}

// Parse reads the configuration with getenv and validates it.
func Parse(getenv func(string) string) (Config, error) {
	r := NewReader(getenv)
	c := Config{
		Env:          r.String("APP_ENV", EnvDevelopment),
		Addr:         ":" + r.String("PORT", "8080"),
		BaseURL:      strings.TrimRight(r.String("BASE_URL", "http://localhost:8080"), "/"),
		SiteName:     r.String("SITE_NAME", "Stickerbed"),
		DatabaseURL:  r.String("DATABASE_URL", ""),
		AutoMigrate:  r.Bool("AUTO_MIGRATE", false),
		ImageWorkers: r.Int("IMAGE_WORKERS", 1, 1, 16),
		StorageDir:   r.String("STORAGE_DIR", ""),
	}
	return c, errors.Join(append(r.Errs, c.validate()...)...)
}

// Reader reads settings from the environment, collecting what's wrong
// with them in Errs.
type Reader struct {
	getenv func(string) string
	Errs   []error
}

func NewReader(getenv func(string) string) *Reader { return &Reader{getenv: getenv} }

// String is the setting, trimmed, or fallback if it's empty.
func (r *Reader) String(key, fallback string) string {
	if v := strings.TrimSpace(r.getenv(key)); v != "" {
		return v
	}
	return fallback
}

// Bool is the setting as true or false, or fallback if it's empty.
func (r *Reader) Bool(key string, fallback bool) bool {
	v := r.String(key, "")
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.Errs = append(r.Errs, fmt.Errorf("%s: %q is not true or false", key, v))
	}
	return b
}

// Int is the setting as a whole number from min to max, or fallback if
// it's empty.
func (r *Reader) Int(key string, fallback, min, max int) int {
	v := r.String(key, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		r.Errs = append(r.Errs, fmt.Errorf("%s: %q is not a number from %d to %d", key, v, min, max))
	}
	return n
}

func (c Config) validate() []error {
	var errs []error
	if c.Env != EnvDevelopment && c.Env != EnvProduction {
		errs = append(errs, fmt.Errorf("APP_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, c.Env))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, fmt.Errorf("BASE_URL must be an absolute URL, got %q", c.BaseURL))
	}
	if c.IsProduction() && u != nil && u.Scheme != "https" {
		errs = append(errs, errors.New("BASE_URL must use https when APP_ENV=production"))
	}
	return errs
}

func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// ForDesktop is the configuration of the desktop app: one person, a
// database the app starts itself, files in a folder, and the site on
// baseURL (a loopback address).
func ForDesktop(baseURL, databaseURL, storageDir string, imageWorkers int) (Config, error) {
	c := Config{
		Env:          EnvDevelopment,
		BaseURL:      strings.TrimRight(baseURL, "/"),
		SiteName:     "Stickerbed",
		DatabaseURL:  databaseURL,
		AutoMigrate:  true,
		ImageWorkers: max(imageWorkers, 1),
		Desktop:      true,
		StorageDir:   storageDir,
	}
	if c.StorageDir == "" {
		return c, errors.New("the desktop app needs a folder for its files")
	}
	return c, errors.Join(c.validate()...)
}

// SecureCookies reports whether cookies should carry the Secure flag.
func (c Config) SecureCookies() bool { return strings.HasPrefix(c.BaseURL, "https://") }
