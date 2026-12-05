package wsdashboard

import (
	stdhtml "html"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestConversationAgentProjectionHTMLAndZeroExtraSnapReads(t *testing.T) {
	now := testNow
	snapCalls := 0
	indexed := map[string]Session{
		"rid-ended": {
			Registration: Registration{ReplyID: "rid-ended", Harness: "codex"},
			Label:        "Ended Reviewer",
		},
	}
	lookup := sessionLookup{
		session: func(replyID string) (Session, bool) {
			s, ok := indexed[replyID]
			return s, ok
		},
		snapshot: func(replyID string) *wslive.Snapshot {
			snapCalls++
			t.Errorf("unexpected lookup.snap(%q) during agent projection", replyID)
			return nil
		},
	}
	lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
	snap := liveSnap(now, lead)
	// Use completed/non-active agents so subagentProjection doesn't invoke lookup.snap either.
	snap.Agents = []wslive.Agent{
		{ID: "ag-1", ReplyID: "rid-worker-1", Harness: "claude", Label: "Auth Worker", Status: "done"},
		{ID: "ag-2", ReplyID: "rid-worker-2", Harness: "agy", Label: "UI Explorer", Status: "failed"},
	}

	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Text: "Start work"}),
		// Standalone tools (not absorbed because followed by no RingTurn? Wait: wrap inside turn + standalone).
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 4, Failed: 1, DurationMs: 2500,
			Batches: []wslive.ToolBatch{
				{
					Names: []string{"Read", "mcp_ws_agent_spawn_playbook", "mcp_ws_mailbox_send", "mcp_ws_agent_spawn"},
					Calls: 4, Failed: 1, DurationMs: 2500,
					CallArgs: []wslive.ToolCallArgs{
						{Name: "Read", ArgsPreview: "main.go", ID: "c-read"},
						{Name: "mcp_ws_agent_spawn_playbook", ArgsPreview: "Auth Worker", ID: "c-spawn-ok"},
						{Name: "mcp_ws_mailbox_send", ArgsPreview: "id:rid-ended check status", ID: "c-send-ended"},
						{Name: "mcp_ws_agent_spawn", ArgsPreview: "UI Explorer", ID: "c-spawn-fail", Failed: true},
					},
				},
			},
		}}),
		// Mail inside the turn gap (absorbed into TurnSummary).
		ringRecord(3, wslive.RingEntry{
			Kind:      wslive.RingMail,
			Direction: wslive.MailSent,
			Peer:      "id:rid-worker-1",
			Title:     "Please run tests",
		}),
		ringRecord(4, wslive.RingEntry{
			Kind:       wslive.RingTurn,
			Done:       4,
			Failed:     1,
			DurationMs: 2500,
			Reason:     "completed",
		}),
		// Lead-only whiteboard update: MUST be excluded.
		ringRecord(5, dashboardEffect("board recap")),
		// Standalone mail received from live subagent.
		ringRecord(6, wslive.RingEntry{
			Kind:      wslive.RingMail,
			Direction: wslive.MailRecv,
			Peer:      "id:rid-worker-1",
			Title:     "Tests green",
		}),
		// System mail (peer "system"): MUST be excluded.
		ringRecord(7, wslive.RingEntry{
			Kind:      wslive.RingMail,
			Direction: wslive.MailRecv,
			Peer:      "system",
			Title:     "compaction notice",
		}),
		// Subagent wake (subagent_done & subagent_failed).
		ringRecord(8, wslive.RingEntry{
			Kind:   wslive.RingWake,
			Cause:  "subagent_done",
			Source: "id:rid-worker-1",
			Title:  "Auth Worker finished",
		}),
		ringRecord(9, wslive.RingEntry{
			Kind:   wslive.RingWake,
			Cause:  "subagent_failed",
			Source: "id:rid-worker-2",
			Title:  "UI Explorer failed",
		}),
		// Background exec wake: MUST be excluded.
		ringRecord(10, wslive.RingEntry{
			Kind:   wslive.RingWake,
			Cause:  "background_exit",
			Source: "exec-1",
			Title:  "go test exited",
		}),
		// Standalone RingTools outside any completed turn -> renders auditcallrow directly.
		ringRecord(11, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 500,
			Batches: []wslive.ToolBatch{
				{
					Names: []string{"mcp_ws_agent_spawn"},
					Calls: 1, DurationMs: 500,
					CallArgs: []wslive.ToolCallArgs{
						{Name: "mcp_ws_agent_spawn", ArgsPreview: "Pending Scout", ID: "c-pending"},
					},
				},
			},
		}}),
	}

	v := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", now),
		Snapshot: snap,
		Ring:     ring,
		Lookup:   lookup,
		Now:      now,
	})
	v.Lang = "en"

	if snapCalls != 0 {
		t.Fatalf("expected 0 lookup.snap calls, got %d", snapCalls)
	}

	set, err := renderSessionRegions(v, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	entries := stdhtml.UnescapeString(string(set[regionEntries].HTML))

	// 1. turnauditcallrow inside collapsed d-turn, mailhead, agenthead, pending spawn.
	for _, want := range []string{
		`class="au-call-details" data-key="call-c-spawn-ok" data-agent-action="spawn" data-agent-id="ag-1" data-agent-harness="claude" data-agent-role="Auth Worker"`,
		`class="au-call-details" data-key="call-c-send-ended" data-agent-action="send" data-agent-id="rid-ended" data-agent-harness="codex" data-agent-role="Ended Reviewer"`,
		`class="au-call-details" data-key="call-c-spawn-fail" data-agent-action="fail" data-agent-id="ag-2" data-agent-harness="agy" data-agent-role="UI Explorer"`,
		// Mail inside turn gap (d-turn-mail-gap).
		`<span class="row-content" data-agent-action="send" data-agent-id="ag-1" data-agent-harness="claude" data-agent-role="Auth Worker"><span class="mpeer">id:rid-worker-1</span><span class="mfirst">Please run tests</span>`,
		// Mail received.
		`<span class="row-content" data-agent-action="recv" data-agent-id="ag-1" data-agent-harness="claude" data-agent-role="Auth Worker"><span class="mpeer">id:rid-worker-1</span><span class="mfirst">Tests green</span>`,
		// Subagent wakes (subagent_done -> recv, subagent_failed -> fail).
		`<span class="row-content" data-agent-action="recv" data-agent-id="ag-1" data-agent-harness="claude" data-agent-role="Auth Worker"><span class="mpeer">id:rid-worker-1</span><span class="mfirst">subagent_done</span>`,
		`<span class="row-content" data-agent-action="fail" data-agent-id="ag-2" data-agent-harness="agy" data-agent-role="UI Explorer"><span class="mpeer">id:rid-worker-2</span><span class="mfirst">subagent_failed</span>`,
		// Pending spawn (no snapshot agent match yet): action="spawn", role="Pending Scout", NO data-agent-id.
		`class="au-call-details" data-key="call-c-pending" data-agent-action="spawn" data-agent-role="Pending Scout"`,
		// Exclusions verified in HTML: system mail and background_exit have clean <span class="row-content">.
		`<span class="row-content"><span class="mpeer">system</span>`,
		`<span class="row-content"><span class="mpeer">exec-1</span>`,
	} {
		if !strings.Contains(entries, want) {
			t.Errorf("rendered HTML missing %q", want)
		}
	}

	// 2. Non-agent Read call must NOT carry data-agent-action.
	if idx := strings.Index(entries, `data-key="call-c-read"`); idx < 0 {
		t.Fatalf("expected call-c-read details in HTML")
	} else {
		lineEnd := strings.Index(entries[idx:], ">")
		tag := entries[idx : idx+lineEnd]
		if strings.Contains(tag, "data-agent-") {
			t.Errorf("non-agent Read call unexpectedly carried data-agent-* attributes: %s", tag)
		}
	}

	// 3. Pending spawn must NOT invent a data-agent-id.
	if idx := strings.Index(entries, `data-key="call-c-pending"`); idx < 0 {
		t.Fatalf("expected call-c-pending details in HTML")
	} else {
		lineEnd := strings.Index(entries[idx:], ">")
		tag := entries[idx : idx+lineEnd]
		if strings.Contains(tag, "data-agent-id=") {
			t.Errorf("pending spawn unexpectedly emitted data-agent-id: %s", tag)
		}
	}

	// 4. .wbupdate, SystemMail ("system"), and background_exit wake must NOT carry data-agent-*.
	for _, e := range v.Conversation.Entries {
		switch e.Kind {
		case wslive.RingWhiteboardEffects:
			if e.AgentAction != "" || e.AgentID != "" {
				t.Errorf("RingWhiteboardEffects unexpectedly projected agent metadata: %+v", e)
			}
		case wslive.RingMail:
			if e.SystemMail() && (e.AgentAction != "" || e.AgentID != "") {
				t.Errorf("SystemMail unexpectedly projected agent metadata: %+v", e)
			}
		case wslive.RingWake:
			if e.Cause == "background_exit" && (e.AgentAction != "" || e.AgentID != "") {
				t.Errorf("background_exit wake unexpectedly projected agent metadata: %+v", e)
			}
		}
	}
}

