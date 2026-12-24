package wsdashboard

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

func usageReset(raw json.RawMessage) int64 {
	text := strings.Trim(string(raw), "\"")
	if n, err := strconv.ParseFloat(text, 64); err == nil && n > 0 && !math.IsNaN(n) && !math.IsInf(n, 0) {
		if n < 1e12 {
			n *= 1000
		}
		return int64(n)
	}
	if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return t.UnixMilli()
	}
	return 0
}
func readUsageJSON(path string, out any) bool {
	raw, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(raw, out) == nil
}
func (s *planUsageStore) configHome(key, fallback string) string {
	if harness := wscred.HarnessForConfigEnv(key); harness != "" {
		var slotDir string
		if s.accountSlots != nil {
			slotDir = s.accountSlots.ActiveSlot(harness).ConfigDir
		}
		if resolved := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
			Harness:       harness,
			ExplicitHome:  s.explicitHome,
			SlotConfigDir: slotDir,
			Getenv:        s.getenv,
			UserHomeDir:   func() (string, error) { return s.home, nil },
		}); resolved != "" {
			return resolved
		}
	}
	if s.getenv != nil {
		if p := s.getenv(key); p != "" {
			return p
		}
	}
	return filepath.Join(s.home, fallback)
}

// Detection decodes only plan/mode/presence, never credential values. Every
// usage request detects, so the result is memoized by the two files' stats
// (path, size, mtime): an unchanged set costs two stats and no reads. A
// rewrite keeping both size and mtime goes unnoticed until the next change.
// Stat-confirmed absence is cacheable; a read failure is not, so transient
// credential access failures remain retryable even without metadata changes.
func (s *planUsageStore) detect() (claudePlan string, codexLogin bool) {
	claudePlan, codexLogin, _ = s.detectWithCodexMatch()
	return claudePlan, codexLogin
}

type codexLoginInfo struct {
	Mode   string `json:"auth_mode"`
	Tokens *struct {
		Account string `json:"account_id"`
	} `json:"tokens"`
}

func (info codexLoginInfo) identity() (bool, string) {
	login := info.Mode == "chatgpt" || (info.Mode == "" && info.Tokens != nil)
	if login && info.Tokens != nil {
		return true, wscred.AccountMatchToken(info.Tokens.Account)
	}
	return login, ""
}

func (s *planUsageStore) credentialStats() ([2]usageCredStat, bool) {
	paths := [2]string{
		// Retained name check: each provider's own credential location, read to learn
		// whether the provider is signed in (TestPlanUsageCodexHomeSelection).
		filepath.Join(s.configHome("CLAUDE_CONFIG_DIR", ".claude"), ".credentials.json"),
		filepath.Join(s.configHome("CODEX_HOME", ".codex"), "auth.json"),
	}
	var stats [2]usageCredStat
	cacheable := true
	for i, path := range paths {
		var err error
		stats[i], err = usageCredentialStat(path)
		if err != nil {
			cacheable = false
		}
	}
	return stats, cacheable
}

func usageCredentialStat(path string) (usageCredStat, error) {
	stat := usageCredStat{path: path}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		stat.missing = true
		return stat, nil
	}
	if err == nil {
		stat.size, stat.modTime = info.Size(), info.ModTime().UnixNano()
	}
	return stat, err
}

func (m usageDetectMemo) matches(stats [2]usageCredStat, generation uint64) bool {
	return m.present && m.ok && m.generation == generation && m.stats == stats
}

// A projection may read login files, even on a cold history request without
// refresh. Only the probe (or an explicit synchronous detect) may use Keychain.
func (s *planUsageStore) projectedDetection() usageDetectMemo {
	return s.usageDetection(false, false, 0)
}

func (s *planUsageStore) detectWithCodexMatch() (string, bool, string) {
	m := s.usageDetection(true, false, 0)
	return m.plan, m.codex, m.codexMatchToken
}

func (s *planUsageStore) detectWithCodexMatchFresh(generation uint64) (string, bool, string) {
	m := s.usageDetection(true, true, generation)
	return m.plan, m.codex, m.codexMatchToken
}

