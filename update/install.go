package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Installing an update (the Mac app only): download the release's zip,
// check it, put it in place of the running app and start it again.
//
// A release is trusted only when its SHA256SUMS is signed with the
// release key (PublicKey; the private half stays on the maintainer's
// computer, cmd/releasesign). The zip must match its line in SHA256SUMS,
// and the app inside must say it's the version the release is tagged
// with, so an older signed release can't be passed off as a newer one.
// The app downloads the zip itself, so macOS doesn't quarantine it and
// Gatekeeper doesn't ask: the signature is what stands in for that.

// MacZip, Sums and SumsSig are the release files the Mac app needs.
const (
	MacZip  = "Stickerbed-macos-arm64.zip"
	Sums    = "SHA256SUMS"
	SumsSig = "SHA256SUMS.sig"
)

// previousName is where the replaced app waits next to the new one until
// the new one has started (RemovePrevious).
const previousName = ".Stickerbed-previous.app"

// ErrNotInstallable means this copy can't replace itself; the page then
// offers the download instead.
var ErrNotInstallable = errors.New("this copy of Stickerbed can't update itself")

// Bundle returns the Mac app bundle the running program is in
// (…/Stickerbed.app), or an error saying why it can't be updated in place.
func Bundle() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	macos := filepath.Dir(exe)
	contents := filepath.Dir(macos)
	bundle := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" || !strings.HasSuffix(bundle, ".app") {
		return "", fmt.Errorf("%w: it isn't running from an app bundle", ErrNotInstallable)
	}
	if strings.Contains(bundle, "/AppTranslocation/") {
		return "", fmt.Errorf("%w: macOS is running it from a temporary copy. Drag Stickerbed to your Applications folder, open it from there, and try again", ErrNotInstallable)
	}
	return bundle, nil
}

// Install downloads rel, checks it and puts it in place of bundle. On
// success the new app is at bundle and the old one beside it, to be
// removed once the new one starts. Nothing is changed on failure.
func (c *Checker) Install(ctx context.Context, rel *Release, bundle string) error {
	if rel == nil || rel.Assets[MacZip] == "" || rel.Assets[Sums] == "" || rel.Assets[SumsSig] == "" {
		return fmt.Errorf("%w: this release has no signed Mac download", ErrNotInstallable)
	}
	parent := filepath.Dir(bundle)
	work, err := os.MkdirTemp(parent, ".stickerbed-update-")
	if err != nil {
		return fmt.Errorf("%w: can't write to %s (%v)", ErrNotInstallable, parent, err)
	}
	defer os.RemoveAll(work)

	sums, err := c.download(ctx, rel.Assets[Sums], 64<<10)
	if err != nil {
		return err
	}
	sig, err := c.download(ctx, rel.Assets[SumsSig], 4<<10)
	if err != nil {
		return err
	}
	if err := Verify(c.publicKey(), sums, sig); err != nil {
		return err
	}
	want, err := sumFor(sums, MacZip)
	if err != nil {
		return err
	}

	zipPath := filepath.Join(work, MacZip)
	if err := c.downloadTo(ctx, rel.Assets[MacZip], zipPath, want); err != nil {
		return err
	}
	unpacked := filepath.Join(work, "app")
	if out, err := exec.CommandContext(ctx, "ditto", "-x", "-k", zipPath, unpacked).CombinedOutput(); err != nil {
		return fmt.Errorf("unpack the update: %v: %s", err, out)
	}
	fresh := filepath.Join(unpacked, filepath.Base(bundle))
	if _, err := os.Stat(fresh); err != nil {
		fresh = filepath.Join(unpacked, "Stickerbed.app")
	}
	if err := checkBundle(ctx, fresh, rel.Version); err != nil {
		return err
	}

	previous := filepath.Join(parent, previousName)
	_ = os.RemoveAll(previous)
	if err := os.Rename(bundle, previous); err != nil {
		return fmt.Errorf("move the old app aside: %w", err)
	}
	if err := os.Rename(fresh, bundle); err != nil {
		if back := os.Rename(previous, bundle); back != nil {
			return fmt.Errorf("put the new app in place: %v; and putting the old one back: %v (it's at %s)", err, back, previous)
		}
		return fmt.Errorf("put the new app in place: %w", err)
	}
	return nil
}

// RemovePrevious deletes the app an update replaced, once the new one has
// started.
func RemovePrevious(bundle string) {
	_ = os.RemoveAll(filepath.Join(filepath.Dir(bundle), previousName))
}

// Verify checks that sig (base64) is the release key's signature of data.
func Verify(key ed25519.PublicKey, data, sig []byte) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || !ed25519.Verify(key, data, raw) {
		return errors.New("the update isn't signed with Stickerbed's release key; nothing was installed")
	}
	return nil
}

// sumFor finds name's SHA-256 in a SHA256SUMS file ("<hex>  <name>").
func sumFor(sums []byte, name string) ([]byte, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			b, err := hex.DecodeString(f[0])
			if err == nil && len(b) == sha256.Size {
				return b, nil
			}
		}
	}
	return nil, fmt.Errorf("SHA256SUMS has no line for %s", name)
}

// checkBundle checks the unpacked app says it's version and its code
// signature holds together.
func checkBundle(ctx context.Context, app, version string) error {
	out, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleShortVersionString", "raw", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return fmt.Errorf("read the update's version: %w", err)
	}
	if got := strings.TrimPrefix(strings.TrimSpace(string(out)), "v"); got != version {
		return fmt.Errorf("the update says it's version %s, not %s; nothing was installed", got, version)
	}
	if out, err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		return fmt.Errorf("the update's code signature doesn't check out: %s", bytes.TrimSpace(out))
	}
	return nil
}

func (c *Checker) download(ctx context.Context, url string, max int64) ([]byte, error) {
	res, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("download the update: %w", err)
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("download the update: %s is too big", url)
	}
	return b, nil
}

func (c *Checker) downloadTo(ctx context.Context, url, path string, want []byte) error {
	res, err := c.get(ctx, url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, 1<<30))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download the update: %w", err)
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return errors.New("the download doesn't match the release's checksum; nothing was installed")
	}
	return nil
}

func (c *Checker) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Stickerbed/"+strings.TrimPrefix(c.Current, "v"))
	client := *c.Client
	client.Timeout = 0 // the zip is big; ctx bounds it
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download the update: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("download the update: %s answered %s", url, res.Status)
	}
	return res, nil
}

func (c *Checker) publicKey() ed25519.PublicKey {
	if c.Key != nil {
		return c.Key
	}
	return PublicKey
}
