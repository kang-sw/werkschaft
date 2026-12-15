package wsinbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func ageEmptyProbeDir(t *testing.T, dir string) {
	t.Helper()
	old := time.Unix(1, 0)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestProbeHeldEmpty(t *testing.T) {
	for _, tc := range []struct {
		name, body, suffix string
		want               bool
	}{
		{"interrupt", `{"interrupt":true}`, ".json", true},
		{"held", `{}`, ".json", false},
		{"malformed", `{`, ".json", false},
		{"cronMissingMarker", `{"interrupt":true}`, ".cron.json", false},
		{"cronInterrupt", `{"interrupt":true,"cron":{}}`, ".cron.json", true},
		{"cronHeld", `{"parts":["x"],"cron":{}}`, ".cron.json", false},
		{"oversize", strings.Repeat(" ", heldEmptyBytes) + `{"interrupt":true}`, ".json", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "20261215T000000.000000000Z-12345678"+tc.suffix), []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			ageEmptyProbeDir(t, dir)
			proof := ProbeHeldEmpty(dir)
			if (proof != nil) != tc.want {
				t.Fatalf("proof present = %v, want %v", proof != nil, tc.want)
			}
			if proof != nil && !proof() {
				t.Fatal("unchanged proof expired")
			}
		})
	}
}

func TestProbeHeldEmptyRecentTimestamp(t *testing.T) {
	dir := t.TempDir()
	// A future timestamp deterministically falls within the untrusted range,
	// independent of filesystem timestamp granularity and scheduler delays.
	future := time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(dir, future, future); err != nil {
		t.Fatal(err)
	}
	if ProbeHeldEmpty(dir) != nil {
		t.Fatal("untrusted timestamp produced proof")
	}
}

func TestProbeHeldEmptyLimits(t *testing.T) {
	for _, entries := range []bool{false, true} {
		t.Run(fmt.Sprint(entries), func(t *testing.T) {
			dir := t.TempDir()
			for i := 0; i < heldEmptyNames; i++ {
				name, body := fmt.Sprint(i), "ignored"
				if entries {
					name = fmt.Sprintf("20261215T000000.000000000Z-%08x.json", i)
					body = `{"interrupt":true}` + strings.Repeat(" ", heldEmptyBytes/4)
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ageEmptyProbeDir(t, dir)
			if ProbeHeldEmpty(dir) != nil {
				t.Fatal("exhausted budget produced proof")
			}
		})
	}
}

func TestProbeHeldEmptyShortCircuit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 64; i++ {
		name := fmt.Sprintf("20261215T000000.000000000Z-%08x.json", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ageEmptyProbeDir(t, dir)
	before := wsstate.FileIOCounters()["file_io_open"]
	if ProbeHeldEmpty(dir) != nil {
		t.Fatal("occupied inbox produced proof")
	}
	if got := wsstate.FileIOCounters()["file_io_open"] - before; got != 2 {
		t.Fatalf("opened %d files, want directory and first entry only", got)
	}
}

func TestProbeHeldEmptyFreshness(t *testing.T) {
	for _, change := range []string{"send", "replace", "mtime", "invalidate", "global"} {
		t.Run(change, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "inbox")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			ageEmptyProbeDir(t, dir)
			proof := ProbeHeldEmpty(dir)
			if proof == nil || !proof() {
				t.Fatal("empty inbox lacks proof")
			}
			switch change {
			case "send":
				send(t, dir, "new")
			case "replace":
				if err := os.Rename(dir, dir+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				ageEmptyProbeDir(t, dir)
			case "mtime":
				if err := os.WriteFile(filepath.Join(dir, "external"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "invalidate":
				InvalidateNames(dir)
			case "global":
				InvalidateNames()
			}
			if proof() {
				t.Fatal("changed inbox retained proof")
			}
		})
	}
}

func TestProbeHeldEmptyMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	proof := ProbeHeldEmpty(dir)
	if proof == nil || !proof() {
		t.Fatal("missing inbox lacks proof")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if proof() {
		t.Fatal("created inbox retained absence proof")
	}
}

func TestProbeHeldEmptySymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	ageEmptyProbeDir(t, dir)
	if ProbeHeldEmpty(dir) != nil {
		t.Fatal("symlink produced proof")
	}
	if ProbeHeldEmpty(filepath.Join(dir, "link")) != nil {
		t.Fatal("symlink directory produced proof")
	}
}
