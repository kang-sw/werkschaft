package wsinbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestDrainedNamesVsWithinUnannouncedExternalChanges covers authoritative
// DrainedNames (used at maxAge 0 by MCP whiteboard dispatch capture and
// direct-update stampInputs) against opt-in DrainedNamesWithin(dir, 5s) when
// a settled drained listing is warm and an external process adds or removes an
// entry without an in-process write or InvalidateNames nudge.
func TestDrainedNamesVsWithinUnannouncedExternalChanges(t *testing.T) {
	const (
		maxAge = 5 * time.Second
		first  = "20261224T050000.000000000Z-aaaa1111.json"
		second = "20261224T050001.000000000Z-bbbb2222.json"
	)

	writeDrained := func(t *testing.T, drained, name string) {
		t.Helper()
		path := filepath.Join(drained, name)
		if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"parts":["external"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	assertCall := func(t *testing.T, label string, call func() ([]string, error), want []string, wantStats, wantReads int64) {
		t.Helper()
		statsBefore, readsBefore := statCount(), readDirs()
		got, err := call()
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", label, err)
		}
		gotStats, gotReads := statCount()-statsBefore, readDirs()-readsBefore
		if !slices.Equal(got, want) {
			t.Fatalf("%s: names = %v, want %v", label, got, want)
		}
		if gotStats != wantStats || gotReads != wantReads {
			t.Fatalf("%s: stats=%d readDirs=%d, want %d/%d", label, gotStats, gotReads, wantStats, wantReads)
		}
	}

	for _, tc := range []struct {
		name    string
		initial []string
		mutate  func(t *testing.T, drained string)
		after   []string
	}{
		{
			name:    "external_addition",
			initial: []string{first},
			mutate: func(t *testing.T, drained string) {
				t.Helper()
				writeDrained(t, drained, second)
			},
			after: []string{first, second},
		},
		{
			name:    "external_removal",
			initial: []string{first, second},
			mutate: func(t *testing.T, drained string) {
				t.Helper()
				if err := os.Remove(filepath.Join(drained, first)); err != nil {
					t.Fatal(err)
				}
			},
			after: []string{second},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
			prevNow := namesNow
			namesNow = func() time.Time { return now }
			t.Cleanup(func() { namesNow = prevNow })

			dir := filepath.Join(t.TempDir(), "inbox")
			drained := DrainedDir(dir)
			if err := os.MkdirAll(drained, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, name := range tc.initial {
				writeDrained(t, drained, name)
			}
			settled := now.Add(-time.Hour)
			settle(t, settled, drained)

			within := func() ([]string, error) { return DrainedNamesWithin(dir, maxAge) }
			authoritative := func() ([]string, error) { return DrainedNames(dir) }

			// Cold fill populates a modTrusted listing.
			assertCall(t, "cold DrainedNamesWithin", within, tc.initial, 1, 1)

			// Unchanged warm window: opt-in skips stat; authoritative stats once without relisting.
			now = now.Add(maxAge - time.Second)
			assertCall(t, "warm unchanged DrainedNamesWithin", within, tc.initial, 0, 0)
			assertCall(t, "unchanged settled DrainedNames", authoritative, tc.initial, 1, 0)

			// Unannounced external mutation with an explicit advanced settled directory stamp.
			tc.mutate(t, drained)
			settle(t, settled.Add(10*time.Second), drained)
			now = now.Add(maxAge - time.Second)

			// Within 5s of DrainedNames' refresh, opt-in returns the stale cached listing with zero I/O.
			assertCall(t, "warm stale DrainedNamesWithin", within, tc.initial, 0, 0)
			// maxAge 0 stats the directory, detects the new stamp, relists once, and refreshes the cache.
			assertCall(t, "authoritative DrainedNames", authoritative, tc.after, 1, 1)
			// Subsequent opt-in reads observe the refreshed listing with zero I/O.
			assertCall(t, "refreshed warm DrainedNamesWithin", within, tc.after, 0, 0)
		})
	}
}