func (s *planUsageStore) usageDetection(keychain, fresh bool, generation uint64) usageDetectMemo {
	s.mu.Lock()
	if !fresh {
		generation = s.detectGeneration
		keychain = keychain && !s.probing
	}
	s.mu.Unlock()
	stats, cacheable := s.credentialStats()
	s.mu.Lock()
	m := s.detected
	probing := s.probing
	forcedPending := s.detectionRefreshPending
	s.mu.Unlock()
	// Pending projections may reuse unchanged warm bodies, but retain the old
	// generation so this memo cannot authorize worker decisions or publication.
	if !keychain && !fresh && forcedPending && cacheable && m.present && m.ok && m.stats == stats {
		return m
	}
	if !fresh && cacheable && m.matches(stats, generation) {
		return m
	}

	result := usageDetectMemo{present: true, generation: generation, stats: stats}
	readJSON := func(index int, out any) bool {
		if result.stats[index].missing {
			return false
		}
		read := s.readFile
		if read == nil {
			read = os.ReadFile
		}
		raw, err := read(result.stats[index].path)
		if err != nil {
			cacheable = false
			return false
		}
		return json.Unmarshal(raw, out) == nil
	}
	// Retained name check: the provider's credential file member, claudeAiOauth.
	var claude struct {
		OAuth struct {
			Plan string `json:"subscriptionType"`
		} `json:"claudeAiOauth"`
	}
	if readJSON(0, &claude) {
		result.plan = claude.OAuth.Plan
	} else if stats[0].missing {
		if !keychain {
			// Never publish a file-only miss as a negative Keychain lookup.
			if m.stats[0] == stats[0] {
				result.plan = m.plan
			}
			if m.present && m.ok && m.stats[1] == stats[1] {
				result.codex, result.codexMatchToken = m.codex, m.codexMatchToken
				return result
			}
		} else {
			plan, err := wscred.ClaudeSlotPlan(filepath.Dir(stats[0].path))
			if err != nil {
				cacheable = false
			}
			result.plan = plan
			// A login can appear while the Keychain command is blocked.
			result.stats[1], err = usageCredentialStat(stats[1].path)
			if err != nil {
				cacheable = false
			}
		}
	}
	var codex codexLoginInfo
	if readJSON(1, &codex) {
		result.codex, result.codexMatchToken = codex.identity()
	}
	result.ok = cacheable && (keychain || !stats[0].missing)
	// Projections can warm file-backed credentials outside a probe. Never
	// replace an owner's memo with a partial result, even after it finishes.
	s.mu.Lock()
	if !s.closed && generation == s.detectGeneration && (fresh || (!probing && !s.probing && result.ok && s.detected == m)) {
		s.detected = result
	}
	s.mu.Unlock()
	return result
}

// entriesLocked lists the usage providers' current entries by delegating
// to entriesLockedCutoff with cutoff == now.
func (s *planUsageStore) entriesLocked(creds planUsageCredentials, now int64) []planUsageEntry {
	return s.entriesLockedCutoff(creds, now, now)
}

// Retained name check: each provider labels its entry with the persisted
// "harness" value its cache and history files and the /usage answer have
// always carried (1881 survivor;
// TestPlanUsageHistoryValidatorsKeepPersistedNames). These are persisted
// names, not behavior branches.
// entriesLockedCutoff is entriesLocked with an earlier expiry cutoff for
// window retention; telemetry slot choices pass now-skew so resets that
// passed within the skew tolerance still reach admission. Live views keep
// cutoff == now.
func (s *planUsageStore) entriesLockedCutoff(creds planUsageCredentials, now, cutoff int64) []planUsageEntry {
	out := []planUsageEntry{}
	if creds.plan != "" || len(s.claude.Windows) > 0 {
		c := s.claude
		c.Harness = "claude"
		c.Plan = creds.plan
		out = append(out, currentUsageCutoff(c, now, cutoff))
	}
	werkID := creds.werkID
	if matchesCodexAndWerkOpenAI(creds.codex, creds.codexMatch, werkID) {
		out = append(out, s.unifiedCodexOpenAIEntryLockedCutoff(now, werkID, cutoff))
	} else {
		if creds.codex {
			x := s.currentCodexUsageLockedCutoff(now, cutoff)
			x.Harness = "codex"
			out = append(out, x)
		}
		if werkID.Configured {
			out = append(out, s.werkOpenAIEntryLockedCutoff(now, werkID, cutoff))
		}
	}
	out = append(out, s.agyEntriesLockedCutoff(now, cutoff)...)
	if orEntry, ok := s.openRouterEntryWithMetaLockedCutoff(creds.orConfigured, creds.orMasked, creds.orRejected, creds.orGen, now, cutoff); ok {
		out = append(out, orEntry)
	}
	return out
}

