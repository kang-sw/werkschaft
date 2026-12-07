package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// wireAgySlots attaches a registry with one managed agy slot per id and makes
// the first id active; the returned map gives each slot's home directory.
func wireAgySlots(t *testing.T, s *planUsageStore, ids ...string) map[string]string {
	t.Helper()
	root := t.TempDir()
	reg := wscred.NewAccountSlotRegistry(filepath.Join(root, wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	dirs := map[string]string{}
	for _, id := range ids {
		dir := filepath.Join(root, "agy", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: id, Harness: "agy", Label: id, ConfigDir: dir, Managed: true}); err != nil {
			t.Fatalf("AddSlot(%s): %v", id, err)
		}
		tokenDir := wscred.AgyCLIDir(dir)
		if err := os.MkdirAll(tokenDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tokenDir, "antigravity-oauth-token"), []byte(`{"token":"fixture"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		dirs[id] = dir
	}
	if len(ids) > 0 {
		if err := reg.SetActive("agy", ids[0]); err != nil {
			t.Fatalf("SetActive: %v", err)
		}
	}
	s.accountSlots = reg
	return dirs
}

func TestAgyProbeEnvSlotOverride(t *testing.T) {
	base := []string{"PATH=/bin", "HOME=/real", "USERPROFILE=/real", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=0"}
	count := func(env []string, name string, fold bool) (n int, last string) {
		for _, e := range env {
			if envNameMatch(envEntryName(e), name, fold) {
				n++
				last = e
			}
		}
		return n, last
	}
	t.Run("slot home overrides", func(t *testing.T) {
		env := agyProbeEnv(base, "/slot/home", false)
		for name, want := range map[string]string{
			"HOME":                             "HOME=/slot/home",
			"USERPROFILE":                      "USERPROFILE=/slot/home",
			"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
			"AGY_CLI_DISABLE_AUTO_UPDATE":      "AGY_CLI_DISABLE_AUTO_UPDATE=true",
		} {
			if n, got := count(env, name, false); n != 1 || got != want {
				t.Fatalf("%s: n=%d got=%q want %q (env=%v)", name, n, got, want, env)
			}
		}
	})
	t.Run("empty home leaves default account env untouched", func(t *testing.T) {
		env := agyProbeEnv(base, "", false)
		if n, got := count(env, "HOME", false); n != 1 || got != "HOME=/real" {
			t.Fatalf("HOME changed: %v", env)
		}
		if _, got := count(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", false); got != "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=0" {
			t.Fatalf("file-token env must not be forced for the default account: %v", env)
		}
	})
	t.Run("windows folding replaces odd-case spellings", func(t *testing.T) {
		env := agyProbeEnv([]string{"Path=C:\\x", "Home=C:\\real", "userprofile=C:\\real"}, `C:\slot`, true)
		if n, got := count(env, "HOME", true); n != 1 || got != `HOME=C:\slot` {
			t.Fatalf("HOME not folded: %v", env)
		}
		if n, got := count(env, "USERPROFILE", true); n != 1 || got != `USERPROFILE=C:\slot` {
			t.Fatalf("USERPROFILE not folded: %v", env)
		}
	})
}

func TestPlanUsageAgyProbeRunsWithActiveSlotHome(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	s, countFile, argsFile := fakeAgyEnv(t, "cat <<'EOF'\n"+validAgyFixtureJSON("2026-11-19T17:00:00Z", "2026-11-26T12:00:00Z")+"\nEOF")
	dirs := wireAgySlots(t, s, "work")

	s.refresh(context.Background(), true)
	s.probes.Wait()
	if fakeAgyCallCount(countFile) != 1 {
		t.Fatalf("probe count = %d, want 1", fakeAgyCallCount(countFile))
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "HOME="+dirs["work"]) {
		t.Fatalf("probe did not run with the slot HOME %q: %s", dirs["work"], raw)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agySlotID != "work" || len(s.agyGroups) == 0 {
		t.Fatalf("slot=%q groups=%d, want work with groups", s.agySlotID, len(s.agyGroups))
	}
	if s.agyLastSaved != nil {
		t.Fatalf("a non-default slot's groups must not be persisted")
	}
	if got := s.agyStampSlotLocked(); got != "work" {
		t.Fatalf("history stamp = %q, want work", got)
	}
}

func TestPlanUsageAgyDefaultSlotPersistsAndStampsEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	s, _, _ := fakeAgyEnv(t, "cat <<'EOF'\n"+validAgyFixtureJSON("2026-11-19T17:00:00Z", "2026-11-26T12:00:00Z")+"\nEOF")
	s.refresh(context.Background(), true)
	s.probes.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agyLastSaved == nil {
		t.Fatalf("default account groups must be persisted")
	}
	if got := s.agyStampSlotLocked(); got != "" {
		t.Fatalf("default history stamp = %q, want empty", got)
	}
}

func TestSyncAgySlotLockedResets(t *testing.T) {
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.mu.Lock()
	defer s.mu.Unlock()

	s.agyGroups = []planUsageEntry{{Group: "gemini"}}
	if s.syncAgySlotLocked(wscred.DefaultAccountSlotID, "") {
		t.Fatal("first sync with the default slot must keep the startup cache")
	}
	if len(s.agyGroups) != 1 || s.agyGen != 0 {
		t.Fatalf("startup cache dropped: groups=%d gen=%d", len(s.agyGroups), s.agyGen)
	}
	if s.syncAgySlotLocked(wscred.DefaultAccountSlotID, "") {
		t.Fatal("unchanged key must not reset")
	}

	cancelled := false
	s.agyProbeCancel = func() { cancelled = true }
	s.agyStatus = "usage unavailable"
	s.agyAuthHold = true
	s.agyProbing = true
	s.agyProbed = true
	s.agyLastProbe = time.Now()
	if !s.syncAgySlotLocked("work", "/slot/work") {
		t.Fatal("slot change must reset")
	}
	if !cancelled || s.agyProbeCancel != nil {
		t.Fatalf("in-flight probe not cancelled: cancelled=%v", cancelled)
	}
	if s.agyGen != 1 || len(s.agyGroups) != 0 || s.agyStatus != "" || s.agyAuthHold || s.agyProbing || s.agyProbed || !s.agyLastProbe.IsZero() {
		t.Fatalf("incomplete reset: %+v", s)
	}
	if s.syncAgySlotLocked("work", "/slot/work") {
		t.Fatal("unchanged slot must not reset again")
	}
	if !s.syncAgySlotLocked("work", "/slot/moved") {
		t.Fatal("a changed slot home must reset")
	}
	if s.agyGen != 2 {
		t.Fatalf("gen = %d, want 2", s.agyGen)
	}
}

func TestSyncAgySlotLockedRestoresDefaultGroupsOnReturn(t *testing.T) {
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agyGroups = []planUsageEntry{{Group: "gemini"}}
	s.syncAgySlotLocked(wscred.DefaultAccountSlotID, "")
	s.syncAgySlotLocked("work", "/slot/work")
	s.agyGroups = []planUsageEntry{{Group: "claude_gpt"}, {Group: "other"}}
	s.syncAgySlotLocked("other", "/slot/other")
	if len(s.agyGroups) != 0 {
		t.Fatalf("named slot inherited groups: %+v", s.agyGroups)
	}
	if !s.syncAgySlotLocked(wscred.DefaultAccountSlotID, "") {
		t.Fatal("switch back to default must reset")
	}
	if len(s.agyGroups) != 1 || s.agyGroups[0].Group != "gemini" {
		t.Fatalf("default groups not restored on return: %+v", s.agyGroups)
	}
	if s.agyProbed || s.agyStatus != "" || s.agyAuthHold {
		t.Fatalf("probe state not reset on return: probed=%v status=%q hold=%v", s.agyProbed, s.agyStatus, s.agyAuthHold)
	}
}

func TestSyncAgySlotLockedFirstNonDefaultResets(t *testing.T) {
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agyGroups = []planUsageEntry{{Group: "gemini"}}
	if !s.syncAgySlotLocked("work", "/slot/work") {
		t.Fatal("first sync landing on a non-default slot must drop the default cache")
	}
	if len(s.agyGroups) != 0 {
		t.Fatal("default account groups leaked into the slot")
	}
}

func TestInvalidateSlotsResetsAgyOnSwitch(t *testing.T) {
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	wireAgySlots(t, s, "work", "other")
	s.seedSlots()
	s.mu.Lock()
	s.agyGroups = []planUsageEntry{{Group: "gemini"}}
	gen := s.agyGen
	s.mu.Unlock()

	s.invalidateSlots()
	s.mu.Lock()
	if s.agyGen != gen || len(s.agyGroups) != 1 {
		t.Fatalf("invalidate without a switch must keep state: gen=%d groups=%d", s.agyGen, len(s.agyGroups))
	}
	s.mu.Unlock()

	if err := s.accountSlots.SetActive("agy", "other"); err != nil {
		t.Fatal(err)
	}
	s.invalidateSlots()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agySlotID != "other" || s.agyGen != gen+1 || len(s.agyGroups) != 0 {
		t.Fatalf("switch not applied: slot=%q gen=%d groups=%d", s.agySlotID, s.agyGen, len(s.agyGroups))
	}
}

func TestPlanUsageAgyBilledLatchIsPerSlot(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	billed := `{"status":"SUCCESS","num_turns":1,"conversation_id":"","command":{"name":"usage","data":{"groups":[]}}}`
	s, countFile, _ := fakeAgyEnv(t, "cat <<'EOF'\n"+billed+"\nEOF")
	s.now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	wireAgySlots(t, s, "a", "b")

	s.refresh(context.Background(), true)
	s.probes.Wait()
	if fakeAgyCallCount(countFile) != 1 {
		t.Fatalf("slot a probe count = %d, want 1", fakeAgyCallCount(countFile))
	}
	clockMu.Lock()
	now = now.Add(30 * time.Minute)
	clockMu.Unlock()
	s.refresh(context.Background(), true)
	s.probes.Wait()
	if fakeAgyCallCount(countFile) != 1 {
		t.Fatalf("slot a latch did not hold: count=%d", fakeAgyCallCount(countFile))
	}

	if err := s.accountSlots.SetActive("agy", "b"); err != nil {
		t.Fatal(err)
	}
	s.refresh(context.Background(), true)
	s.probes.Wait()
	if fakeAgyCallCount(countFile) != 2 {
		t.Fatalf("slot b must not inherit slot a's latch: count=%d", fakeAgyCallCount(countFile))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.agyBilledLatch["a"] || !s.agyBilledLatch["b"] {
		t.Fatalf("latches = %v, want both slots latched independently", s.agyBilledLatch)
	}
}

func TestProjectHistoryKeepsUnstampedAgySamplesForDefaultOnly(t *testing.T) {
	const reset = int64(1_800_000_000_000)
	mk := func(h, slot string, asOf int64) planUsageHistoryRecord {
		return planUsageHistoryRecord{Sample: planUsageSample{Harness: h, Group: "gemini", Kind: "5h", Source: "src", SlotID: slot, ResetsAt: reset, AsOf: asOf, Percent: 10}}
	}
	entry := func(h string) planUsageEntry {
		return planUsageEntry{Harness: h, Group: "gemini", Source: "src", AsOf: 100, Windows: []planUsageWindow{{Kind: "5h", Percent: 20, ResetsAt: reset, AsOf: 100}}}
	}
	slotsOf := func(samples []planUsageSample) string {
		var ids []string
		for _, s := range samples {
			ids = append(ids, s.Harness+":"+s.SlotID)
		}
		return strings.Join(ids, ",")
	}

	agy := []planUsageHistoryRecord{mk("agy", "", 1), mk("agy", "work", 2)}
	if got := slotsOf(projectPlanUsageHistoryForSlots(agy, []planUsageEntry{entry("agy")}, map[string]string{"agy": "work"}, false)); got != "agy:work" {
		t.Fatalf("named agy slot view = %q, want only its own stamped sample", got)
	}
	if got := slotsOf(projectPlanUsageHistoryForSlots(agy, []planUsageEntry{entry("agy")}, map[string]string{"agy": "default"}, false)); got != "agy:" {
		t.Fatalf("default agy view = %q, want only the unstamped default sample", got)
	}

	// Legacy swap-style harnesses keep treating unstamped samples as the active slot's.
	legacy := []planUsageHistoryRecord{mk("codex", "", 1)}
	if got := slotsOf(projectPlanUsageHistoryForSlots(legacy, []planUsageEntry{entry("codex")}, map[string]string{"codex": "work"}, false)); got != "codex:" {
		t.Fatalf("non-agy unstamped sample dropped for a named slot: %q", got)
	}
}

func TestClassifyActiveSlotsNeverTreatsAgyAsGPT(t *testing.T) {
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, gptHarness, gptActive := s.classifyActiveSlotsLocked(map[string]string{"agy": "work"})
	if gptHarness != "" || gptActive != "" {
		t.Fatalf("agy classified as gpt slot: %q/%q", gptHarness, gptActive)
	}
	_, _, gptHarness, gptActive = s.classifyActiveSlotsLocked(map[string]string{"agy": "work", "codex": "cx"})
	if gptHarness != "codex" || gptActive != "cx" {
		t.Fatalf("codex must stay the gpt slot next to agy: %q/%q", gptHarness, gptActive)
	}
	if got := s.activeSlotForHarnessLocked("agy"); got != s.agySlotID {
		t.Fatalf("activeSlotForHarnessLocked(agy) = %q, want agySlotID %q", got, s.agySlotID)
	}
}

func TestPlanUsageAgySlotKeyedGroupsSurviveSwitchesAndQuotaResetAtForSlot(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	defReset := now.Add(3 * time.Hour).UnixMilli()
	workReset := now.Add(5 * time.Hour).UnixMilli()

	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.now = func() time.Time { return now }
	s.readFile = func(string) ([]byte, error) {
		t.Fatalf("quotaResetAtForSlot must never perform disk reads")
		return nil, nil
	}
	dirs := wireAgySlots(t, s, "work", "personal")
	// Start on default slot.
	if err := s.accountSlots.SetActive("agy", wscred.DefaultAccountSlotID); err != nil {
		t.Fatal(err)
	}
	s.seedSlots()

	s.mu.Lock()
	// Populate exhausted default slot groups.
	s.agyGroups = []planUsageEntry{{
		Harness: "agy",
		Group:   "gemini",
		Windows: []planUsageWindow{{Kind: "five_hour", Percent: 100, ResetsAt: defReset}},
	}}
	// Switch to work slot (stashes default groups).
	if !s.syncAgySlotLocked("work", dirs["work"]) {
		t.Fatal("expected reset switching default -> work")
	}
	if len(s.agyGroups) != 0 {
		t.Fatalf("work slot should start empty, got %+v", s.agyGroups)
	}
	// Populate healthy work slot groups (20% gemini, 100% claude_gpt).
	s.agyGroups = []planUsageEntry{
		{
			Harness: "agy",
			Group:   "gemini",
			Windows: []planUsageWindow{{Kind: "five_hour", Percent: 20, ResetsAt: workReset}},
		},
		{
			Harness: "agy",
			Group:   "claude_gpt",
			Windows: []planUsageWindow{{Kind: "five_hour", Percent: 100, ResetsAt: workReset}},
		},
	}
	// Switch to personal slot (stashes work groups without losing default).
	if !s.syncAgySlotLocked("personal", dirs["personal"]) {
		t.Fatal("expected reset switching work -> personal")
	}
	if len(s.agyGroups) != 0 {
		t.Fatalf("personal slot should start empty, got %+v", s.agyGroups)
	}
	s.mu.Unlock()

	// While personal is active, slot-scoped quotaResetAtForSlot still distinguishes
	// exhausted default vs healthy work (gemini) vs exhausted work (claude_gpt)!
	if got := s.quotaResetAtForSlot("agy", wscred.DefaultAccountSlotID, "gemini-2.5-pro"); got != defReset {
		t.Fatalf("default gemini reset = %d, want %d", got, defReset)
	}
	if got := s.quotaResetAtForSlot("agy", "work", "gemini-2.5-pro"); got != 0 {
		t.Fatalf("work gemini reset = %d, want 0 (healthy)", got)
	}
	if got := s.quotaResetAtForSlot("agy", "work", "claude-sonnet-4-6"); got != workReset {
		t.Fatalf("work claude_gpt reset = %d, want %d", got, workReset)
	}
	if got := s.quotaResetAtForSlot("agy", "personal", "gemini-2.5-pro"); got != 0 {
		t.Fatalf("personal gemini reset = %d, want 0", got)
	}

	// Switching back to work restores work's cached groups immediately!
	s.mu.Lock()
	if !s.syncAgySlotLocked("work", dirs["work"]) {
		t.Fatal("expected switch personal -> work")
	}
	if len(s.agyGroups) != 2 || s.agyGroups[0].Group != "gemini" || s.agyGroups[0].Windows[0].Percent != 20 {
		t.Fatalf("work groups not restored on return: %+v", s.agyGroups)
	}
	// Switching back to default restores default's cached groups immediately!
	if !s.syncAgySlotLocked(wscred.DefaultAccountSlotID, "") {
		t.Fatal("expected switch work -> default")
	}
	if len(s.agyGroups) != 1 || s.agyGroups[0].Windows[0].Percent != 100 {
		t.Fatalf("default groups not restored on return: %+v", s.agyGroups)
	}
	s.agyBilledLatch = map[string]bool{"work": true, "personal": true}
	s.mu.Unlock()

	// Removing "work" slot and calling invalidateSlots prunes its cached groups & latch.
	if err := s.accountSlots.RemoveSlot("agy", "work"); err != nil {
		t.Fatal(err)
	}
	s.invalidateSlots()
	s.mu.Lock()
	if _, exists := s.agySlotGroups["work"]; exists {
		t.Fatal("removed agy slot groups were not pruned by invalidateSlots")
	}
	if s.agyBilledLatch["work"] {
		t.Fatal("removed agy slot billed latch was not pruned by invalidateSlots")
	}
	if _, exists := s.agySlotGroups[wscred.DefaultAccountSlotID]; !exists {
		t.Fatal("default agy slot groups must be retained after pruning another slot")
	}
	s.mu.Unlock()
}

func TestAgySlotPreviewsPartitionHistory(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC).UnixMilli()
	group := func(key string, at, reset int64) planUsageEntry {
		return planUsageEntry{Harness: "agy", Group: key, Source: agyUsageSource, AsOf: at,
			Windows: []planUsageWindow{{Kind: "five_hour", Percent: 25, AsOf: at, ResetsAt: reset}}}
	}
	gemini := group("gemini", now-1000, now+3600000)
	claude := group("claude_gpt", now-500, now+3600000)
	expired := group("gemini", now-2000, now)
	for _, active := range []string{"", "default", "work"} {
		t.Run("active="+active, func(t *testing.T) {
			s := usageTestStore(t)
			s.agySlotID = active
			s.agySlotGroups = map[string][]planUsageEntry{
				"default": {gemini, claude}, "work": {gemini, claude},
				"other":   {gemini, group("claude_gpt", now-500, now)},
				"expired": {expired}, "empty": nil,
			}
			if active == "" {
				s.agySlotGroups[""] = s.agySlotGroups["default"]
				delete(s.agySlotGroups, "default")
			}
			s.agyHist.ok = true
			for _, slot := range []string{"", "work", "other"} {
				for _, g := range []planUsageEntry{gemini, claude} {
					sample := usageSamples(g)[0]
					sample.SlotID = slot
					s.agyHist.file.Records = append(s.agyHist.file.Records, historyRecord(sample))
				}
			}
			reads := 0
			s.readFile = func(string) ([]byte, error) { reads++; return nil, os.ErrNotExist }
			got := s.slotPreviews(now)["agy"]
			if len(s.slotSnapshots) != 0 || len(got) != 2 {
				t.Fatalf("AgY-only preview count: %+v", got)
			}
			activeID := active
			if activeID == "" {
				activeID = "default"
			}
			if _, ok := got[activeID]; ok {
				t.Fatal("active slot included")
			}
			for slot, preview := range got {
				wantGroups := 2
				if slot == "other" {
					wantGroups = 1
				}
				if len(preview.Groups) != wantGroups {
					t.Fatalf("%s groups: %+v", slot, preview)
				}
				wantAsOf := now - 500
				if slot == "other" {
					wantAsOf = now - 1000
				}
				if preview.AsOf != wantAsOf {
					t.Fatalf("%s AsOf=%d", slot, preview.AsOf)
				}
				for key, g := range preview.Groups {
					if len(g.Windows) != 1 || len(g.Samples) != 1 {
						t.Fatalf("%s/%s: %+v", slot, key, g)
					}
					wantStamp := slot
					if slot == "default" {
						wantStamp = ""
					}
					if g.Samples[0].SlotID != wantStamp || g.Samples[0].Group != key {
						t.Fatalf("sample leakage: %s/%s %+v", slot, key, g.Samples)
					}
				}
			}
			if reads != 0 {
				t.Fatalf("preview read %d files", reads)
			}
		})
	}
}
