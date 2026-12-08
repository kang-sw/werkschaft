package wsinbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCompleteReadersWithinWarmListingsAndFreshness(t *testing.T) {
	for _, drained := range []bool{false, true} {
		label := "held"
		if drained {
			label = "drained"
		}
		t.Run(label, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "inbox")
			read := HeldCompleteWithin
			fresh := HeldComplete
			folder := dir
			if drained {
				read, fresh, folder = DrainedCompleteWithin, DrainedComplete, DrainedDir(dir)
			}
			check := func(want int) {
				t.Helper()
				got, complete, err := read(dir, time.Hour)
				if err != nil || !complete || len(got) != want {
					t.Fatalf("records = %v, complete=%t, err=%v; want %d", got, complete, err, want)
				}
			}
			check(0)
			beforeStats, beforeReads := statCount(), readDirs()
			for range 10 {
				check(0)
			}
			if statCount() != beforeStats || readDirs() != beforeReads {
				t.Fatal("warm absent listing touched disk")
			}
			send(t, dir, "first")
			if drained {
				if _, err := Drain(dir); err != nil {
					t.Fatal(err)
				}
			}
			check(1) // No clock advance: local send/drain must invalidate absence.
			beforeStats, beforeReads = statCount(), readDirs()
			for range 10 {
				check(1)
			}
			if statCount() != beforeStats || readDirs() != beforeReads {
				t.Fatal("warm nonempty listing used stat or read_dir")
			}
			external := filepath.Join(folder, "20261201T000000.000000000Z-0123abcd.json")
			if err := os.WriteFile(external, []byte(`{"schemaVersion":1,"parts":["external"]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			check(1) // Only opt-in reads may defer an unannounced external write.
			if got, complete, err := fresh(dir); err != nil || !complete || len(got) != 2 {
				t.Fatalf("authoritative read missed external delivery: %v, %t, %v", got, complete, err)
			}
			if err := os.Remove(external); err != nil {
				t.Fatal(err)
			}
			InvalidateNames(folder) // An external nudge also expires a warm listing.
			check(1)
		})
	}
}

func TestRecordCronClaimInvalidatesRevision(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "inbox")
	if _, _, err := Send(dir, cronEntry("scheduled input"), time.Now()); err != nil {
		t.Fatal(err)
	}
	held, err := Held(dir)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := ClaimInputs(dir, held)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if _, err := ClaimNamesWithin(dir, time.Hour); err != nil {
		t.Fatal(err)
	}
	revision := Revision(dir)
	claimed[0].CronClaim = CronClaimAuthorized
	if err := RecordCronClaim(dir, claimed[0]); err != nil {
		t.Fatal(err)
	}
	if Revision(dir) == revision {
		t.Fatal("same-name disposition replacement retained the derived-view revision")
	}
	got, complete, err := PendingClaimsWithinComplete(dir, time.Hour, nil)
	if err != nil || !complete || len(got) != 1 || got[0].CronClaim != CronClaimAuthorized {
		t.Fatalf("pending disposition = %v, %t, %v", got, complete, err)
	}
	if err := AcknowledgeClaims(dir, []string{claimed[0].Name}); err != nil {
		t.Fatal(err)
	}
	if got, err := ClaimNamesWithin(dir, time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("acknowledged claims = %v, %v", got, err)
	}
}
