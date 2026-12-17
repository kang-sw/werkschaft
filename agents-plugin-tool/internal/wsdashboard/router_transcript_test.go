package wsdashboard

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The live grant is separate from the record snapshot. Revoking it leaves
// the same key, label and parent visible to the dashboard.
type routerTranscriptHost struct {
	*transcriptTestHost
	live bool
}

const (
	routerCaller    = "explorer"
	routerCallerKey = "private-worker-key"
	routerOwner     = "sess" // auditArchiveFixture's retained session
	routerOwnerKey  = "private-owner-key"
)

func (h *routerTranscriptHost) RouterTranscriptOwns(id, key, target string) bool {
	return h.live && id == routerCaller && key == routerCallerKey && target == routerOwner
}

func routerTranscriptFixture(t *testing.T) (*Daemon, *routerTranscriptHost, *fixtureAudit) {
	t.Helper()
	child := func(id, key string) AgentRecordSnapshot {
		return AgentRecordSnapshot{ReplyID: id, WSKey: key, Label: "Read-only exploration", Parent: &AgentRecordParent{Kind: "lead", ReplyID: routerOwner}}
	}
	d, a := newTranscriptDaemon(t, map[string]AgentRecordSnapshot{
		routerOwner:   {ReplyID: routerOwner, WSKey: routerOwnerKey, Lead: true, Parent: &AgentRecordParent{Kind: "lead", ReplyID: "grandparent"}},
		routerCaller:  child(routerCaller, routerCallerKey),
		"sibling":     child("sibling", "sibling-key"),
		"grandparent": {ReplyID: "grandparent", Lead: true, WSKey: "grandparent-key"},
		"foreign":     {ReplyID: "foreign", Lead: true, WSKey: "foreign-key"},
	})
	h := &routerTranscriptHost{d.agents.(*transcriptTestHost), true}
	d.agents = h
	return d, h, a
}

func TestRouterTranscriptDirectOwnerOnly(t *testing.T) {
	ctx := context.Background()
	d, _, _ := routerTranscriptFixture(t)
	for _, target := range []string{"id:" + routerOwner, routerOwnerKey} {
		if id, err := d.TranscriptResolveTargetFor(ctx, routerCaller, routerCallerKey, target); id != routerOwner || err != nil {
			t.Fatalf("owner resolution = %q, %v", id, err)
		}
	}
	if _, err := d.TranscriptResolveTarget(ctx, routerCaller, "id:"+routerOwner); err != ErrTranscriptNotOwned {
		t.Fatalf("keyless resolution: %v", err)
	}
	for _, tc := range []struct{ caller, key, target string }{
		{routerCaller, "wrong", routerOwner},
		{routerCaller, "", routerOwner},
		{"sibling", "sibling-key", routerOwner},
		{"sibling", routerCallerKey, routerOwner},
		{routerCaller, routerCallerKey, "sibling"},
		{routerCaller, routerCallerKey, "grandparent"},
		{routerCaller, routerCallerKey, "foreign"},
		{routerCaller, routerCallerKey, "unknown"},
	} {
		if got, err := d.TranscriptResolveTargetFor(ctx, tc.caller, tc.key, "id:"+tc.target); got != "" || err != ErrTranscriptNotOwned {
			t.Errorf("%s -> %s resolution = %q, %v", tc.caller, tc.target, got, err)
		}
		for _, src := range []string{TranscriptSourceRing, TranscriptSourceAudit} {
			_, err := d.TranscriptRead(ctx, TranscriptReadRequest{CallerReplyID: tc.caller, CallerWSKey: tc.key, TargetReplyID: tc.target, Source: src})
			if err != ErrTranscriptNotOwned {
				t.Errorf("%s -> %s %s read: %v", tc.caller, tc.target, src, err)
			}
			_, err = d.TranscriptSearch(ctx, TranscriptSearchRequest{CallerReplyID: tc.caller, CallerWSKey: tc.key, TargetReplyID: tc.target, Sources: []string{src}, Query: "needle"})
			if err != ErrTranscriptNotOwned {
				t.Errorf("%s -> %s %s search: %v", tc.caller, tc.target, src, err)
			}
		}
	}
}

