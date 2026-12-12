package update

import (
	"crypto/ed25519"
	"encoding/base64"
)

// PublicKey checks release signatures (install.go). Its private half is
// the maintainer's, made with `go run ./cmd/releasesign keygen`.
var PublicKey = mustKey("goRAIKRHbBN4XNDGDNhyz6xK4ih47+2SnQtp1K28wiQ=")

func mustKey(s string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		panic("update: bad release key")
	}
	return ed25519.PublicKey(b)
}
