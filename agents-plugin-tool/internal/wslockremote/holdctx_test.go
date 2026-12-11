package wslockremote

import (
	"errors"
	"strings"
	"testing"
)

func TestHoldContextParseAppendAndNesting(t *testing.T) {
	if entries, err := ParseHoldContext(""); err != nil || entries != nil {
		t.Fatal(entries, err)
	}
	entry := HoldEntry{Profile: "primary", Host: "host", RemoteRoot: "/cache", Lane: "", LeaseID: "lease"}
	raw, err := AppendHoldContext("", entry)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseHoldContext(raw)
	if err != nil || len(entries) != 1 || entries[0].Lane != "default" {
		t.Fatal(entries, err)
	}
	// The caller's profile name is deliberately absent from the key: an alias
	// resolves to exactly the same host/root/lane and cannot evade the guard.
	for _, profile := range []string{"primary", "alias"} {
		t.Run(profile, func(t *testing.T) {
			err := CheckHoldNestingEnv([]string{HoldContextEnv + "=" + raw}, "host", "/cache", "default")
			var nested *HoldNestingError
			if !errors.As(err, &nested) || nested.Code() != "hold_nesting" {
				t.Fatal(err)
			}
			for _, text := range []string{"primary", "host", "/cache", "default", "lease", "unlocked", "release the hold first"} {
				if !strings.Contains(err.Error(), text) {
					t.Fatal(err)
				}
			}
		})
	}
	for _, target := range [][3]string{{"host", "/cache", "other"}, {"host", "/other", "default"}, {"other", "/cache", "default"}} {
		if err := CheckHoldNesting(entries, target[0], target[1], target[2]); err != nil {
			t.Fatal(err)
		}
	}
	second := HoldEntry{Profile: "secondary", Host: "host", RemoteRoot: "/cache", Lane: "other", LeaseID: "next"}
	raw, err = AppendHoldContext(raw, second)
	if err != nil {
		t.Fatal(err)
	}
	entries, err = ParseHoldContext(raw)
	if err != nil || len(entries) != 2 || entries[0].LeaseID != "lease" || entries[1] != (HoldEntry{Profile: second.Profile, Host: second.Host, RemoteRoot: second.RemoteRoot, Lane: second.Lane, EffectiveLane: second.Lane, LeaseID: second.LeaseID}) {
		t.Fatal(entries, err)
	}
}

func TestHoldContextMalformed(t *testing.T) {
	for _, raw := range []string{"{", "null", "{}", "[null]", "[{}]", "[1]", "[] trailing", "[{\"profile\":\"p\",\"host\":\"h\",\"remote_root\":\"/r\",\"lane\":\"../bad\",\"lease_id\":\"l\"}]"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseHoldContext(raw); err == nil {
				t.Fatal("accepted malformed context")
			}
			if _, err := AppendHoldContext(raw, HoldEntry{}); err == nil {
				t.Fatal("append accepted malformed context")
			}
			if err := CheckHoldNestingEnv([]string{HoldContextEnv + "=" + raw}, "host", "/cache", "default"); err == nil {
				t.Fatal("guard ignored malformed context")
			}
		})
	}
}

func TestHoldContextEffectiveLane(t *testing.T) {
	for _, effective := range []string{"", "DEFAULT"} {
		e := HoldEntry{Profile: "p", Host: "h", RemoteRoot: "/r", Lane: "heavy", EffectiveLane: effective, LeaseID: "lease"}
		raw, err := AppendHoldContext("", e)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := ParseHoldContext(raw)
		if err != nil {
			t.Fatal(err)
		}
		want := "default"
		if effective == "" {
			want = "heavy"
		}
		if entries[0].EffectiveLane != want {
			t.Fatal(entries)
		}
		for _, lane := range []string{"heavy", want} {
			var nested *HoldNestingError
			if err := CheckHoldNesting(entries, "h", "/r", lane); !errors.As(err, &nested) {
				t.Fatal(lane, err)
			}
		}
		var nested *HoldNestingError
		if err := CheckEffectiveHoldNesting(entries, want); !errors.As(err, &nested) {
			t.Fatal(err)
		}
		if err := CheckEffectiveHoldNesting(entries, "light"); err != nil {
			t.Fatal(err)
		}
	}
	// Entries from older controllers omit effective_lane and compare by lane.
	if err := CheckEffectiveHoldNesting([]HoldEntry{{Lane: "default"}}, "default"); err == nil {
		t.Fatal("legacy entry ignored")
	}
	if err := CheckEffectiveHoldNesting(nil, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseHoldContext(`[{"profile":"p","host":"h","remote_root":"/r","lane":"heavy","effective_lane":"../bad","lease_id":"l"}]`); err == nil {
		t.Fatal("accepted invalid effective lane")
	}
}
