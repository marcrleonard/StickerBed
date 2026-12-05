package config

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{name: "development defaults", env: map[string]string{}},
		{name: "storage folder", env: map[string]string{"STORAGE_DIR": "/tmp/files"}},
		{
			name:    "production needs https",
			env:     map[string]string{"APP_ENV": "production", "BASE_URL": "http://example.com"},
			wantErr: "must use https",
		},
		{name: "production ok", env: map[string]string{"APP_ENV": "production", "BASE_URL": "https://example.com"}},
		{name: "unknown env", env: map[string]string{"APP_ENV": "staging"}, wantErr: "APP_ENV must be"},
		{name: "bad bool", env: map[string]string{"AUTO_MIGRATE": "yes please"}, wantErr: "AUTO_MIGRATE"},
		{name: "missing database", env: map[string]string{"DATABASE_URL": " "}, wantErr: "DATABASE_URL is required"},
		{name: "relative base URL", env: map[string]string{"BASE_URL": "/here"}, wantErr: "BASE_URL"},
		{name: "image workers", env: map[string]string{"IMAGE_WORKERS": "4"}},
		{name: "too many image workers", env: map[string]string{"IMAGE_WORKERS": "40"}, wantErr: "IMAGE_WORKERS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"DATABASE_URL": "postgres://localhost/stickerbed"}
			for k, v := range tt.env {
				env[k] = v
			}
			_, err := Parse(func(k string) string { return env[k] })
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestForDesktop(t *testing.T) {
	c, err := ForDesktop("http://localhost:47827", "postgres://127.0.0.1:5000/stickerbed", "/data/files", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Desktop || !c.AutoMigrate || c.ImageWorkers != 1 || c.StorageDir != "/data/files" {
		t.Errorf("unexpected desktop config: %+v", c)
	}
	if _, err := ForDesktop("http://localhost:47827", "postgres://x", "", 1); err == nil {
		t.Error("a desktop config without a files folder was accepted")
	}
}
