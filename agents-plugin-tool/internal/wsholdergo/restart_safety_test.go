package wsholdergo

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRecordRestartSafetyJSON(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value *bool
		want  bool
	}{
		{"absent", nil, true},
		{"true", boolPointer(true), true},
		{"false", boolPointer(false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := recordFixture(t)
			r.RestartSafe = tc.value
			encoded := mustJSON(t, r)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			field, exists := fields["restart_safe"]
			if exists != (tc.value != nil) || exists && string(field) != tc.name {
				t.Fatalf("restart_safe=%s present=%v", field, exists)
			}
			var decoded Record
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(r, decoded) || decoded.IsRestartSafe() != tc.want {
				t.Fatalf("restart safety did not round trip: %v", decoded.IsRestartSafe())
			}
			if err := decoded.Validate(decoded.Generation() + ".json"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func boolPointer(value bool) *bool { return &value }

// Discovery records are immutable, externally read blobs (storage type 5).
// All variants use the existing publication/read/retirement operations exactly;
// changing the serialized field adds zero file operations.
func TestRestartSafetyPublicationOperations(t *testing.T) {
	var baseline map[string]int
	for _, value := range []*bool{nil, boolPointer(true), boolPointer(false)} {
		root := t.TempDir()
		dir, err := initializeDir(root, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := recordFixture(t)
		r.RestartSafe = value
		counts := &operationCounts{}
		if err := publishRecord(dir, r, counts.observe); err != nil {
			t.Fatal(err)
		}
		got := counts.snapshot()
		if baseline == nil {
			baseline = got
		} else {
			wantOperations(t, got, baseline)
		}
		path := filepath.Join(dir, r.Generation()+".json")
		decoded, err := readRecord(path, nil)
		if err != nil || decoded.IsRestartSafe() != r.IsRestartSafe() {
			t.Fatalf("read safety=%v error=%v", decoded.IsRestartSafe(), err)
		}
		changed := decoded
		changed.RestartSafe = boolPointer(!r.IsRestartSafe())
		if err := guardedUnlink(dir, changed, nil); err == nil {
			t.Fatal("retirement ignored changed restart safety")
		}
		if err := guardedUnlink(dir, r, nil); err != nil {
			t.Fatalf("retirement compared pointer addresses: %v", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("retirement left record: %v", err)
		}
	}
	t.Logf("publication wrapper operations, absent/true/false: %v", baseline)
}

func TestServicePublishesRestartSafety(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value *bool
		want  bool
	}{
		{"default", nil, true},
		{"isolated", boolPointer(true), true},
		{"containing-job", boolPointer(false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			r, ended := serveDiscoveryOptionsFixture(t, ServeOptions{CacheDir: root, RestartSafe: tc.value})
			if r.RestartSafe == nil || r.IsRestartSafe() != tc.want {
				t.Fatalf("published restart safety=%v", r.IsRestartSafe())
			}
			entries, err := Discover(testContext(t), DiscoveryOptions{CacheDir: root})
			if err != nil || len(entries) != 1 || !entries[0].Authenticated || entries[0].Record.IsRestartSafe() != tc.want {
				t.Fatalf("discovered restart safety lost: entries=%d err=%v", len(entries), err)
			}
			client, err := Attach(testContext(t), r)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			fixtureShutdown(t, client)
			wstestutil.WaitSignal(t, "service with explicit restart safety retired", ended)
		})
	}
}