// slotPreviews builds the in-memory ?history=1 slotPreviews map for every
// non-active stashed slot that still has at least one live window. Zero disk
// reads or probes occur here.
func (s *planUsageStore) slotPreviews(now int64) map[string]map[string]planUsageSlotPreview {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.slotSnapshots) == 0 && len(s.agySlotGroups) == 0 {
		return nil
	}
	var sharedPruned, codex5hPruned []planUsageHistoryRecord
	prunedLoaded := false
	loadPruned := func() {
		if prunedLoaded {
			return
		}
		prunedLoaded = true
		if s.hist.ok && s.hist.err == nil && len(s.hist.file.Records) > 0 {
			sharedPruned = prunePlanUsageHistory(s.hist.file.Records, now)
		}
		if s.codexHist.ok && s.codexHist.err == nil && len(s.codexHist.file.Records) > 0 {
			codex5hPruned = prunePlanUsageHistory(s.codexHist.file.Records, now)
		}
	}
	var out map[string]map[string]planUsageSlotPreview
	for k, entry := range s.slotSnapshots {
		activeID := s.activeSlotForHarnessLocked(k.harness)
		if activeID == "" || k.slotID == activeID {
			continue
		}
		cur := currentUsage(entry, now)
		if len(cur.Windows) == 0 {
			continue
		}
		cur.Harness = k.harness
		loadPruned()
		filter := map[string]string{k.harness: k.slotID}
		samples := []planUsageSample{}
		if len(sharedPruned) > 0 {
			samples = append(samples, projectPlanUsageHistoryForSlots(sharedPruned, []planUsageEntry{cur}, filter, true)...)
		}
		if s.harnesses.separateFiveHour(k.harness) && len(codex5hPruned) > 0 {
			var fiveWindows []planUsageWindow
			for _, w := range cur.Windows {
				if w.Kind == wslive.LimitFiveHour {
					fiveWindows = append(fiveWindows, w)
				}
			}
			if len(fiveWindows) > 0 {
				fiveEntry := cur
				fiveEntry.Windows = fiveWindows
				samples = append(samples, projectPlanUsageHistoryForSlots(codex5hPruned, []planUsageEntry{fiveEntry}, filter, true)...)
			}
		}
		if out == nil {
			out = map[string]map[string]planUsageSlotPreview{}
		}
		if out[k.harness] == nil {
			out[k.harness] = map[string]planUsageSlotPreview{}
		}
		out[k.harness][k.slotID] = planUsageSlotPreview{
			AsOf:    cur.AsOf,
			Windows: cur.Windows,
			Samples: samples,
		}
	}
	if agy := s.agySlotPreviewsLocked(now); len(agy) > 0 {
		if out == nil {
			out = map[string]map[string]planUsageSlotPreview{}
		}
		// Retained name check: agy is the slotPreviews response key read by usage cards.
		out["agy"] = agy
	}
	return out
}

// GET is viewer-authorized by the daemon's ordinary access wrapper. Pages
// request while connected; there is no polling goroutine without viewers.
func (d *Daemon) handlePlanUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	includeHistory := r.URL.Query().Get("history") == "1"
	refresh := false
	if d.planUsage != nil {
		// Cross-origin pages cannot set the custom header without a CORS preflight, which the daemon does not grant.
		refresh = r.URL.Query().Get("refresh") == "1" && (r.Header.Get("Sec-Fetch-Site") == "same-origin" || sameOrigin(r) || r.Header.Get("X-WS-Usage-Refresh") == "1")
		d.planUsage.refresh(r.Context(), refresh)
	}
	_ = json.NewEncoder(w).Encode(d.buildPlanUsagePayloadWithRefresh(includeHistory, refresh))
}

type claudeUsagePushKey struct {
	rev     uint64
	snapSeq uint64
}

func (d *Daemon) snapshotClock() time.Time {
	if d != nil && d.snapshots != nil {
		return d.snapshots.clock()
	}
	return time.Now()
}

func (d *Daemon) claudeUsageAlreadyPushed(replyID string, rev, snapSeq uint64) bool {
	if d == nil {
		return false
	}
	d.claudeUsageMu.Lock()
	got, ok := d.claudeUsagePushed[replyID]
	d.claudeUsageMu.Unlock()
	return ok && got.rev == rev && got.snapSeq == snapSeq
}

func (d *Daemon) markClaudeUsagePushed(replyID string, rev, snapSeq uint64) {
	if d == nil || replyID == "" {
		return
	}
	d.claudeUsageMu.Lock()
	if d.claudeUsagePushed == nil {
		d.claudeUsagePushed = map[string]claudeUsagePushKey{}
	}
	d.claudeUsagePushed[replyID] = claudeUsagePushKey{rev: rev, snapSeq: snapSeq}
	d.claudeUsageMu.Unlock()
}

func (d *Daemon) clearClaudeUsagePushed(replyID string) {
	if d == nil || replyID == "" {
		return
	}
	d.claudeUsageMu.Lock()
	delete(d.claudeUsagePushed, replyID)
	d.claudeUsageMu.Unlock()
}

func (d *Daemon) pruneClaudeUsagePushed(seen map[string]bool) {
	if d == nil {
		return
	}
	d.claudeUsageMu.Lock()
	for id := range d.claudeUsagePushed {
		if !seen[id] {
			delete(d.claudeUsagePushed, id)
		}
	}
	d.claudeUsageMu.Unlock()
}

