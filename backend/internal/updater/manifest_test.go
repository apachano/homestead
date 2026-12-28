package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func signedTestManifest(t *testing.T, priv ed25519.PrivateKey, mutate func(*Manifest)) ([]byte, string) {
	t.Helper()
	manifest := Manifest{
		SchemaVersion:       ManifestSchemaVersion,
		Channel:             "stable",
		Version:             "0.2.0",
		ReleasedAt:          time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC),
		ExpiresAt:           time.Date(2027, 3, 23, 0, 0, 0, 0, time.UTC),
		MinSupportedVersion: "0.1.0",
		ReleaseNotes:        "Initial updater release",
		Artifacts: map[string]Artifact{
			"linux/amd64": {
				URL:    "https://github.com/apachano/homestead/releases/download/v0.2.0/homestead-manager-linux-amd64.tar.gz",
				SHA256: strings.Repeat("a", 64),
				Size:   1024,
			},
		},
	}
	if mutate != nil {
		mutate(&manifest)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	return raw, sig
}

func TestParseAndVerifyManifest(t *testing.T) {
	pub, priv := testKeyPair(t)
	_, otherPriv := testKeyPair(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		build   func() VerifyOptions
		wantErr error
		anyErr  bool
	}{
		{
			name: "valid signed manifest",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, priv, nil)
				return VerifyOptions{RawManifest: raw, Signature: sig, TrustedKeys: []ed25519.PublicKey{pub}, Channel: "stable", Now: now}
			},
		},
		{
			name: "wrong signing key",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, otherPriv, nil)
				return VerifyOptions{RawManifest: raw, Signature: sig, TrustedKeys: []ed25519.PublicKey{pub}, Channel: "stable", Now: now}
			},
			wantErr: ErrInvalidSignature,
		},
		{
			name: "tampered payload",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, priv, nil)
				tampered := append([]byte(nil), raw...)
				tampered = []byte(strings.Replace(string(tampered), "0.2.0", "0.9.9", 1))
				return VerifyOptions{RawManifest: tampered, Signature: sig, TrustedKeys: []ed25519.PublicKey{pub}, Channel: "stable", Now: now}
			},
			wantErr: ErrInvalidSignature,
		},
		{
			name: "expired manifest",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, priv, func(m *Manifest) {
					m.ExpiresAt = now.Add(-time.Minute)
				})
				return VerifyOptions{RawManifest: raw, Signature: sig, TrustedKeys: []ed25519.PublicKey{pub}, Channel: "stable", Now: now}
			},
			wantErr: ErrManifestExpired,
		},
		{
			name: "wrong channel",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, priv, func(m *Manifest) { m.Channel = "beta" })
				return VerifyOptions{RawManifest: raw, Signature: sig, TrustedKeys: []ed25519.PublicKey{pub}, Channel: "stable", Now: now}
			},
			anyErr: true,
		},
		{
			name: "disallowed host",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, priv, func(m *Manifest) {
					m.Artifacts["linux/amd64"] = Artifact{URL: "https://evil.example/bin.tar.gz", SHA256: strings.Repeat("a", 64), Size: 100}
				})
				return VerifyOptions{RawManifest: raw, Signature: sig, TrustedKeys: []ed25519.PublicKey{pub}, Channel: "stable", Now: now}
			},
			wantErr: ErrDisallowedHost,
		},
		{
			name: "no trusted keys",
			build: func() VerifyOptions {
				raw, sig := signedTestManifest(t, priv, nil)
				return VerifyOptions{RawManifest: raw, Signature: sig, TrustedKeys: nil, Channel: "stable", Now: now}
			},
			wantErr: ErrNoTrustedKeys,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseAndVerifyManifest(test.build())
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("error = %v, want %v", err, test.wantErr)
				}
				return
			}
			if test.anyErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		left  string
		right string
		want  int
	}{
		{"0.2.0", "0.1.9", 1},
		{"v0.2.0", "0.2.0", 0},
		{"1.0.0-beta.1", "1.0.0", -1},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"0.2.0-beta.2", "0.2.0-beta.10", -1},
		{"0.2.0-beta.10", "0.2.0-beta.2", 1},
		{"0.2.0-1", "0.2.0-alpha", -1},
		{"0.2.0-alpha", "0.2.0-alpha.1", -1},
		{"0.1.0", "0.2.0", -1},
	}
	for _, test := range tests {
		got, err := CompareVersions(test.left, test.right)
		if err != nil || got != test.want {
			t.Fatalf("CompareVersions(%q, %q) = (%d, %v), want (%d, nil)", test.left, test.right, got, err, test.want)
		}
	}
}

func TestVerifyFileSHA256(t *testing.T) {
	path := filepath.Join(t.TempDir(), "payload.bin")
	content := []byte("homestead-release-bytes")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	hexSum := hex.EncodeToString(sum[:])

	if err := VerifyFileSHA256(path, hexSum, int64(len(content))); err != nil {
		t.Fatalf("valid checksum failed: %v", err)
	}
	if err := VerifyFileSHA256(path, strings.Repeat("0", 64), int64(len(content))); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
}

func TestTrustedPublicKeysDecodesEmbeddedKey(t *testing.T) {
	keys, err := TrustedPublicKeys()
	if err != nil {
		t.Fatalf("TrustedPublicKeys() failed: %v", err)
	}
	if len(keys) != 1 || len(keys[0]) != ed25519.PublicKeySize {
		t.Fatalf("unexpected trusted keys: count=%d", len(keys))
	}
}

func TestValidateDownloadURL(t *testing.T) {
	allowed := []string{
		"https://github.com/apachano/homestead/releases/download/channel-beta/manager-release-beta.json",
		"https://release-assets.githubusercontent.com/github-production-release-asset/123/asset",
		"https://objects.githubusercontent.com/github-production-release-asset/123/asset",
	}
	for _, rawURL := range allowed {
		if err := ValidateDownloadURL(rawURL); err != nil {
			t.Fatalf("expected %s to be allowed, got %v", rawURL, err)
		}
	}
	if err := ValidateDownloadURL("https://evil.example/asset"); !errors.Is(err, ErrDisallowedHost) {
		t.Fatalf("expected ErrDisallowedHost, got %v", err)
	}
}
