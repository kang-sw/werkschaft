package wsdashboard

import (
	"bytes"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	stdhtml "html"
	"reflect"
	"strings"
	"testing"
)

func flatSummary(calls ...wslive.ToolCallArgs) *wslive.ToolSummary {
	s := &wslive.ToolSummary{Calls: len(calls)}
	for _, c := range calls {
		s.Batches = append(s.Batches, wslive.ToolBatch{Calls: 1, DurationMs: 100, InBytes: c.InBytes, OutBytes: c.OutBytes, CallArgs: []wslive.ToolCallArgs{c}})
		s.InBytes += c.InBytes
		s.OutBytes += c.OutBytes
	}
	return s
}
func TestFlatChronologicalStream(t *testing.T) {
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Text: "go", Origin: "whiteboard"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingReply, Text: "before"}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "a", Name: "Read"})}),
		ringRecord(4, wslive.RingEntry{Kind: wslive.RingMail, Peer: "peer", Title: "mail"}),
		ringRecord(5, wslive.RingEntry{Kind: wslive.RingWake, Cause: "subagent_done", Text: "wake"}),
		ringRecord(6, wslive.RingEntry{Kind: wslive.RingReply, Text: "after"}),
		ringRecord(7, wslive.RingEntry{Kind: wslive.RingTurn, Done: 1, Reason: "completed"}),
	}
	raw := string(renderIdleHistory(t, ring, "en")[regionEntries].HTML)
	rows := splitEntryRows(raw)
	if rows == nil {
		t.Fatal("entries do not split")
	}
	var want []string
	for _, r := range ring {
		want = append(want, r.Name)
	}
	if !reflect.DeepEqual(rows.order, want) {
		t.Fatalf("order=%v want=%v", rows.order, want)
	}
	for _, gone := range []string{"toolsline", "data-turn-absorbed", "data-turn-live-absorbed", "data-replies", "src wb", "data-conv-turn-summary"} {
		if strings.Contains(raw, gone) {
			t.Errorf("retained %s", gone)
		}
	}
}
func TestFlatFooterTokensAnchorsAndCache(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "reasoning"}[wrapped], func(t *testing.T) {
			turn := wslive.RingEntry{Kind: wslive.RingTurn, Failed: 1, Reason: "failed", DurationMs: 300}
			if wrapped {
				turn.SummaryHistory = &wslive.SummaryHistory{V: 1, Commit: strings.Repeat("b", 64), Requests: []wslive.SummaryAttempt{{Request: 1, Attempt: 1, Provider: "openai", API: "openai-responses", Model: "gpt-5", Status: wslive.SummaryComplete, Parts: []wslive.SummaryPart{{Text: "Reasoned.", Status: wslive.SummaryComplete, ObservedBytes: 9, RetainedBytes: 9}}}}}
			}
			ring := []wslive.RingRecord{
				ringRecord(1, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{InBytes: 400}}),
				ringRecord(2, wslive.RingEntry{Kind: wslive.RingReply, Text: "12345678"}),
				ringRecord(3, turn),
			}
			v := historyView(ring, "", PageContent{}, sessionLookup{})
			e := v.Conversation.Entries[2]
			if e.TurnTok != 102 || !e.TurnTokEst {
				t.Fatalf("estimate %d %v", e.TurnTok, e.TurnTokEst)
			}
			a, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := a.templateFor("en").ExecuteTemplate(&buf, "entry", e); err != nil {
				t.Fatal(err)
			}
			raw := stdhtml.UnescapeString(buf.String())
			rows := splitEntryRows("<div class=\"centries\">" + raw + "</div>")
			if rows == nil || len(rows.order) != 1 {
				t.Fatalf("footer not atomic: %s", raw)
			}
			row := rows.rows[e.Key].HTML
			tag, _, _ := strings.Cut(row, ">")
			for _, want := range []string{`data-entry="` + e.Key + `"`, `data-conv-turn="1"`, `data-turn-at="` + e.AtRFC + `"`, `data-turn-failed="1"`, `data-turn-tok="102"`, `data-turn-tok-est="1"`} {
				if !strings.Contains(tag, want) {
					t.Errorf("outer anchor missing %s: %s", want, tag)
				}
			}
			for _, want := range []string{`class="conv-audit-items"`, `class="d-turn-reason">failed`, "~+102 tok"} {
				if !strings.Contains(raw, want) {
					t.Errorf("missing %s", want)
				}
			}
			if wrapped && !strings.HasPrefix(raw, `<div class="turn-with-summary"`) {
				t.Fatal("missing wrapper")
			}
			trimmed := historyView(ring[1:], "", PageContent{}, sessionLookup{}).Conversation.Entries[1]
			if trimmed.TurnTok != 2 || entryCacheKey(trimmed) == entryCacheKey(e) {
				t.Fatal("ring eviction retained stale footer estimate")
			}
			key := entryCacheKey(e)
			e.TurnTok++
			if entryCacheKey(e) == key {
				t.Fatal("token cache stale")
			}
			e.TurnTok--
			e.TurnTokEst = false
			if entryCacheKey(e) == key {
				t.Fatal("estimate flag cache stale")
			}
			ring[2].AddedTokens = 12345
			exact := historyView(ring, "", PageContent{}, sessionLookup{}).Conversation.Entries[2]
			if exact.TurnTok != 12345 || exact.TurnTokEst || exact.TurnTokenText() != "+12.3k tok" {
				t.Fatalf("exact %+v", exact)
			}
		})
	}
	zero := string(renderIdleHistory(t, []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingTurn})}, "en")[regionEntries].HTML)
	if !strings.Contains(zero, `data-conv-turn="1"`) {
		t.Fatal("zero-tool footer omitted")
	}
}
func TestFlatLiveGapGateAndDoContinuation(t *testing.T) {
	s := flatSummary(wslive.ToolCallArgs{ID: "do-1-1", Name: "ws/fs.read"})
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingTools, Tools: s}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingMail, Peer: "peer"}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingTools, Tools: s}),
	}
	for _, phase := range []string{"idle", wslive.PhaseTool} {
		t.Run(phase, func(t *testing.T) {
			lead := wslive.Lead{Activity: wslive.Activity{Phase: phase}, TurnStartedAt: 1, ToolGap: s}
			v := buildSessionView(pageInputs{Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, lead), Ring: ring, Now: testNow})
			if v.Conversation.Entries[2].DoAnchors["do-1"] != ring[2].Name+":do-1" {
				t.Fatal("empty-parent fragments merged across mail")
			}
			raw := string(mustRegions(t, v)[regionConvLive].HTML)
			if strings.Contains(raw, `data-key="tools-live"`) != (phase != "idle") {
				t.Fatalf("gate: %s", raw)
			}
			if phase != "idle" && !strings.Contains(raw, `data-do-id="`+ring[0].Name+`:do-1"`) {
				t.Fatal("live continuation lost")
			}
			if phase != "idle" && (!strings.Contains(raw, "au-run") || strings.Contains(raw, "au-done")) {
				t.Fatalf("in-flight continuation must render running: %s", raw)
			}
		})
	}
	ring = append(ring, ringRecord(4, wslive.RingEntry{Kind: wslive.RingTurn}), ringRecord(5, wslive.RingEntry{Kind: wslive.RingTools, Tools: s}))
	cv := historyView(ring, "", PageContent{}, sessionLookup{}).Conversation
	if cv.Entries[4].DoAnchors["do-1"] != ring[4].Name+":do-1" {
		t.Fatal("turn failed to reset identity")
	}
	e := cv.Entries[4]
	key := entryCacheKey(e)
	e.DoAnchors = map[string]string{"do-1": "different:do-1"}
	if entryCacheKey(e) == key {
		t.Fatal("anchor cache stale")
	}
	// With no ParentID, a separated execution gets a fresh identity.
	ring = append(ring, ringRecord(6, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "other", Name: "Read"})}), ringRecord(7, wslive.RingEntry{Kind: wslive.RingTools, Tools: s}))
	cv = historyView(ring, "", PageContent{}, sessionLookup{}).Conversation
	if cv.Entries[6].DoAnchors["do-1"] != ring[6].Name+":do-1" {
		t.Fatal("nonadjacent tools merged")
	}
}
func TestFlatDoRowsAndSumi(t *testing.T) {
	// Historical multi-call summaries keep same-summary nesting, including an
	// outer-as-head. Cross-entry per-call chronology is covered separately.
	for _, parent := range []string{"", "outer", "absent"} {
		t.Run("parent-"+parent, func(t *testing.T) {
			calls := []wslive.ToolCallArgs{{ID: "do-7-1", ParentID: parent, Name: "ws/fs.read", InBytes: 100}, {ID: "other", Name: "Read"}, {ID: "do-7-2", ParentID: parent, Name: "ws/mailbox.send", OutBytes: 100}}
			if parent == "outer" {
				calls = append(calls, wslive.ToolCallArgs{ID: "outer", Name: "ws/do"})
			}
			rows := buildAuditCallRows("en", flatSummary(calls...), map[string]string{"do-7": "first:do-7"})
			var ids []string
			heads, children := 0, 0
			for _, r := range rows {
				ids = append(ids, r.ID)
				if r.DoHead {
					heads++
					if r.ArgsPreview != "2 calls" || r.TokText != "+50" || r.Duration != "0.2s" {
						t.Errorf("head %+v", r)
					}
				}
				if r.DoInner {
					children++
					if r.DoID != "first:do-7" {
						t.Fatal("identity")
					}
				}
			}
			want := []string{"", "do-7-1", "do-7-2", "other"}
			if parent == "outer" {
				want = []string{"other", "outer", "do-7-1", "do-7-2"}
			}
			if !reflect.DeepEqual(ids, want) || children != 2 || heads != map[bool]int{true: 0, false: 1}[parent == "outer"] {
				t.Fatalf("rows=%v heads=%d children=%d", ids, heads, children)
			}
			a, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			ctx := makeAuditToolsCtx("first", 0, "", flatSummary(calls...), map[string]string{"do-7": "first:do-7"})
			if err := a.templateFor("en").ExecuteTemplate(&buf, "audittools", ctx); err != nil {
				t.Fatal(err)
			}
			raw := buf.String()
			for _, want := range []string{`class="au-do-child" data-do-id="first:do-7"`, `data-do-inner="1"`, `data-key="call-do-7-1"`, `data-call="do-7-1"`, `data-sumi="send"`} {
				if !strings.Contains(raw, want) {
					t.Errorf("missing %s: %s", want, raw)
				}
			}
			if parent != "" && !strings.Contains(raw, `data-do-parent="`+parent+`"`) {
				t.Fatal("parent join missing")
			}
		})
	}
	rows := buildAuditCallRows("en", flatSummary(wslive.ToolCallArgs{ID: "outer", Name: "ws/do"}))
	if len(rows) != 1 || rows[0].DoHead || rows[0].DoID != "" {
		t.Fatal("outer fallback")
	}
	for name, want := range map[string]string{
		"mcp__ws__whiteboard.update":        "wb",
		" wb:topic ":                        "wb",
		"wsflow/mailbox.recv":               "recv",
		"ws/mail.read":                      "recv",
		"ws/mailbox.send":                   "send",
		"spawn_agent":                       "spawn",
		"ws/agent.spawn_playbook":           "spawn",
		"ws/do":                             "wsdo",
		"mcp_ws_whiteboard_update":          "wb",
		"mcp_ws_e9b3c778_whiteboard_update": "wb",
		"mcp_wsflow_e9b3c778_mailbox_send":  "send",
		"mcp_ws_e9b3c778_mailbox_recv":      "recv",
		"mcp_ws_do":                         "wsdo",
		"mcp_ws_e9b3c778_do":                "wsdo",
		"mcp_ws_e9b3c778_agent_spawn":       "spawn",
		"mcp_ws_nothex99_do":                "tool",
		"mcp_ws_e9b3c77_do":                 "tool",
		"mcp_ws_e9b3c7780_do":               "tool",
		"mcp_ws_E9B3C778_do":                "tool",
		"mcp_other_e9b3c778_do":             "tool",
		"mcp_ws_E9B3C778_whiteboard_update": "tool",
		"mcp_ws_nothex99_whiteboard_update": "tool",
		"mcp_ws_e9b3c77_whiteboard_update":  "tool",
		"mcp_ws_ws_git_status":              "tool",
		"mcp_ws_mcp_git_status":             "tool",
		"mcp_ws_mcp_ws_mailbox_send":        "tool",
		"mcp_ws_ws.do":                      "tool",
		"mcp_ws_mcp__ws__do":                "tool",
		"mcp_wsflow_e9b3c778_ws.do":         "tool",
		"mcp_wsflow_do":                     "wsdo",
		"mcp__ws__do":                       "wsdo",
		"Read":                              "tool",
	} {
		if got := callSumi(name); got != want {
			t.Errorf("%s=%s want %s", name, got, want)
		}
	}
}

