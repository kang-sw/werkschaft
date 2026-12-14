package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// captureDoAudit runs code through ws/do and returns the inner-call audit
// envelopes it recorded.
func captureDoAudit(t *testing.T, code string) []wsaudit.Envelope {
	t.Helper()
	s, key := newParallelDoTestServer(t)
	var mu sync.Mutex
	var envelopes []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		envelopes = append(envelopes, ev)
		return nil
	})
	if resp := runDo(t, s, key, code); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]wsaudit.Envelope(nil), envelopes...)
}

// Every ws/do inner call and result carries its own non-empty audit ID, while
// the call_id still pairs the two records of one step.
func TestDoInnerAuditIDsAreDistinct(t *testing.T) {
	t.Parallel()
	first := captureDoAudit(t, `ws.doc({tool:"doc"}); return ws.doc({tool:"do"});`)
	second := captureDoAudit(t, `return ws.doc({tool:"doc"});`)
	if len(first) != 4 || len(second) != 2 {
		t.Fatalf("envelopes: first=%d second=%d", len(first), len(second))
	}
	seen := map[string]bool{}
	for _, evs := range [][]wsaudit.Envelope{first, second} {
		for i := 0; i < len(evs); i += 2 {
			call, result := evs[i], evs[i+1]
			if call.Kind != wsaudit.KindToolCall || result.Kind != wsaudit.KindToolResult {
				t.Fatalf("kinds: %s %s", call.Kind, result.Kind)
			}
			if !strings.HasPrefix(call.CallID, "do-") || call.CallID != result.CallID {
				t.Fatalf("call_id pairing changed: %q %q", call.CallID, result.CallID)
			}
			if !strings.HasSuffix(call.ID, "#call") || !strings.HasSuffix(result.ID, "#result") {
				t.Fatalf("ids: %q %q", call.ID, result.ID)
			}
		}
		for _, ev := range evs {
			if ev.ID == "" || seen[ev.ID] {
				t.Fatalf("audit id empty or reused: %q", ev.ID)
			}
			seen[ev.ID] = true
		}
	}
}

// A ws/do inner call's audit record, found by transcript.search, reads back
// by the hit's id.
func TestDoInnerAuditSearchReadRoundTrip(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: filepath.Join(t.TempDir(), "dashboard"), Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	store := daemon.AuditStore()
	if store == nil {
		t.Fatal("daemon has no audit store")
	}

	evs := captureDoAudit(t, `return ws.doc({tool:"doc"});`)
	f := newHostedKeyFixture(t)
	self := wsmailbox.ReplyID(f.hosted)
	ctx := context.Background()
	for _, ev := range evs {
		ev.Session = self
		if err := store.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	s := hostedTranscriptServer(t, f, f.hosted, daemon)

	text, isErr := callTranscript(t, s, transcriptSearchTool, map[string]any{
		"format": "json", "sources": []any{"audit"}, "kinds": []any{"tool_call", "tool_result"},
	})
	if isErr {
		t.Fatalf("search: %s", text)
	}
	var search wsdashboard.TranscriptSearchResponse
	if err := json.Unmarshal([]byte(text), &search); err != nil {
		t.Fatalf("search json: %v: %s", err, text)
	}
	if len(search.Hits) != len(evs) {
		t.Fatalf("hits = %+v, want %d", search.Hits, len(evs))
	}
	for _, hit := range search.Hits {
		if hit.ID == "" || !strings.HasPrefix(hit.CallID, "do-") {
			t.Fatalf("hit lacks a readable id: %+v", hit)
		}
		text, isErr := callTranscript(t, s, transcriptReadTool, map[string]any{"format": "json", "source": "audit", "id": hit.ID})
		if isErr {
			t.Fatalf("read %q: %s", hit.ID, text)
		}
		var read wsdashboard.TranscriptReadResponse
		if err := json.Unmarshal([]byte(text), &read); err != nil {
			t.Fatalf("read json: %v: %s", err, text)
		}
		if len(read.Records) != 1 || !read.Records[0].Match || read.Records[0].ID != hit.ID || read.Records[0].CallID != hit.CallID {
			t.Fatalf("read by id %q = %+v", hit.ID, read)
		}
	}
}

// An explicitly empty id or cursor is refused rather than read as "page from
// the oldest record"; omitting them (or passing null) still pages.
func TestTranscriptToolsRefuseBlankIDAndCursor(t *testing.T) {
	f := newHostedKeyFixture(t)
	host := newFakeTranscriptHost()
	s := hostedTranscriptServer(t, f, f.hosted, host)

	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{transcriptReadTool, map[string]any{"source": "audit", "id": ""}, "id must not be empty"},
		{transcriptReadTool, map[string]any{"source": "audit", "id": "   "}, "id must not be empty"},
		{transcriptReadTool, map[string]any{"source": "audit", "cursor": ""}, "cursor must not be empty"},
		{transcriptSearchTool, map[string]any{"query": "x", "cursor": ""}, "cursor must not be empty"},
	} {
		text, isErr := callTranscript(t, s, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Fatalf("%s %v: isErr=%v text=%q, want %q", tc.tool, tc.args, isErr, text, tc.want)
		}
	}
	if host.reads != 0 || host.searches != 0 {
		t.Fatalf("refused calls reached the host: reads=%d searches=%d", host.reads, host.searches)
	}

	for _, args := range []map[string]any{{"source": "audit"}, {"source": "audit", "id": nil, "cursor": nil}} {
		if text, isErr := callTranscript(t, s, transcriptReadTool, args); isErr {
			t.Fatalf("read %v: %s", args, text)
		}
		if req := host.lastRead; req.ID != "" || req.Cursor != "" || req.Source != "audit" {
			t.Fatalf("paging read request = %+v", req)
		}
	}
	if text, isErr := callTranscript(t, s, transcriptSearchTool, map[string]any{"query": "x"}); isErr {
		t.Fatalf("search without cursor: %s", text)
	}
	if host.reads != 2 || host.searches != 1 || host.lastSearch.Cursor != "" {
		t.Fatalf("paging calls: reads=%d searches=%d last=%+v", host.reads, host.searches, host.lastSearch)
	}
}
