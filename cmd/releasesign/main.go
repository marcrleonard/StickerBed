// Command releasesign makes and uses the key that signs Stickerbed
// releases. The Mac app installs an update only when the release's
// SHA256SUMS carries this key's signature (package update).
//
//	go run ./cmd/releasesign keygen   # once: writes the private key, prints the public one
//	go run ./cmd/releasesign sign SHA256SUMS   # writes SHA256SUMS.sig
//
// The private key lives in ~/.config/stickerbed/release.key (or
// $STICKERBED_RELEASE_KEY). Keep a copy somewhere safe: without it, apps
// already out there can't update themselves to a new release.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "releasesign:", err)
		os.Exit(1)
	}
}

func keyPath() (string, error) {
	if p := os.Getenv("STICKERBED_RELEASE_KEY"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "stickerbed", "release.key"), nil
}

func run(args []string) error {
	path, err := keyPath()
	if err != nil {
		return err
	}
	switch {
	case len(args) == 1 && args[0] == "keygen":
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s already exists; not replacing it", path)
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
			return err
		}
		fmt.Printf("Wrote %s. Back it up.\nPublic key (for update/key.go): %s\n", path, base64.StdEncoding.EncodeToString(pub))
		return nil
	case len(args) == 2 && args[0] == "sign":
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(seed) != ed25519.SeedSize {
			return errors.New("the key file isn't a release key")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), data)
		return os.WriteFile(args[1]+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644)
	}
	return errors.New("usage: releasesign keygen | releasesign sign SHA256SUMS")
}
