package config

import (
	"net/netip"
	"reflect"
	"testing"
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
