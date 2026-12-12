package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeApp makes a small signed Stickerbed.app saying it's version.
func fakeApp(t *testing.T, dir, version string) string {
	t.Helper()
	app := filepath.Join(dir, "Stickerbed.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>test.stickerbed</string><key>CFBundleExecutable</key><string>Stickerbed</string><key>CFBundleShortVersionString</key><string>` + version + `</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.ReadFile("/usr/bin/true")
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "Stickerbed"), exe, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("codesign", "--force", "--deep", "-s", "-", app).CombinedOutput(); err != nil {
		t.Fatalf("codesign: %v %s", err, out)
	}
	return app
}

// release serves a release like GitHub's, built from an app saying
// appVersion, signed with key, under the tag.
type release struct {
	tag, appVersion string
	key             ed25519.PrivateKey
	badSum          bool
}

func (r release) serve(t *testing.T) *httptest.Server {
	t.Helper()
	build := t.TempDir()
	app := fakeApp(t, build, r.appVersion)
	zip := filepath.Join(build, MacZip)
	if out, err := exec.Command("ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", app, zip).CombinedOutput(); err != nil {
		t.Fatalf("ditto: %v %s", err, out)
	}
	zipData, _ := os.ReadFile(zip)
	h := sha256.Sum256(zipData)
	if r.badSum {
		h[0] ^= 1
	}
	sums := []byte(hex.EncodeToString(h[:]) + "  " + MacZip + "\n")
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(r.key, sums))
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/latest":
			base := srv.URL + "/"
			w.Write([]byte(`{"tag_name":"` + r.tag + `","html_url":"x","assets":[` +
				`{"name":"` + MacZip + `","browser_download_url":"` + base + MacZip + `"},` +
				`{"name":"SHA256SUMS","browser_download_url":"` + base + `SHA256SUMS"},` +
				`{"name":"SHA256SUMS.sig","browser_download_url":"` + base + `SHA256SUMS.sig"},` +
				`{"name":"evil","browser_download_url":"https://evil.example/x"}]}`))
		case "/" + MacZip:
			w.Write(zipData)
		case "/SHA256SUMS":
			w.Write(sums)
		case "/SHA256SUMS.sig":
			w.Write([]byte(sig))
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestInstall(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	tests := []struct {
		name    string
		rel     release
		wantErr string
	}{
		{"installs", release{tag: "v0.3.0", appVersion: "v0.3.0", key: priv}, ""},
		{"wrong key", release{tag: "v0.3.0", appVersion: "v0.3.0", key: other}, "isn't signed"},
		{"older app under a newer tag", release{tag: "v0.3.0", appVersion: "v0.2.0", key: priv}, "says it's version 0.2.0"},
		{"bad checksum", release{tag: "v0.3.0", appVersion: "v0.3.0", key: priv, badSum: true}, "checksum"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := tt.rel.serve(t)
			apps := t.TempDir()
			bundle := fakeApp(t, apps, "v0.2.1")
			c := New("v0.2.1")
			c.URL = srv.URL + "/latest"
			c.Key = pub
			rel, err := c.Newer(context.Background(), false)
			if err != nil || rel == nil {
				t.Fatalf("Newer = %+v, %v", rel, err)
			}
			if _, ok := rel.Assets["evil"]; ok {
				t.Fatal("kept a file from another host")
			}
			err = c.Install(context.Background(), rel, bundle)
			got := version(t, bundle)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				if got != "v0.3.0" {
					t.Fatalf("app is %s after the update", got)
				}
				if _, err := os.Stat(filepath.Join(apps, previousName)); err != nil {
					t.Fatal("the old app isn't kept beside the new one")
				}
				RemovePrevious(bundle)
				if _, err := os.Stat(filepath.Join(apps, previousName)); !os.IsNotExist(err) {
					t.Fatal("RemovePrevious left the old app")
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if got != "v0.2.1" {
					t.Fatalf("app changed to %s after a failed update", got)
				}
			}
			left, _ := filepath.Glob(filepath.Join(apps, ".stickerbed-update-*"))
			if len(left) > 0 {
				t.Fatalf("left %v behind", left)
			}
		})
	}
}

func version(t *testing.T, app string) string {
	out, err := exec.Command("plutil", "-extract", "CFBundleShortVersionString", "raw", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
