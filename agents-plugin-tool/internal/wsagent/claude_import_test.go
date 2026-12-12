package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type importSummaryTestPool struct {
	supports func(string) bool
}

func (p importSummaryTestPool) SupportsHarness(h string) bool {
	if p.supports != nil {
		return p.supports(h)
	}
	return true
}

func (p importSummaryTestPool) Execute(context.Context, EphemeralRequest) (string, error) {
	return "", errors.New("unused in target resolution test")
}

func postLeadHTTP(t *testing.T, r *Runner, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://"+localBrowser.host+path, strings.NewReader(body))
	req.RemoteAddr, req.Host = localBrowser.remote, localBrowser.host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", localBrowser.origin)
	res := httptest.NewRecorder()
	r.Handler().ServeHTTP(res, req)
	return res
}

func TestPrepareImportLaunchHTTPParity(t *testing.T) {
	t.Parallel()

	t.Run("failure parity with HTTP routes", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		h.start()

		cases := []struct {
			name     string
			httpPath string
			httpBody map[string]any
			impBody  map[string]any
			wantCode int
		}{
			{
				name:     "invalid permission_level",
				httpPath: "/agents/leads/permission",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "bogus"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "bogus"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "full without ack",
				httpPath: "/agents/leads/permission",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "full"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "full"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "non-boolean permission_full_ack",
				httpPath: "/agents/leads/permission",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "workdir-write", "permission_full_ack": "yes"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "workdir-write", "permission_full_ack": "yes"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "invalid approval_strategy",
				httpPath: "/agents/leads/permission",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "workdir-write", "approval_strategy": "bogus"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "workdir-write", "approval_strategy": "bogus"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "unknown harness",
				httpPath: "/agents/leads",
				httpBody: map[string]any{"root": h.root, "harness": "unknown-harness"},
				impBody:  map[string]any{"root": h.root, "harness": "unknown-harness"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "invalid model",
				httpPath: "/agents/leads",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "model": "bad model!"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "model": "bad model!"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "invalid effort",
				httpPath: "/agents/leads",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "effort": "HIGH"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "effort": "HIGH"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "invalid label",
				httpPath: "/agents/leads",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "label": "bad\nlabel"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "label": "bad\nlabel"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "invalid permission_mode",
				httpPath: "/agents/leads",
				httpBody: map[string]any{"root": h.root, "harness": BackendClaude, "permission_mode": "bogus-mode"},
				impBody:  map[string]any{"root": h.root, "harness": BackendClaude, "permission_mode": "bogus-mode"},
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "relative root",
				httpPath: "/agents/leads",
				httpBody: map[string]any{"root": "relative/path", "harness": BackendClaude},
				impBody:  map[string]any{"root": "relative/path", "harness": BackendClaude},
				wantCode: http.StatusBadRequest,
			},
		}

		for _, field := range []string{"permission_level", "permission_full_ack", "approval_strategy", "root", "model"} {
			body := map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "workdir-write"}
			body[field] = nil
			cases = append(cases, struct {
				name     string
				httpPath string
				httpBody map[string]any
				impBody  map[string]any
				wantCode int
			}{field + " null", "/agents/leads/permission", body, body, http.StatusBadRequest})
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rawHTTP, err := json.Marshal(tc.httpBody)
				if err != nil {
					t.Fatal(err)
				}
				rawImp, err := json.Marshal(tc.impBody)
				if err != nil {
					t.Fatal(err)
				}

				res := postLeadHTTP(t, h.runner, tc.httpPath, string(rawHTTP))
				_, impErr := h.runner.PrepareImportLaunch(rawImp)
				if impErr == nil {
					t.Fatalf("expected PrepareImportLaunch error, HTTP returned %d %s", res.Code, res.Body.String())
				}
				var status interface{ HTTPStatus() int }
				if !errors.As(impErr, &status) {
					t.Fatalf("PrepareImportLaunch error %T lacks HTTPStatus(): %v", impErr, impErr)
				}
				if res.Code != tc.wantCode {
					t.Fatalf("HTTP status = %d, want %d (body: %s)", res.Code, tc.wantCode, res.Body.String())
				}
				if status.HTTPStatus() != res.Code {
					t.Fatalf("PrepareImportLaunch status = %d, want HTTP %d", status.HTTPStatus(), res.Code)
				}
				if gotMsg, wantMsg := impErr.Error(), strings.TrimSpace(res.Body.String()); gotMsg != wantMsg {
					t.Fatalf("PrepareImportLaunch msg = %q, want HTTP %q", gotMsg, wantMsg)
				}
				if len(h.runner.List()) != 0 || h.keys.n != 0 {
					t.Fatalf("refused launch mutated state: convs=%d keys=%d", len(h.runner.List()), h.keys.n)
				}
			})
		}

		t.Run("non-boolean isolation rejected", func(t *testing.T) {
			for _, raw := range []string{
				`{"root":` + jsonString(t, h.root) + `,"harness":"claude","isolation":"yes"}`,
				`{"root":` + jsonString(t, h.root) + `,"harness":"claude","isolation":null}`,
			} {
				_, err := h.runner.PrepareImportLaunch(json.RawMessage(raw))
				var status interface{ HTTPStatus() int }
				if !errors.As(err, &status) || status.HTTPStatus() != http.StatusBadRequest {
					t.Fatalf("raw %s: got err=%v, want 400", raw, err)
				}
			}
		})
	})

	t.Run("equivalent inputs and zero side effects", func(t *testing.T) {
		t.Parallel()
		h := permissionHarness(t)
		h.start()

		raw, err := json.Marshal(map[string]any{
			"root":                 h.root,
			"harness":              BackendClaude,
			"model":                "claude-sonnet-4-6",
			"effort":               "medium",
			"label":                "Imported Lead",
			"permission_level":     "",
			"permission_full_ack":  false,
			"approval_strategy":    "",
			"permission_mode":      "",
			"isolation":            true,
			"whiteboard_first":     true,
			"conversation_history": true,
			"dashboard_control":    true,
		})
		if err != nil {
			t.Fatal(err)
		}

		launch, err := h.runner.PrepareImportLaunch(raw)
		if err != nil {
			t.Fatalf("PrepareImportLaunch: %v", err)
		}
		if launch.Root != filepath.Clean(h.root) || launch.Harness != BackendClaude || launch.Model != "claude-sonnet-4-6" || launch.Effort != "medium" {
			t.Fatalf("unexpected launch tuple: %+v", launch)
		}
		if launch.options.PluginIsolation != "isolated" || launch.options.WhiteboardFirst == nil || !*launch.options.WhiteboardFirst || !launch.options.ConvHistoryAccess || !launch.options.DashboardControlAccess {
			t.Fatalf("unexpected mapped LeadOptions: %+v", launch.options)
		}
		if len(h.runner.List()) != 0 || h.keys.n != 0 {
			t.Fatalf("PrepareImportLaunch created state: convs=%d keys=%d", len(h.runner.List()), h.keys.n)
		}

		// Verify HTTP /agents/leads/permission succeeds for the equivalent permission selection.
		permBody, err := json.Marshal(map[string]any{
			"root":                     h.root,
			"harness":                  BackendClaude,
			"permission_level":         "full",
			"permission_full_ack":      true,
			"approval_strategy":        "manual",
			"plugin_isolation":         "isolated",
			"whiteboard_first":         true,
			"conv_history_access":      true,
			"dashboard_control_access": true,
		})
		if err != nil {
			t.Fatal(err)
		}
		res := postLeadHTTP(t, h.runner, "/agents/leads/permission", string(permBody))
		if res.Code != http.StatusCreated {
			t.Fatalf("HTTP /agents/leads/permission = %d %s", res.Code, res.Body.String())
		}
		impPerm, err := h.runner.PrepareImportLaunch(json.RawMessage(mapStringJSON(t, map[string]any{
			"root":                 h.root,
			"harness":              BackendClaude,
			"permission_level":     "full",
			"permission_full_ack":  true,
			"approval_strategy":    "manual",
			"isolation":            true,
			"whiteboard_first":     true,
			"conversation_history": true,
			"dashboard_control":    true,
		})))
		if err != nil {
			t.Fatalf("PrepareImportLaunch permission parity: %v", err)
		}
		if impPerm.options.PermissionLevel != PermissionFull || !impPerm.options.PermissionFullAck || impPerm.options.ApprovalStrategy != ApprovalStrategyManual {
			t.Fatalf("unexpected permission options: %+v", impPerm.options)
		}
	})
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mapStringJSON(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCreateImportedLeadLifecycleAndRollback(t *testing.T) {
	t.Parallel()

	t.Run("staged success observed at publication and session idle", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		var mu sync.Mutex
		var observedID string
		var handoffAtPublish, snapshotAtPublish bool
		h.runner = NewRunner(h.opts)
		h.runner.SetLeadLabelInitializer(
			func(_ string, requested string, _ map[string]struct{}) (string, error) {
				if requested == "" {
					return "Imported Lead", nil
				}
				return requested, nil
			},
			func(string) error { return nil },
		)
		h.runner.Start(func(replyID, _ string) {
			sessionDir := wsdashboard.SessionDir(h.dir, replyID)
			_, errH := os.Stat(filepath.Join(sessionDir, wsclaudeimport.HandoffFileName))
			_, errS := os.Stat(filepath.Join(sessionDir, wsclaudeimport.SnapshotPartName(1)))
			mu.Lock()
			observedID = replyID
			handoffAtPublish = errH == nil
			snapshotAtPublish = errS == nil
			mu.Unlock()
		})
		t.Cleanup(h.runner.Close)

		launch, err := h.runner.PrepareImportLaunch(json.RawMessage(mapStringJSON(t, map[string]any{
			"root":    h.root,
			"harness": BackendClaude,
		})))
		if err != nil {
			t.Fatalf("PrepareImportLaunch: %v", err)
		}

		stagingDir := filepath.Join(h.dir, wsclaudeimport.StagingDirName, "job-success")
		if err := os.MkdirAll(stagingDir, 0o700); err != nil {
			t.Fatal(err)
		}
		seedTestImportFiles(t, stagingDir, h.root)

		st, err := h.runner.CreateImportedLead(launch, stagingDir)
		if err != nil {
			t.Fatalf("CreateImportedLead: %v", err)
		}
		if st.Status != StatusIdle || st.Process {
			t.Fatalf("expected idle session with no process, got status=%q process=%v", st.Status, st.Process)
		}
		if len(h.holders.opList()) != 0 {
			t.Fatalf("expected no turn or process started, got holder ops=%v", h.holders.opList())
		}
		if _, err := os.Stat(stagingDir); !os.IsNotExist(err) {
			t.Fatalf("expected staging dir %s removed on success, stat err=%v", stagingDir, err)
		}

		eventually(t, "publication callback", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return observedID == st.ID
		})
		mu.Lock()
		if !handoffAtPublish || !snapshotAtPublish {
			mu.Unlock()
			t.Fatalf("staged files missing at publication: handoff=%v snapshot=%v", handoffAtPublish, snapshotAtPublish)
		}
		mu.Unlock()
	})

	t.Run("invalid staging rolls back label and session dir", func(t *testing.T) {
		t.Parallel()
		for _, kind := range []string{"missing-handoff", "foreign-file", "subdir", "malformed-handoff", "symlink"} {
			t.Run(kind, func(t *testing.T) {
				t.Parallel()
				h := newLeadHarness(t)
				h.runner = NewRunner(h.opts)
				var mu sync.Mutex
				var initID, rolledBackID string
				h.runner.SetLeadLabelInitializer(
					func(id, _ string, _ map[string]struct{}) (string, error) {
						mu.Lock()
						initID = id
						mu.Unlock()
						return "Imported Lead", nil
					},
					func(id string) error {
						mu.Lock()
						rolledBackID = id
						mu.Unlock()
						return nil
					},
				)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)

				launch, err := h.runner.PrepareImportLaunch(json.RawMessage(mapStringJSON(t, map[string]any{
					"root":    h.root,
					"harness": BackendClaude,
				})))
				if err != nil {
					t.Fatalf("PrepareImportLaunch: %v", err)
				}

				stagingDir := filepath.Join(h.dir, wsclaudeimport.StagingDirName, "job-"+kind)
				if err := os.MkdirAll(stagingDir, 0o700); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "missing-handoff":
					if err := os.WriteFile(filepath.Join(stagingDir, wsclaudeimport.SnapshotPartName(1)), []byte("{}\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				case "foreign-file":
					seedTestImportFiles(t, stagingDir, h.root)
					if err := os.WriteFile(filepath.Join(stagingDir, "foreign.txt"), []byte("bad"), 0o600); err != nil {
						t.Fatal(err)
					}
				case "subdir":
					seedTestImportFiles(t, stagingDir, h.root)
					if err := os.Mkdir(filepath.Join(stagingDir, "nested"), 0o700); err != nil {
						t.Fatal(err)
					}
				case "malformed-handoff":
					if err := os.WriteFile(filepath.Join(stagingDir, wsclaudeimport.HandoffFileName), []byte("{bad-json"), 0o600); err != nil {
						t.Fatal(err)
					}
				case "symlink":
					target := filepath.Join(h.root, "outside.jsonl")
					if err := os.WriteFile(target, []byte("{}\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					seedTestImportFiles(t, stagingDir, h.root)
					linkPath := filepath.Join(stagingDir, wsclaudeimport.SnapshotPartName(2))
					if err := os.Symlink(target, linkPath); err != nil {
						t.Skipf("symlink unsupported: %v", err)
					}
				}

				if _, err := h.runner.CreateImportedLead(launch, stagingDir); err == nil {
					t.Fatalf("expected error for invalid staging %s", kind)
				}
				if len(h.runner.List()) != 0 {
					t.Fatalf("expected zero registered sessions, got %d", len(h.runner.List()))
				}
				mu.Lock()
				gotInit, gotRollback := initID, rolledBackID
				mu.Unlock()
				if gotInit == "" || gotRollback != gotInit {
					t.Fatalf("label rollback mismatch: init=%q rollback=%q", gotInit, gotRollback)
				}
				if _, err := os.Stat(wsdashboard.SessionDir(h.dir, gotInit)); !os.IsNotExist(err) {
					t.Fatalf("expected session dir removed after rollback, stat err=%v", err)
				}
			})
		}
	})

	t.Run("persist failure rolls back moved files and label", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		h.runner = NewRunner(h.opts)
		var mu sync.Mutex
		var initID, rolledBackID string
		h.runner.SetLeadLabelInitializer(
			func(id, _ string, _ map[string]struct{}) (string, error) {
				mu.Lock()
				initID = id
				mu.Unlock()
				// Block atomic record write at recordPath(sessionDir) so persistAgentRecord fails after moveImportFiles.
				if err := os.Mkdir(recordPath(wsdashboard.SessionDir(h.dir, id)), 0o700); err != nil {
					return "", err
				}
				return "Imported Lead", nil
			},
			func(id string) error {
				mu.Lock()
				rolledBackID = id
				mu.Unlock()
				return nil
			},
		)
		h.runner.Start(nil)
		t.Cleanup(h.runner.Close)

		launch, err := h.runner.PrepareImportLaunch(json.RawMessage(mapStringJSON(t, map[string]any{
			"root":    h.root,
			"harness": BackendClaude,
		})))
		if err != nil {
			t.Fatalf("PrepareImportLaunch: %v", err)
		}
		stagingDir := filepath.Join(h.dir, wsclaudeimport.StagingDirName, "job-persist-fail")
		if err := os.MkdirAll(stagingDir, 0o700); err != nil {
			t.Fatal(err)
		}
		seedTestImportFiles(t, stagingDir, h.root)

		if _, err := h.runner.CreateImportedLead(launch, stagingDir); err == nil {
			t.Fatal("expected CreateImportedLead to fail on persist error")
		}
		if len(h.runner.List()) != 0 {
			t.Fatalf("expected zero registered sessions, got %d", len(h.runner.List()))
		}
		mu.Lock()
		gotInit, gotRollback := initID, rolledBackID
		mu.Unlock()
		if gotInit == "" || gotRollback != gotInit {
			t.Fatalf("label rollback mismatch: init=%q rollback=%q", gotInit, gotRollback)
		}
		if _, err := os.Stat(wsdashboard.SessionDir(h.dir, gotInit)); !os.IsNotExist(err) {
			t.Fatalf("expected session dir removed after persist rollback, stat err=%v", err)
		}
	})

	t.Run("unprepared launch and empty staging dir rejected", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		h.start()

		if _, err := h.runner.CreateImportedLead(ImportLaunch{}, filepath.Join(h.dir, "staging")); err == nil {
			t.Fatal("expected error for unprepared ImportLaunch")
		}
		launch, err := h.runner.PrepareImportLaunch(json.RawMessage(mapStringJSON(t, map[string]any{
			"root":    h.root,
			"harness": BackendClaude,
		})))
		if err != nil {
			t.Fatalf("PrepareImportLaunch: %v", err)
		}
		if _, err := h.runner.CreateImportedLead(launch, ""); err == nil {
			t.Fatal("expected error for empty stagingDir")
		}
	})
}

