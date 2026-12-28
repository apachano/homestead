package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// ManifestSchemaVersion is the supported release manifest schema.
	ManifestSchemaVersion = 1
	// MaxManifestBytes limits release manifest payloads fetched over HTTP.
	MaxManifestBytes = 1 << 20 // 1 MiB
	// MaxArtifactBytes limits downloaded manager tarball size.
	MaxArtifactBytes = 100 << 20 // 100 MiB
)

var (
	// ErrInvalidSignature indicates the manifest signature failed verification.
	ErrInvalidSignature = errors.New("invalid manifest signature")
	// ErrManifestExpired indicates the manifest is past its expires_at timestamp.
	ErrManifestExpired = errors.New("manifest expired")
	// ErrDisallowedHost indicates an artifact URL host is outside the allowlist.
	ErrDisallowedHost = errors.New("artifact host not allowed")
	// ErrChecksumMismatch indicates a downloaded file did not match its expected SHA-256.
	ErrChecksumMismatch = errors.New("checksum mismatch")
	// semverPattern validates strict semantic versions with optional prerelease tag.
	semverPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$`)
	// allowedDownloadHosts restricts HTTPS artifact fetches to trusted release hosts.
	allowedDownloadHosts = map[string]struct{}{
		"github.com":                           {},
		"objects.githubusercontent.com":        {},
		"raw.githubusercontent.com":            {},
		"release-assets.githubusercontent.com": {},
	}
)

// Manifest describes a signed Homestead Manager release.
type Manifest struct {
	SchemaVersion       int                 `json:"schema_version"`
	Channel             string              `json:"channel"`
	Version             string              `json:"version"`
	ReleasedAt          time.Time           `json:"released_at"`
	ExpiresAt           time.Time           `json:"expires_at"`
	MinSupportedVersion string              `json:"min_supported_version"`
	ReleaseNotes        string              `json:"release_notes"`
	Artifacts           map[string]Artifact `json:"artifacts"`
}

// Artifact describes one downloadable platform tarball.
type Artifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// VerifyOptions configures manifest signature, expiry, and channel checks.
type VerifyOptions struct {
	RawManifest []byte
	Signature   string
	TrustedKeys []ed25519.PublicKey
	Channel     string
	Now         time.Time
}

// ParseAndVerifyManifest verifies a detached Ed25519 signature and validates manifest fields.
func ParseAndVerifyManifest(opts VerifyOptions) (Manifest, error) {
	if len(opts.TrustedKeys) == 0 {
		return Manifest{}, ErrNoTrustedKeys
	}
	if err := verifyDetachedSignature(opts.RawManifest, opts.Signature, opts.TrustedKeys); err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(opts.RawManifest, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	if err := validateManifestFields(manifest, opts.Channel, opts.Now); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// verifyDetachedSignature checks a base64 Ed25519 signature against any trusted key.
func verifyDetachedSignature(payload []byte, encodedSig string, keys []ed25519.PublicKey) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encodedSig))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}
	for _, key := range keys {
		if ed25519.Verify(key, payload, sig) {
			return nil
		}
	}
	return ErrInvalidSignature
}

// validateManifestFields checks schema, channel, version, expiry, and artifact URLs.
func validateManifestFields(manifest Manifest, expectedChannel string, now time.Time) error {
	if manifest.SchemaVersion != ManifestSchemaVersion {
		return fmt.Errorf("unsupported manifest schema version %d", manifest.SchemaVersion)
	}
	if expectedChannel != "" && manifest.Channel != expectedChannel {
		return fmt.Errorf("manifest channel %q does not match %q", manifest.Channel, expectedChannel)
	}
	if _, err := parseSemver(manifest.Version); err != nil {
		return fmt.Errorf("invalid manifest version %q: %w", manifest.Version, err)
	}
	if manifest.MinSupportedVersion != "" {
		if _, err := parseSemver(manifest.MinSupportedVersion); err != nil {
			return fmt.Errorf("invalid min_supported_version %q: %w", manifest.MinSupportedVersion, err)
		}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if manifest.ExpiresAt.IsZero() || !now.Before(manifest.ExpiresAt) {
		return ErrManifestExpired
	}
	if len(manifest.Artifacts) == 0 {
		return errors.New("manifest contains no artifacts")
	}
	for platform, artifact := range manifest.Artifacts {
		if err := validateArtifact(platform, artifact); err != nil {
			return err
		}
	}
	return nil
}

// validateArtifact checks a single platform artifact URL, checksum, and size.
func validateArtifact(platform string, artifact Artifact) error {
	if err := ValidateDownloadURL(artifact.URL); err != nil {
		return fmt.Errorf("artifact %s: %w", platform, err)
	}
	decoded, err := hex.DecodeString(artifact.SHA256)
	if err != nil || len(decoded) != sha256.Size {
		return fmt.Errorf("artifact %s: invalid sha256 digest", platform)
	}
	if artifact.Size <= 0 || artifact.Size > MaxArtifactBytes {
		return fmt.Errorf("artifact %s: invalid size %d", platform, artifact.Size)
	}
	return nil
}

// ValidateDownloadURL ensures release fetches use HTTPS against allowlisted hosts.
func ValidateDownloadURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if parsed.Scheme != "https" || parsed.Host == "" {
		return errors.New("URL must use https")
	}
	if parsed.User != nil {
		return errors.New("URL must not include credentials")
	}
	host := strings.ToLower(parsed.Hostname())
	if _, ok := allowedDownloadHosts[host]; !ok {
		return fmt.Errorf("%w: %s", ErrDisallowedHost, host)
	}
	return nil
}

// VerifyFileSHA256 confirms a file's SHA-256 hex digest and size match expectations.
func VerifyFileSHA256(path string, expectedHex string, expectedSize int64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hasher := sha256.New()
	written, err := io.Copy(hasher, io.LimitReader(file, MaxArtifactBytes+1))
	if err != nil {
		return err
	}
	if expectedSize > 0 && written != expectedSize {
		return fmt.Errorf("file size %d does not match expected %d", written, expectedSize)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actual, expectedHex) {
		return fmt.Errorf("%w: got %s, want %s", ErrChecksumMismatch, actual, expectedHex)
	}
	return nil
}

// NormalizeVersion strips a leading "v" prefix from a valid semantic version.
func NormalizeVersion(raw string) (string, error) {
	parsed, err := parseSemver(raw)
	if err != nil {
		return "", err
	}
	if parsed.prerelease != "" {
		return fmt.Sprintf("%d.%d.%d-%s", parsed.major, parsed.minor, parsed.patch, parsed.prerelease), nil
	}
	return fmt.Sprintf("%d.%d.%d", parsed.major, parsed.minor, parsed.patch), nil
}

// CompareVersions compares two semantic versions, returning -1, 0, or 1.
func CompareVersions(left string, right string) (int, error) {
	a, err := parseSemver(left)
	if err != nil {
		return 0, err
	}
	b, err := parseSemver(right)
	if err != nil {
		return 0, err
	}
	if a.major != b.major {
		return cmpInt(a.major, b.major), nil
	}
	if a.minor != b.minor {
		return cmpInt(a.minor, b.minor), nil
	}
	if a.patch != b.patch {
		return cmpInt(a.patch, b.patch), nil
	}
	return comparePrerelease(a.prerelease, b.prerelease), nil
}

// semver holds parsed semantic version components.
type semver struct {
	major      int
	minor      int
	patch      int
	prerelease string
}

// parseSemver parses a strict semver string with optional leading "v".
func parseSemver(raw string) (semver, error) {
	match := semverPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return semver{}, fmt.Errorf("invalid semantic version %q", raw)
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return semver{}, err
	}
	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return semver{}, err
	}
	patch, err := strconv.Atoi(match[3])
	if err != nil {
		return semver{}, err
	}
	return semver{major: major, minor: minor, patch: patch, prerelease: match[4]}, nil
}

// cmpInt returns -1, 0, or 1 comparing two integers.
func cmpInt(left int, right int) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

// comparePrerelease orders release versions above prereleases and compares dot-separated
// identifiers per SemVer 2.0.0 section 11.4 (numeric identifiers sort numerically).
func comparePrerelease(left string, right string) int {
	if left == right {
		return 0
	}
	if left == "" {
		return 1
	}
	if right == "" {
		return -1
	}
	leftParts := strings.Split(left, ".")
	rightParts := strings.Split(right, ".")
	limit := len(leftParts)
	if len(rightParts) < limit {
		limit = len(rightParts)
	}
	for index := 0; index < limit; index++ {
		if leftParts[index] == rightParts[index] {
			continue
		}
		leftNum, leftErr := strconv.ParseUint(leftParts[index], 10, 64)
		rightNum, rightErr := strconv.ParseUint(rightParts[index], 10, 64)
		switch {
		case leftErr == nil && rightErr == nil:
			if leftNum < rightNum {
				return -1
			}
			return 1
		case leftErr == nil:
			return -1
		case rightErr == nil:
			return 1
		case leftParts[index] < rightParts[index]:
			return -1
		default:
			return 1
		}
	}
	return cmpInt(len(leftParts), len(rightParts))
}
