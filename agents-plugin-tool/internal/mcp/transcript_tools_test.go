package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// fakeTranscriptHost records the last requests and resolves targets the way
// the daemon does: "" or the caller is self, "id:<reply-id>" or a known ws key
// names a session, and only an owned one resolves.
type fakeTranscriptHost struct {
	mu         sync.Mutex
	owned      map[string]map[string]bool // caller reply id -> owned reply ids
	keys       map[string]string          // ws key -> reply id
	lastSearch wsdashboard.TranscriptSearchRequest
	lastRead   wsdashboard.TranscriptReadRequest
	searchResp wsdashboard.TranscriptSearchResponse
	readResp   wsdashboard.TranscriptReadResponse
	searches   int
	reads      int
}

func (f *fakeTranscriptHost) own(caller, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owned == nil {
		f.owned = map[string]map[string]bool{}
	}
	if f.owned[caller] == nil {
		f.owned[caller] = map[string]bool{}
	}
	f.owned[caller][target] = true
}

func (f *fakeTranscriptHost) TranscriptResolveTarget(_ context.Context, caller, target string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if target == "" || target == caller {
		return caller, nil
	}
	id, ok := strings.CutPrefix(target, "id:")
	if !ok {
		id = f.keys[target]
	}
	if id != "" && f.owned[caller][id] {
		return id, nil
	}
	return "", wsdashboard.ErrTranscriptNotOwned
}

func (f *fakeTranscriptHost) TranscriptSearch(_ context.Context, req wsdashboard.TranscriptSearchRequest) (wsdashboard.TranscriptSearchResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSearch = req
	f.searches++
	return f.searchResp, nil
}

func (f *fakeTranscriptHost) TranscriptRead(_ context.Context, req wsdashboard.TranscriptReadRequest) (wsdashboard.TranscriptReadResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastRead = req
	f.reads++
	return f.readResp, nil
}

func newFakeTranscriptHost() *fakeTranscriptHost {
	return &fakeTranscriptHost{
		keys: map[string]string{},
		searchResp: wsdashboard.TranscriptSearchResponse{Hits: []wsdashboard.TranscriptHit{{
			Source: wsdashboard.TranscriptSourceAudit, ID: "ev-0001", Kind: "tool_result", Timestamp: "2026-12-13T12:00:00Z", Snippet: "needle found",
		}}, NextCursor: "cur-1"},
		readResp: wsdashboard.TranscriptReadResponse{Records: []wsdashboard.TranscriptRecord{{
			Source: wsdashboard.TranscriptSourceRing, ID: "ring-0001", Kind: "reply", Timestamp: "2026-12-13T12:00:01Z", Text: "verbatim body", Bytes: 13, Match: true,
		}}},
	}
}

// hostedTranscriptServer is the hosted connection of key: its token binding
// names key's conversation and the daemon answers the transcript tools.
func hostedTranscriptServer(t *testing.T, f *hostedKeyFixture, key string, host TranscriptHost) *Server {
	t.Helper()
	hostedSessionEnv(t, key)
	s := NewServer(f.root, "test")
	t.Cleanup(s.Close)
	s.recordReader = f.records
	if s.hostedSessionKey() != key {
		t.Fatal("precondition: the connection is the hosted session's")
	}
	s.conversation = wsmailbox.ReplyID(key)
	s.transcript = host
	return s
}

func callTranscript(t *testing.T, s *Server, name string, args map[string]any) (string, bool) {
	t.Helper()
	return invokeCompanionTestTool(t, s, name, args)
}

// A hosted lead and a hosted read-only worker both search and read their own
// history; no conv_history_access opt-in is involved, and the caller identity
// is the connection's, whatever the arguments say.
func TestTranscriptToolsHostedLeadAndWorkerOwnHistory(t *testing.T) {
	for _, tc := range []struct {
		name   string
		worker bool
	}{{name: "lead"}, {name: "worker", worker: true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHostedKeyFixture(t)
			key := f.hosted
			if tc.worker {
				key = f.child
				t.Setenv(envAllowedTools, strings.Join(wsagent.AgentWSTools, ","))
				t.Setenv(wsagent.EnvPermissionLevel, "read-only")
			}
			host := newFakeTranscriptHost()
			s := hostedTranscriptServer(t, f, key, host)
			self := wsmailbox.ReplyID(key)

			ordinaryToolInventory(t, s)
			listed := listToolNames(t, s)
			for _, name := range []string{transcriptSearchTool, transcriptReadTool} {
				if !listed[name] {
					t.Fatalf("tools/list missing %s on a hosted %s connection", name, tc.name)
				}
			}

			// Naming a descendant's session_key does not change the caller:
			// identity is the connection's token binding, never an argument.
			descendant := f.child
			if tc.worker {
				descendant = f.grandchild
			}
			text, isErr := callTranscript(t, s, transcriptSearchTool, map[string]any{"query": "needle", "session_key": descendant})
			if isErr || !strings.Contains(text, "id=ev-0001") || !strings.Contains(text, "next_cursor: cur-1") {
				t.Fatalf("search: isErr=%v text=%q", isErr, text)
			}
			if host.lastSearch.CallerReplyID != self || host.lastSearch.CallerWSKey != key || host.lastSearch.TargetReplyID != self || host.lastSearch.Query != "needle" {
				t.Fatalf("search request identity = %+v, want caller and target %s", host.lastSearch, self)
			}

			text, isErr = callTranscript(t, s, transcriptReadTool, map[string]any{"source": "ring", "id": "ring-0001", "before": 2, "after": 3})
			if isErr || !strings.Contains(text, "verbatim body") || !strings.Contains(text, "[MATCH]") {
				t.Fatalf("read: isErr=%v text=%q", isErr, text)
			}
			r := host.lastRead
			if r.CallerReplyID != self || r.TargetReplyID != self || r.Source != "ring" || r.ID != "ring-0001" || r.Before != 2 || r.After != 3 {
				t.Fatalf("read request = %+v", r)
			}
		})
	}
}