func TestConversationAgentProjectionSavedConversationDegraded(t *testing.T) {
	now := testNow
	snapCalls := 0
	lookup := sessionLookup{
		session: func(replyID string) (Session, bool) {
			if replyID == "rid-historic" {
				return Session{
					Registration: Registration{ReplyID: "rid-historic", Harness: "codex"},
					Label:        "Historic Codex",
				}, true
			}
			return Session{}, false
		},
		snapshot: func(replyID string) *wslive.Snapshot {
			snapCalls++
			return nil
		},
	}
	contacts := []Contact{
		{Address: "reviewer@worktree", ReplyID: "rid-historic"},
	}

	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{
			Kind:      wslive.RingMail,
			Direction: wslive.MailSent,
			Peer:      "reviewer@worktree",
			Title:     "Review diff",
		}),
		ringRecord(2, wslive.RingEntry{
			Kind:      wslive.RingMail,
			Direction: wslive.MailRecv,
			Peer:      "id:rid-gone",
			Title:     "All done",
		}),
	}

	v := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", now),
		Snapshot: nil,
		Ring:     ring,
		Lookup:   lookup,
		Page:     PageContent{Contacts: contacts},
		Now:      now,
	})
	if !v.SavedConversation {
		t.Fatalf("expected SavedConversation=true when Snapshot is nil")
	}
	cv := v.Conversation

	if snapCalls != 0 {
		t.Fatalf("SavedConversation projection invoked lookup.snap %d times, want 0", snapCalls)
	}
	if len(cv.Entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(cv.Entries))
	}
	// Contact resolved via contacts + lookup.get.
	e0 := cv.Entries[0]
	if e0.AgentID != "rid-historic" || e0.AgentHarness != "codex" || e0.AgentRole != "Historic Codex" || e0.AgentAction != "send" {
		t.Errorf("contact mail projection = (%q,%q,%q,%q), want (rid-historic,codex,Historic Codex,send)",
			e0.AgentID, e0.AgentHarness, e0.AgentRole, e0.AgentAction)
	}
	// Reaped agent (neither in snapshot nor index): degrades cleanly with reply id, empty harness.
	e1 := cv.Entries[1]
	if e1.AgentID != "rid-gone" || e1.AgentHarness != "" || e1.AgentRole != "rid-gone" || e1.AgentAction != "recv" {
		t.Errorf("reaped mail projection = (%q,%q,%q,%q), want (rid-gone,'',rid-gone,recv)",
			e1.AgentID, e1.AgentHarness, e1.AgentRole, e1.AgentAction)
	}
}