func TestToolFamilyCategoryAGYAliases(t *testing.T) {
	for name, want := range map[string]string{
		"mcp__ws__whiteboard_update":           "tickets",
		"mcp_ws_whiteboard_update":             "tickets",
		"mcp_ws_e9b3c778_whiteboard_update":    "tickets",
		"mcp_wsflow_e9b3c778_tickets_query":    "tickets",
		"mcp_ws_e9b3c778_git_status":           "git",
		"mcp_ws_e9b3c778_exec_shell":           "exec",
		"mcp_ws_e9b3c778_agent_list":           "agent",
		"mcp_ws_nothex99_whiteboard_update":    "think",
		"mcp_ws_e9b3c77_whiteboard_update":     "think",
		"mcp_ws_e9b3c7780_whiteboard_update":   "think",
		"mcp_ws_E9B3C778_whiteboard_update":    "think",
		"mcp_other_e9b3c778_whiteboard_update": "think",
	} {
		if got := toolFamilyCategory(name); got != want {
			t.Errorf("toolFamilyCategory(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestAuditToolRowKeepsRawAliasedNameInTitle(t *testing.T) {
	const name = "mcp_ws_e9b3c778_do"
	for _, tc := range []struct {
		kind               string
		batch              wslive.ToolBatch
		title, label, sumi string
	}{
		{"detail", wslive.ToolBatch{Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "a1", Name: name}}}, name, "do", "wsdo"},
		{"names", wslive.ToolBatch{Calls: 1, Names: []string{name}}, name + " · 1 call", "do · 1 call", "tool"},
		{"tally", wslive.ToolBatch{Calls: 1, Tools: []wslive.ToolTally{{Name: name, Calls: 1}}}, name + " · 1 call", "do · 1 call", "tool"},
		{"mixed", wslive.ToolBatch{Calls: 2, Names: []string{name, "Read"}}, name + ", Read · 2 calls", "do, Read · 2 calls", "tool"},
		{"anonymous", wslive.ToolBatch{Calls: 1}, "1 call", "1 call", "tool"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			summary := &wslive.ToolSummary{Calls: tc.batch.Calls, Batches: []wslive.ToolBatch{tc.batch}}
			ctx := makeAuditToolsCtx("e1", 0, "", summary)
			html := renderNamed(t, "audittools", ctx)
			want := `<span class="au-tool" title="` + tc.title + `">` + tc.label + `</span>`
			if !strings.Contains(html, want) || !strings.Contains(html, `data-sumi="`+tc.sumi+`"`) {
				t.Errorf("want %s and data-sumi=%q in %s", want, tc.sumi, html)
			}
		})
	}
}

