package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func assertPrepareConfirmed(t *testing.T, store *sessionStore, key string, confirmed, found bool) {
	t.Helper()
	ledger, gotFound, err := store.loadPrepareLedger(key)
	if err != nil || gotFound != found || ledger.EnforceConfirmed != confirmed {
		t.Fatalf("confirmation for %s = %+v, found=%v, err=%v; want confirmed=%v found=%v", key, ledger, gotFound, err, confirmed, found)
	}
}

func TestPrepareConfirmMintModes(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, capability := range []string{"enabled", "code-off", "missing-do", "missing-prepare", "vanilla"} {
			t.Run(mode+"/"+capability, func(t *testing.T) {
				s, parent := doTestServer(t)
				enableCatalogMode(t, s, parent)
				setPrepareMode(t, s, parent, mode, wsconfig.ScopeGlobal)
				switch capability {
				case "code-off":
					setPrepareConfig(t, s, parent, wsconfig.ItemMCPCodeMode+".all", "off")
				case "missing-do":
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=prepare,git.status"))
				case "missing-prepare":
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,git.status"))
				case "vanilla":
					s.workflowModeSpec, _ = wsflowmode.Get(wsflowmode.ModeVanilla)
					s.workflowModePending = false
				}
				resolved, err := s.resolveSession(sessionAccess{mode: sessionAccessMint, root: s.root, scope: roleLead})
				if err != nil {
					t.Fatal(err)
				}
				// Vanilla hides software-workflow namespaces, while do and
				// prepare remain eligible (wsflowmode.ModeSpec.HidesTool).
				want := mode == PrepareModeEnforce && (capability == "enabled" || capability == "vanilla")
				assertPrepareConfirmed(t, s.sessions, resolved.key, want, want)
				// Minting never upgrades the pre-existing parent out of grace.
				assertPrepareConfirmed(t, s.sessions, parent, false, false)
			})
		}
	}
}

func TestPrepareConfirmMintEntryPoints(t *testing.T) {
	s, parent := doTestServer(t)
	enableCatalogMode(t, s, parent)
	setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeGlobal)
	key, _ := parseLoginResponse(t, callLogin(t, s, 71, s.root, nil))
	assertPrepareConfirmed(t, s.sessions, key, true, true)
	manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": freshBootstrapKey, "root": s.root}, false)
	if err != nil {
		t.Fatal(err)
	}
	manualKey := extractMintedSessionKey(t, manual.text())
	assertPrepareConfirmed(t, s.sessions, manualKey, true, true)
	for _, name := range []string{"ordinary", "prepare-selector"} {
		t.Run(name, func(t *testing.T) {
			rsrc := buildTestRsrcTree(t, map[string]string{name + "/" + name + ".md": workerPlaybookContent})
			body, _, err := renderPlaybookBody(s, os.DirFS(rsrc), name, nil, s.configOptions(), s.root, parent, "", nil, "")
			if err != nil {
				t.Fatal(err)
			}
			key := extractSplicedKey(t, body)
			want := !wsagent.PrepareExemptProfile(name)
			assertPrepareConfirmed(t, s.sessions, key, want, want)
		})
	}
}