// An owned descendant resolves; a sibling, a parent, an unrelated session and
// an unknown id all get one identical refusal that never echoes the target.
func TestTranscriptToolsTargetScope(t *testing.T) {
	f := newHostedKeyFixture(t)
	host := newFakeTranscriptHost()
	lead := wsmailbox.ReplyID(f.hosted)
	child := wsmailbox.ReplyID(f.child)
	host.own(lead, child)
	host.keys[f.child] = child
	host.keys[f.peer] = wsmailbox.ReplyID(f.peer)
	s := hostedTranscriptServer(t, f, f.hosted, host)

	for _, target := range []string{"id:" + child, f.child} {
		text, isErr := callTranscript(t, s, transcriptSearchTool, map[string]any{"target": target})
		if isErr || host.lastSearch.TargetReplyID != child || host.lastSearch.CallerReplyID != lead {
			t.Fatalf("owned target %q: isErr=%v text=%q req=%+v", target, isErr, text, host.lastSearch)
		}
	}

	want := map[string]string{
		transcriptSearchTool: transcriptNotOwnedRefusal(transcriptSearchTool),
		transcriptReadTool:   transcriptNotOwnedRefusal(transcriptReadTool),
	}
	for _, target := range []string{
		"id:" + wsmailbox.ReplyID(f.peer),
		"id:" + wsmailbox.ReplyID(f.peerChild),
		"id:00000000000000000000",
		f.peer,
		"not-a-session",
	} {
		for tool, refusal := range want {
			before := host.searches + host.reads
			args := map[string]any{"target": target}
			if tool == transcriptReadTool {
				args["source"] = "audit"
			}
			text, isErr := callTranscript(t, s, tool, args)
			if !isErr || text != refusal {
				t.Fatalf("%s target %q: isErr=%v text=%q, want %q", tool, target, isErr, text, refusal)
			}
			if host.searches+host.reads != before {
				t.Fatalf("%s target %q reached the daemon", tool, target)
			}
		}
	}

	// A worker cannot widen its scope to its parent through arguments.
	wf := hostedTranscriptServer(t, f, f.child, host)
	text, isErr := callTranscript(t, wf, transcriptReadTool, map[string]any{"source": "audit", "target": "id:" + lead})
	if !isErr || text != transcriptNotOwnedRefusal(transcriptReadTool) {
		t.Fatalf("worker reading its parent: isErr=%v text=%q", isErr, text)
	}
}

// Outside a dashboard-hosted session the tools are unlisted and answer an
// explicit unsupported refusal, not the conv opt-in refusal.
func TestTranscriptToolsUnsupportedWhenNotHosted(t *testing.T) {
	host := newFakeTranscriptHost()
	for _, tc := range []struct {
		name string
		opts ServerOptions
	}{
		{name: "no-conversation", opts: ServerOptions{Root: t.TempDir(), Version: "test", Transcript: host}},
		{name: "no-host", opts: ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "lead1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServerWithOptions(tc.opts)
			ordinaryToolInventory(t, s)
			listed := listToolNames(t, s)
			for _, name := range []string{transcriptSearchTool, transcriptReadTool} {
				if listed[name] {
					t.Fatalf("tools/list advertises %s on a non-hosted connection", name)
				}
				args := map[string]any{}
				if name == transcriptReadTool {
					args["source"] = "audit"
				}
				text, isErr := callTranscript(t, s, name, args)
				if !isErr || text != transcriptUnsupportedRefusal(name) {
					t.Fatalf("%s: isErr=%v text=%q", name, isErr, text)
				}
			}
			if host.searches+host.reads != 0 {
				t.Fatal("a non-hosted call reached the daemon")
			}
		})
	}
}

