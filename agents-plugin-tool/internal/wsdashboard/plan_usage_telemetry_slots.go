package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// The wire choices have no account keys. Rebuild this index from the current
// snapshot for each selection, so a stale ID cannot select an old union.
type telemetrySlotSet struct {
	choices     map[slotKey]*telemetrySlot
	unifiedWerk slotKey
}

func telemetryKey(harness, account string) slotKey {
	return slotKey{harness: harness, slotID: wscred.NormalizeAccountSlotID(account)}
}

func (slots *telemetrySlotSet) add(k slotKey, historical bool) *telemetrySlot {
	if slot := slots.choices[k]; slot != nil {
		return slot
	}
	// Quote the harness to delimit the pair unambiguously. Only the opaque
	// digest and a display label are sent to the viewer.
	sum := sha256.Sum256([]byte(strconv.Quote(k.harness) + k.slotID))
	id := hex.EncodeToString(sum[:16])
	label := k.slotID
	switch {
	case k.harness == tokenMatrixCanonicalHarnesses[columnWerk]:
		switch k.slotID {
		case wscred.DefaultAccountSlotID:
			label = "OpenRouter · default"
		case string(wscred.ProviderOpenRouter):
			label = "OpenRouter"
		default:
			label = "#" + id[:8]
		}
	case !wscred.SupportedSlotHarness(k.harness) || !wscred.ValidAccountSlotID(k.slotID):
		label = "#" + id[:8]
	}
	slot := &telemetrySlot{ID: id, Harness: k.harness, Label: label, Historical: historical}
	slots.choices[k] = slot
	return slot
}

func (slots *telemetrySlotSet) observe(harness string, b wsmeta.HarnessTokenUsageBucket, now int64) {
	// The first retained hour may straddle the exact cutoff. UpdatedAt
	// records the latest turn in that bucket when available.
	if b.BucketStart > now || (b.UpdatedAt > 0 && b.UpdatedAt < now-wsmeta.HarnessUsageRetentionMs) {
		return
	}
	k := telemetryKey(harness, b.AccountKey)
	if k != slots.unifiedWerk {
		slots.add(k, true)
	}
}

// addReset admits both five_hour and seven_day windows under the shared
// skew tolerance: now-skew < resetsAt <= now+windowDuration+skew, valid
// percent, not disabled. Five-hour clocks also populate the legacy Resets
// map (five_hour for non-AgY, per-group for AgY); seven_day clocks only
// populate ResetWindows, preserving the T0 wire contract. Collecting does
// not stop at the first admitted window, and the first clock for a
// (window, group) pair wins so active snapshots are never overwritten by
// later historical ones.
func (slot *telemetrySlot) addReset(entry planUsageEntry, now int64) {
	group := ""
	if isAgySlotHarness(slot.Harness) {
		if _, known := agyGroupByKey[entry.Group]; !known {
			return
		}
		group = entry.Group
	}
	for _, w := range entry.Windows {
		duration, known := telemetryWindowDuration(w.Kind)
		if !known || w.Disabled || !validUsage(w.Percent) || w.ResetsAt <= now-tokenMatrixResetSkewTolerance || w.ResetsAt > now+duration+tokenMatrixResetSkewTolerance {
			continue
		}
		slot.addResetWindow(w.Kind, group, w.ResetsAt)
		if w.Kind != wslive.LimitFiveHour {
			continue
		}
		key := group
		if key == "" {
			key = wslive.LimitFiveHour
		}
		if slot.Resets == nil {
			slot.Resets = make(map[string]int64)
		}
		if _, exists := slot.Resets[key]; !exists {
			slot.Resets[key] = w.ResetsAt
		}
	}
}

func (slot *telemetrySlot) addResetWindow(window, group string, resetsAt int64) {
	for _, rw := range slot.ResetWindows {
		if rw.Window == window && rw.Group == group {
			return
		}
	}
	slot.ResetWindows = append(slot.ResetWindows, telemetryResetWindow{Window: window, Group: group, ResetsAt: resetsAt})
	sortResetWindows(slot.ResetWindows)
}

func sortResetWindows(windows []telemetryResetWindow) {
	sort.SliceStable(windows, func(i, j int) bool {
		if windows[i].Window != windows[j].Window {
			return telemetryWindowRank(windows[i].Window) < telemetryWindowRank(windows[j].Window)
		}
		return telemetryGroupRank(windows[i].Group) < telemetryGroupRank(windows[j].Group)
	})
}

func telemetryWindowRank(window string) int {
	if window == wslive.LimitSevenDay {
		return 1
	}
	return 0
}

func telemetryGroupRank(group string) int {
	switch group {
	case "gemini":
		return 0
	case "claude_gpt":
		return 1
	default:
		return 2
	}
}

// The registry is eagerly loaded at startup. ActiveSlotState reads that RAM
// snapshot even after a load failure. Take its lock before the usage lock.
func (s *planUsageStore) telemetryPiSlot() string {
	if s.accountSlots == nil {
		return wscred.DefaultAccountSlotID
	}
	id, _ := s.accountSlots.ActiveSlotState(tokenMatrixCanonicalHarnesses[columnPi])
	return id
}