func TestConversationAgentProjectionStandaloneAuditCallRow(t *testing.T) {
	now := testNow
	lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
	snap := liveSnap(now, lead)
	snap.Agents = []wslive.Agent{
		{ID: "ag-solo", ReplyID: "rid-solo", Harness: "codex", Label: "Solo Worker", Status: "done"},
	}
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 300,
			Batches: []wslive.ToolBatch{
				{
					Names: []string{"mcp_ws_agent_spawn"},
					Calls: 1, DurationMs: 300,
					CallArgs: []wslive.ToolCallArgs{
						{Name: "mcp_ws_agent_spawn", ArgsPreview: "Solo Worker", ID: "c-solo"},
					},
				},
			},
		}}),
	}
	v := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", now),
		Snapshot: snap,
		Ring:     ring,
		Now:      now,
	})
	v.Lang = "en"
	// Force standalone audittools rendering by clearing TurnSummary (mirrors non-turn tool entry).
	v.Conversation.Entries[0].TurnSummary = nil
	set, err := renderSessionRegions(v, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	entries := stdhtml.UnescapeString(string(set[regionEntries].HTML))
	want := `class="au-call-details" data-key="call-c-solo" data-agent-action="spawn" data-agent-id="ag-solo" data-agent-harness="codex" data-agent-role="Solo Worker"`
	if !strings.Contains(entries, want) {
		t.Errorf("standalone auditcallrow missing %q\nHTML:\n%s", want, entries)
	}
}