func TestPrepareConfirmMintOffLeavesWorkflowModePending(t *testing.T) {
	s, parent := doTestServer(t)
	setPrepareMode(t, s, parent, PrepareModeOff, wsconfig.ScopeSession)
	if !s.workflowModePending || s.workflowModeSpec.ID != "" {
		t.Fatal("expected an unresolved workflow mode before mint")
	}
	child, err := s.resolveSession(sessionAccess{mode: sessionAccessMint, root: s.root, scope: roleDelegate, parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	if !s.workflowModePending || s.workflowModeSpec.ID != "" {
		t.Fatalf("off-mode mint captured workflow mode %q", s.workflowModeSpec.ID)
	}
	assertPrepareConfirmed(t, s.sessions, child.key, false, false)
}

func TestPrepareConfirmWorktreeAcquireEnforce(t *testing.T) {
	for _, path := range []string{"dispatch", "missing-memo", "stale-memo"} {
		t.Run(path, func(t *testing.T) {
			setupMailboxTestEnv(t)
			s, _, base, parent := worktreeListServer(t)
			enableCatalogMode(t, s, parent)
			setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeSession)
			args := map[string]any{
				"session_key": parent, "base": base, "profile": "full", "target_branch": "impl/test/prepare", "format": "json",
			}
			var resp response
			if path == "dispatch" {
				resp = prepareGateCall(s, parent, "worktree.acquire", args)
			} else {
				// Direct handler calls bypass prepareGate's memo refresh.
				s.codeCatalog.mu.Lock()
				s.codeCatalog.prepareModes = make(map[string]prepareModeMemo)
				if path == "stale-memo" {
					s.codeCatalog.prepareModes[parent] = prepareModeMemo{mode: PrepareModeOff, generation: webResearchConfigGeneration.Load() - 1}
				}
				s.codeCatalog.mu.Unlock()
				resp = s.handleWorktreeAcquire(context.Background(), json.RawMessage("1"), args)
			}
			// A parent in grace can receive a warning after the JSON block.
			blocks := prepareIntegrationBlocks(t, resp)
			var acq worktreeAcquireResult
			if err := json.Unmarshal([]byte(blocks[0].Text), &acq); err != nil {
				t.Fatal(err)
			}
			assertPrepareConfirmed(t, s.sessions, acq.WorkerKey, true, true)
			assertPrepareConfirmed(t, s.sessions, parent, false, false)
		})
	}
}

func TestPrepareConfirmAgentKeyStoreMintAndRecreate(t *testing.T) {
	s, parent := doTestServer(t)
	enableCatalogMode(t, s, parent)
	setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeGlobal)
	keys := NewAgentKeyStore()
	for _, tc := range []struct {
		name   string
		mint   func() (string, error)
		ensure func(string) error
	}{
		{"delegate", func() (string, error) { return keys.Mint(s.root) }, func(key string) error { return keys.Ensure(s.root, key) }},
		{"lead", func() (string, error) { return keys.MintLead(s.root) }, func(key string) error { return keys.EnsureLead(s.root, key) }},
		{"playbook", func() (string, error) {
			key, _, err := keys.MintPlaybookChild(s.root, parent, "worker")
			return key, err
		}, func(key string) error {
			return keys.EnsurePlaybookChild(s.root, key, wsagent.PlaybookCredential{Scope: string(roleLead), SpawnerKey: parent, Parented: true})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := tc.mint()
			if err != nil {
				t.Fatal(err)
			}
			assertPrepareConfirmed(t, keys.store, key, true, true)
			sessionTestDelete(t, keys.store, key)
			if err := tc.ensure(key); err != nil {
				t.Fatal(err)
			}
			assertPrepareConfirmed(t, keys.store, key, true, true)
		})
	}
	for _, role := range []string{CompanionRoleBody, CompanionRoleWork} {
		key, err := keys.MintCompanionLead(s.root, role)
		if err != nil {
			t.Fatal(err)
		}
		assertPrepareConfirmed(t, keys.store, key, false, false)
		sessionTestDelete(t, keys.store, key)
		if err := keys.EnsureCompanionLead(s.root, key, role); err != nil {
			t.Fatal(err)
		}
		assertPrepareConfirmed(t, keys.store, key, false, false)
	}
	key, _, err := keys.MintBoardSidecarChild(s.root, parent)
	if err != nil {
		t.Fatal(err)
	}
	assertPrepareConfirmed(t, keys.store, key, false, false)
}

