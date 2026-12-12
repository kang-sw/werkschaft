package wsagent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const durableInstructionExtension = "durable-instruction-fixture"

func newDurableInstructionHarness(t *testing.T) (*leadHarness, *fakeBackend) {
	t.Helper()
	h := newLeadHarness(t)
	b := &fakeBackend{}
	h.opts.Backends[durableInstructionExtension] = BackendRegistration{
		Backend: durableStartFixture{fakeBackend: b}, ProcessKind: ProcessDurable,
		LeadProfile: "durable-instruction-lead", WorkerProfile: "durable-instruction-worker", WorkerCapable: true,
		Lifecycle:        LifecyclePolicy{ComposedLeadInstructions: true},
		Permission:       PermissionPolicy{LegacyDefault: PermissionWorkdirWrite},
		PermissionLevels: LeadPermissionLevels(), PermissionModes: LeadPermissionModes,
	}
	h.opts.DaemonMCP = func(string) (MCPCommand, error) { return MCPCommand{}, nil }
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{}, nil }
	writeStructured(t, filepath.Join(h.opts.Config.ConfigHome, "config.json"), map[string]string{
		ProfilePrefix + "durable-instruction-lead":   `{"backend":"durable-instruction-fixture","lead":true,"model":"m"}`,
		ProfilePrefix + "durable-instruction-worker": `{"backend":"durable-instruction-fixture","model":"m","ws_tools":["git.status"]}`,
	})
	editInstructions(t, h.opts.Config, durableInstructionExtension, `{"text":"DURABLE-HARNESS","models":{"m":{"text":"DURABLE-MODEL"}}}`)
	h.opts.LeadManual = func(_, _, _ string) (string, error) { return "fixture manual", nil }
	store, err := wsmeta.Open(t.TempDir(), wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	_, err = store.Cutover(context.Background(), wsmeta.CutoverOptions{
		Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.runner = NewRunner(h.opts)
	h.runner.SetMeta(store, snap)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	h.runner.Start(nil)
	t.Cleanup(h.runner.Close)
	return h, b
}

func durableInstructionConversation(t *testing.T, h *leadHarness, lead bool) string {
	t.Helper()
	if lead {
		return h.lead(durableInstructionExtension, LeadOptions{}).ID
	}
	st, err := h.runner.Create("durable-instruction-worker", h.root)
	if err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func durableInstructionRecord(t *testing.T, h *leadHarness, id string) Record {
	t.Helper()
	rec, ok := h.runner.readAgentRecordFromStore(id, durableInstructionExtension)
	if !ok {
		t.Fatal("missing authoritative durable record")
	}
	return rec
}

func checkDurableInstructionSetup(t *testing.T, h *leadHarness, b *fakeBackend, id string, index int) Record {
	t.Helper()
	spec := b.start(index)
	body := instructionsOf(t, spec)
	if strings.Count(body, "DURABLE-HARNESS") != 1 || strings.Count(body, "DURABLE-MODEL") != 1 ||
		!strings.Contains(body, "DURABLE-HARNESS\n\nDURABLE-MODEL") || len(body) != spec.instructionsBytes {
		t.Fatalf("fresh durable StartSpec delivered %q (%d bytes)", body, spec.instructionsBytes)
	}
	rec := durableInstructionRecord(t, h, id)
	want := AppliedInstructions{
		Harness: durableInstructionExtension, Model: "m", DaemonNonce: h.runner.daemonNonce,
		HarnessHash: fmt.Sprintf("%x", sha256.Sum256([]byte("DURABLE-HARNESS"))),
		ModelHash:   fmt.Sprintf("%x", sha256.Sum256([]byte("DURABLE-MODEL"))),
	}
	if spec.SessionID == "" || spec.SessionID != rec.SessionID || spec.Holder != nil || rec.HolderID != "" ||
		rec.AppliedInstructions == nil || *rec.AppliedInstructions != want {
		t.Fatalf("fresh durable ID %q, record ID %q, evidence %+v, want %+v", spec.SessionID, rec.SessionID, rec.AppliedInstructions, want)
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsCurrent)
	return rec
}

func TestHarnessInstructionDurableExtensionFresh(t *testing.T) {
	for _, lead := range []bool{false, true} {
		t.Run(fmt.Sprintf("lead=%t", lead), func(t *testing.T) {
			h, b := newDurableInstructionHarness(t)
			id := durableInstructionConversation(t, h, lead)
			c := h.runner.conv(id)
			var err error
			c.do(func() { err = c.startProcess() })
			if err != nil {
				t.Fatal(err)
			}
			before := checkDurableInstructionSetup(t, h, b, id, 0)
			editInstructions(t, h.opts.Config, durableInstructionExtension, `{"text":"EDITED-HARNESS","models":{"m":{"text":"EDITED-MODEL"}}}`)
			h.runner.ReloadGlobalConfig()
			checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingBoth)
			c.do(func() {
				c.stopProcess("")
				err = c.startProcess()
			})
			if err != nil {
				t.Fatal(err)
			}
			spec := b.start(1)
			// Both roles may recompose their own parts, but a retained native
			// session must not receive either old or newly edited defaults.
			if spec.Instructions != "" {
				body := instructionsOf(t, spec)
				if strings.Contains(body, "DURABLE-") || strings.Contains(body, "EDITED-") {
					t.Fatalf("retaining resume reapplied defaults: %q", body)
				}
			}
			after := durableInstructionRecord(t, h, id)
			if spec.SessionID != before.SessionID || after.AppliedInstructions == nil || *after.AppliedInstructions != *before.AppliedInstructions {
				t.Fatalf("same-session resume lost evidence: ID %q, stamp %+v", spec.SessionID, after.AppliedInstructions)
			}
			checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingBoth)
		})
	}
}

func TestHarnessInstructionDurableExtensionUnknownResume(t *testing.T) {
	for _, lead := range []bool{false, true} {
		for _, stale := range []bool{false, true} {
			t.Run(fmt.Sprintf("lead=%t/stale=%t", lead, stale), func(t *testing.T) {
				h, b := newDurableInstructionHarness(t)
				id := durableInstructionConversation(t, h, lead)
				c := h.runner.conv(id)
				var err error
				c.do(func() {
					err = c.update(func(rec *Record) {
						rec.SessionID = "pre-existing-native"
						if stale {
							rec.AppliedInstructions = h.runner.bindInstructions(h.runner.instructionSetup(durableInstructionExtension, "m").stamp, "")
							rec.AppliedInstructions.DaemonNonce = "previous-daemon"
						}
					})
					if err == nil {
						err = c.startProcess()
					}
				})
				if err != nil {
					t.Fatal(err)
				}
				spec := b.start(0)
				if spec.SessionID != "pre-existing-native" {
					t.Fatalf("replaced existing ID: %q", spec.SessionID)
				}
				if spec.Instructions != "" && strings.Contains(instructionsOf(t, spec), "DURABLE-") {
					t.Fatal("unknown resume received fresh defaults")
				}
				if rec := durableInstructionRecord(t, h, id); rec.AppliedInstructions != nil {
					t.Fatalf("unknown resume acquired evidence: %+v", rec.AppliedInstructions)
				}
				checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsUnknown)
			})
		}
	}
}