func TestImportSummaryTargetTierAndFallback(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.opts.Backends[BackendCodex] = BackendRegistration{
		Backend:          CodexBackend{Command: fakeHarness("codex")},
		Permission:       builtinPermission(BackendCodex),
		Lifecycle:        builtinLifecycle(BackendCodex),
		LeadProfile:      LeadProfileCodex,
		PermissionModes:  CodexPermissionModes,
		PermissionLevels: LeadPermissionLevels(),
		Catalog:          CodexCatalog(),
	}
	h.opts.TierRoles = func() ([]wsconfig.TierRole, error) {
		return []wsconfig.TierRole{{Name: CompactionSummaryRole, Size: "medium"}}, nil
	}
	h.start()

	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "medium", "", "summary-codex-med", BackendCodex, "low"); err != nil {
		t.Fatal(err)
	}
	setTierRouting(t, h.opts.Config, `{"nodes":{"compaction-summary":{"*":"codex.medium"}}}`)

	launch, err := h.runner.PrepareImportLaunch(json.RawMessage(mapStringJSON(t, map[string]any{
		"root":    h.root,
		"harness": BackendClaude,
		"model":   "claude-sonnet-4-6",
		"effort":  "high",
	})))
	if err != nil {
		t.Fatalf("PrepareImportLaunch: %v", err)
	}

	// 1. Routed compaction-summary tier when pool supports the routed harness.
	h.runner.SetCompactionSummary(CompactionSummaryWiring{
		Pool:  importSummaryTestPool{supports: func(harness string) bool { return harness == TierRuntimeHarness(BackendCodex) }},
		Stage: SupervisorStage{Role: CompactionSummaryRole, Size: "medium", SystemPrompt: "should be cleared", Schema: json.RawMessage(`{"type":"object"}`)},
	})
	got := h.runner.ImportSummaryTarget(launch)
	if got.Harness != TierRuntimeHarness(BackendCodex) || got.Model != "summary-codex-med" || got.Effort != "low" || got.Mode != PureOneShot || got.SystemPrompt != "" {
		t.Fatalf("unexpected routed ImportSummaryTarget: %+v", got)
	}

	// 2. Falls back to launch tuple when pool does not support the routed harness.
	h.runner.SetCompactionSummary(CompactionSummaryWiring{
		Pool:  importSummaryTestPool{supports: func(string) bool { return false }},
		Stage: SupervisorStage{Role: CompactionSummaryRole, Size: "medium", SystemPrompt: "unused", Schema: json.RawMessage(`{"type":"object"}`)},
	})
	fallback := h.runner.ImportSummaryTarget(launch)
	if fallback.Harness != TierRuntimeHarness(BackendClaude) || fallback.Model != "claude-sonnet-4-6" || fallback.Effort != "high" || fallback.Mode != PureOneShot {
		t.Fatalf("unexpected unsupported-pool fallback: %+v", fallback)
	}

	// 3. Falls back to launch tuple when compaction summary pool is unwired.
	h.runner.SetCompactionSummary(CompactionSummaryWiring{})
	unwired := h.runner.ImportSummaryTarget(launch)
	if unwired.Harness != TierRuntimeHarness(BackendClaude) || unwired.Model != "claude-sonnet-4-6" || unwired.Effort != "high" || unwired.Mode != PureOneShot {
		t.Fatalf("unexpected unwired fallback: %+v", unwired)
	}
}