func TestAuditMixedDialectBatchTitles(t *testing.T) {
	const claude = "mcp__ws__tracker_update"
	const agy = "mcp_ws_e9b3c778_do"
	const flow = "mcp_wsflow_git_status"
	for kind, batch := range map[string]wslive.ToolBatch{
		"names": {Calls: 3, Names: []string{claude, agy, flow}},
		"tally": {Calls: 3, Tools: []wslive.ToolTally{
			{Name: claude, Calls: 1}, {Name: agy, Calls: 1}, {Name: flow, Calls: 1},
		}},
	} {
		t.Run(kind, func(t *testing.T) {
			summary := &wslive.ToolSummary{Calls: batch.Calls, Batches: []wslive.ToolBatch{batch}}
			html := renderNamed(t, "audittools", makeAuditToolsCtx("e1", 0, "", summary))
			const want = `<span class="au-tool" title="tracker_update, ` + agy + `, ` + flow + ` · 3 calls">tracker_update, do, git_status · 3 calls</span>`
			if !strings.Contains(html, want) {
				t.Errorf("want %s in %s", want, html)
			}
		})
	}
}

func TestHeldSteerCapabilityProjection(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		for _, steered := range []bool{false, true} {
			for _, system := range []bool{false, true} {
				records := []wsinbox.Record{{Name: "held.json", Entry: wsinbox.Entry{Parts: []string{"payload"}, Steer: steered, SystemNotice: system}}}
				views := heldViewsWithSteer(records, "", "", allowed)
				v := views[0]
				if v.CanSteer != allowed || v.Steer != steered || v.SystemNotice != system {
					t.Fatalf("projection = %#v", v)
				}
				a, err := loadDashboardAssets()
				if err != nil {
					t.Fatal(err)
				}
				var b bytes.Buffer
				if err := a.templateFor("en").ExecuteTemplate(&b, "held", v); err != nil {
					t.Fatal(err)
				}
				raw := b.String()
				if strings.Contains(raw, `class="heldtag steertag"`) != (allowed && steered) || strings.Contains(raw, `data-steer=`) != (allowed && !steered) || !strings.Contains(raw, `data-cancel=`) {
					t.Fatalf("controls: %s", raw)
				}
				origin := `class="src wb">whiteboard`
				if system {
					origin = `class="src">system`
				}
				if !strings.Contains(raw, origin) {
					t.Fatalf("origin: %s", raw)
				}
			}
		}
	}
}

func TestHeldExecSteerCapabilityProjection(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []bool{false, true} {
		v := heldViewsWithSteer([]wsinbox.Record{{Name: "exec.json", Entry: wsinbox.Entry{EventID: "exec:job:exit", Parts: []string{"completed"}, Steer: true, SystemNotice: true}}}, "", "", allowed)[0]
		if v.ExecNotice == nil || !v.Steer || v.CanSteer != allowed {
			t.Fatalf("projection=%#v", v)
		}
		var b bytes.Buffer
		if err := a.templateFor("en").ExecuteTemplate(&b, "held", v); err != nil {
			t.Fatal(err)
		}
		raw := b.String()
		if !strings.Contains(raw, `class="exec-notice held-exec`) || strings.Contains(raw, `class="src`) || strings.Contains(raw, "steer") != allowed {
			t.Fatalf("allowed=%v exec=%s", allowed, raw)
		}
	}
}
