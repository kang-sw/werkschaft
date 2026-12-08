package wsagent

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Real capture adapters and a real store keep the recovery fixture honest about
// harness failure metadata and CurrentWindow's writer ordering.
func recoveryAuditPair(t *testing.T, store *wsauditstore.Store, session, backend string) {
	t.Helper()
	var adapter auditAdapter
	var lines []string
	switch backend {
	case BackendClaude:
		adapter = newClaudeAudit(session)
		lines = []string{
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"c1","name":"Bash","input":{"command":"verify"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","is_error":true,"content":"verification failed"}]}}`,
		}
	case BackendCodex:
		adapter = newCodexAudit(session)
		lines = []string{`{"method":"item/completed","params":{"threadId":"th1","turnId":"tu1","item":{"type":"commandExecution","id":"c1","command":"verify","status":"failed","aggregatedOutput":"verification failed","exitCode":2}}}`}
	default:
		t.Fatalf("missing capture fixture for %s", backend)
	}
	seq := uint64(10)
	for _, line := range lines {
		ok, carried, events := adapter.mapLine([]byte(line), time.Now().Add(-time.Minute))
		if !ok {
			t.Fatal("unrecognized capture fixture", line)
		}
		for _, event := range append(carried, events...) {
			seq++
			ev := event.ev
			ev.ID, ev.Seq = fmt.Sprintf("current-%d", seq), seq
			appendEvidence(t, store, ev)
		}
	}
}

func checkpointEvidenceRows(t *testing.T, cp string) []map[string]any {
	t.Helper()
	const open = `<transcript format="jsonl">`
	if strings.Count(cp, open) != 1 || strings.Count(cp, "</transcript>") != 1 || strings.Contains(cp, "<dialog>") {
		t.Fatal("expected one unified transcript", cp)
	}
	_, tail, _ := strings.Cut(cp, open)
	raw, _, ok := strings.Cut(tail, "</transcript>")
	if !ok {
		t.Fatal("missing transcript end")
	}
	return evidenceRows(t, raw)
}

// Decode only dialog rows so existing byte, mail-pointer and tail assertions
// continue testing the rendered text rather than JSON escaping/framing bytes.
func checkpointDialogText(t *testing.T, cp string) string {
	t.Helper()
	var texts []string
	for _, row := range checkpointEvidenceRows(t, cp) {
		if row["type"] == "dialog" {
			text, ok := row["text"].(string)
			if !ok {
				t.Fatal("dialog row without text", row)
			}
			texts = append(texts, text)
		}
	}
	if len(texts) == 0 {
		t.Fatal("missing dialog")
	}
	return "<dialog>\n" + strings.Join(texts, "\n") + "\n</dialog>"
}

func assertRecoveryPair(t *testing.T, cp string) {
	t.Helper()
	rows := checkpointEvidenceRows(t, cp)
	call, result := -1, -1
	for i, row := range rows {
		switch row["type"] {
		case "tool_call":
			if call >= 0 || row["call_id"] != "c1" {
				t.Fatal(rows)
			}
			call = i
		case "tool_result":
			if result >= 0 || row["call_id"] != "c1" || row["status"] != "failed" || row["body"] != "verification failed" || row["orphan"] != nil {
				t.Fatal(rows)
			}
			result = i
		}
	}
	if call < 0 || result <= call {
		t.Fatal("tool call/result missing or out of causal order", rows)
	}
}

func TestMissingNativeRecoveryCurrentAuditEvidence(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), backend, wsconfig.CompactionModeWS, nil)
			s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
			r.mu.Lock()
			r.opts.AuditWindow = s
			r.mu.Unlock()
			for i, kind := range []wsaudit.Kind{wsaudit.KindToolResult, wsaudit.KindCompaction} {
				ev, _ := wsaudit.NewEnvelope(id, backend, time.Now().Add(-2*time.Minute), kind)
				ev.ID, ev.Seq, ev.Out = fmt.Sprint("prior-", i), uint64(i+1), "old-window-output"
				appendEvidence(t, s.Store, ev)
			}
			recoveryAuditPair(t, s.Store, id, backend)
			c := r.conv(id)
			var note string
			var recoverErr error
			var handled bool
			c.do(func() {
				// Wrap away a real preview: audit alone must still supply its pair.
				entries := []wslive.RingEntry{{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Tools: []wslive.ToolTally{{Name: "evicted-preview", Calls: 1}}}}}
				for range wslive.RingHistoryCap {
					entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: "ring capacity filler"})
				}
				entries = append(entries,
					wslive.RingEntry{Kind: wslive.RingUser, Text: "rolling dialog before native cut"},
					wslive.RingEntry{Kind: wslive.RingCompact},
					wslive.RingEntry{Kind: wslive.RingReply, Text: "rolling dialog after native cut"},
				)
				recoverErr = wslive.AppendRing(filepath.Join(c.dir, "ring"), entries)
				if recoverErr != nil {
					return
				}
				page, err := wslive.ReadRingPage(filepath.Join(c.dir, "ring"), "", wslive.RingHistoryCap)
				if err != nil {
					recoverErr = err
					return
				}
				for _, record := range page.Records {
					if record.Kind == wslive.RingTools {
						recoverErr = errors.New("fixture tool preview survived ring cap")
						return
					}
				}
				handled, recoverErr = c.recoverMissingNativeSession(&missingNativeSessionError{cause: errors.New("native history missing")})
				if recoverErr == nil {
					recoverErr = c.startProcess()
				}
				note = c.compactNote
			})
			if !handled || recoverErr != nil {
				t.Fatal(handled, recoverErr)
			}
			assertRecoveryPair(t, note)
			for _, want := range []string{"rolling dialog before native cut", "rolling dialog after native cut", "Recent failed tools:"} {
				if !strings.Contains(note, want) {
					t.Fatal("missing "+want, note)
				}
			}
			if strings.Contains(note, "old-window-output") || strings.Index(note, "rolling dialog before native cut") > strings.Index(note, "rolling dialog after native cut") {
				t.Fatal(note)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 1 || starts[0].SessionID != "" {
				t.Fatal("recovery must start only its fresh native process", starts)
			}
		})
	}
}