func TestRouterTranscriptContinuation(t *testing.T) {
	for _, src := range []string{TranscriptSourceRing, TranscriptSourceAudit} {
		t.Run(src, func(t *testing.T) {
			ctx := context.Background()
			d, h, a := routerTranscriptFixture(t)
			body := "needle " + routerCallerKey + " and " + routerOwnerKey
			for _, text := range []string{body + " one", body + " two", body + " three"} {
				appendTranscriptRing(t, d.dir, routerOwner, wslive.RingEntry{Kind: wslive.RingReply, Text: text})
			}
			a.set(routerOwner, wsauditstore.View{InventoryRevision: 1, Events: []wsaudit.Envelope{
				trAuditEv("first", 1, auditBase, wsaudit.KindToolResult, "", body+" one"),
				trAuditEv("second", 2, auditBase, wsaudit.KindToolResult, "", body+" two"),
				trAuditEv("third", 3, auditBase, wsaudit.KindToolResult, "", body+" three"),
			}})
			target, err := d.TranscriptResolveTargetFor(ctx, routerCaller, routerCallerKey, "id:"+routerOwner)
			if err != nil {
				t.Fatal(err)
			}
			search := TranscriptSearchRequest{CallerReplyID: routerCaller, CallerWSKey: routerCallerKey, TargetReplyID: target, Query: "needle", Sources: []string{src}, Order: "oldest", Limit: 1}
			read := TranscriptReadRequest{CallerReplyID: routerCaller, CallerWSKey: routerCallerKey, TargetReplyID: target, Source: src, Limit: 1}
			var prev string
			for page := 0; page < 2; page++ {
				hits, err := d.TranscriptSearch(ctx, search)
				if err != nil || len(hits.Hits) != 1 || hits.NextCursor == "" {
					t.Fatalf("search page %d: %d hits, cursor=%v, %v", page, len(hits.Hits), hits.NextCursor != "", err)
				}
				records, err := d.TranscriptRead(ctx, read)
				if err != nil || len(records.Records) != 1 || records.NextCursor == "" {
					t.Fatalf("read page %d: %d records, cursor=%v, %v", page, len(records.Records), records.NextCursor != "", err)
				}
				hit, record := hits.Hits[0], records.Records[0]
				if hit.Source != src || record.Source != src || hit.ID != record.ID || hit.ID == prev {
					t.Fatalf("unexpected page %d: %q / %q", page, hit.ID, record.ID)
				}
				for _, text := range []string{hit.Snippet, record.Text} {
					if !strings.Contains(text, "needle") || strings.Contains(text, routerCallerKey) || strings.Contains(text, routerOwnerKey) {
						t.Fatal("missing content or leaked caller/target key")
					}
				}
				prev, search.Cursor, read.Cursor = hit.ID, hits.NextCursor, records.NextCursor
			}
			// Each variant is independently authorized for its target, so only the
			// cursor binding can reject the changed request.
			for _, change := range []string{"caller", "target", "shape"} {
				s, r := search, read
				switch change {
				case "caller":
					s.CallerReplyID, s.CallerWSKey = target, routerOwnerKey
					r.CallerReplyID, r.CallerWSKey = target, routerOwnerKey
				case "target":
					s.TargetReplyID, r.TargetReplyID = routerCaller, routerCaller
				case "shape":
					s.Query = "other"
					r.Source = TranscriptSourceRing
					if src == TranscriptSourceRing {
						r.Source = TranscriptSourceAudit
					}
				}
				if _, err := d.TranscriptSearch(ctx, s); !errors.Is(err, ErrTranscriptBadCursor) {
					t.Errorf("search changed %s: %v", change, err)
				}
				if _, err := d.TranscriptRead(ctx, r); !errors.Is(err, ErrTranscriptBadCursor) {
					t.Errorf("read changed %s: %v", change, err)
				}
			}
			h.live = false
			if _, err := d.TranscriptResolveTargetFor(ctx, routerCaller, routerCallerKey, "id:"+target); err != ErrTranscriptNotOwned {
				t.Errorf("revoked resolution: %v", err)
			}
			for i := 0; i < 2; i++ {
				if _, err := d.TranscriptSearch(ctx, search); err != ErrTranscriptNotOwned {
					t.Fatalf("revoked search: %v", err)
				}
				if _, err := d.TranscriptRead(ctx, read); err != ErrTranscriptNotOwned {
					t.Fatalf("revoked read: %v", err)
				}
				search.Cursor, read.Cursor = "", ""
			}
		})
	}
}

func TestRouterTranscriptArchivedAudit(t *testing.T) {
	d, h, _ := routerTranscriptFixture(t)
	d.auditRead, _ = auditArchiveFixture(t, 1, false)
	ctx := context.Background()
	target, err := d.TranscriptResolveTargetFor(ctx, routerCaller, routerCallerKey, routerOwnerKey)
	if err != nil {
		t.Fatal(err)
	}
	s := TranscriptSearchRequest{CallerReplyID: routerCaller, CallerWSKey: routerCallerKey, TargetReplyID: target, Query: "archived", Sources: []string{TranscriptSourceAudit}, Limit: 1}
	hits, err := d.TranscriptSearch(ctx, s)
	if err != nil || len(hits.Hits) != 1 || hits.NextCursor == "" || !strings.Contains(hits.Hits[0].Snippet, "needle archived") {
		t.Fatalf("archive search: %+v, %v", hits, err)
	}
	r := TranscriptReadRequest{CallerReplyID: routerCaller, CallerWSKey: routerCallerKey, TargetReplyID: target, Source: TranscriptSourceAudit, ID: hits.Hits[0].ID}
	got, err := d.TranscriptRead(ctx, r)
	if err != nil || len(got.Records) != 1 || !got.Records[0].Match || !strings.Contains(got.Records[0].Text, "needle archived") {
		t.Fatalf("archived hit read: %+v, %v", got, err)
	}
	h.live = false
	s.Cursor = hits.NextCursor
	if _, err := d.TranscriptSearch(ctx, s); err != ErrTranscriptNotOwned {
		t.Errorf("revoked archive continuation: %v", err)
	}
	if _, err := d.TranscriptRead(ctx, r); err != ErrTranscriptNotOwned {
		t.Errorf("revoked archive read: %v", err)
	}
}
