package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockControllerElasticMaxCapacity(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	profile := filepath.Join(root, "profile.json")
	if err = os.WriteFile(profile, []byte(`{"lanes":{"heavy":{"max_concurrent":2,"elastic":{"max_slots":6}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, diagnostic := newControllerCapture(), newControllerCapture()
	var capacity, base, configured, configuredBase int
	var slots []int
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	code := runLockControllerCore(ctx, lockControllerOptions{
		Domain: uuid.NewString(), Lane: "heavy", Priority: wslock.PriorityNormal, Exclusive: true,
		LockRoot: root, ProfileFile: profile, Executable: self, Env: os.Environ(),
		Stdin: strings.NewReader(""), Stdout: out, Stderr: diagnostic, Payload: []string{self, "remote-fixture", "hold-env", "0"},
	}, nil, lockControllerHooks{
		Configured: func(n, b int, _ bool, _ map[string]wslock.DeclaredLane) { configured, configuredBase = n, b },
		Acquired: func(a *wslock.Lease) {
			capacity, base = a.Capacity, a.BaseSlots
			slots = append([]int(nil), a.Slots...)
		},
	})
	if code != 0 || capacity != 6 || base != 2 || configured != 6 || configuredBase != 2 || !reflect.DeepEqual(slots, []int{0, 1, 2, 3, 4, 5}) {
		t.Fatalf("code=%d capacity=%d base=%d configured=%d slots=%v stderr=%s", code, capacity, base, configured, slots, diagnostic.String())
	}
	scanner := bufio.NewScanner(strings.NewReader(out.String()))
	var env map[string]string
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &env) != nil {
		t.Fatal(out.String())
	}
	if env["WS_LOCK_CAPACITY"] != "6" || env["WS_LOCK_SLOTS"] != "0,1,2,3,4,5" {
		t.Fatal(env)
	}
}

func TestLockWakeStaticAcquisition(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	profile := filepath.Join(root, "profile.json")
	if err := os.WriteFile(profile, []byte(`{"lanes":{"heavy":{"max_concurrent":2}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	w := &lockWakes{}
	acquired := false
	out, diagnostic := newControllerCapture(), newControllerCapture()
	code := runLockControllerCore(context.Background(), lockControllerOptions{
		Domain: uuid.NewString(), Lane: "heavy", Priority: wslock.PriorityNormal,
		LockRoot: root, ProfileFile: profile, Executable: self, Env: os.Environ(),
		Stdin: strings.NewReader(""), Stdout: out, Stderr: diagnostic,
		Payload: []string{self, "remote-fixture", "hold-env", "0"},
	}, nil, lockControllerHooks{
		Configured: func(n, b int, _ bool, _ map[string]wslock.DeclaredLane) { w.configure(n, false, "", b) },
		Acquired: func(a *wslock.Lease) {
			acquired = true
			w.lease(a)
			raw, err := json.Marshal(w.body)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if a.Tier != "" {
				t.Errorf("static lease tier=%q", a.Tier)
			}
			for _, key := range []string{"tier", "base_capacity"} {
				if _, ok := fields[key]; ok {
					t.Errorf("static wake has %s: %s", key, raw)
				}
			}
		},
	})
	if code != 0 || !acquired {
		t.Fatalf("code=%d acquired=%v stderr=%s", code, acquired, diagnostic.String())
	}
}

func TestLockWakeElasticProjection(t *testing.T) {
	for _, elastic := range []bool{false, true} {
		w := &lockWakes{}
		capacity, base, tier := 2, 0, ""
		if elastic {
			capacity, base, tier = 6, 2, wslock.TierElastic
		}
		w.configure(capacity, false, "", base)
		w.lease(&wslock.Lease{Capacity: capacity, BaseSlots: 2, Tier: tier, Slot: capacity - 1})
		raw, err := json.Marshal(w.body)
		if err != nil {
			t.Fatal(err)
		}
		if w.body.Capacity != capacity || w.body.BaseCapacity != base || w.body.Tier != tier {
			t.Fatal(string(raw))
		}
		if !elastic && (strings.Contains(string(raw), "base_capacity") || strings.Contains(string(raw), "tier")) {
			t.Fatal(string(raw))
		}
	}
}
