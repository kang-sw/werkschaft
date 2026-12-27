package mcp

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsreview"
)

func returnShapeStructFixtures() map[string]any {
	return map[string]any{
		"compact":                    compactJSONResult{},
		"todo.read":                  todoReadPayload{},
		"studio.std_list":            []wsdashboard.CompanionStudioStdClip{{}},
		"studio.unpack":              wsdashboard.CompanionStudioUnpackResult{},
		"studio.materialize":         wsdashboard.CompanionStudioMaterializeResult{},
		"studio.inspect":             wsdashboard.CompanionStudioInspect{},
		"studio.preview":             wsdashboard.CompanionStudioPreviewResult{},
		"studio.capture":             wsdashboard.CompanionStudioCaptureResult{},
		"config.list":                configListView{},
		"config.resolve_agent":       resolveAgentTierResult{},
		"git.status":                 gitStatusResult{},
		"git.diff":                   wsgit.DiffResult{},
		"git.log":                    wsgit.LogResult{},
		"git.followups":              wsrationale.FollowupResult{},
		"rationale.query":            wsrationale.JSON(wsrationale.Result{}),
		"git.merge_base":             wsgit.MergeBaseResult{},
		"git.merge_plan":             mergePlanResult{},
		"git.merge":                  implMergeResult{},
		"git.commit":                 wsgit.CommitResult{},
		"worktree.acquire":           worktreeAcquireResult{},
		"worktree.release":           worktreeReleaseResult{},
		"worktree.remove":            worktreeRemoveResult{},
		"worktree.list":              worktreeListResult{},
		"note.write":                 []wsnote.Record{{}},
		"mailbox.recv":               []wsmailbox.Envelope{{}},
		"mailbox.workspace_peers":    []wsdashboard.SessionPeer{{}},
		"mailbox.history":            []mailboxHistoryOut{{}},
		"mailbox.read":               mailboxReadOut{},
		"review.marker":              reviewMarkerJSON{},
		"review.receipt":             reviewReceiptJSON{},
		"tickets.verify":             wsdoc.VerifyResult{},
		"session.open_card":          openCardResult{},
		"session.roster":             []wsdashboard.SessionRosterRow{{}},
		"companion.phone_pickup":     companionDeprecatedAliasResult{},
		"companion.phone_read":       companionDeprecatedAliasResult{},
		"companion.phone_send":       companionDeprecatedAliasResult{},
		"companion.phone_putdown":    companionDeprecatedAliasResult{},
		"companion.delegate_work":    companionDeprecatedAliasResult{},
		"companion.act":              wsdashboard.CompanionActResult{},
		"companion.remember_soul":    wsdashboard.RememberSoulResult{},
		"companion.remember_episode": wsdashboard.CompanionEpisode{},
		"companion.recall_memory":    wsdashboard.CompanionRecallResult{},
		"delegation.report":          companionDeprecatedAliasResult{},
		"daemon.curl":                wsdashboard.DaemonCurlResponse{},
		"curl":                       curlToolResponse{},
		"curl.result":                curlToolResponse{},
		"curl.list":                  curlListResponse{Jobs: []wsagent.CurlJobMetadata{{}}},
		"curl.stop":                  wsagent.CurlJobMetadata{},
		"daemon.dom":                 wsdashboard.DaemonDOMSnapshot{},
		"daemon.ui":                  wsdashboard.DaemonUIResponse{},
		"daemon.screenshot":          wsdashboard.DaemonScreenshotResponse{},
		"daemon.request_permission":  wsdashboard.DaemonPermissionResult{},
		"daemon.highlight":           wsdashboard.DaemonHighlightResponse{},
		"daemon.monitor":             wsdashboard.DaemonMonitorStatus{},
		"conv.sessions":              wsdashboard.ConvSessionsResponse{},
		"conv.search":                wsdashboard.ConvSearchResponse{},
		"conv.history":               wsdashboard.ConvHistoryResponse{},
		"conv.read":                  wsdashboard.ConvReadResponse{},
		"conv.reveal":                wsdashboard.ConvRevealResponse{},
		"conv.board":                 wsdashboard.ConvBoardResponse{},
		"conv.workspace":             convWorkspacePeek{},
		"agent.spawn":                wsagent.AgentSpawnResult{},
		"agent.spawn_playbook":       wsagent.AgentSpawnResult{},
		"agent.interrupt":            wsagent.AgentInterruptResult{},
		"agent.tiers":                wsagent.AgentTiers{},
		"agent.spawn_batch":          wsagent.AgentBatchResult{},
		"agent.grant":                wsagent.AgentGrantResult{},
		"agent.revoke":               wsagent.AgentRevokeResult{},
	}
}

