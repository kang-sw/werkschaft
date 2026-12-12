package wslock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueIdentityCanonicalAndUnknown(t *testing.T) {
	root := t.TempDir()
	id := queueID(root, "machine-a", "linux")
	if len(id) != 64 || strings.Contains(id, "machine-a") {
		t.Fatal(id)
	}
	if id != queueID(filepath.Join(root, "."), "machine-a", "linux") {
		t.Fatal("unclean root")
	}
	if id == queueID(root, "machine-b", "linux") {
		t.Fatal("machine collision")
	}
	other := t.TempDir()
	if id == queueID(other, "machine-a", "linux") {
		t.Fatal("root collision")
	}
	for _, args := range [][2]string{{root, ""}, {"", "machine-a"}, {filepath.Join(root, "missing"), "machine-a"}} {
		if queueID(args[0], args[1], "linux") != "" {
			t.Fatal("unreliable evidence accepted")
		}
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Log("symlink unavailable:", err)
		return
	}
	if id != queueID(alias, "machine-a", "linux") {
		t.Fatal("symlink split queue")
	}
}
func TestValidatedLaneCapacity(t *testing.T) {
	for _, tc := range []struct {
		p     Profile
		lane  string
		known bool
	}{
		{Profile{}, "default", false},
		{Profile{Lanes: map[string]LaneProfile{}}, "default", true},
		{Profile{Lanes: map[string]LaneProfile{}}, "other", false},
		{Profile{Lanes: map[string]LaneProfile{"default": {MaxConcurrent: 65}}}, "default", false},
		{Profile{Lanes: map[string]LaneProfile{"other": {MaxConcurrent: 2}}}, "other", true},
	} {
		if got := tc.p.ValidatedLaneCapacity(tc.lane); got != tc.known {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}
