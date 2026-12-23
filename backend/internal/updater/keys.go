// Package updater implements signed release verification, backup/rollback, and updater IPC.
package updater

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
)

// ErrNoTrustedKeys indicates no release signing public key has been embedded yet.
var ErrNoTrustedKeys = errors.New("no trusted release signing keys configured")

// trustedPublicKeyStrings holds base64-encoded raw 32-byte Ed25519 public keys.
// Add additional entries here to support key rotation.
var trustedPublicKeyStrings = []string{
	"2TpclO11WlFJTl/C5Q02ynWQy6qIWEV4+x4CAz6Aixw=",
}

// TrustedPublicKeys decodes the embedded Ed25519 release signing keys.
func TrustedPublicKeys() ([]ed25519.PublicKey, error) {
	if len(trustedPublicKeyStrings) == 0 {
		return nil, ErrNoTrustedKeys
	}
	keys := make([]ed25519.PublicKey, 0, len(trustedPublicKeyStrings))
	for _, encoded := range trustedPublicKeyStrings {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("decode trusted public key: %w", err)
		}
		if len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("trusted public key length = %d, want %d", len(raw), ed25519.PublicKeySize)
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys, nil
}
