package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckDataFolder(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string // relative path → contents; nil means no folder
		wantErr string
	}{
		{name: "no folder yet", files: nil},
		{name: "empty folder", files: map[string]string{}},
		{name: "this major version", files: map[string]string{"PG_VERSION": "17\n", "base/1": "x"}},
		{name: "another major version", files: map[string]string{"PG_VERSION": "18\n"}, wantErr: "is for Postgres 18"},
		{name: "files but no version", files: map[string]string{"base/1": "x"}, wantErr: "no PG_VERSION"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "data")
			if tt.files != nil {
				if err := os.MkdirAll(data, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for name, body := range tt.files {
				p := filepath.Join(data, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := checkDataFolder(data)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("got %v, want an error containing %q", err, tt.wantErr)
			}
			// A refused folder is never touched.
			for name := range tt.files {
				if _, err := os.Stat(filepath.Join(data, name)); err != nil {
					t.Errorf("%s is gone: %v", name, err)
				}
			}
		})
	}
}

func TestLastPort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "running.json")
	if got := LastPort(path); got != DefaultPort {
		t.Errorf("no state file: got %d, want %d", got, DefaultPort)
	}
	tests := []struct {
		url  string
		want int
	}{
		{"http://localhost:50123", 50123},
		{"http://localhost:80", DefaultPort},
		{"http://localhost", DefaultPort},
		{"nonsense", DefaultPort},
	}
	for _, tt := range tests {
		if err := WriteRunning(path, Running{URL: tt.url}); err != nil {
			t.Fatal(err)
		}
		if got := LastPort(path); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.url, got, tt.want)
		}
	}
}

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.lock")
	release, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(path); err != ErrRunning {
		t.Errorf("second lock: got %v, want ErrRunning", err)
	}
	release()
	release2, err := Lock(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	release2()
}

func TestSecretIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	a, err := secret(path)
	if err != nil || len(a) < 32 {
		t.Fatalf("secret = %q, %v", a, err)
	}
	b, err := secret(path)
	if err != nil || a != b {
		t.Fatalf("second read = %q, %v; want %q", b, err, a)
	}
}

func TestBundledToolEnv(t *testing.T) {
	contents := t.TempDir()
	touch := func(parts ...string) {
		p := filepath.Join(append([]string{contents}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A bundle without the tools sets nothing.
	if env := BundledToolEnv(contents); len(env) != 0 {
		t.Fatalf("empty bundle: %v", env)
	}
	touch("Helpers", "magick")
	touch("Resources", "ImageMagick", "config", "policy.xml")
	touch("Resources", "ImageMagick", "coders", "png.so")
	env := BundledToolEnv(contents)
	for k, want := range map[string]string{
		"STICKERBED_TOOLS":         filepath.Join(contents, "Helpers"),
		"MAGICK_CONFIGURE_PATH":    filepath.Join(contents, "Resources", "ImageMagick", "config"),
		"MAGICK_CODER_MODULE_PATH": filepath.Join(contents, "Resources", "ImageMagick", "coders"),
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	for _, k := range []string{"LIBHEIF_PLUGIN_PATH", "MAGICK_CODER_FILTER_PATH"} {
		if _, ok := env[k]; ok {
			t.Errorf("%s set without its folder", k)
		}
	}
}
