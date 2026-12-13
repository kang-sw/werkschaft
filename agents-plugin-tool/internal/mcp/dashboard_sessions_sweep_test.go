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

func TestSweepTicketBoardPrintDeduplicatesPerProjectRoot(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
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

	stateDir := t.TempDir()
	now := time.Now().UTC()
	src := dashboardPageSource(t, &now, f.s.sessions.boards)
	src.stateDir = func() (string, error) { return stateDir, nil }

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
	before := wsstate.FileIOCounters()
	idx.Refresh()
	after := wsstate.FileIOCounters()

	// ticketBoardPrint scans 2 directories ("ready" and "todo") per distinct
	// project root: 2 total for 1 root across 5 sessions, not 5 * 2 = 10.
	got := readDirDelta(before, after, "dashboard_sessions_sweep.go")
	if got != 2 {
		t.Fatalf("sweep ticketBoardPrint read_dir = %d across 5 sessions on 1 project root, want 2", got)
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

func TestSweepSharedRecordsExpireWhileNudgesDelete(t *testing.T) {
	caches, src, idx, regs, now := sharedRecordSweepFixture(t)
	d, err := src.store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	c := caches.cache(d)
	reg := regs[0]
	keys := c.keysForReply(reg.ReplyID)
	if len(keys) != 1 {
		t.Fatalf("keys=%v", keys)
	}
	path := d.partPath(keys[0], partKey)
	// A real page read warms the cache immediately before an unnudged write.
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
	rewrite := func(note string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rec sessionKeyRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			t.Fatal(err)
		}
		rec.Note = note
		data, err = json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := src.store.writeFileAtomic(path, data); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(time.Second) // still within the record cache's TTL
	rewrite("unnudged-external")
	before := wsstate.FileIOCounters()
	idx.Refresh()
	if got := sessionRecordSiteDelta(before, "read_file"); got != 1 {
		t.Fatalf("changed sweep reads=%d want=1", got)
	}
	if got := sessionRecordSiteDelta(before, "stat"); got != 16 {
		t.Fatalf("changed sweep stats=%d want=16 (15 paths + changed post-stat)", got)
	}
	afterSession, ok := idx.Session(reg.ReplyID)
	afterPrint := fingerprint()
	if !ok || afterSession.Rev <= beforeSession.Rev || afterPrint == beforePrint {
		t.Fatal("sweep missed the write inside TTL")
	}
	if got := recordCacheRead(t, c, path).Note; got != "unnudged-external" {
		t.Fatal(got)
	}

	// Let the changed entry age past its racy read, then read once to establish
	// stable metadata. A subsequent sweep must validate every path with stat only.
	*now = now.Add(c.ttl)
	recordCacheRead(t, c, path)
	before = wsstate.FileIOCounters()
	idx.Refresh()
	if reads, stats := sessionRecordSiteDelta(before, "read_file"), sessionRecordSiteDelta(before, "stat"); reads != 0 || stats != 15 {
		t.Fatalf("unchanged sweep read/stat=%d/%d want=0/15", reads, stats)
	}

	// Explicit ReadSession is the nudge path. It must delete all three resident
	// records and reload immediately, even with their TTLs freshly renewed.
	rewrite("nudge-external")
	prior := c.stats()
	before = wsstate.FileIOCounters()
	data, ok, err := src.ReadSession(reg)
	if err != nil || !ok || data.Fingerprint == afterPrint {
		t.Fatalf("nudge ok=%v err=%v", ok, err)
	}
	if got := sessionRecordSiteDelta(before, "read_file"); got != 3 {
		t.Fatalf("nudge reads=%d want=3", got)
	}
	if got := c.stats().invalidations - prior.invalidations; got != 3 {
		t.Fatalf("nudge invalidations=%d want=3", got)
	}
	if got := recordCacheRead(t, c, path).Note; got != "nudge-external" {
		t.Fatal(got)
	}
}