func TestReturnShapeStructContracts(t *testing.T) {
	t.Parallel()

	fixtures := returnShapeStructFixtures()
	if len(fixtures) != 68 {
		t.Fatalf("struct fixtures=%d, want 68", len(fixtures))
	}
	for name, sample := range fixtures {
		t.Run(name, func(t *testing.T) {
			assertReturnShapeValue(t, name, sample)
			assertReturnShapeValue(t, name, populatedReturnShapeValue(sample))
		})
	}
}
func TestReturnShapeNamedWrapperByteParity(t *testing.T) {
	t.Parallel()

	compact := populatedReturnShapeValue(compactJSONResult{}).(compactJSONResult)
	oldCompact := struct {
		wsagent.CompactResult
		Warnings []string `json:"warnings,omitempty"`
	}{compact.CompactResult, compact.Warnings}
	alias := companionDeprecatedAliasResult{Deprecated: true, Tool: "companion.phone_send", Notice: "deprecated"}
	oldAlias := struct {
		Deprecated bool   `json:"deprecated"`
		Tool       string `json:"tool"`
		Notice     string `json:"notice"`
	}{alias.Deprecated, alias.Tool, alias.Notice}
	for _, pair := range []struct{ old, new any }{{oldCompact, compact}, {oldAlias, alias}} {
		before, err := json.Marshal(pair.old)
		if err != nil {
			t.Fatal(err)
		}
		after, err := json.Marshal(pair.new)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("wrapper bytes changed:\n%s\n%s", before, after)
		}
	}
}

// Drive the real handler before and after delivery to require an empty JSON
// array whenever the mailbox has no unread envelopes.
func TestReturnShapeMailboxRecvEmptyAndPopulated(t *testing.T) {
	f := newFanOutFixture(t)
	receive := func(id int) any {
		raw := callToolWithKey(t, f.alice, id, f.aliceKey, "mailbox.recv", map[string]any{"format": "json"})
		return assertReturnShapeJSON(t, "mailbox.recv", raw)
	}
	if got, ok := receive(1).([]any); !ok || len(got) != 0 {
		t.Fatalf("empty mailbox.recv = %#v, want empty array", got)
	}
	callToolWithKey(t, f.sender, 2, f.workerKey, "mailbox.send", map[string]any{
		"to": "alice@worktree", "content": "return shape contract", "format": "json",
	})
	got := receive(3)
	rows, ok := got.([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("populated mailbox.recv = %#v, want one envelope", got)
	}
	if got, ok := receive(4).([]any); !ok || len(got) != 0 {
		t.Fatalf("drained mailbox.recv = %#v, want empty array", got)
	}
}

func TestReturnShapeWireKeys(t *testing.T) {
	marshalObject := func(name string, v any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s marshal: %v", name, err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s unmarshal: %v", name, err)
		}
		return out
	}
	assertKeys := func(label string, obj any, want ...string) {
		t.Helper()
		m, ok := obj.(map[string]any)
		if !ok {
			t.Fatalf("%s: got %T, want JSON object", label, obj)
		}
		got := make([]string, 0, len(m))
		for k := range m {
			got = append(got, k)
		}
		slices.Sort(got)
		exp := slices.Clone(want)
		slices.Sort(exp)
		if !slices.Equal(got, exp) {
			t.Fatalf("%s keys = %v, want %v", label, got, exp)
		}
	}
	firstElem := func(label string, v any) any {
		t.Helper()
		arr, ok := v.([]any)
		if !ok || len(arr) == 0 {
			t.Fatalf("%s: got %#v, want non-empty JSON array", label, v)
		}
		return arr[0]
	}

	verify := marshalObject("tickets.verify", wsdoc.VerifyResult{
		OK: true,
		Findings: []wsdoc.VerifyFinding{{
			Path:      "ai-docs/tickets/ready/example.md",
			Guardrail: "frontmatter",
			Message:   "ok",
		}},
		Warnings: []wsdoc.VerifyFinding{{
			Path:      "ai-docs/tickets/ready/example.md",
			Guardrail: "warning",
			Message:   "check",
		}},
		Advisories: []wsdoc.VerifyAdvisory{{
			Kind: wsdoc.AdvisoryKindCheck,
			Text: "advisory",
		}},
	})
	assertKeys("tickets.verify", verify, "ok", "findings", "warnings", "advisories")
	assertKeys("tickets.verify.findings[0]", firstElem("tickets.verify.findings", verify["findings"]), "path", "guardrail", "message")
	assertKeys("tickets.verify.warnings[0]", firstElem("tickets.verify.warnings", verify["warnings"]), "path", "guardrail", "message")
	assertKeys("tickets.verify.advisories[0]", firstElem("tickets.verify.advisories", verify["advisories"]), "kind", "text")

	merge := marshalObject("git.merge", implMergeResult{
		Strategy: "ff",
		Branch:   "impl/main/example",
		Target:   "main",
		Status:   "merged",
		Review: &implMergeReviewEvidence{
			Frontier: &wsreview.Entry{
				Base:    "abc",
				Head:    "def",
				Verdict: wsreview.VerdictPass,
				Ref:     "",
			},
			Note: "clear",
		},
	})
	reviewObj, ok := merge["review"].(map[string]any)
	if !ok {
		t.Fatalf("git.merge.review: got %T, want JSON object", merge["review"])
	}
	assertKeys("git.merge.review.frontier", reviewObj["frontier"], "base", "head", "verdict", "ref")

	recall := marshalObject("companion.recall_memory", wsdashboard.CompanionRecallResult{
		Scope: "soul",
		Snippets: []wsdashboard.CompanionRecallSnippet{{
			Source:    "soul",
			Timestamp: "2026-12-15T00:00:00Z",
			Content:   "memory",
			Tags:      nil,
		}},
	})
	assertKeys("companion.recall_memory.snippets[0]", firstElem("companion.recall_memory.snippets", recall["snippets"]), "source", "timestamp", "content", "tags")
}