func TestHarnessInstructionDurableExtensionRetry(t *testing.T) {
	h, b := newDurableInstructionHarness(t)
	id := durableInstructionConversation(t, h, true)
	c := h.runner.conv(id)
	b.startErr = errors.New("fixture open refused")
	var err error
	c.do(func() { err = c.startProcess() })
	failed := durableInstructionRecord(t, h, id)
	if err == nil || !strings.Contains(err.Error(), "fixture open refused") || failed.SessionID == "" || failed.AppliedInstructions != nil {
		t.Fatalf("failed fresh open: %v, ID %q, evidence %+v", err, failed.SessionID, failed.AppliedInstructions)
	}
	b.mu.Lock()
	b.startErr = nil
	b.mu.Unlock()
	c.do(func() { err = c.startProcess() })
	if err != nil {
		t.Fatal(err)
	}
	if rec := checkDurableInstructionSetup(t, h, b, id, 0); rec.SessionID != failed.SessionID {
		t.Fatalf("retry changed the staged ID: %q -> %q", failed.SessionID, rec.SessionID)
	}
}

func TestHarnessInstructionDurableExtensionSwitch(t *testing.T) {
	h, b := newDurableInstructionHarness(t)
	id := h.lead(BackendClaude, LeadOptions{}).ID
	if err := h.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: durableInstructionExtension, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	h.quiesce(id)
	checkDurableInstructionSetup(t, h, b, id, 0)
}

func TestHarnessInstructionDurableExtensionRollback(t *testing.T) {
	h, b := newDurableInstructionHarness(t)
	id := durableInstructionConversation(t, h, true)
	c := h.runner.conv(id)
	b.startErr = errors.New("fixture open refused")
	var err error
	c.do(func() { err = c.startProcess() })
	before := durableInstructionRecord(t, h, id)
	if err == nil || before.SessionID == "" || before.AppliedInstructions != nil {
		t.Fatalf("expected an unopened source: %v, %+v", err, before.AppliedInstructions)
	}
	// A switch may be attempted after an open failed. Staging an external
	// target must not discard proof that the source ID has never opened.
	c.do(func() {
		note := c.compactNote
		saved := c.beginHarnessSwitch(&harnessTarget{profile: LeadProfileClaude, backend: BackendClaude})
		c.rollbackHarnessSwitch(saved, note)
	})
	if rec := durableInstructionRecord(t, h, id); rec.Backend != before.Backend || rec.SessionID != before.SessionID {
		t.Fatalf("rollback changed source identity: %s/%s", rec.Backend, rec.SessionID)
	}
	b.mu.Lock()
	b.startErr = nil
	b.mu.Unlock()
	c.do(func() { err = c.startProcess() })
	if err != nil {
		t.Fatal(err)
	}
	checkDurableInstructionSetup(t, h, b, id, 0)
}

func TestHarnessInstructionDurableExtensionFreshIDMismatch(t *testing.T) {
	h, b := newDurableInstructionHarness(t)
	id := durableInstructionConversation(t, h, true)
	c := h.runner.conv(id)
	b.startErr = errors.New("fixture open refused")
	var err error
	c.do(func() { err = c.startProcess() })
	if err == nil {
		t.Fatal("expected failed fresh open")
	}
	b.mu.Lock()
	b.startErr = nil
	b.mu.Unlock()
	c.do(func() {
		err = c.update(func(rec *Record) { rec.SessionID = "another-native" })
		if err == nil {
			err = c.startProcess()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	spec := b.start(0)
	if spec.SessionID != "another-native" || strings.Contains(instructionsOf(t, spec), "DURABLE-") {
		t.Fatalf("freshness escaped its specific ID: %+v", spec)
	}
	if rec := durableInstructionRecord(t, h, id); rec.AppliedInstructions != nil {
		t.Fatalf("unrelated ID acquired evidence: %+v", rec.AppliedInstructions)
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsUnknown)
}