func TestConversationAgentProjectionInvalidatesEntryCacheAndTurnRev(t *testing.T) {
	now := testNow
	lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Text: "Spawn worker"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 1200,
			Batches: []wslive.ToolBatch{
				{
					Names: []string{"mcp_ws_agent_spawn_playbook"},
					Calls: 1, DurationMs: 1200,
					CallArgs: []wslive.ToolCallArgs{
						{Name: "mcp_ws_agent_spawn_playbook", ArgsPreview: "Code Reviewer", ID: "call-spawn-1"},
					},
				},
			},
		}}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingTurn, Done: 1, DurationMs: 1200, Reason: "completed"}),
	}

	cache := newEntryCache()

	// Pass 1: pending spawn — agent is not yet in snapshot.
	snap1 := liveSnap(now, lead)
	v1 := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", now),
		Snapshot: snap1,
		Ring:     ring,
		Now:      now,
	})
	v1.Lang = "en"
	rev1 := v1.Conversation.Entries[1].TurnSummary.TurnRev()
	set1, err := renderSessionRegions(v1, cache)
	if err != nil {
		t.Fatal(err)
	}
	html1 := stdhtml.UnescapeString(string(set1[regionEntries].HTML))
	if !strings.Contains(html1, `class="au-call-details" data-key="call-call-spawn-1" data-agent-action="spawn" data-agent-role="Code Reviewer"`) {
		t.Fatalf("pass 1 missing pending spawn attributes:\n%s", html1)
	}
	if strings.Contains(html1, `data-agent-id="ag-rev"`) {
		t.Fatalf("pass 1 unexpectedly contained resolved agent ID:\n%s", html1)
	}

	// Pass 2: same ring + same entryCache, now snapshot contains the spawned agent.
	snap2 := liveSnap(now, lead)
	snap2.Agents = []wslive.Agent{
		{ID: "ag-rev", ReplyID: "rid-rev", Harness: "agy", Label: "Code Reviewer", Status: "done"},
	}
	v2 := buildSessionView(pageInputs{
		Session:  liveSession("self", "/proj", now),
		Snapshot: snap2,
		Ring:     ring,
		Now:      now,
	})
	v2.Lang = "en"
	rev2 := v2.Conversation.Entries[1].TurnSummary.TurnRev()
	if rev1 == rev2 {
		t.Fatalf("TurnRev() did not change when pending spawn resolved: both %q", rev1)
	}
	set2, err := renderSessionRegions(v2, cache)
	if err != nil {
		t.Fatal(err)
	}
	html2 := stdhtml.UnescapeString(string(set2[regionEntries].HTML))
	if !strings.Contains(html2, `class="au-call-details" data-key="call-call-spawn-1" data-agent-action="spawn" data-agent-id="ag-rev" data-agent-harness="agy" data-agent-role="Code Reviewer"`) {
		t.Fatalf("pass 2 served stale entryCache HTML after spawn resolution:\n%s", html2)
	}
}

func TestConversationAgentProjectionAgentSenderAlias(t *testing.T) {
	idx := newAgentIdentityIndex(nil, nil, sessionLookup{})
	idx.byReplyID["child"] = agentIdentity{ID: "child-agent", ReplyID: "child", Harness: "codex", Role: "Worker"}
	for _, address := range []string{"id:child", "agent:child"} {
		got, ok := idx.resolveReplyOrAddress(address)
		if !ok || got.ID != "child-agent" || got.Harness != "codex" || got.Role != "Worker" {
			t.Fatalf("%s: %+v, %v", address, got, ok)
		}
		meta, ok := idx.resolveToolCall("mailbox.send", "", address+" status", false)
		if !ok || meta.ID != "child-agent" || meta.Harness != "codex" || meta.Role != "Worker" {
			t.Fatalf("tool %s: %+v, %v", address, meta, ok)
		}
	}
}
