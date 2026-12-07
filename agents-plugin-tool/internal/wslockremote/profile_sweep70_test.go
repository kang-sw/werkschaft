package wslockremote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateProfileNameReservesLocalCaseInsensitively(t *testing.T) {
	for _, reserved := range []string{"local", "Local", "LOCAL", "lOcAl"} {
		if err := ValidateProfileName(reserved); err == nil {
			t.Fatalf("ValidateProfileName(%q) succeeded, want reserved error", reserved)
		}
		raw, err := json.Marshal(map[string]Profile{reserved: {Host: "build-host", RemoteRoot: "/srv/build"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseProfiles(string(raw)); err == nil {
			t.Fatalf("ParseProfiles accepted reserved profile name %q", reserved)
		}
		if err := ValidateProfilesJSON(string(raw)); err == nil {
			t.Fatalf("ValidateProfilesJSON accepted reserved profile name %q", reserved)
		}
	}
	for _, allowed := range []string{"local-1", "localhost", "my_local", "local.build"} {
		if err := ValidateProfileName(allowed); err != nil {
			t.Fatalf("ValidateProfileName(%q) failed: %v", allowed, err)
		}
	}
}

func TestEffectiveTimeoutSecExplicitPresence(t *testing.T) {
	p := Profile{Host: "build-host", RemoteRoot: "/srv/build", DefaultTimeoutSec: 45}
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"legacy_zero_uses_default", p.EffectiveTimeoutSec(0), 45},
		{"legacy_nonzero_overrides", p.EffectiveTimeoutSec(12), 12},
		{"explicit_unset_zero_uses_default", p.EffectiveTimeoutSec(0, false), 45},
		{"explicit_unset_nonzero_retains_nonzero", p.EffectiveTimeoutSec(12, false), 12},
		{"explicit_set_zero_disables_default", p.EffectiveTimeoutSec(0, true), 0},
		{"explicit_set_nonzero_overrides", p.EffectiveTimeoutSec(19, true), 19},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("EffectiveTimeoutSec = %d, want %d", tc.got, tc.want)
			}
		})
	}
	if err := ValidateProfileName("Local"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("unexpected error for Local: %v", err)
	}
}
