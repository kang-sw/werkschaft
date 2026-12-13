package wsdashboard

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

// legacyIDAudit opens a real audit store holding session self's events in
// order; an empty id appends the event without an ID, as ws/do inner calls
// were recorded before they carried one.
func legacyIDAudit(t *testing.T, self string, ids []string) *wsauditstore.Store {
	t.Helper()
	store, err := wsauditstore.Open(wsauditstore.Options{
		Root:          filepath.Join(t.TempDir(), "audit"),
		Limits:        wsauditstore.Limits{SessionBytes: 4 << 20, TotalBytes: 64 << 20, BodyBytes: 64 << 10, Retention: 7 * 24 * time.Hour},
		SweepInterval: -1,
		IsAlive:       func(string) bool { return false },
		Log:           io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).UTC()
	for i, id := range ids {
		ev, err := wsaudit.NewEnvelope(self, "claude", base.Add(time.Duration(i)*time.Second), wsaudit.KindToolResult)
		if err != nil {
			t.Fatal(err)
		}
		ev.ID, ev.CallID, ev.Subkind, ev.Out = id, fmt.Sprintf("do-1-%d", i+1), "doc", fmt.Sprintf("needle body %d", i)
		if err := store.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	return store
}

// Audit records stored without an ID (before ws/do inner calls carried one)
// are addressed by their store sequence: search hits name them, read finds
// them by that name, and one-hit pages walk past them without restarting.
func TestTranscriptLegacyIDLessAuditRecords(t *testing.T) {
	const self = "selflead09"
	ctx := context.Background()
	ids := []string{"", "", "named-2", "", "named-4", ""}
	d, _ := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{self: {ReplyID: self, Lead: true}})
	d.auditRead = legacyIDAudit(t, self, ids)

	audit := []string{TranscriptSourceAudit}
	for _, order := range []string{"newest", "oldest"} {
		var paged []TranscriptHit
		cursor := ""
		for range 2 * len(ids) {
			resp, err := d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: self, Query: "needle", Sources: audit, Order: order, Limit: 1, Cursor: cursor})
			if err != nil {
				t.Fatal(err)
			}
			paged = append(paged, resp.Hits...)
			if cursor = resp.NextCursor; cursor == "" {
				break
			}
		}
		if cursor != "" || len(paged) != len(ids) {
			t.Fatalf("%s: one-hit pages returned %d hits (cursor %q), want %d once each: %+v", order, len(paged), cursor, len(ids), paged)
		}
		seen := map[string]bool{}
		for _, h := range paged {
			if h.ID == "" || seen[h.ID] {
				t.Fatalf("%s: hit id empty or repeated: %+v", order, paged)
			}
			seen[h.ID] = true
		}
		for _, named := range []string{"named-2", "named-4"} {
			if !seen[named] {
				t.Fatalf("%s: stored id %s not kept: %+v", order, named, paged)
			}
		}
		legacy := 0
		for id := range seen {
			if strings.HasPrefix(id, wsauditstore.LegacySeqIDPrefix) {
				legacy++
			}
		}
		if legacy != 4 {
			t.Fatalf("%s: %d legacy sequence ids, want 4: %+v", order, legacy, paged)
		}

		for _, h := range paged {
			read, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: TranscriptSourceAudit, ID: h.ID})
			if err != nil {
				t.Fatal(err)
			}
			var match *TranscriptRecord
			for i := range read.Records {
				if read.Records[i].Match {
					match = &read.Records[i]
				}
			}
			if match == nil || match.ID != h.ID || match.CallID != h.CallID || !strings.Contains(match.Text, "needle body") {
				t.Fatalf("%s: read by hit id %q = %+v", order, h.ID, read)
			}
		}
	}

	// Forward reads without an id page across the ID-less records too.
	var records []TranscriptRecord
	cursor := ""
	for range 2 * len(ids) {
		read, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: self, Source: TranscriptSourceAudit, Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, read.Records...)
		if cursor = read.NextCursor; cursor == "" {
			break
		}
	}
	if cursor != "" || len(records) != len(ids) {
		t.Fatalf("one-record pages returned %d records (cursor %q), want %d: %+v", len(records), cursor, len(ids), records)
	}
	for i, r := range records {
		if want := fmt.Sprintf("needle body %d", i); r.ID == "" || !strings.Contains(r.Text, want) {
			t.Fatalf("record %d = %+v, want %q", i, r, want)
		}
	}
}
