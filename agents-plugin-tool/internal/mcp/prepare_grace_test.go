package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestPrepareLegacyGraceCutoverDispatch(t *testing.T) {
	for _, initial := range []string{"null", "legacy"} {
		for _, boundary := range []string{"revive", "compaction"} {
			t.Run(initial+"/"+boundary, func(t *testing.T) {
				r := prepareGateRig(t, PrepareModeShadow, false)
				if initial == "null" {
					sessionTestExec(t, r.s.sessions, r.key, `UPDATE sessions SET prepare_state = NULL WHERE key = ?`, r.key)
				}
				setPrepareMode(t, r.s, r.key, PrepareModeEnforce, wsconfig.ScopeGlobal)
				r.s.prepareMode(r.key)
				args := func() map[string]any { return map[string]any{"key": "workflow.lang", "format": "json"} }
				before := prepareIntegrationBlocks(t, prepareGateCall(r.s, r.key, "config.get", args()))
				if len(before) != 2 || !strings.Contains(before[1].Text, "prepare_warning:") {
					t.Fatalf("legacy call did not warn: %+v", before)
				}
				assertPrepareConfirmed(t, r.s.sessions, r.key, false, initial != "null")
				if boundary == "revive" {
					if resp := prepareGateCall(r.s, r.key, "workflow_manual", nil); responseIsError(resp) {
						t.Fatal(doResponseText(resp))
					}
				} else {
					// A restart is not a compaction boundary and must retain grace.
					if _, err := RenderHostedRestoreBundle(r.s.environ(), r.s.root, HostedRender{Harness: wsagent.BackendClaude}, r.key, "restart", nil); err != nil {
						t.Fatal(err)
					}
					assertPrepareConfirmed(t, r.s.sessions, r.key, false, initial != "null")
					if _, err := RenderHostedRestoreBundle(r.s.environ(), r.s.root, HostedRender{Harness: wsagent.BackendClaude, CompactionRestoreToken: "cutover"}, r.key, "compaction", nil); err != nil {
						t.Fatal(err)
					}
				}
				assertPrepareConfirmed(t, r.s.sessions, r.key, true, true)
				requirePrepareRefusal(t, prepareGateCall(r.s, r.key, "config.get", args()), "prepare_locked: config.get")
				r.selector(prepareReplies(`{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":[],"unlock_tools":["config.get"],"situational_note":""}`))
				r.call(t, map[string]any{"intent": "read settings"})
				after := prepareIntegrationBlocks(t, prepareGateCall(r.s, r.key, "config.get", args()))
				if len(after) != 1 || after[0].Text != before[0].Text {
					t.Fatalf("prepared value changed: before=%+v after=%+v", before, after)
				}
			})
		}
	}
}

func TestPrepareLegacyGraceCloneDispatch(t *testing.T) {
	f := newCloneBoundaryFixture(t, "")
	s := NewServer(f.root, "test")
	t.Cleanup(s.Close)
	s.sessions = f.stores.sessions
	enableCatalogMode(t, s, f.srcKey)
	setPrepareMode(t, s, f.srcKey, PrepareModeEnforce, wsconfig.ScopeGlobal)
	if _, err := s.sessions.updatePrepareLedger(f.srcKey, func(l *PrepareLedger) error {
		l.EnforceConfirmed = true
		l.UnlockedTools = []string{"config.get"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	source := mustPrepareLedger(t, s.sessions, f.srcKey)
	result, err := f.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: f.srcID, Mode: wsdashboard.MigrationClone, TargetRoot: f.target,
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := &AgentKeyStore{store: s.sessions}
	clone, ok := keys.LeadSession(f.target, result.ReplyID)
	if !ok || clone.Key == f.srcKey {
		t.Fatal("missing independent clone identity")
	}
	assertPrepareConfirmed(t, s.sessions, clone.Key, false, false)
	assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, f.srcKey), source)
	args := func() map[string]any { return map[string]any{"key": "workflow.lang", "format": "json"} }
	blocks := prepareIntegrationBlocks(t, prepareGateCall(s, clone.Key, "config.get", args()))
	if len(blocks) != 2 || !strings.Contains(blocks[1].Text, "prepare_warning:") {
		t.Fatalf("clone skipped grace: %+v", blocks)
	}
	if resp := prepareGateCall(s, clone.Key, "workflow_manual", nil); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	assertPrepareConfirmed(t, s.sessions, clone.Key, true, true)
	requirePrepareRefusal(t, prepareGateCall(s, clone.Key, "config.get", args()), "prepare_locked: config.get")
	assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, f.srcKey), source)
}