func TestTranscriptToolsJSONAndArgumentErrors(t *testing.T) {
	f := newHostedKeyFixture(t)
	host := newFakeTranscriptHost()
	host.readResp = wsdashboard.TranscriptReadResponse{}
	s := hostedTranscriptServer(t, f, f.hosted, host)

	text, isErr := callTranscript(t, s, transcriptSearchTool, map[string]any{
		"format": "json", "sources": []any{"ring"}, "kinds": []any{"reply"}, "order": "oldest",
		"since": "2026-12-01T00:00:00Z", "limit": 50, "max_bytes": 65536,
	})
	if isErr {
		t.Fatalf("search json: %s", text)
	}
	var search map[string]any
	if err := json.Unmarshal([]byte(text), &search); err != nil {
		t.Fatalf("search json is not an object: %v: %s", err, text)
	}
	if hits, ok := search["hits"].([]any); !ok || len(hits) != 1 {
		t.Fatalf("search json hits = %#v", search["hits"])
	}
	req := host.lastSearch
	if len(req.Sources) != 1 || req.Sources[0] != "ring" || len(req.Kinds) != 1 || req.Order != "oldest" || req.SinceMs == 0 || req.Limit != 50 || req.MaxBytes != 65536 {
		t.Fatalf("search request = %+v", req)
	}

	text, isErr = callTranscript(t, s, transcriptReadTool, map[string]any{"format": "json", "source": "audit"})
	if isErr {
		t.Fatalf("read json: %s", text)
	}
	var read map[string]any
	if err := json.Unmarshal([]byte(text), &read); err != nil {
		t.Fatalf("read json is not an object: %v: %s", err, text)
	}
	if recs, ok := read["records"].([]any); !ok || len(recs) != 0 {
		t.Fatalf("empty read must return records: [], got %#v", read["records"])
	}

	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{transcriptReadTool, map[string]any{}, "source"},
		{transcriptReadTool, map[string]any{"source": "audit", "before": -1}, "before must be 0 or greater"},
		{transcriptSearchTool, map[string]any{"limit": 1.5}, "limit"},
		{transcriptSearchTool, map[string]any{"since": "yesterday"}, "since"},
	} {
		text, isErr := callTranscript(t, s, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Fatalf("%s %v: isErr=%v text=%q, want %q", tc.tool, tc.args, isErr, text, tc.want)
		}
	}
}

func TestTranscriptToolSchemasFitByteCap(t *testing.T) {
	f := newHostedKeyFixture(t)
	s := hostedTranscriptServer(t, f, f.hosted, newFakeTranscriptHost())
	ordinaryToolInventory(t, s)
	found := 0
	for _, tool := range listedToolSizes(t, s) {
		if !isTranscriptTool(tool.name) {
			continue
		}
		found++
		t.Logf("%s: %d B", tool.name, tool.size)
		if tool.size > toolSchemaByteCap {
			t.Fatalf("%s listed schema is %d B, over the %d B cap", tool.name, tool.size, toolSchemaByteCap)
		}
	}
	if found != 2 {
		t.Fatalf("listed %d transcript tools on a hosted connection, want 2", found)
	}
}

// Against the real daemon, a verbatim read of the caller's own ring returns
// the body with the caller's ws key scrubbed.
func TestTranscriptToolsRealDaemonScrubsWSKeys(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	dir := filepath.Join(t.TempDir(), "dashboard")
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()

	f := newHostedKeyFixture(t)
	self := wsmailbox.ReplyID(f.hosted)
	if !wsdashboard.ValidReplyID(self) {
		t.Fatalf("precondition: %q is not a valid reply id", self)
	}
	ring := wslive.RingDir(wsdashboard.SessionDir(dir, self))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: wslive.RingReply, Text: "needle " + f.hosted + " leaked"}}); err != nil {
		t.Fatal(err)
	}
	s := hostedTranscriptServer(t, f, f.hosted, daemon)

	for _, format := range []string{"", "json"} {
		args := map[string]any{"source": "ring"}
		if format != "" {
			args["format"] = format
		}
		text, isErr := callTranscript(t, s, transcriptReadTool, args)
		if isErr || !strings.Contains(text, "needle") {
			t.Fatalf("read (format %q): isErr=%v text=%q", format, isErr, text)
		}
		if strings.Contains(text, f.hosted) {
			t.Fatalf("read (format %q) leaks the caller's ws key: %q", format, text)
		}
	}
}

// Code Mode ws.transcript.search / ws.transcript.read return the JSON object,
// not the text rendering.
func TestTranscriptToolsCodeModeReturnObjects(t *testing.T) {
	f := newHostedKeyFixture(t)
	host := newFakeTranscriptHost()
	s := hostedTranscriptServer(t, f, f.hosted, host)
	code := "const s = ws.transcript.search({ query: 'needle' }); const r = ws.transcript.read({ source: s.hits[0].source, id: s.hits[0].id });" +
		" return (Array.isArray(s.hits) && Array.isArray(r.records)) ? 'objects:' + s.hits[0].id + ':' + r.records[0].text : 'text';"
	resp := keyedCall(t, s, 1, f.hosted, "do", map[string]any{"code": code})
	if toolIsError(t, resp) || !strings.Contains(resp, "objects:ev-0001:verbatim body") {
		t.Fatalf("ws/do transcript calls: %s", resp)
	}
	if host.lastRead.Source != wsdashboard.TranscriptSourceAudit || host.lastRead.ID != "ev-0001" || host.lastRead.CallerReplyID != wsmailbox.ReplyID(f.hosted) {
		t.Fatalf("ws/do read request = %+v", host.lastRead)
	}
}
