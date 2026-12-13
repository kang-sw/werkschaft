package mcp

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func sessionRecordSiteDelta(before map[string]int64, op string) int64 {
	after := wsstate.FileIOCounters()
	var n int64
	for site, count := range after {
		if stringsContainsRecordSite(site, op) {
			n += count - before[site]
		}
	}
	return n
}

func stringsContainsRecordSite(site, op string) bool {
	return strings.Contains(site, "session_record_cache.go:") && strings.HasSuffix(site, ":"+op)
}

func sharedRecordSweepFixture(t *testing.T) (*SessionRecordCaches, *DashboardSessionSource, *wsdashboard.Index, []wsdashboard.Registration, *time.Time) {
	t.Helper()
	caches, store, d, now := sharedRecordFixture(t)
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	store.records = nil
	stateDir := t.TempDir()
	root := t.TempDir()
	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	src.now = caches.now
	src.stateDir = func() (string, error) { return stateDir, nil }
	var regs []wsdashboard.Registration
	for i := 0; i < 5; i++ {
		key, err := store.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range []recordPart{partAgenda, partTodos, partWhiteboard} {
			payload := []byte("null")
			if part == partTodos {
				payload = []byte("[]")
			}
			if part == partAgenda {
				payload = []byte(fmt.Sprintf("{\"agenda\":{\"sample\":%d}}", i))
			}
			if err := os.WriteFile(d.partPath(key, part), payload, 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, part := range recordParts {
			old := now.Add(-time.Minute)
			if err := os.Chtimes(d.partPath(key, part), old, old); err != nil {
				t.Fatal(err)
			}
		}
		reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key), Project: root, Harness: "claude", RegisteredAt: now.Format(time.RFC3339), HeartbeatAt: now.Format(time.RFC3339)}
		regs = append(regs, reg)
		if err := wsdashboard.WriteRegistration(stateDir, reg); err != nil {
			t.Fatal(err)
		}
	}
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: stateDir, Source: src, Now: caches.now})
	idx.Refresh()
	return caches, src, idx, regs, now
}

func TestSessionRecordCacheSweepMeasurement(t *testing.T) {
	caches, src, idx, _, now := sharedRecordSweepFixture(t)
	d, err := src.store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	c := caches.cache(d)
	c.mu.Lock()
	resident := len(c.entries)
	c.mu.Unlock()
	// Metadata-only sweeps use SQLite board metadata, leaving the legacy
	// whiteboard.json rollback copy cold: key, agenda and todos are resident.
	if resident != 15 {
		t.Fatalf("resident paths=%d, want 15", resident)
	}
	*now = now.Add(6 * time.Second)
	before := wsstate.FileIOCounters()
	idx.Refresh()
	stats, reads := sessionRecordSiteDelta(before, "stat"), sessionRecordSiteDelta(before, "read_file")
	t.Logf("safety sweep: sessions=5 resident_paths=%d stat=%d read_file=%d", resident, stats, reads)
	// Baseline before revalidation: 0 stats, 15 read_file operations.
	if stats != int64(resident) || reads != 0 {
		t.Fatalf("sweep stat=%d read_file=%d, want %d/0", stats, reads, resident)
	}
}