func TestPrepareConfirmExistingAndCorruptEnsure(t *testing.T) {
	s, parent := doTestServer(t)
	keys := NewAgentKeyStore()
	key, err := keys.Mint(s.root)
	if err != nil {
		t.Fatal(err)
	}
	enableCatalogMode(t, s, parent)
	setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeGlobal)
	if err := keys.Ensure(s.root, key); err != nil {
		t.Fatal(err)
	}
	assertPrepareConfirmed(t, keys.store, key, false, false)
	// Both an existing legacy ledger and an unreadable ledger must survive
	// Ensure and a losing concurrent-claim equivalent byte for byte.
	for _, raw := range []string{`{"epoch":9}`, `{bad`} {
		sessionTestExec(t, keys.store, key, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, []byte(raw), key)
		if err := keys.Ensure(s.root, key); err != nil {
			t.Fatal(err)
		}
		identity := mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: s.root, Scope: string(roleDelegate)})
		claimed, err := keys.store.claimSession(mustSessionDirs(t, keys.store), key, []byte(identity), "", "")
		if err != nil || claimed {
			t.Fatalf("losing claim=%v err=%v", claimed, err)
		}
		if err := keys.store.withPrepareLedgerDB(key, func(db *sessionDB) error {
			db.mu.Lock()
			defer db.mu.Unlock()
			var got []byte
			if err := db.db.QueryRow(`SELECT prepare_state FROM sessions WHERE key = ?`, key).Scan(&got); err != nil {
				return err
			}
			if string(got) != raw {
				t.Fatalf("Ensure/claim changed %q to %q", raw, got)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrepareConfirmMintInheritsConfigAtNewRoot(t *testing.T) {
	s, parent := doTestServer(t)
	enableCatalogMode(t, s, parent)
	setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeSession)
	keys := NewAgentKeyStore()
	key, err := keys.MintChild(t.TempDir(), parent)
	if err != nil {
		t.Fatal(err)
	}
	assertPrepareConfirmed(t, keys.store, key, true, true)
	setPrepareMode(t, s, parent, PrepareModeOff, wsconfig.ScopeSession)
	key, err = keys.MintChild(s.root, parent)
	if err != nil {
		t.Fatal(err)
	}
	assertPrepareConfirmed(t, keys.store, key, false, false)
}

func TestPrepareConfirmClaimFailureRollsBack(t *testing.T) {
	s, parent := doTestServer(t)
	enableCatalogMode(t, s, parent)
	setPrepareMode(t, s, parent, PrepareModeEnforce, wsconfig.ScopeGlobal)
	sessionTestExec(t, s.sessions, parent, `CREATE TRIGGER reject_prepare_confirmation BEFORE UPDATE OF prepare_state ON sessions BEGIN SELECT RAISE(FAIL, 'confirmation denied'); END`)
	keys := NewAgentKeyStore()
	err := keys.Ensure(s.root, "failed-confirmation")
	if err == nil || !strings.Contains(err.Error(), "confirmation denied") {
		t.Fatalf("confirmation failure=%v", err)
	}
	if _, found := keys.store.lookup("failed-confirmation"); found {
		t.Fatal("failed confirmation published identity")
	}
	if _, _, err := keys.store.loadPrepareLedger("failed-confirmation"); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("failed claim ledger=%v", err)
	}
}

func TestPrepareResetConfirmation(t *testing.T) {
	for _, initial := range []string{"null", "legacy", "confirmed", "corrupt"} {
		for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce, "degraded"} {
			t.Run(initial+"/"+mode, func(t *testing.T) {
				s, key := doTestServer(t)
				bindPrepareTestCapabilities(t, s, key)
				enableCatalogMode(t, s, key)
				configured := mode
				if mode == "degraded" {
					configured = PrepareModeEnforce
					setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
				}
				setPrepareMode(t, s, key, configured, wsconfig.ScopeGlobal)
				if initial == "corrupt" {
					sessionTestExec(t, s.sessions, key, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, []byte(`{bad`), key)
				} else if initial != "null" {
					if _, err := s.sessions.updatePrepareLedger(key, func(l *PrepareLedger) error {
						l.EnforceConfirmed = initial == "confirmed"
						l.Epoch = 7
						l.UnlockedTools = []string{"git.status"}
						return nil
					}); err != nil {
						t.Fatal(err)
					}
				}
				ledger, reset, err := s.resetPrepareLedger(key, "handoff")
				if err != nil || !reset {
					t.Fatalf("reset=%v err=%v", reset, err)
				}
				want := initial == "confirmed" || mode == PrepareModeEnforce
				assertPrepareConfirmed(t, s.sessions, key, want, true)
				epoch := int64(1)
				if initial == "legacy" || initial == "confirmed" {
					epoch = 8
				}
				assertPrepareLedgerCleared(t, ledger, epoch)
				if _, repeated, err := s.resetPrepareLedger(key, "handoff"); err != nil || repeated {
					t.Fatalf("duplicate reset=%v err=%v", repeated, err)
				}
			})
		}
	}
}

func TestPrepareLegacyGraceDuplicateResetConfirmsWithoutNewEpoch(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeShadow, wsconfig.ScopeGlobal)
	if _, _, err := s.resetPrepareLedger(key, "same-handoff"); err != nil {
		t.Fatal(err)
	}
	before := fillPrepareLedger(t, s.sessions, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	got, reset, err := s.resetPrepareLedger(key, "same-handoff")
	if err != nil || reset || !got.EnforceConfirmed {
		t.Fatalf("confirmation-only=%+v reset=%v err=%v", got, reset, err)
	}
	before.EnforceConfirmed = true
	before.UpdatedAt = got.UpdatedAt
	assertPrepareLedgerKept(t, got, before)
	assertPrepareConfirmed(t, s.sessions, key, true, true)
	if sessionDBSchemaVersion != 1 {
		t.Fatalf("schema version=%d", sessionDBSchemaVersion)
	}
}