func TestImportSummarySchemaWithPoolValidator(t *testing.T) {
	t.Parallel()
	var schema map[string]any
	if err := json.Unmarshal(wsclaudeimport.SummaryResponseSchema(), &schema); err != nil {
		t.Fatalf("unmarshal SummaryResponseSchema: %v", err)
	}

	good := `{
		"goal_and_context": "Migrate auth middleware",
		"current_work": "Updating token verification",
		"decisions": ["Use RS256"],
		"files_and_artifacts": ["internal/auth/verify.go"],
		"open_questions_or_next_steps": [],
		"caveats": []
	}`
	if cleaned, err := validateResponseJSON(good, schema); err != nil || cleaned == "" {
		t.Fatalf("expected valid summary to pass, got cleaned=%q err=%v", cleaned, err)
	}

	badSchemaCases := []struct {
		name  string
		reply string
		want  error
	}{
		{
			name:  "missing required field",
			reply: `{"goal_and_context":"g","current_work":"c","decisions":[],"files_and_artifacts":[],"open_questions_or_next_steps":[]}`,
			want:  ErrSchemaViolation,
		},
		{
			name:  "extra field",
			reply: `{"goal_and_context":"g","current_work":"c","decisions":[],"files_and_artifacts":[],"open_questions_or_next_steps":[],"caveats":[],"extra":1}`,
			want:  ErrSchemaViolation,
		},
		{
			name:  "wrong field type",
			reply: `{"goal_and_context":"g","current_work":"c","decisions":"not-an-array","files_and_artifacts":[],"open_questions_or_next_steps":[],"caveats":[]}`,
			want:  ErrSchemaViolation,
		},
		{
			name:  "invalid json",
			reply: `{not-json`,
			want:  ErrInvalidJSONResponse,
		},
	}

	for _, tc := range badSchemaCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateResponseJSON(tc.reply, schema); !errors.Is(err, tc.want) {
				t.Fatalf("validateResponseJSON(%s) = %v, want %v", tc.name, err, tc.want)
			}
		})
	}
}
