package wsdashboard

import (
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAuditDisplayThinking(t *testing.T) {
	type meta = map[string]any
	signature := meta{wsaudit.MetaSignatureOnly: true}
	for _, tc := range []struct {
		name, harness, subkind, in, out string
		meta                            meta
		empty, signature, incomplete    bool
	}{
		{"encrypted", "codex", "", "", "", signature, true, true, false},
		{"redacted", "claude", "redacted", "", "", signature, true, true, false},
		{"signed", "pi-rpc", "", "", "", signature, true, true, false},
		{"encrypted body", "werk", "", "", "opaque", signature, false, true, false},
		{"empty", "claude", "", "\t", " \n", nil, true, false, false},
		{"input", "werk", "", "plan", "", nil, false, false, false},
		{"output", "codex", "", "", "plan", nil, false, false, false},
		{"capture cap", "agy", "", "", "", meta{wsaudit.MetaIncomplete: true, wsaudit.MetaLossReason: wsaudit.LossCaptureCap}, true, false, true},
		{"partial", "claude", "", "", "part", meta{wsaudit.MetaIncomplete: true}, false, false, true},
		{"loss reason", "claude", "", "", "", meta{wsaudit.MetaLossReason: wsaudit.LossDropped}, true, false, true},
		{"signed loss", "claude", "", "", "", meta{wsaudit.MetaSignatureOnly: true, wsaudit.MetaLost: uint64(1)}, true, true, true},
		{"metadata overflow", "claude", "", "", "", meta{wsauditstore.MetaTruncated: meta{"dropped_keys": 1}}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := wsaudit.Envelope{Kind: wsaudit.KindThinking, Harness: tc.harness, Subkind: tc.subkind, In: tc.in, Out: tc.out, Meta: tc.meta}
			got := summarize([]wsaudit.Envelope{ev}, []int{0})[0]
			if got.Hook != nil || got.ThinkingEmpty != tc.empty || got.SignatureOnly != tc.signature || got.Incomplete != tc.incomplete {
				t.Errorf("summary = %+v, want empty=%t signature=%t incomplete=%t", got, tc.empty, tc.signature, tc.incomplete)
			}
		})
	}
}

// Put all run evidence beyond the old title clip, as in stored hook params.
func displayCodexParams(run string) string {
	return `{"threadId":"` + strings.Repeat("x", auditTitleMax) + `","run":{` + run + `}}`
}