func (d *Daemon) pushClaudeFromSession(session Session, now time.Time) {
	if d == nil || d.planUsage == nil || !d.harnesses.pushesClaudeUsage(session.Harness) {
		return
	}
	if d.regLive(session.Registration, now) || d.snapshots.hasLive(d.dir, session.ReplyID) {
		d.clearClaudeUsagePushed(session.ReplyID)
		d.planUsage.pushClaude(d.snapshots.snapshotWithoutObserved(d.dir, session.ReplyID))
		return
	}
	snapSeq := d.snapshots.usageSeqFor(d.dir, session.ReplyID)
	if d.claudeUsageAlreadyPushed(session.ReplyID, session.Rev, snapSeq) {
		return
	}
	snap, err := d.snapshots.snapshotWithoutObservedResult(d.dir, session.ReplyID)
	if err != nil || snap == nil {
		return
	}
	d.planUsage.pushClaude(snap)
	// Only record as pushed if no concurrent SetLive/ClearLive/Invalidate moved
	// usageSeq while snapshotWithoutObservedResult was reading.
	if snap.Stale(now) && d.snapshots.usageSeqFor(d.dir, session.ReplyID) == snapSeq {
		d.markClaudeUsagePushed(session.ReplyID, session.Rev, snapSeq)
	}
}

// Retained name check: codex_reset_credits is the existing response member read by the usage page.
func (d *Daemon) buildPlanUsagePayload(includeHistory bool) map[string]any {
	return d.buildPlanUsagePayloadWithRefresh(includeHistory, false)
}

func (d *Daemon) buildPlanUsagePayloadWithRefresh(includeHistory bool, refreshPi bool) map[string]any {
	if d.planUsage == nil {
		body := map[string]any{"entries": []planUsageEntry{}, "warnPercent": bandWarnPercent, "critPercent": bandCritPercent}
		if includeHistory {
			body["history"] = d.planUsage.history(time.Now().UnixMilli())
		}
		return body
	}
	d.refreshPiOpenRouterWithRefresh(refreshPi)
	if d.index != nil {
		now := d.snapshotClock()
		sessions := d.index.Sessions()
		seen := make(map[string]bool, len(sessions))
		for _, session := range sessions {
			if d.harnesses.pushesClaudeUsage(session.Harness) {
				seen[session.ReplyID] = true
				d.pushClaudeFromSession(session, now)
			}
		}
		d.pruneClaudeUsagePushed(seen)
	}
	var snapshot telemetrySnapshot
	if includeHistory {
		snapshot = d.planUsage.telemetrySnapshot(0)
	} else {
		snapshot.entries = d.planUsage.entries()
	}
	entries := snapshot.entries
	body := map[string]any{"entries": entries, "warnPercent": bandWarnPercent, "critPercent": bandCritPercent}
	if summaries := d.planUsage.codexResetSummaries(); len(summaries) > 0 {
		body["codex_reset_credits"] = summaries
	}
	if includeHistory {
		now := snapshot.now
		body["history"] = d.planUsage.historyView(entries, now)
		if codexHist, ok := d.planUsage.codexFiveHourHistoryView(entries, now); ok {
			// Retained name check: the response member the dashboard page reads.
			body["codexFiveHourHistory"] = codexHist
		}
		d.planUsage.addAgyHistory(body, entries, now)
		if previews := d.planUsage.slotPreviews(now); len(previews) > 0 {
			body["slotPreviews"] = previews
		}
		if wh := d.planUsage.werkHistoryView(now); wh != nil {
			body["werkHistory"] = wh
		}
		if tm := d.planUsage.tokenMatrixView(&snapshot, now); tm != nil {
			body["tokenMatrix"] = tm
		}
	}
	nowMs := d.planUsage.nowTime().UnixMilli()
	if includeHistory && snapshot.now > 0 {
		nowMs = snapshot.now
	}
	activePiSlot := d.activePiOpenRouterSlot()
	slots, unattributed, keyed, pending := d.planUsage.openRouterRailProjectionForActive(nowMs, includeHistory, activePiSlot)
	if keyed {
		mirrorOpenRouterQuota(entries, slots)
	}
	if keyed || unattributed != nil {
		if slots == nil {
			slots = []openRouterKeySlot{}
		}
		body["openRouterSlots"] = slots
	}
	if unattributed != nil {
		body["openRouterUnattributed"] = *unattributed
	}
	if pending {
		body["openRouterPending"] = true
	}
	// Last, so the views above keep keying on the un-enriched entries and the
	// burn fields reach only this response copy (7322).
	body["entries"] = d.planUsage.withDailyBurn(entries)
	return body
}
