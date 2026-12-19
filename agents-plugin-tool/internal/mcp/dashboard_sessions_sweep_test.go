package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func readDirDelta(before, after map[string]int64, site string) int64 {
	var total int64
	for k, v := range after {
		if strings.Contains(k, site+":") && strings.HasSuffix(k, ":read_dir") {
			total += v - before[k]
		}
	}
	return total
}

func TestDashboardSweepTicketBoardPrintDeduplicatesPerProjectRoot(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	caches, src := bindDashboardSourceFixture(t, f)
	now := time.Now().UTC()
	src.now = func() time.Time { return now }
	stateDir, err := src.stateDir()
	if err != nil {
		t.Fatal(err)
	}

	for _, status := range []string{"ready", "todo"} {
		dir := filepath.Join(f.root, "ai-docs", "tickets", status)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "261129-feat-sample.md"), []byte("# sample\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.update(t, `<wb:topic name="Plan"><wb:body>lead 0</wb:body></wb:topic>`)

	regs := []wsdashboard.Registration{{
		ReplyID:      f.replyID(),
		Project:      f.root,
		Harness:      "claude",
		RegisteredAt: now.Format(time.RFC3339),
		HeartbeatAt:  now.Format(time.RFC3339),
	}}
	// Add 4 more independent lead sessions sharing the exact same project root.
	for i := 1; i <= 4; i++ {
		k, _ := parseLoginResponse(t, callLogin(t, f.s, 920000+i, f.root, nil))
		resp := callToolOnce(t, f.s, 930000+i, "whiteboard.update", map[string]any{
			"session_key": k,
			"commands":    `<wb:topic name="Plan"><wb:body>lead</wb:body></wb:topic>`,
		})
		if isToolError(resp) {
			t.Fatalf("whiteboard.update(%d): %s", i, toolText(t, resp))
		}
		regs = append(regs, wsdashboard.Registration{
			ReplyID:      wsmailbox.ReplyID(k),
			Project:      f.root,
			Harness:      "claude",
			RegisteredAt: now.Format(time.RFC3339),
			HeartbeatAt:  now.Format(time.RFC3339),
		})
	}
	for _, reg := range regs {
		if err := wsdashboard.WriteRegistration(stateDir, reg); err != nil {
			t.Fatal(err)
		}
	}
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{
		Dir:    stateDir,
		Source: src,
		Now:    func() time.Time { return now },
	})
	idx.Refresh()

	// Warm up, then advance past the 5s FileCache TTL so every live session's
	// ReadSessionSweep runs fully during the next safety sweep.
	now = now.Add(6 * time.Second)
	beforeCounts := map[string]int64{}
	caches.identityCounters(beforeCounts)
	before := wsstate.FileIOCounters()
	idx.Refresh()
	after := wsstate.FileIOCounters()
	afterCounts := map[string]int64{}
	caches.identityCounters(afterCounts)

	// ticketBoardPrint scans 2 directories ("ready" and "todo") per distinct
	// project root: 2 total for 1 root across 5 sessions, not 5 * 2 = 10.
	if got := readDirDelta(before, after, "dashboard_sessions_sweep.go"); got != 2 {
		t.Fatalf("sweep ticketBoardPrint read_dir = %d across 5 sessions on 1 project root, want 2", got)
	}
	if delta := legacySessionIODelta(before); delta != 0 {
		t.Fatalf("sweep touched legacy session files: delta=%d", delta)
	}
	wantHits := int64(2 * len(regs))
	if hits := afterCounts["record_cache_hits"] - beforeCounts["record_cache_hits"]; hits != wantHits ||
		afterCounts["record_cache_misses"] != beforeCounts["record_cache_misses"] ||
		afterCounts["record_cache_entries"] != int64(len(regs)) {
		t.Fatalf("sweep bound identity counters: before=%+v after=%+v, want hits+=%d", beforeCounts, afterCounts, wantHits)
	}

	// Sweep and explicit ReadSession must produce identical fingerprints.
	sweep := &wsdashboard.RefreshSweep{}
	for _, reg := range regs {
		explicitData, ok, err := src.ReadSession(reg)
		if err != nil || !ok {
			t.Fatalf("ReadSession(%s): ok=%v err=%v", reg.ReplyID, ok, err)
		}
		sweepData, ok, err := src.ReadSessionSweep(reg, sweep)
		if err != nil || !ok {
			t.Fatalf("ReadSessionSweep(%s): ok=%v err=%v", reg.ReplyID, ok, err)
		}
		if explicitData.NonLiveFingerprint != sweepData.NonLiveFingerprint || explicitData.Fingerprint != sweepData.Fingerprint {
			t.Fatalf("fingerprint mismatch for %s: explicit=%+v sweep=%+v", reg.ReplyID, explicitData, sweepData)
		}
	}

	// A post-sweep ticket change must be detected on the very next safety sweep
	// even within the FileCache TTL (cache invalidation is preserved on sweeps).
	if err := os.WriteFile(filepath.Join(f.root, "ai-docs", "tickets", "ready", "261129-feat-added.md"), []byte("# new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeRev := map[string]uint64{}
	beforePrint := map[string]string{}
	for _, reg := range regs {
		s, ok := idx.Session(reg.ReplyID)
		if !ok {
			t.Fatalf("missing session %s before ticket change", reg.ReplyID)
		}
		beforeRev[reg.ReplyID] = s.Rev
		src.mu.Lock()
		beforePrint[reg.ReplyID] = src.prints[reg.ReplyID]
		src.mu.Unlock()
	}
	idx.Refresh()
	for _, reg := range regs {
		s, ok := idx.Session(reg.ReplyID)
		if !ok {
			t.Fatalf("missing session %s after ticket change", reg.ReplyID)
		}
		src.mu.Lock()
		afterPrint := src.prints[reg.ReplyID]
		src.mu.Unlock()
		if s.Rev <= beforeRev[reg.ReplyID] || afterPrint == beforePrint[reg.ReplyID] {
			t.Fatalf("session %s did not update after post-sweep ticket change: rev %d->%d print %q->%q", reg.ReplyID, beforeRev[reg.ReplyID], s.Rev, beforePrint[reg.ReplyID], afterPrint)
		}
	}
}

func TestDashboardSweepIdentityCacheCoherenceAndRefresh(t *testing.T) {
	caches, src, idx, regs, keys, now := boundRecordSweepFixture(t)
	reg := regs[0]
	key := keys[0]

	d, err := src.store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	for _, legacyDir := range []string{d.sessions, d.legacy} {
		if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
			t.Fatalf("expected absent legacy dir %s, stat err=%v", legacyDir, err)
		}
	}

	if _, ok, err := src.ReadPage(reg); err != nil || !ok {
		t.Fatalf("page ok=%v err=%v", ok, err)
	}
	fingerprint := func() string {
		src.mu.Lock()
		defer src.mu.Unlock()
		return src.prints[reg.ReplyID]
	}
	beforePrint := fingerprint()
	beforeSession, ok := idx.Session(reg.ReplyID)
	if !ok {
		t.Fatal("missing session")
	}

	// Write-through identity mutations propagate coherently to the next sweep
	// without invalidating or missing the bound identity cache.
	*now = now.Add(time.Second)
	if err := src.store.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
		r.Note = "write-through-sweep"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	beforeCounts := map[string]int64{}
	caches.identityCounters(beforeCounts)
	beforeIO := wsstate.FileIOCounters()
	idx.Refresh()
	afterCounts := map[string]int64{}
	caches.identityCounters(afterCounts)

	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("write-through sweep touched legacy session files: delta=%d", delta)
	}
	wantHits := int64(2 * len(regs))
	if hits := afterCounts["record_cache_hits"] - beforeCounts["record_cache_hits"]; hits != wantHits ||
		afterCounts["record_cache_misses"] != beforeCounts["record_cache_misses"] ||
		afterCounts["record_cache_invalidations"] != beforeCounts["record_cache_invalidations"] {
		t.Fatalf("write-through sweep counters: before=%+v after=%+v, want hits+=%d misses+0 inv+0", beforeCounts, afterCounts, wantHits)
	}
	afterSession, ok := idx.Session(reg.ReplyID)
	afterPrint := fingerprint()
	if !ok || afterSession.Rev <= beforeSession.Rev || afterPrint == beforePrint {
		t.Fatalf("sweep missed write-through update: ok=%v rev %d->%d print %q->%q", ok, beforeSession.Rev, afterSession.Rev, beforePrint, afterPrint)
	}
	rec, err := src.store.readStateWithError(key, partKey)
	if err != nil || rec.Note != "write-through-sweep" {
		t.Fatalf("readStateWithError after write-through = (%+v, %v)", rec, err)
	}

	// An unchanged subsequent sweep hits every resident identity without DB misses or legacy I/O.
	*now = now.Add(6 * time.Second)
	beforeCounts = map[string]int64{}
	caches.identityCounters(beforeCounts)
	beforeIO = wsstate.FileIOCounters()
	idx.Refresh()
	afterCounts = map[string]int64{}
	caches.identityCounters(afterCounts)

	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("unchanged sweep touched legacy session files: delta=%d", delta)
	}
	if hits := afterCounts["record_cache_hits"] - beforeCounts["record_cache_hits"]; hits != wantHits ||
		afterCounts["record_cache_misses"] != beforeCounts["record_cache_misses"] ||
		afterCounts["record_cache_entries"] != int64(len(regs)) {
		t.Fatalf("unchanged sweep counters: before=%+v after=%+v, want hits+=%d", beforeCounts, afterCounts, wantHits)
	}
	unchangedSession, ok := idx.Session(reg.ReplyID)
	if !ok || unchangedSession.Rev != afterSession.Rev || fingerprint() != afterPrint {
		t.Fatalf("unchanged sweep bumped session: rev %d->%d", afterSession.Rev, unchangedSession.Rev)
	}

	// Invalidating a row in sessions.db drops its cached identity and explicit
	// ReadSession (the nudge path) reloads it immediately from SQLite.
	rec.Note = "nudge-sql-update"
	payload, err := json.Marshal(&rec.sessionKeyRecord)
	if err != nil {
		t.Fatal(err)
	}
	beforeExec := map[string]int64{}
	caches.identityCounters(beforeExec)
	sessionTestExec(t, src.store, key, `UPDATE sessions SET identity = ? WHERE key = ?`, payload, key)
	afterExec := map[string]int64{}
	caches.identityCounters(afterExec)
	if afterExec["record_cache_invalidations"]-beforeExec["record_cache_invalidations"] != 1 ||
		afterExec["record_cache_entries"] != int64(len(regs)-1) {
		t.Fatalf("sessionTestExec did not invalidate bound identity: before=%+v after=%+v", beforeExec, afterExec)
	}

	beforeIO = wsstate.FileIOCounters()
	data, ok, err := src.ReadSession(reg)
	if err != nil || !ok || data.Fingerprint == afterPrint {
		t.Fatalf("nudge ReadSession = (ok=%v, err=%v, fp=%q prev=%q)", ok, err, data.Fingerprint, afterPrint)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("nudge ReadSession touched legacy session files: delta=%d", delta)
	}
	afterNudge := map[string]int64{}
	caches.identityCounters(afterNudge)
	if afterNudge["record_cache_misses"]-afterExec["record_cache_misses"] != 1 ||
		afterNudge["record_cache_hits"]-afterExec["record_cache_hits"] != 1 ||
		afterNudge["record_cache_entries"] != int64(len(regs)) {
		t.Fatalf("nudge reload counters: before=%+v after=%+v", afterExec, afterNudge)
	}
	reloaded, err := src.store.readStateWithError(key, partKey)
	if err != nil || reloaded.Note != "nudge-sql-update" {
		t.Fatalf("post-nudge note = (%q, %v), want nudge-sql-update", reloaded.Note, err)
	}

	// Deleting a session row invalidates its identity entry and removes it on the next sweep.
	sessionTestDelete(t, src.store, key)
	afterDelete := map[string]int64{}
	caches.identityCounters(afterDelete)
	if afterDelete["record_cache_invalidations"]-afterNudge["record_cache_invalidations"] != 1 ||
		afterDelete["record_cache_entries"] != int64(len(regs)-1) {
		t.Fatalf("sessionTestDelete did not invalidate bound identity: before=%+v after=%+v", afterNudge, afterDelete)
	}
	beforeIO = wsstate.FileIOCounters()
	idx.Refresh()
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("post-delete sweep touched legacy session files: delta=%d", delta)
	}
	if _, ok := idx.Session(reg.ReplyID); ok {
		t.Fatal("deleted session remained in index after sweep")
	}
}
