package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAgySlotsAddRejectsUnmanagedFolder(t *testing.T) {
	env := newAgySignInEnv(t, "/bin/true")
	folder := t.TempDir()
	body := `{"harness":"agy","slot_id":"alias","label":"Alias","config_dir":` + strconv.Quote(folder) + `}`
	w := requestAccount(t, env.d, http.MethodPost, "slots/add", body)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"unmanaged_slot_unsupported"`) {
		t.Fatalf("slots/add agy = %d %s, want 400 unmanaged_slot_unsupported", w.Code, w.Body.String())
	}
	if _, ok := env.d.accountSlots.ResolveSlot("agy", "alias"); ok {
		t.Fatal("rejected add registered an agy slot")
	}
}

func TestAgyAuthSnapshotFollowsActiveSlot(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	s, _, _ := fakeAgyEnv(t, "exit 0")
	t.Cleanup(func() { s.close(context.Background()) })
	if got := s.agyAuthState().SlotID; got != "default" {
		t.Fatalf("default-active SlotID = %q, want default", got)
	}
	wireAgySlots(t, s, "work", "other")
	s.seedSlots()
	if got := s.agyAuthState().SlotID; got != "work" {
		t.Fatalf("named-active SlotID = %q, want work", got)
	}
	if err := s.accountSlots.SetActive("agy", "other"); err != nil {
		t.Fatal(err)
	}
	s.invalidateSlots()
	if got := s.agyAuthState().SlotID; got != "other" {
		t.Fatalf("after switch SlotID = %q, want other", got)
	}
}

func TestAgyHarnessAuthStartBlockedWhileNamedSlotActive(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	s, countFile, _ := fakeAgyEnv(t, "exit 0")
	t.Cleanup(func() { s.close(context.Background()) })
	wireAgySlots(t, s, "work")
	s.seedSlots()

	d := authFixture(t)
	d.planUsage = s
	t.Cleanup(d.harnessAuth.stop)

	w := requestAccount(t, d, http.MethodPost, "harness-auth/start", `{"harness":"agy"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"harness_auth_slot_active"`) {
		t.Fatalf("harness-auth/start with a named slot active = %d %s", w.Code, w.Body.String())
	}
	if got := fakeAgyCallCount(countFile); got != 0 {
		t.Fatalf("blocked sign-in spawned agy %d time(s)", got)
	}
	var st struct {
		Providers []harnessAuthSnapshot `json:"providers"`
	}
	sw := requestAccount(t, d, http.MethodGet, "harness-auth/status", "")
	if err := json.Unmarshal(sw.Body.Bytes(), &st); err != nil || len(st.Providers) != 1 || st.Providers[0].SlotID != "work" {
		t.Fatalf("status providers = %s (err=%v), want slot_id work", sw.Body.String(), err)
	}
}

func TestPlanUsageAgyStaleProbeDroppedWhenGenerationAdvances(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	s, countFile, _ := fakeAgyEnv(t, "sleep 1\ncat <<'EOF'\n"+validAgyFixtureJSON("2026-11-19T17:00:00Z", "2026-11-26T12:00:00Z")+"\nEOF")
	t.Cleanup(func() { s.close(context.Background()) })
	wireAgySlots(t, s, "a", "b")
	s.seedSlots()

	s.refresh(context.Background(), true)
	for deadline := time.Now().Add(5 * time.Second); fakeAgyCallCount(countFile) < 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("probe for slot a never started")
		}
	}
	s.mu.Lock()
	genBefore := s.agyGen
	s.mu.Unlock()

	if err := s.accountSlots.SetActive("agy", "b"); err != nil {
		t.Fatal(err)
	}
	s.invalidateSlots()
	s.probes.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agyGen <= genBefore || s.agySlotID != "b" {
		t.Fatalf("generation did not advance: gen %d->%d slot=%q", genBefore, s.agyGen, s.agySlotID)
	}
	if len(s.agyGroups) != 0 || s.agyProbed {
		t.Fatalf("stale slot-a probe result landed on slot b: groups=%d probed=%v", len(s.agyGroups), s.agyProbed)
	}
}