func (s *planUsageStore) telemetrySlotsLocked(entries []planUsageEntry, piSlot string, now int64) telemetrySlotSet {
	slots := telemetrySlotSet{choices: make(map[slotKey]*telemetrySlot)}
	// Include idle providers even when the current quota entry is absent.
	// Unpinned provider turns have an empty account key in the ledger.
	active := map[string]string{
		tokenMatrixCanonicalHarnesses[columnClaude]: s.claudeSlotID,
		tokenMatrixCanonicalHarnesses[columnCodex]:  s.gptSlotID,
		tokenMatrixCanonicalHarnesses[columnAgy]:    s.agySlotKeyLocked(),
		tokenMatrixCanonicalHarnesses[columnPi]:     piSlot,
		tokenMatrixCanonicalHarnesses[columnWerk]:   wscred.DefaultAccountSlotID,
	}
	for h, id := range active {
		slots.add(telemetryKey(h, id), false)
	}
	for _, entry := range entries {
		h := normalizeTokenMatrixHarness(entry.Harness)
		if entry.Werk != nil && entry.Werk.clientID != "" {
			k := telemetryKey(tokenMatrixCanonicalHarnesses[columnWerk], entry.Werk.clientID)
			// Only an exact workspace match in entriesLocked sets Unified.
			if entry.Harness == codexOpenAIUnifiedHarness && entry.Werk.Unified {
				slots.unifiedWerk = k
				slots.choices[telemetryKey(h, s.gptSlotID)].Unified = true
			} else if entry.Harness == werkOpenAIHarness {
				slots.add(k, false).addReset(entry, now)
				continue
			}
		}
		if id, ok := active[h]; ok {
			slots.choices[telemetryKey(h, id)].addReset(entry, now)
		}
	}

	// Inactive caches can still have a live five-hour window. An older
	// snapshot for the active slot must never supply a missing live reset.
	for k, entry := range s.slotSnapshots {
		k = telemetryKey(normalizeTokenMatrixHarness(k.harness), k.slotID)
		if k.harness != tokenMatrixCanonicalHarnesses[columnClaude] && k.harness != tokenMatrixCanonicalHarnesses[columnCodex] {
			continue
		}
		if slot := slots.add(k, true); slot.Historical {
			slot.addReset(entry, now)
		}
	}
	for id, groups := range s.agySlotGroups {
		slot := slots.add(telemetryKey(tokenMatrixCanonicalHarnesses[columnAgy], id), true)
		if slot.Historical {
			for _, entry := range groups {
				slot.addReset(entry, now)
			}
		}
	}
	return slots
}

func (slots *telemetrySlotSet) sorted() []telemetrySlot {
	out := make([]telemetrySlot, 0, len(slots.choices))
	for _, slot := range slots.choices {
		out = append(out, *slot)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Historical != b.Historical {
			return !a.Historical
		}
		if a.Harness != b.Harness {
			return a.Harness < b.Harness
		}
		if a.Label != b.Label {
			return a.Label < b.Label
		}
		return a.ID < b.ID
	})
	return out
}

// The caller owns the slot map and adds historical ledger choices to it.
type telemetrySnapshot struct {
	now     int64
	entries []planUsageEntry
	slots   telemetrySlotSet
}

type telemetryCredentialSlots struct {
	codexID, claudeID   string
	codexRev, claudeRev uint64
}

func (s *planUsageStore) telemetryCredentialSlots() (slots telemetryCredentialSlots) {
	if s.accountSlots != nil {
		slots.codexID, slots.codexRev = s.activeCodexSlotState()
		slots.claudeID, slots.claudeRev = s.accountSlots.ActiveSlotState(tokenMatrixCanonicalHarnesses[columnClaude])
	}
	return slots
}

// Capture entries and slot choices together. AgY can switch independently of
// detectGeneration, so a generation check alone cannot protect a later lookup.
func (s *planUsageStore) telemetrySnapshot(now int64) telemetrySnapshot {
	s.mu.Lock()
	generation := s.detectGeneration
	s.mu.Unlock()

	// The registry publishes a switch before its callback invalidates usage.
	// Bracket detection with revisions to catch a switch away and back.
	before := s.telemetryCredentialSlots()
	creds := s.entryCredentials()
	after := s.telemetryCredentialSlots()
	piSlot := s.telemetryPiSlot()
	s.mu.Lock()
	defer s.mu.Unlock()
	if now == 0 {
		now = s.nowTime().UnixMilli()
	}
	mismatch := s.accountSlots != nil && (after.codexID != wscred.NormalizeAccountSlotID(s.gptSlotID) ||
		after.claudeID != wscred.NormalizeAccountSlotID(s.claudeSlotID))
	if generation != s.detectGeneration || before != after || mismatch {
		// Discard stale credentials without repeating disk reads. A missing
		// slot map suppresses the matrix and rejects exact slot queries.
		return telemetrySnapshot{now: now, entries: []planUsageEntry{}}
	}
	entries := s.entriesLocked(creds, now)
	// Slot choices admit resets that passed within the shared skew tolerance
	// (now-skew < resetsAt), which live entries above drop as expired. Build
	// choices from skew-tolerant entries; snapshot.entries keeps the live
	// expiry filtering its history/matrix consumers rely on. Both builds are
	// RAM-only over the same bounded entry set.
	slotEntries := s.entriesLockedCutoff(creds, now, now-tokenMatrixResetSkewTolerance)
	return telemetrySnapshot{now: now, entries: entries, slots: s.telemetrySlotsLocked(slotEntries, piSlot, now)}
}

func (s *planUsageStore) resolveTelemetrySlot(id string, now int64) (slotKey, slotKey, *telemetrySlot) {
	slots := s.telemetrySnapshot(now).slots
	if slots.choices == nil {
		return slotKey{}, slotKey{}, nil
	}
	s.mu.Lock()
	cutoff := harnessTokenRetentionCutoffMs(now)
	for _, b := range s.tokenBuckets {
		if h := activeTokenBucketHarness(b, cutoff); h != "" {
			slots.observe(h, b, now)
		}
	}
	s.mu.Unlock()
	for k, slot := range slots.choices {
		if slot.ID == id {
			if slot.Unified {
				return k, slots.unifiedWerk, slot
			}
			return k, slotKey{}, slot
		}
	}
	return slotKey{}, slotKey{}, nil
}
