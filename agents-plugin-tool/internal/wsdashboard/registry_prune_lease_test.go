package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// External publication bypasses WriteRegistration's in-process invalidation.
func externalRegistrationReplacement(t *testing.T, dir string, reg Registration) func() {
	t.Helper()
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(t.TempDir(), "registration.json")
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := wsstate.AtomicReplaceFile(tmp, RegistrationPath(dir, reg.ReplyID)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPruneRegistrationsSeesExternalResumeWithinLease(t *testing.T) {
	for _, daemon := range []bool{false, true} {
		name := "legacy"
		if daemon {
			name = "daemon-final-check"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Now().UTC().Truncate(time.Second)
			old := now.Add(-RegistryRetention - time.Hour)
			row := Registration{ReplyID: "externalresume", Project: "/project", RegisteredAt: stampFor(old), HeartbeatAt: stampFor(old)}
			if err := WriteRegistration(dir, row); err != nil {
				t.Fatal(err)
			}
			retained := filepath.Join(SessionDir(dir, row.ReplyID), "retained-data")
			if err := os.WriteFile(retained, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			ageRegistration(t, dir, row.ReplyID)
			if _, err := ReadRegistrations(dir); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadRegistration(dir, row.ReplyID); err != nil || got.HeartbeatAt != row.HeartbeatAt {
				t.Fatalf("warm expired registration=%+v %v", got, err)
			}
			resumed := row
			resumed.HeartbeatAt = stampFor(now)
			replace := externalRegistrationReplacement(t, dir, resumed)
			swapped := false
			var pruned int
			if daemon {
				original := registrationListedNow
				t.Cleanup(func() { registrationListedNow = original })
				// The directory stamp was sampled before this clock seam. Publish the
				// external resume now, so the listing returns its cached expired row.
				registrationListedNow = func() time.Time {
					if !swapped {
						replace()
						swapped = true
					}
					return now
				}
				pruned = pruneRegistrationsWith(dir, now, RegistryRetention,
					func(string) (agentRecordEnd, bool) { return agentRecordEnd{}, false },
					func(string, bool) bool { t.Fatal("resumed session reached removal callback"); return false }, nil)
				if !swapped {
					t.Fatal("external replacement did not run at the listing boundary")
				}
			} else {
				replace()
				// Prove this fixture still has the expired leased answer. Only the
				// authoritative retention read may decide to keep the resumed directory.
				if got, err := ReadRegistration(dir, row.ReplyID); err != nil || got.HeartbeatAt != row.HeartbeatAt {
					t.Fatalf("fixture did not retain expired lease: %+v %v", got, err)
				}
				pruned = PruneRegistrations(dir, now, RegistryRetention)
			}
			if pruned != 0 {
				t.Fatalf("pruned resumed session: count=%d", pruned)
			}
			if raw, err := os.ReadFile(retained); err != nil || string(raw) != "keep" {
				t.Fatalf("retained data=%q %v", raw, err)
			}
			if got, err := readRegistration(dir, row.ReplyID, 0); err != nil || got.HeartbeatAt != resumed.HeartbeatAt {
				t.Fatalf("resumed registration=%+v %v", got, err)
			}
		})
	}
}
