package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgySlotReauthClearsOnlyActiveAuthHoldAndReprobes(t *testing.T) {
	for _, active := range []bool{true, false} {
		t.Run(fmt.Sprintf("active=%v", active), func(t *testing.T) {
			d := newSlotReauthDaemon(t)
			slot, path, _ := addSlotReauthFixture(t, d, "agy", "work")
			script := agyLoginScript(t, filepath.Join(t.TempDir(), "input"), agyFinishOK)
			d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
				return "/bin/sh", []string{script}, nil
			}
			base := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)
			okJSON := validAgyFixtureJSON(base.Add(time.Hour).Format(time.RFC3339), base.Add(24*time.Hour).Format(time.RFC3339))
			s, countFile, _ := fakeAgyEnv(t, "cat <<'EOF'\n"+okJSON+"\nEOF")
			s.now = func() time.Time { return base }
			s.accountSlots = d.accountSlots
			d.planUsage = s
			t.Cleanup(func() { s.close(context.Background()) })
			activeID := "default"
			if active {
				activeID = "work"
				if err := d.accountSlots.SetActive("agy", "work"); err != nil {
					t.Fatal(err)
				}
			}
			s.invalidateSlots()
			s.mu.Lock()
			s.agyAuthHold = true
			s.agyStatus = agyStatusSignInRequired
			s.agyLastProbe = base
			s.mu.Unlock()
			started := startSlotReauth(t, d, "agy", "browser", true)
			waitSlotReauth(t, d, "AgY waiting for code", func(st accountSlotSignInStatus) bool { return st.StdinReady && st.AuthorizeURL != "" })
			finishSlotReauthInput(t, d, started.Attempt, agyTestCode)
			waitSlotReauth(t, d, "AgY refreshed", func(st accountSlotSignInStatus) bool { return st.State == "succeeded" })
			wstestutil.Wait(t, "AgY notification", func() (bool, string) { return d.accountRev.Load() > 0, "notification pending" })
			s.probes.Wait()
			s.mu.Lock()
			hold, status, groups := s.agyAuthHold, s.agyStatus, len(s.agyGroups)
			s.mu.Unlock()
			count := fakeAgyCallCount(countFile)
			if active {
				if hold || status == agyStatusSignInRequired || count != 1 || groups != 2 {
					t.Fatalf("active reauth: hold=%v status=%s probes=%d groups=%d", hold, status, count, groups)
				}
			} else if !hold || status != agyStatusSignInRequired || count != 0 {
				t.Fatalf("inactive reauth: hold=%v status=%s probes=%d", hold, status, count)
			}
			// The login helper supplied a valid, different token with an email;
			// metadata must retain the user's custom label in either case.
			if !wscred.SlotAuthReady("agy", slot.ConfigDir) {
				t.Fatal("AgY credential is not ready")
			}
			if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), agyTestTokenSecret) {
				t.Fatal("AgY login did not update the token in place")
			}
			assertSlotReauthMetadata(t, d, slot, activeID)
		})
	}
}

func TestAgySlotReauthGeminiSetupFailurePreservesSlotDir(t *testing.T) {
	d := newSlotReauthDaemon(t)
	slot, path, original := addSlotReauthFixture(t, d, "agy", "work")
	// A blocked .gemini path cannot simultaneously contain a ready token.
	// Move the prior tree aside and retain it under slotHome, then block setup;
	// the early failure must preserve both that tree and the blocking file.
	geminiDir := wscred.AgyGeminiDir(slot.ConfigDir)
	savedDir := geminiDir + ".saved"
	if err := os.Rename(geminiDir, savedDir); err != nil {
		t.Fatal(err)
	}
	blocker := []byte("existing setup blocker")
	if err := os.WriteFile(geminiDir, blocker, 0o600); err != nil {
		t.Fatal(err)
	}
	d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "must-not-launch", nil, nil
	}
	w := requestAccount(t, d, http.MethodPost, "slots/sign-in/start", `{"harness":"agy","slot_id":"work","reauth":true}`)
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "slot_dir_failed") {
		t.Fatalf("setup failure = %d %s", w.Code, w.Body.String())
	}
	assertSlotReauthBytes(t, geminiDir, blocker)
	assertSlotReauthBytes(t, filepath.Join(savedDir, "antigravity-cli", filepath.Base(path)), original)
	assertSlotReauthMetadata(t, d, slot, "default")
	if d.slotSignInBusyForSlot("agy", "work") {
		t.Fatal("setup failure armed an attempt")
	}
}
