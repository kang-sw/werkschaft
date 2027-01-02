package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
					render := HostedRender{Harness: wsagent.BackendClaude, Conversation: r.s.conversation, FileWrites: r.s.fileWrites, NativeReadsRemoved: true}
					if _, err := RenderHostedRestoreBundle(r.s.environ(), r.s.root, render, r.key, "restart", nil); err != nil {
						t.Fatal(err)
					}
					assertPrepareConfirmed(t, r.s.sessions, r.key, false, initial != "null")
					render.CompactionRestoreToken = "cutover"
					if _, err := RenderHostedRestoreBundle(r.s.environ(), r.s.root, render, r.key, "compaction", nil); err != nil {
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
	testPrepareGraceCloneDispatch(t, false)
}

func TestPrepareClone(t *testing.T) {
	t.Run("admitted", func(t *testing.T) {
		testPrepareGraceCloneDispatch(t, true)
	})
	t.Run("claim preserves confirmation", func(t *testing.T) {
		s, parent := doTestServer(t)
		enableCatalogMode(t, s, parent)
		setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeGlobal)
		keys := &AgentKeyStore{store: s.sessions}
		key, err := keys.MintLead(s.root)
		if err != nil {
			t.Fatal(err)
		}
		assertPrepareConfirmed(t, s.sessions, key, true, true)
		before := mustPrepareLedger(t, s.sessions, key)
		payload, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: s.root, Scope: string(roleLead)})
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.sessions.dirs()
		if err != nil {
			t.Fatal(err)
		}
		if claimed, err := s.sessions.claimSessionWithPrepare(d, key, payload, "", "", nil, "", false); err != nil || claimed {
			t.Fatalf("clone collision claimed=%v err=%v", claimed, err)
		}
		assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, key), before)
		clone, err := keys.MintCloneLeadWithCwd(s.root, s.root)
		if err != nil {
			t.Fatal(err)
		}
		assertPrepareConfirmed(t, s.sessions, clone, false, false)
		wantRoot, err := canonicalSetupRoot(wsgit.ExecRunner{}, s.root)
		if err != nil {
			t.Fatal(err)
		}
		wantCwd := filepath.Clean(s.root)
		entry, ok := s.sessions.lookup(clone)
		if !ok || entry.root != wantRoot || entry.cwd != wantCwd || entry.scope != roleLead || entry.parent != "" {
			t.Fatalf("clone identity = %+v, found=%v (want root=%q cwd=%q)", entry, ok, wantRoot, wantCwd)
		}
	})
}

func testPrepareGraceCloneDispatch(t *testing.T, admitted bool) {
	t.Helper()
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
	req := wsdashboard.SessionMigrationRequest{
		SourceReplyID: f.srcID, Mode: wsdashboard.MigrationClone, TargetRoot: f.target,
	}
	migrate := f.runner.ExecuteSessionMigration
	if admitted {
		migrate = f.runner.AdmitSessionMigration
	}
	result, err := migrate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	keys := &AgentKeyStore{store: s.sessions}
	clone, ok := keys.LeadSession(f.target, result.ReplyID)
	if !ok || clone.Key == f.srcKey {
		t.Fatal("missing independent clone identity")
	}
	bindPrepareTestCapabilities(t, s, clone.Key)
	assertPrepareConfirmed(t, s.sessions, clone.Key, false, false)
	if admitted {
		// The admission return proves allocation completed; assert grace both
		// before and after the job publishes its preallocated destination.
		wstestutil.Wait(t, "clone job publication", func() (bool, string) {
			for _, view := range f.runner.SessionMigrationViews() {
				if view.JobID != result.JobID {
					continue
				}
				switch view.Status {
				case wsdashboard.MigrationFailed, wsdashboard.MigrationCanceled:
					t.Fatalf("clone job terminated: %+v", view)
				}
				return view.Status == wsdashboard.MigrationCompleted, view.Status
			}
			return false, "job not visible"
		})
		assertPrepareConfirmed(t, s.sessions, clone.Key, false, false)
	}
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
