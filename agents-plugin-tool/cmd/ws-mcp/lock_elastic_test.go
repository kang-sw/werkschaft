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
	var capacity, base, configured int
	var slots []int
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	code := runLockControllerCore(ctx, lockControllerOptions{
		Domain: uuid.NewString(), Lane: "heavy", Priority: wslock.PriorityNormal, Exclusive: true,
		LockRoot: root, ProfileFile: profile, Executable: self, Env: os.Environ(),
		Stdin: strings.NewReader(""), Stdout: out, Stderr: diagnostic, Payload: []string{self, "remote-fixture", "hold-env", "0"},
	}, nil, lockControllerHooks{
		Configured: func(n int, _ bool) { configured = n },
		Acquired: func(a *wslock.Lease) {
			capacity, base = a.Capacity, a.BaseSlots
			slots = append([]int(nil), a.Slots...)
		},
	})
	if code != 0 || capacity != 6 || base != 2 || configured != 2 || !reflect.DeepEqual(slots, []int{0, 1, 2, 3, 4, 5}) {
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
