package config

import (
	"net/netip"
	"reflect"
	"testing"
	"time"
)

// TestParseAdminInterfaces covers comma-separated interface allowlist parsing.
func TestParseAdminInterfaces(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "single interface", raw: "eth0", want: []string{"eth0"}},
		{name: "multiple interfaces", raw: "eth0,wlan0", want: []string{"eth0", "wlan0"}},
		{name: "whitespace and empty entries", raw: " eth0, , wlan0, ", want: []string{"eth0", "wlan0"}},
		{name: "empty", raw: " , ", want: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := parseAdminInterfaces(test.raw); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("parseAdminInterfaces(%q) = %v, want %v", test.raw, got, test.want)
			}
		})
	}
}

// TestParseAdminSubnets covers CIDR allowlist parsing and validation.
func TestParseAdminSubnets(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    []netip.Prefix
		wantErr bool
	}{
		{
			name: "single subnet",
			raw:  "192.168.1.0/24",
			want: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")},
		},
		{
			name: "multiple subnets",
			raw:  "192.168.1.0/24,10.0.0.0/8",
			want: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("10.0.0.0/8")},
		},
		{
			name: "whitespace and empty entries",
			raw:  " 192.168.1.10/24, , fd00::/64, ",
			want: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("fd00::/64")},
		},
		{name: "empty", raw: " , ", want: nil},
		{name: "invalid CIDR", raw: "192.168.1.0", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseAdminSubnets(test.raw)
			if (err != nil) != test.wantErr {
				t.Fatalf("parseAdminSubnets(%q) error = %v, wantErr %t", test.raw, err, test.wantErr)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("parseAdminSubnets(%q) = %v, want %v", test.raw, got, test.want)
			}
		})
	}
}

// TestLoadUpdateConfig verifies defaults and rejection of unsafe update settings.
func TestLoadUpdateConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr bool
		check   func(*testing.T, Config)
	}{
		{
			name: "defaults",
			check: func(t *testing.T, cfg Config) {
				if !cfg.UpdateEnabled || cfg.UpdateChannel != "stable" || cfg.UpdateCheckInterval != 6*time.Hour || cfg.UpdateManifestURL != DefaultUpdateManifestURL {
					t.Fatalf("unexpected defaults: %+v", cfg)
				}
			},
		},
		{
			name: "beta channel and disabled",
			env: map[string]string{
				"HOMESTEAD_UPDATE_ENABLED":        "false",
				"HOMESTEAD_UPDATE_CHANNEL":        "beta",
				"HOMESTEAD_UPDATE_CHECK_INTERVAL": "15m",
			},
			check: func(t *testing.T, cfg Config) {
				if cfg.UpdateEnabled || cfg.UpdateChannel != "beta" || cfg.UpdateCheckInterval != 15*time.Minute || cfg.UpdateManifestURL != DefaultBetaUpdateManifestURL {
					t.Fatalf("unexpected config: %+v", cfg)
				}
			},
		},
		{
			name:    "invalid channel",
			env:     map[string]string{"HOMESTEAD_UPDATE_CHANNEL": "nightly"},
			wantErr: true,
		},
		{
			name:    "non-https manifest URL",
			env:     map[string]string{"HOMESTEAD_UPDATE_MANIFEST_URL": "http://example.com/manifest.json"},
			wantErr: true,
		},
		{
			name:    "interval too short",
			env:     map[string]string{"HOMESTEAD_UPDATE_CHECK_INTERVAL": "10s"},
			wantErr: true,
		},
		{
			name:    "invalid enabled bool",
			env:     map[string]string{"HOMESTEAD_UPDATE_ENABLED": "maybe"},
			wantErr: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for key, value := range test.env {
				t.Setenv(key, value)
			}
			cfg, err := Load()
			if (err != nil) != test.wantErr {
				t.Fatalf("Load() error = %v, wantErr %t", err, test.wantErr)
			}
			if !test.wantErr && test.check != nil {
				test.check(t, cfg)
			}
		})
	}
}

func TestIsDefaultManifestURL(t *testing.T) {
	for _, raw := range []string{"", DefaultUpdateManifestURL, DefaultBetaUpdateManifestURL} {
		if !IsDefaultManifestURL(raw) {
			t.Errorf("IsDefaultManifestURL(%q) = false, want true", raw)
		}
	}
	if IsDefaultManifestURL("https://mirror.example.com/manager-release.json") {
		t.Error("expected custom mirror URL not to be treated as default")
	}
}

func TestLoadLocalSuffixValidation(t *testing.T) {
	t.Setenv("HOMESTEAD_LOCAL_SUFFIX", "-DEV")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected valid local suffix, got %v", err)
	}
	if cfg.LocalSuffix != "-dev" {
		t.Fatalf("LocalSuffix = %q, want -dev", cfg.LocalSuffix)
	}
	for _, bad := range []string{"dev", "-bad.local", "-bad_char", "-"} {
		t.Setenv("HOMESTEAD_LOCAL_SUFFIX", bad)
		if _, err := Load(); err == nil {
			t.Fatalf("expected invalid HOMESTEAD_LOCAL_SUFFIX %q to fail", bad)
		}
	}
}