func TestNativeRecoveryUnavailableEvidenceStillStarts(t *testing.T) {
	for _, tc := range []struct {
		name, status, reason string
		reader               AuditWindowReader
	}{
		{"nil-reader", "unavailable", "audit-disabled", nil},
		{"disabled", "unavailable", "audit-disabled", unavailableAuditWindow{}},
		{"unavailable-window", "unavailable", "audit-unavailable", &evidenceWindowFixture{}},
		{"partial-window", "partial", "audit-window-incomplete", &evidenceWindowFixture{window: wsauditstore.CompactionWindow{Available: true, Lost: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendCodex, wsconfig.CompactionModeWS, nil)
			r.mu.Lock()
			r.opts.AuditWindow = tc.reader
			r.mu.Unlock()
			c := r.conv(id)
			var note string
			var handled bool
			var err error
			c.do(func() {
				handled, err = c.recoverMissingNativeSession(&missingNativeSessionError{cause: errors.New("missing")})
				if err == nil {
					err = c.startProcess()
				}
				note = c.compactNote
			})
			if !handled || err != nil || b.latest() == nil {
				t.Fatal(handled, err)
			}
			rows := checkpointEvidenceRows(t, note)
			if rows[0]["type"] != "evidence" || rows[0]["status"] != tc.status || rows[0]["reason"] != tc.reason || !strings.Contains(note, "Tool evidence "+tc.status) {
				t.Fatal(note)
			}
		})
	}
}

func TestNativeRecoveryEmptyAvailablePreservesLegacy(t *testing.T) {
	r, _, id := newWSCompactTestRunner(t, t.TempDir(), BackendCodex, wsconfig.CompactionModeWS, nil)
	s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	r.mu.Lock()
	r.opts.AuditWindow = s
	r.mu.Unlock()
	ev, err := wsaudit.NewEnvelope(id, BackendCodex, time.Now(), wsaudit.KindAssistantText)
	if err != nil {
		t.Fatal(err)
	}
	ev.ID = "dialog-only"
	appendEvidence(t, s.Store, ev)
	c := r.conv(id)
	var got, want string
	var fixtureErr error
	c.do(func() {
		fixtureErr = wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{
			{Kind: wslive.RingUser, Text: "before native cut"},
			{Kind: wslive.RingCompact},
			{Kind: wslive.RingReply, Text: "after native cut"},
		})
		if fixtureErr != nil {
			return
		}
		page, err := wslive.ReadRingPage(filepath.Join(c.dir, "ring"), "", wslive.RingHistoryCap)
		if err != nil {
			fixtureErr = err
			return
		}
		var history []wslive.RingRecord
		for _, row := range page.Records {
			if row.Kind != wslive.RingCompact {
				history = append(history, row)
			}
		}
		rec := c.record()
		dialog := wscompact.BuildRingDialog(history, "ring")
		summary := wscompact.BuildWorkerFallbackSummary(history, rec.Root)
		want = wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: rec.Lead, Ticket: dialog.Ticket, InitialPrompt: rec.InitialPrompt, LatestInstruction: rec.LatestInstruction, Prose: summary.Prose, Dialog: dialog.Dialog})
		c.queueNativeRecoveryRestore()
		start := strings.Index(c.compactNote, "<compaction-checkpoint")
		if start < 0 {
			fixtureErr = errors.New("missing checkpoint")
			return
		}
		got = c.compactNote[start:]
	})
	if fixtureErr != nil || got != want {
		t.Fatalf("empty-available recovery changed: %v\ngot: %s\nwant: %s", fixtureErr, got, want)
	}
}