func TestAuditDisplayHooks(t *testing.T) {
	type meta = map[string]any
	const complete = `"status":"completed",`
	const empty = `"statusMessage":null,"entries":[]`
	quiet := displayCodexParams(complete + empty)
	done := meta{"phase": "completed", "status": "completed"}
	enriched := meta{"phase": "completed", "status": "completed", "has_status_message": false, "has_entries": false}
	success := meta{"phase": "hook_response", "outcome": "success", "exit_code": 0}
	zero, two := 0, 2
	for _, tc := range []struct {
		name, harness, out string
		meta               meta
		want               auditHookSummary
	}{
		{"Codex start", "codex", displayCodexParams(`"status":"running"`), meta{"phase": "started"},
			auditHookSummary{Phase: "started", Status: "running"}},
		{"missing phase", "codex", quiet, nil,
			auditHookSummary{Status: "completed"}},
		{"Codex quiet", "codex", quiet, enriched,
			auditHookSummary{Phase: "completed", Status: "completed", SilentSuccess: true}},
		{"legacy quiet", "codex", displayCodexParams(complete + `"statusMessage":"","entries":[]`), done,
			auditHookSummary{Phase: "completed", Status: "completed", SilentSuccess: true}},
		{"failed", "codex", displayCodexParams(`"status":"failed",` + empty), done,
			auditHookSummary{Phase: "completed", Status: "failed"}},
		{"blocked", "codex", quiet, meta{"phase": "completed", "status": "blocked"},
			auditHookSummary{Phase: "completed", Status: "blocked"}},
		{"denied", "codex", displayCodexParams(complete + `"outcome":"denied",` + empty), done,
			auditHookSummary{Phase: "completed", Status: "completed", Outcome: "denied"}},
		{"nonzero", "codex", displayCodexParams(complete + `"exitCode":2,` + empty), done,
			auditHookSummary{Phase: "completed", Status: "completed", ExitCode: &two}},
		{"entry", "codex", displayCodexParams(complete + `"statusMessage":null,"entries":[{},{"message":"check\nmore"}]`), done,
			auditHookSummary{Phase: "completed", Status: "completed", Message: "check"}},
		{"Claude start", "claude", "", meta{"phase": "hook_started"},
			auditHookSummary{Phase: "hook_started"}},
		{"progress", "claude", "running", meta{"phase": "hook_progress"},
			auditHookSummary{Phase: "hook_progress", Message: "running"}},
		{"Claude quiet", "claude", "", success,
			auditHookSummary{Phase: "hook_response", Outcome: "success", ExitCode: &zero, SilentSuccess: true}},
		{"missing exit", "claude", "", meta{"phase": "hook_response", "outcome": "success"},
			auditHookSummary{Phase: "hook_response", Outcome: "success"}},
		{"invalid exit", "claude", "", meta{"phase": "hook_response", "outcome": "success", "exit_code": "0"},
			auditHookSummary{Phase: "hook_response", Outcome: "success"}},
		{"missing outcome", "claude", "", meta{"phase": "hook_response", "exit_code": 0},
			auditHookSummary{Phase: "hook_response", ExitCode: &zero}},
		{"Claude nonzero", "claude", "", meta{"phase": "hook_response", "outcome": "success", "exit_code": 2},
			auditHookSummary{Phase: "hook_response", Outcome: "success", ExitCode: &two}},
		{"Claude blocked", "claude", "", meta{"phase": "hook_response", "outcome": "blocked", "exit_code": 0},
			auditHookSummary{Phase: "hook_response", Outcome: "blocked", ExitCode: &zero}},
		{"output", "claude", `{"systemMessage":"check settings"}`, success,
			auditHookSummary{Phase: "hook_response", Outcome: "success", ExitCode: &zero, Message: "check settings"}},
		{"stdout", "claude", "warning\nmore", success,
			auditHookSummary{Phase: "hook_response", Outcome: "success", ExitCode: &zero, Message: "warning"}},
		{"stderr", "claude", "", meta{"phase": "hook_response", "outcome": "success", "exit_code": 0, "stderr": "warning\nmore"},
			auditHookSummary{Phase: "hook_response", Outcome: "success", ExitCode: &zero, Message: "warning"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := wsaudit.Envelope{Kind: wsaudit.KindHook, Harness: tc.harness, Meta: tc.meta, Out: tc.out}
			got := summarize([]wsaudit.Envelope{ev}, []int{0})[0]
			if !reflect.DeepEqual(got.Hook, &tc.want) || tc.want.Message != "" && got.Title != tc.want.Message {
				t.Errorf("title %q hook %+v, want %+v", got.Title, got.Hook, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name, out string
		extra     meta
	}{
		{"missing body", "", nil},
		{"malformed", "not JSON", nil},
		{"truncated", quiet[:len(quiet)-1], nil},
		{"missing status", displayCodexParams(empty), nil},
		{"missing message", displayCodexParams(complete + `"entries":[]`), nil},
		{"missing entries", displayCodexParams(complete + `"statusMessage":null`), nil},
		{"invalid message", displayCodexParams(complete + `"statusMessage":false,"entries":[]`), nil},
		{"null entries", displayCodexParams(complete + `"statusMessage":null,"entries":null`), nil},
		{"opaque entry", displayCodexParams(complete + `"statusMessage":null,"entries":[{}]`), nil},
		{"message marker", quiet, meta{"has_status_message": true}},
		{"entry marker", quiet, meta{"has_entries": true}},
		{"incomplete", quiet, meta{wsaudit.MetaIncomplete: true}},
		{"malformed marker", quiet, meta{"has_entries": "false"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := maps.Clone(enriched)
			maps.Copy(m, tc.extra)
			ev := wsaudit.Envelope{Kind: wsaudit.KindHook, Harness: "codex", Meta: m, Out: tc.out}
			got := summarize([]wsaudit.Envelope{ev}, []int{0})[0]
			if got.Hook == nil || got.Hook.SilentSuccess || got.Hook.Message != "" || got.Title != "completed" {
				t.Errorf("unknown evidence yielded title %q and hook %+v", got.Title, got.Hook)
			}
		})
	}
}

func TestAuditDisplayStoredTruncation(t *testing.T) {
	// A middle cut can leave valid JSON with an apparently empty message.
	body := displayCodexParams(`"status":"completed","statusMessage":"","entries":[]`)
	cut := strings.Index(body, `","entries"`)
	hook := wsaudit.Envelope{
		Kind: wsaudit.KindHook, Harness: "codex", Out: body, Meta: map[string]any{"phase": "completed"},
		StoredTrunc: &wsaudit.StoredTrunc{Out: &wsaudit.BodyTrunc{OriginalBytes: len(body) + 1, HeadBytes: cut, TailBytes: len(body) - cut}},
	}
	thought := wsaudit.Envelope{Kind: wsaudit.KindThinking, StoredTrunc: &wsaudit.StoredTrunc{Out: &wsaudit.BodyTrunc{OriginalBytes: 1}}}
	got := summarize([]wsaudit.Envelope{hook, thought}, []int{0, 1})
	if got[0].Hook == nil || got[0].Hook.SilentSuccess || !got[1].Incomplete {
		t.Errorf("lost body evidence: hook %+v, thinking %+v", got[0].Hook, got[1])
	}
}

func TestAuditDisplayHookRedaction(t *testing.T) {
	// The escape hides the key from a pre-decode scan. The decoded secret
	// crosses the title bound, so clipping before masking would leak a prefix.
	prefix := strings.Repeat("x", auditTitleMax-12) + " "
	const secret = `sk\u002dabcdefghijklmnopqrstuvwxyz012345`
	for _, tc := range []struct {
		name, harness, out, stderr, want string
	}{
		{"message", "codex", displayCodexParams(`"statusMessage":"` + prefix + secret + `","entries":[]`), "", prefix + "***"},
		{"entry", "codex", displayCodexParams(`"entries":[{"text":"check ` + secret + `"}]`), "", "check ***"},
		{"stderr", "claude", "", `{"message":"check ` + secret + `"}`, "check ***"},
		{"utf8", "claude", strings.Repeat("界", auditTitleMax), "", strings.Repeat("界", auditTitleMax/3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := wsaudit.Envelope{Kind: wsaudit.KindHook, Harness: tc.harness, Out: tc.out, Meta: map[string]any{"stderr": tc.stderr}}
			got := summarize([]wsaudit.Envelope{ev}, []int{0})[0]
			if got.Hook == nil || got.Hook.Message != tc.want || got.Title != tc.want || !utf8.ValidString(got.Title) {
				t.Errorf("title %q and hook %+v, want %q", got.Title, got.Hook, tc.want)
			}
		})
	}
}

func TestAuditDisplayHookBoundedPreview(t *testing.T) {
	prefix := strings.Repeat("x", auditTitleMax-4) + " "
	for _, tc := range []struct{ name, text, want string }{
		{"multiline", "check\n" + strings.Repeat("token=private\n", 80000), "check"},
		{"boundary token", prefix + "sk-" + strings.Repeat("a", 1<<20), prefix + "***"},
		{"boundary assignment", prefix + "token=" + strings.Repeat("a", 1<<20), strings.Clone(clipUTF8(prefix+"token=***", auditTitleMax))},
		{"long URL authority", "check https://user:" + strings.Repeat("p", 1<<20) + "@host/path", "check https://***"},
		{"Unicode before URL", "İ check https://user:" + strings.Repeat("p", 1<<20) + "@host/path", "İ check https://***"},
		{"long URL mixed case", "check HTTPS://user:" + strings.Repeat("p", 1<<20) + "@host/path", "check HTTPS://***"},
		{"long URL embedded at", "check https://user:p@" + strings.Repeat("p", 1<<20) + "@host/path", "check https://***"},
		{"complete URL", "check https://user:password@host/path\n" + strings.Repeat("x", 1<<20), "check https://***@host/path"},
		{"rune boundary", strings.Repeat("界", 1<<19), strings.Repeat("界", auditTitleMax/3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := wsaudit.Envelope{Kind: wsaudit.KindHook, Harness: "claude", Out: tc.text,
				Meta: map[string]any{"phase": "hook_response", "outcome": "success", "exit_code": 0}}
			got := summarize([]wsaudit.Envelope{ev}, []int{0})[0]
			if got.Hook == nil || got.Hook.SilentSuccess || got.Hook.Message != tc.want || got.Title != tc.want || !utf8.ValidString(got.Title) {
				t.Errorf("title %q hook %+v, want %q", got.Title, got.Hook, tc.want)
			}
		})
	}
}

func TestAuditDisplayRetainedRoutes(t *testing.T) {
	type fields = map[string]any
	const quiet = `"status":"completed","statusMessage":null,"entries":[]`
	const message = `"status":"completed","statusMessage":"check scope","entries":[]`
	withMessage := fields{"hook": fields{"phase": "completed", "status": "completed", "message": "check scope"}}
	legacy := fields{"phase": "completed", "status": "completed"}
	enriched := fields{"phase": "completed", "status": "completed", "has_status_message": true, "has_entries": false}
	overflow := fields{"phase": "hook_response", "outcome": "success", "exit_code": 0, "stderr": strings.Repeat("x", int(wsauditstore.MetadataBound))}
	// Append a legacy-shaped record after an enriched one, then read both
	// from a cold store without a writer resident.
	rows := []struct {
		kind          wsaudit.Kind
		harness, out  string
		meta, display fields
	}{
		{wsaudit.KindToolCall, "codex", "", nil, fields{}},
		{wsaudit.KindThinking, "claude", "", fields{"signature_only": true, "lost": float64(1)}, fields{"signature_only": true, "thinking_empty": true, "incomplete": true}},
		{wsaudit.KindHook, "codex", displayCodexParams(quiet), legacy,
			fields{"hook": fields{"phase": "completed", "status": "completed", "silent_success": true}}},
		{wsaudit.KindHook, "claude", "", overflow,
			fields{"hook": fields{"phase": "hook_response", "outcome": "success", "exit_code": float64(0)}}},
		{wsaudit.KindHook, "codex", displayCodexParams(message), enriched, withMessage},
		{wsaudit.KindHook, "codex", displayCodexParams(message), legacy, withMessage},
		{wsaudit.KindHook, "claude", "", fields{"phase": "hook_response", "outcome": "success"},
			fields{"hook": fields{"phase": "hook_response", "outcome": "success"}}},
	}
	opts := wsauditstore.Options{
		Root: filepath.Join(t.TempDir(), "audit"), DeferFirstSweep: true,
		SweepInterval: -1, IdleCheckInterval: -1, Now: func() time.Time { return auditBase },
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	check := func(first, end int) {
		t.Helper()
		store, err := wsauditstore.Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		}()
		if err := store.WaitInventory(ctx); err != nil {
			t.Fatal(err)
		}
		for i := first; i < end; i++ {
			row := rows[i]
			ev := auditEv(i+1, row.kind, auditBase)
			ev.Harness, ev.Out, ev.Meta = row.harness, row.out, row.meta
			if i == 0 {
				ev.CallID = "c1"
			} else {
				ev.ParentID = "c1"
			}
			if err := store.Append(ctx, ev); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		d := auditDaemon(store)
		const base = "/s/sess/audit/"
		page := auditJSON[pageOut](t, d, base+"events", 200)
		sameIDs(t, "event order", page.ids(), seqIDs(1, end))
		call := auditJSON[struct {
			Call   fields   `json:"call"`
			Events []fields `json:"events"`
		}](t, d, base+"events?call=c1", 200)
		if !reflect.DeepEqual(call.Call, page.Events[0]) || !reflect.DeepEqual(call.Events, page.Events[1:]) {
			t.Fatalf("call lookup differs from page: %+v vs %+v", call, page)
		}
		toolOnly := auditJSON[pageOut](t, d, base+"events?kinds=tool_call", 200)
		sameIDs(t, "tool page", toolOnly.ids(), []string{"e1"})
		want := make([]any, 0, end-1)
		for _, id := range seqIDs(2, end) {
			want = append(want, id)
		}
		for _, tool := range []fields{call.Call, toolOnly.Events[0]} {
			if got := tool["attached"]; !reflect.DeepEqual(got, want) {
				t.Errorf("attachments = %v, want %v", got, want)
			}
		}
		for i, summary := range page.Events {
			row := rows[i]
			got := fields{}
			for _, k := range []string{"signature_only", "thinking_empty", "incomplete", "hook"} {
				if v, ok := summary[k]; ok {
					got[k] = v
				}
			}
			if !reflect.DeepEqual(got, row.display) {
				t.Errorf("%s display = %v, want %v", summary["id"], got, row.display)
			}
			detail := auditJSON[wsaudit.Envelope](t, d, base+"event/"+summary["id"].(string), 200)
			if detail.ID != summary["id"] || detail.Kind != row.kind || detail.Out != row.out {
				t.Errorf("unexpected inspector detail %+v", detail)
			}
			if row.meta["stderr"] != nil {
				m := detail.Meta
				if _, ok := m["stderr"]; ok || m[wsauditstore.MetaTruncated] == nil ||
					m["phase"] != "hook_response" || m["outcome"] != "success" || m["exit_code"] != float64(0) {
					t.Errorf("expected only stderr to be dropped, got %v", m)
				}
			} else if !reflect.DeepEqual(detail.Meta, row.meta) {
				t.Errorf("%s retained metadata = %v, want %v", detail.ID, detail.Meta, row.meta)
			}
		}
	}
	check(0, 5)
	check(5, len(rows))
	check(len(rows), len(rows))
}
